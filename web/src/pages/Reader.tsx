// Reader host (docs/READER.md §2): the reader bundle in a same-origin iframe; this page only saves progress,
// settings and annotations through the API and passes remote progress back. It draws nothing over the reader.
import { useEffect, useRef, useState } from "react";
import { useNavigate, useParams, useSearchParams } from "react-router";
import type { Book, BookFile, Progress } from "@shared/api-types";
import { DEFAULT_READER_SETTINGS, isReaderMessage, PROTOCOL_VERSION, type HostToReader, type OpenBook, type ReaderSettings, type ReaderToHost } from "@shared/reader-protocol";
import { api } from "@/api";
import { useServerEvent, useBack } from "@/lib/hooks";
import { markChapter } from "@/lib/readMarks";
import { isDark, onThemeChange } from "@/theme/theme";
import { ErrorState } from "@/ui/kit";
import { toastError } from "@/ui/toast";

const DEVICE = "网页";
const PREFERRED = ["epub", "azw3", "kf8", "mobi", "fb2", "fbz", "txt", "cbz", "cbr", "cb7", "zip", "pdf"];
type Msg<T extends ReaderToHost["type"]> = Extract<ReaderToHost, { type: T }>;

function pickFile(b: Book, fileId: number | null): BookFile | null {
  const ok = b.files.filter((f) => f.status === "ok");
  if (fileId) return ok.find((f) => f.id === fileId) ?? null;
  return [...ok].sort((x, y) => rank(x.format) - rank(y.format))[0] ?? null;
}
const rank = (f: string) => {
  const i = PREFERRED.indexOf(f.toLowerCase());
  return i < 0 ? 99 : i;
};

export function safeArea() {
  return { top: 0, bottom: 0, left: 0, right: 0 };
}

/** Shared plumbing: the iframe, the message channel, the veil until the reader has loaded. */
export function useReaderFrame(onMessage: (m: ReaderToHost, post: (m: Record<string, unknown>) => void) => void) {
  const frame = useRef<HTMLIFrameElement>(null);
  const [loaded, setLoaded] = useState(false);
  const handler = useRef(onMessage);
  handler.current = onMessage;
  const post = (m: Record<string, unknown>) => frame.current?.contentWindow?.postMessage({ v: PROTOCOL_VERSION, ...m } as HostToReader, location.origin);
  useEffect(() => {
    const f = (e: MessageEvent) => {
      if (e.origin !== location.origin || e.source !== frame.current?.contentWindow || !isReaderMessage(e.data)) return;
      if (e.data.type === "loaded" || e.data.type === "error") setLoaded(true);
      handler.current(e.data, post);
    };
    window.addEventListener("message", f);
    const off = onThemeChange(() => post({ type: "appearance", systemDark: isDark(), safeArea: safeArea() }));
    return () => {
      window.removeEventListener("message", f);
      off();
    };
  }, []);
  return { frame, loaded, post };
}

