// Reader for a library book. A copy on this phone (lib/bookCache.ts) opens at once from the cached book, settings,
// progress and notes, and the server is asked afterwards (`sync`: newer progress from another device, notes,
// settings, a changed file). Without a copy the book opens from the server right away — the reader reads the file
// in byte ranges, so a large book does not wait for its download — and once the first page shows the file
// downloads to the phone in the background for the next open. Files on cloud storage (`direct` links) download
// first (the CDN is fast). Comic page sets that stay on the server use cached pages. `?fileId=` picks a format.
// Web reads straight from the server (also in ranges).
import { useCallback } from "react";
import { useLocalSearchParams } from "expo-router";
import { DEFAULT_READER_SETTINGS, type Locator, type OpenBook, type ReaderSettings } from "@shared/reader-protocol";
import { ReaderHost, type PrepareCtx, type Prepared, type SyncResult } from "@/components/reader/ReaderHost";
import { api, deviceName, type Annotation, type Book, type Progress } from "@/lib/api";
import { getCached, mutate } from "@/lib/query";
import { logger } from "@/lib/log";
import {
  bookMeta, cacheSupported, cachePages, canCache, cachedFor, coverUri, download, fileUri, pendingFor, pickFile, revalidate, touch, type CachedFile,
} from "@/lib/bookCache";

const log = logger("reader");

async function nextInSeries(book: Book): Promise<OpenBook["next"]> {
  if (!book.series || book.kind !== "comic") return null;
  const s = await api.series(book.series.id);
  const i = s.books.findIndex((b) => b.id === book.id);
  const n = i >= 0 ? s.books[i + 1] : undefined;
  return n ? { bookId: n.id, title: n.title } : null;
}

/** Where to open: this phone's unsent progress or the server's, whichever is newer, for this file. */
function startAt(bookId: number, fileId: number, progress: Progress | null | undefined): { locator?: Locator; at: string } {
  const pending = pendingFor(bookId);
  const mine = pending?.fileId === fileId ? pending : undefined;
  const theirs = progress?.fileId === fileId ? progress : undefined;
  if (mine && (!theirs || mine.updatedAt >= theirs.updatedAt)) return { locator: mine.locator, at: mine.updatedAt };
  return theirs ? { locator: theirs.locator, at: theirs.updatedAt } : { at: "" };
}

const globalOf = (rs: ReaderSettings | null | undefined): ReaderSettings => ({ ...DEFAULT_READER_SETTINGS, ...(rs ?? {}) });

/** Fetch everything the reader shows and keep it for the next (offline) open. */
async function fetchBookData(bookId: number) {
  const [book, progress, annotations, rs, over] = await Promise.all([
    api.book(bookId), api.progress(bookId), api.annotations(bookId), api.readerSettings(), api.bookReaderSettings(bookId),
  ]);
  // `global` is null until the user saves once; defaults fill fields older saves lack
  const global = globalOf(rs.global);
  mutate(`book:${bookId}`, () => book);
  mutate(`book:${bookId}:progress`, () => progress);
  mutate(`book:${bookId}:notes`, () => annotations);
  mutate("readerSettings", () => global);
  mutate(`book:${bookId}:readerOverride`, () => over.override);
  return { book, progress, annotations, global, override: over.override };
}

