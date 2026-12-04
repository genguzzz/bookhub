// Reader for a library book: loads the book, the chosen file, progress, annotations and reader settings,
// then hands them to the reader bundle (components/reader/ReaderHost.tsx). `?fileId=` picks a format;
// `?offline=1` opens the copy on this phone.
import { useCallback } from "react";
import { useLocalSearchParams } from "expo-router";
import { DEFAULT_READER_SETTINGS, type OpenBook, type ReaderSettings } from "@shared/reader-protocol";
import { ReaderHost, type Prepared } from "@/components/reader/ReaderHost";
import { api, type Annotation, type Book, type BookFile, type Progress } from "@/lib/api";
import { getCached, mutate } from "@/lib/query";
import { offlineEntry } from "@/lib/offline";

// Which file opens when a book has several formats (text first, PDF last).
const PREFERRED = ["epub", "azw3", "mobi", "fb2", "fbz", "txt", "cbz", "cbr", "cb7", "pdf"];
function pickFile(files: BookFile[], fileId?: number): BookFile {
  const ok = files.filter((f) => f.status === "ok");
  const byId = fileId ? ok.find((f) => f.id === fileId) : undefined;
  const best = byId ?? [...ok].sort((a, b) => (PREFERRED.indexOf(a.format) + 99) % 99 - (PREFERRED.indexOf(b.format) + 99) % 99)[0];
  if (!best) throw new Error(files.length ? "这本书的文件缺失或损坏" : "这本书没有可读的文件");
  return best;
}

async function nextInSeries(book: Book): Promise<OpenBook["next"]> {
  if (!book.series) return null;
  const s = await api.series(book.series.id);
  const i = s.books.findIndex((b) => b.id === book.id);
  const n = i >= 0 ? s.books[i + 1] : undefined;
  return n ? { bookId: n.id, title: n.title } : null;
}

export default function ReadBook() {
  const params = useLocalSearchParams<{ bookId: string; fileId?: string; offline?: string }>();
  const bookId = Number(params.bookId);
  const fileParam = params.fileId ? Number(params.fileId) : undefined;
  const cachedBook = getCached<Book>(`book:${bookId}`);

  const prepare = useCallback(async (offline: boolean): Promise<Prepared> => {
    if (offline) {
      const e = offlineEntry(bookId);
      if (!e) throw new Error("这本书没有下载到本机");
      const global = getCached<ReaderSettings>("readerSettings") ?? DEFAULT_READER_SETTINGS;
      const progress = getCached<Progress | null>(`book:${bookId}:progress`);
      const locator = e.pending?.locator ?? (progress?.fileId === e.fileId ? progress.locator : undefined);
      return {
        // CBZ opens through foliate's comic-book support offline: the comic engine needs the server's page API
        book: { bookId, fileId: e.fileId, title: e.title, format: e.format, engine: e.engine === "comic" ? "foliate" : e.engine, url: e.uri, direction: e.direction, next: null },
        locator, settings: global, globalSettings: global, override: null, annotations: getCached<Annotation[]>(`book:${bookId}:notes`) ?? [], coverUri: e.coverUri, offline: true,
      };
    }
    const [book, progress, annotations, rs, over] = await Promise.all([
      api.book(bookId), api.progress(bookId), api.annotations(bookId), api.readerSettings(), api.bookReaderSettings(bookId),
    ]);
    mutate(`book:${bookId}`, () => book);
    mutate(`book:${bookId}:progress`, () => progress);
    mutate(`book:${bookId}:notes`, () => annotations);
    // `global` is null until the user saves once; defaults fill fields older saves lack
    const global: ReaderSettings = { ...DEFAULT_READER_SETTINGS, ...(rs.global ?? {}) };
    mutate("readerSettings", () => global);
    const file = pickFile(book.files, fileParam);
    let pages: OpenBook["pages"];
    if (file.engine === "comic") {
      const fp = await api.filePages(file.id);
      pages = { count: fp.count, url: api.pageUrlTemplate(file.id) };
    }
    const e = offlineEntry(bookId);
    const pending = e?.pending && e.pending.fileId === file.id ? e.pending : undefined;
    const serverNewer = pending && progress && progress.updatedAt > pending.updatedAt;
    const locator = pending && !serverNewer ? pending.locator : progress?.fileId === file.id ? progress.locator : undefined;
    return {
      book: {
        bookId, fileId: file.id, title: book.title, format: file.format, engine: file.engine,
        url: file.engine === "comic" ? null : api.fileContentUrl(file.id), pages, direction: book.readingDirection,
        next: book.kind === "comic" ? await nextInSeries(book).catch(() => null) : null,
      },
      locator,
      serverProgress: pending && serverNewer ? progress ?? undefined : undefined,
      settings: { ...global, ...(over.override ?? {}) },
      globalSettings: global,
      override: over.override,
      annotations,
      cover: book.cover,
      offline: false,
    };
  }, [bookId, fileParam]);

  return <ReaderHost bookId={bookId} title={cachedBook?.title ?? offlineEntry(bookId)?.title ?? ""} prepare={prepare} initialOffline={params.offline === "1"} />;
}