export function ReaderPage() {
  const { bookId: idParam } = useParams();
  const bookId = Number(idParam);
  const [params] = useSearchParams();
  const nav = useNavigate();
  const back = useBack(`/books/${bookId}`);
  const [error, setError] = useState<unknown>(null);
  const ctx = useRef<{
    book: Book;
    file: BookFile;
    global: ReaderSettings;
    override: Partial<ReaderSettings> | null;
    lastSaved: string | null;
    pending: Msg<"relocate"> | null;
    last: Msg<"relocate"> | null;
    finished: boolean;
    timer?: ReturnType<typeof setTimeout>;
    coverSent: boolean;
    open: Record<string, unknown> | null;
  } | null>(null);

  const save = async (post: (m: Record<string, unknown>) => void, force = false) => {
    const c = ctx.current;
    const r = c?.pending ?? (force ? c?.last : null);
    if (!c || !r) return;
    c.pending = null;
    clearTimeout(c.timer);
    const updatedAt = new Date().toISOString();
    c.lastSaved = updatedAt;
    try {
      const res = await api.saveProgress(c.book.id, { fileId: c.file.id, locator: r.locator, percentage: r.percentage, finished: c.finished || undefined, device: DEVICE, updatedAt });
      if (!res.accepted) post({ type: "progressRemote", progress: res.progress });
    } catch (e) {
      console.warn("[web] progress not saved", e);
      post({ type: "toast", title: "未能保存阅读进度", body: (e as Error).message, error: true });
    }
  };

  const { frame, loaded, post } = useReaderFrame(async (m, post) => {
    const c = ctx.current;
    switch (m.type) {
      case "ready":
        if (c?.open) post(c.open);
        break;
      case "relocate":
        if (!c) return;
        c.pending = m;
        c.last = m;
        clearTimeout(c.timer);
        c.timer = setTimeout(() => save(post), 2000);
        break;
      case "closed":
        await save(post);
        back();
        break;
      case "settingsChanged":
        if (!c) return;
        try {
          if (m.scope === "global") {
            c.global = { ...c.global, ...m.changed };
            await api.saveReaderSettings(c.global);
          } else {
            c.override = { ...(c.override ?? {}), ...m.changed };
            await api.saveBookReaderSettings(bookId, c.override);
          }
        } catch (e) {
          post({ type: "toast", title: "未能保存阅读设置", body: (e as Error).message, error: true });
        }
        break;
      case "annotationCreate":
        try {
          const a = await api.createAnnotation(bookId, m.annotation);
          post({ type: "annotationSaved", replyTo: m.id, annotation: a });
        } catch (e) {
          post({ type: "toast", title: "未能保存笔记", body: (e as Error).message, error: true });
        }
        break;
      case "annotationUpdate":
        try {
          const a = await api.updateAnnotation(m.annotationId, m.patch);
          post({ type: "annotationSaved", replyTo: m.id, annotation: a });
        } catch (e) {
          post({ type: "toast", title: "未能修改笔记", body: (e as Error).message, error: true });
        }
        break;
      case "annotationDelete":
        api.deleteAnnotation(m.annotationId).catch((e) => post({ type: "toast", title: "未能删除笔记", body: (e as Error).message, error: true }));
        break;
      case "finished":
        if (!c) return;
        c.finished = true;
        await save(post, true);
        break;
      case "cover":
        if (!c || c.coverSent || c.book.cover) return;
        c.coverSent = true;
        try {
          const blob = await (await fetch(m.dataUrl)).blob();
          await api.uploadCover(bookId, blob, "client");
        } catch (e) {
          console.warn("[web] cover from reader not saved", e);
        }
        break;
      case "link":
        window.open(m.url, "_blank", "noopener,noreferrer");
        break;
      case "openBook":
        await save(post);
        nav(`/read/${m.bookId}`, { replace: true });
        break;
      case "error":
        console.warn("[web] reader error", m.code, m.message);
        break;
    }
  });

  // Load everything the reader needs, then post `open` (now if the reader is ready, else on `ready`).
  useEffect(() => {
    let dead = false;
    (async () => {
      try {
        const book = await api.book(bookId);
        const file = pickFile(book, params.get("file") ? Number(params.get("file")) : null);
        if (!file) throw new Error("这本书没有能打开的文件");
        const [progress, annotations, settings, override, series, pages] = await Promise.all([
          api.progress(bookId),
          api.annotations(bookId),
          api.readerSettings(),
          api.bookReaderSettings(bookId),
          book.series ? api.series(book.series.id).catch(() => null) : Promise.resolve(null),
          file.engine === "comic" ? api.filePages(file.id) : Promise.resolve(null),
        ]);
        if (dead) return;
        const global = { ...DEFAULT_READER_SETTINGS, ...settings.global };
        const merged: ReaderSettings = { ...global, ...(override.override ?? {}) };
        // comics open in the book's reading direction unless the reader remembered another one
        if (file.engine === "comic" && !override.override?.comic) merged.comic = { ...merged.comic, direction: book.readingDirection };
        const idx = series?.books.findIndex((b) => b.id === book.id) ?? -1;
        const nextBook = idx >= 0 ? series!.books[idx + 1] : undefined;
        const openBook: OpenBook = {
          bookId: book.id,
          fileId: file.id,
          title: book.title,
          format: file.format,
          engine: file.engine,
          url: file.engine === "comic" ? null : api.fileContentUrl(file.id),
          pages: pages ? { count: pages.count, url: api.pageUrlTemplate(file.id) } : undefined,
          direction: book.readingDirection,
          next: nextBook ? { bookId: nextBook.id, title: nextBook.title } : null,
        };
        const sameFile = (p: Progress | null) => p && p.fileId === file.id;
        ctx.current = {
          book,
          file,
          global,
          override: override.override,
          lastSaved: null,
          pending: null,
          last: null,
          finished: false,
          coverSent: false,
          open: {
            type: "open",
            book: openBook,
            settings: merged,
            override: override.override,
            annotations,
            locator: sameFile(progress) ? progress!.locator : progress ? { type: "page", page: 0, pages: 1, fraction: progress.percentage } : undefined,
            device: { platform: "web", safeArea: safeArea(), systemDark: isDark() },
          },
        };
        document.title = `${book.title} · 书库`;
        post(ctx.current.open!);
      } catch (e) {
        if (!dead) setError(e);
      }
    })();
    return () => {
      dead = true;
      const c = ctx.current;
      if (c?.pending) save(post);
      document.title = "书库";
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [bookId]);

  // Another device moved on: tell the reader (it offers 跳转).
  useServerEvent((ev) => {
    if (ev.type !== "progress.updated" || ev.bookId !== bookId) return;
    const c = ctx.current;
    if (!c || ev.updatedAt === c.lastSaved || ev.device === DEVICE) return;
    api.progress(bookId).then(
      (p) => p && post({ type: "progressRemote", progress: p }),
      (e) => console.warn("[web] remote progress", e),
    );
  });

  useEffect(() => {
    const flush = () => ctx.current?.pending && save(post);
    window.addEventListener("pagehide", flush);
    return () => window.removeEventListener("pagehide", flush);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  if (error)
    return (
      <div className="page" style={{ maxWidth: 560, margin: "15vh auto" }}>
        <ErrorState error={error} retry={() => location.reload()} />
        <button className="btn" style={{ marginTop: 14 }} onClick={() => back()}>
          返回
        </button>
      </div>
    );
  return (
    <>
      <iframe ref={frame} className="reader-frame" src="/reader/reader.html" title="阅读器" allow="fullscreen; clipboard-write; screen-wake-lock" onLoad={() => frame.current?.focus()} />
      {!loaded ? (
        <div className="reader-veil" style={{ animation: "fade-in 200ms" }}>
          <span className="spin" style={{ width: 28, height: 28, color: "var(--primary)" }} />
        </div>
      ) : null}
    </>
  );
}

/** Online reading of a source chapter before download: comic engine, page URLs from the source, nothing saved. */
export function OnlineReaderPage() {
  const { sourceId = "", itemId = "", chapterId = "" } = useParams();
  const [params] = useSearchParams();
  const back = useBack(`/discover/${encodeURIComponent(sourceId)}/${itemId}`);
  const [error, setError] = useState<unknown>(null);
  const open = useRef<Record<string, unknown> | null>(null);
  const { frame, loaded, post } = useReaderFrame((m, post) => {
    if (m.type === "ready" && open.current) post(open.current);
    if (m.type === "closed") back();
    if (m.type === "settingsChanged" && m.scope === "global")
      api.readerSettings().then((s) => api.saveReaderSettings({ ...DEFAULT_READER_SETTINGS, ...s.global, ...m.changed })).catch((e) => toastError("未能保存阅读设置", e));
  });
  useEffect(() => {
    markChapter(sourceId, itemId, chapterId); // 继续阅读 on the item page
    (async () => {
      try {
        const [pages, settings] = await Promise.all([api.chapterPages(sourceId, itemId, chapterId), api.readerSettings()]);
        const book: OpenBook = {
          bookId: null,
          fileId: null,
          title: params.get("title") ?? "在线阅读",
          format: "images",
          engine: "comic",
          url: null,
          pages: { pages: pages.pages.map((p) => ({ index: p.index, url: api.url(p.url) })) },
          direction: "ltr",
        };
        open.current = { type: "open", book, settings: { ...DEFAULT_READER_SETTINGS, ...settings.global }, annotations: [], device: { platform: "web", safeArea: safeArea(), systemDark: isDark() } };
        post(open.current);
      } catch (e) {
        setError(e);
      }
    })();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [sourceId, itemId, chapterId]);
  if (error)
    return (
      <div className="page" style={{ maxWidth: 560, margin: "15vh auto" }}>
        <ErrorState error={error} retry={() => location.reload()} />
        <button className="btn" style={{ marginTop: 14 }} onClick={() => back()}>
          返回
        </button>
      </div>
    );
  return (
    <>
      <iframe ref={frame} className="reader-frame" src="/reader/reader.html" title="阅读器" allow="fullscreen" onLoad={() => frame.current?.focus()} />
      {!loaded ? (
        <div className="reader-veil">
          <span className="spin" style={{ width: 28, height: 28, color: "var(--primary)" }} />
        </div>
      ) : null}
    </>
  );
}
