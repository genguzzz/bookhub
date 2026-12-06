// Reader host (docs/READER.md §2): the reader bundle in a same-origin iframe; this page only saves progress,
// settings and annotations through the API and passes remote progress back. It draws nothing over the reader.
import { useEffect, useRef, useState } from "react";
import { useNavigate, useParams, useSearchParams } from "react-router";
import type { Book, BookFile, Progress } from "@shared/api-types";
import { DEFAULT_READER_SETTINGS, isReaderMessage, PROTOCOL_VERSION, type HostToReader, type OpenBook, type ReaderSettings, type ReaderToHost } from "@shared/reader-protocol";
import { READER_URL, takeReading } from "@/lib/readerUrl";
import { api } from "@/api";
import { useServerEvent, useBack } from "@/lib/hooks";
import { markChapter } from "@/lib/readMarks";
import { applyTheme, isDark, onThemeChange } from "@/theme/theme";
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

/** What covers the full-screen reader: the notch / home indicator (env(safe-area-inset-*), given by
 * viewport-fit=cover) and, in iOS Safari, the toolbar the frame reaches under (.reader-frame is 100lvh tall, the
 * visible part is innerHeight). The reader keeps text and controls out of these; its background fills them. */
export function safeArea(frame?: HTMLElement | null) {
  const probe = document.createElement("div");
  probe.style.cssText =
    "position:fixed;visibility:hidden;pointer-events:none;padding:env(safe-area-inset-top) env(safe-area-inset-right) env(safe-area-inset-bottom) env(safe-area-inset-left)";
  document.body.appendChild(probe);
  const cs = getComputedStyle(probe);
  const px = (v: string) => Math.round(parseFloat(v) || 0);
  const inset = { top: px(cs.paddingTop), right: px(cs.paddingRight), bottom: px(cs.paddingBottom), left: px(cs.paddingLeft) };
  probe.remove();
  const under = frame ? Math.round(frame.getBoundingClientRect().bottom - window.innerHeight) : 0;
  return { ...inset, bottom: Math.max(inset.bottom, under) };
}

const LAST_BG = "bookhub.reader.lastBg"; // the reader stores the last page colour (reader/src/main.ts)
const lastReaderBg = () => {
  try {
    return localStorage.getItem(LAST_BG);
  } catch {
    return null;
  }
};

/** While reading, everything around the reader takes the book's page colour: the page behind the frame and
 * theme-color, which tints Safari's status bar area and toolbar. Leaving restores the app theme. */
let painted: { bg: string; dark?: boolean } | null = null;
function paintAround(bg: string | null, dark?: boolean) {
  painted = bg ? { bg, dark } : null;
  const r = document.documentElement;
  let meta = document.querySelector<HTMLMetaElement>('meta[name="theme-color"][data-reader]');
  if (!bg) {
    meta?.remove();
    document.body.style.removeProperty("background-color");
    r.style.removeProperty("--reader-bg");
    applyTheme();
    return;
  }
  if (!meta) {
    meta = document.createElement("meta");
    meta.name = "theme-color";
    meta.dataset.reader = "";
    document.head.appendChild(meta);
  }
  meta.content = bg;
  r.style.setProperty("--reader-bg", bg);
  r.style.backgroundColor = bg;
  document.body.style.backgroundColor = bg;
  if (dark !== undefined) r.style.colorScheme = dark ? "dark" : "light";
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
      if (e.data.type === "theme") paintAround(e.data.bg, e.data.dark);
      handler.current(e.data, post);
    };
    window.addEventListener("message", f);
    paintAround(lastReaderBg());
    let last = "";
    const appearance = () => {
      const a = safeArea(frame.current);
      const key = JSON.stringify([a, isDark()]);
      if (key === last) return;
      last = key;
      post({ type: "appearance", systemDark: isDark(), safeArea: a });
    };
    const off = onThemeChange(() => {
      appearance();
      if (painted) paintAround(painted.bg, painted.dark); // applyTheme() just repainted the page in the app's colours
    });
    // rotation, Safari's toolbar collapsing or showing: the covered edges change
    window.addEventListener("resize", appearance);
    return () => {
      window.removeEventListener("message", f);
      window.removeEventListener("resize", appearance);
      off();
      paintAround(null);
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
        const fileId = params.get("file") ? Number(params.get("file")) : null;
        const data = await (takeReading(bookId, fileId) ?? api.reading(bookId, fileId));
        const book = data.book;
        const file = book.files.find((f) => f.id === data.fileId);
        if (!file) throw new Error("这本书没有能打开的文件");
        const [progress, annotations, settings, override, pages] = [data.progress, data.annotations, { global: data.settings }, { override: data.override }, data.pages];
        const nextBook = data.next ? { id: data.next.bookId, title: data.next.title } : undefined;
        if (dead) return;
        const global = { ...DEFAULT_READER_SETTINGS, ...settings.global };
        const merged: ReaderSettings = { ...global, ...(override.override ?? {}) };
        // comics open in the book's reading direction unless the reader remembered another one
        if (file.engine === "comic" && !override.override?.comic) merged.comic = { ...merged.comic, direction: book.readingDirection };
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
            device: { platform: "web", safeArea: safeArea(frame.current), systemDark: isDark() },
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

  // Another device moved on: tell the reader (it offers to jump there).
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
      <iframe ref={frame} className="reader-frame" src={READER_URL} title="阅读器" allow="fullscreen; clipboard-write; screen-wake-lock" onLoad={() => frame.current?.focus()} />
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
    markChapter(sourceId, itemId, chapterId); // "Continue reading" on the item page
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
        open.current = { type: "open", book, settings: { ...DEFAULT_READER_SETTINGS, ...settings.global }, annotations: [], device: { platform: "web", safeArea: safeArea(frame.current), systemDark: isDark() } };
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
      <iframe ref={frame} className="reader-frame" src={READER_URL} title="阅读器" allow="fullscreen" onLoad={() => frame.current?.focus()} />
      {!loaded ? (
        <div className="reader-veil">
          <span className="spin" style={{ width: 28, height: 28, color: "var(--primary)" }} />
        </div>
      ) : null}
    </>
  );
}