export default function ReadBook() {
  const params = useLocalSearchParams<{ bookId: string; fileId?: string }>();
  const bookId = Number(params.bookId);
  const fileParam = params.fileId ? Number(params.fileId) : undefined;
  const cachedBook = getCached<Book>(`book:${bookId}`);

  const prepare = useCallback(async (ctx: PrepareCtx): Promise<Prepared> => {
    const local = cacheSupported ? cachedFor(bookId, fileParam) : undefined;
    if (local) return fromPhone(bookId, local);

    const d = await fetchBookData(bookId);
    const file = pickFile(d.book.files, fileParam);
    const start = startAt(bookId, file.id, d.progress);
    const next = await nextInSeries(d.book).catch(() => null);
    mutate(`book:${bookId}:next`, () => next);
    let url: string | null = null;
    let pages: OpenBook["pages"];
    let engine = file.engine;
    let format = file.format;
    const link = cacheSupported && canCache(file) ? await api.fileLink(file.id) : null;
    let afterOpen: (() => void) | undefined;
    // a CBZ from a far server opens sooner page by page; from cloud storage the whole file is quick
    if (link && link.direct) {
      ctx.onProgress({ done: 0, total: link.size || file.size });
      const e = await download(bookMeta(d.book), file, { link, onProgress: ctx.onProgress });
      if (ctx.cancelled()) throw new Error("已取消");
      touch(e);
      url = fileUri(e);
      engine = e.engine;
      format = e.format;
    } else if (link && file.engine !== "comic") {
      url = api.fileContentUrl(file.id);
      const meta = bookMeta(d.book);
      afterOpen = () => void download(meta, file, { link }).then(
        () => log.info("cached after opening from the server", { bookId, fileId: file.id }),
        (e: unknown) => log.warn("background download failed", { bookId, fileId: file.id, e }),
      );
    } else if (file.engine === "comic") {
      const fp = await api.filePages(file.id);
      const tpl = api.pageUrlTemplate(file.id);
      const list = Array.from({ length: fp.count }, (_, i) => ({ index: i, url: tpl.replace("{index}", String(i)) }));
      pages = cacheSupported ? { pages: await cachePages(`f${file.id}`, list, start.locator?.type === "page" ? start.locator.page : 0) } : { count: fp.count, url: tpl };
    } else {
      url = api.fileContentUrl(file.id); // web
    }
    return {
      book: { bookId, fileId: file.id, title: d.book.title, format, engine, url, pages, direction: d.book.readingDirection, next },
      locator: start.locator,
      settings: { ...d.global, ...(d.override ?? {}) },
      globalSettings: d.global,
      override: d.override,
      annotations: d.annotations,
      cover: d.book.cover,
      local: false,
      afterOpen,
    };
  }, [bookId, fileParam]);

  return <ReaderHost bookId={bookId} title={cachedBook?.title ?? cachedFor(bookId)?.title ?? ""} prepare={prepare} />;
}

/** Open the copy on this phone from what the app already knows; `sync` asks the server once the book is shown. */
function fromPhone(bookId: number, local: CachedFile): Prepared {
  touch(local);
  const global = globalOf(getCached<ReaderSettings>("readerSettings"));
  const override = getCached<Partial<ReaderSettings> | null>(`book:${bookId}:readerOverride`) ?? null;
  const start = startAt(bookId, local.fileId, getCached<Progress | null>(`book:${bookId}:progress`));
  const book = getCached<Book>(`book:${bookId}`);
  const sync = async (): Promise<SyncResult> => {
    const d = await fetchBookData(bookId);
    const file = d.book.files.find((f) => f.id === local.fileId);
    if (file) void revalidate(local, bookMeta(d.book), file);
    const p = d.progress;
    const newer = p && p.fileId === local.fileId && p.updatedAt > start.at && p.device !== deviceName ? p : undefined;
    return { progress: newer, annotations: d.annotations, global: d.global, override: d.override };
  };
  return {
    book: {
      bookId, fileId: local.fileId, title: local.title, format: local.format, engine: local.engine, url: fileUri(local), direction: local.direction,
      next: getCached<OpenBook["next"]>(`book:${bookId}:next`) ?? null,
    },
    locator: start.locator,
    settings: { ...global, ...(override ?? {}) },
    globalSettings: global,
    override,
    annotations: getCached<Annotation[]>(`book:${bookId}:notes`) ?? [],
    cover: book?.cover,
    coverUri: coverUri(local),
    local: true,
    sync,
  };
}
