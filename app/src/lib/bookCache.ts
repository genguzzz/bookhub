// Book files on this phone (docs/READER.md §2, app column). Every book the app opens (and every book a download
// task imports, `cacheImported`) is downloaded once into <documents>/bookhub/books — large files as parallel byte
// ranges — keyed by file id + etag (GET /api/files/{id}/link), and read from there with no network: OpenList files come straight from the cloud storage CDN (`direct`, no auth header), local-library files
// from the server (Bearer). "Download to this phone" pins a book so it is never evicted; other books are evicted oldest-opened
// first above CACHE_LIMIT. Comic pages that stay on the server (CBR/CB7/image folders, online chapters) are cached
// under pages/<key>/. Progress the server did not accept (offline) waits in `pending` and is sent on the next
// `hello`. One index file (index.json); names, not absolute paths, because the app container path changes
// between app versions. The reader page itself is installed next to these by lib/readerBundle.ts, so one read-access
// root (`cacheRoot`) covers both. Native only: the web build reads from the server.
import { useSyncExternalStore } from "react";
import { Platform } from "react-native";
import { Directory, File, FileMode, Paths } from "expo-file-system";
import { api, authHeaders, type Book, type BookFile, type FileLink, type ProgressPut } from "./api";
import { getSettings } from "./settings";
import { logger } from "./log";

const log = logger("book-cache");

export const cacheSupported = Platform.OS !== "web";
export const cacheRoot = cacheSupported ? new Directory(Paths.document, "bookhub") : null;
const booksDir = cacheRoot ? new Directory(cacheRoot, "books") : null;
const pagesDir = cacheRoot ? new Directory(cacheRoot, "pages") : null;
const coversDir = cacheRoot ? new Directory(cacheRoot, "covers") : null;
const indexFile = cacheRoot ? new File(cacheRoot, "index.json") : null;

/** Files from this size download as SEGMENTS parallel byte ranges: one long-distance TCP stream to the server
 * stays well below the line's speed, several together fill it. */
const SEGMENT_MIN = 8 * 1024 ** 2;
const SEGMENTS = 4;

/** Books and pages that are not pinned are evicted (oldest opened first) above this size. */
export const CACHE_LIMIT = 2 * 1024 ** 3;

export interface CachedFile {
  fileId: number;
  bookId: number;
  etag: string; // "" for copies made by app versions before the link API
  name: string; // file name in books/
  title: string;
  authors: string;
  format: string;
  engine: BookFile["engine"];
  direction: "ltr" | "rtl";
  size: number;
  cover: string | null; // file name in covers/
  pinned: boolean; // downloaded to this phone
  savedAt: string;
  openedAt: string;
}

interface PageSet {
  bytes: number;
  openedAt: string;
}

interface Index {
  v: 2;
  files: Record<string, CachedFile>; // by file id
  pages: Record<string, PageSet>; // by page-set key (pages/<key>/)
  pending: Record<string, ProgressPut>; // by book id
}

export interface Progress {
  done: number;
  total: number;
}

let index: Index = { v: 2, files: {}, pages: {}, pending: {} };
const active = new Map<number, { promise: Promise<CachedFile>; progress: Progress; bookId: number; cancel: () => void }>();
// Two channels: index changes (cheap boolean subscribers such as the dot on every book tile) and download
// progress ticks (only the screens that show a bar), so a running download does not re-render every list.
let version = 0;
let progressVersion = 0;
const listeners = new Set<() => void>();
const progressListeners = new Set<() => void>();
const emit = () => {
  version++;
  listeners.forEach((l) => l());
};
const emitProgress = () => {
  progressVersion++;
  progressListeners.forEach((l) => l());
};

function ensureDir(d: Directory | null) {
  if (d && !d.exists) d.create({ intermediates: true, idempotent: true });
}

function saveIndex() {
  if (!cacheRoot || !indexFile) return;
  try {
    ensureDir(cacheRoot);
    indexFile.writeSync(JSON.stringify(index));
  } catch (e) {
    log.error("index save failed", e);
  }
}

function loadIndex() {
  if (!indexFile) return;
  try {
    if (indexFile.exists) index = { v: 2, files: {}, pages: {}, pending: {}, ...(JSON.parse(indexFile.textSync()) as Partial<Index>) };
  } catch (e) {
    log.warn("index unreadable, starting empty", e);
  }
  migrateOffline();
}

/** App 0.1.1 kept downloaded-to-phone copies in documents/offline with absolute paths; move them in as pinned files. */
function migrateOffline() {
  const old = new Directory(Paths.document, "offline");
  if (!booksDir || !coversDir || !old.exists) return;
  try {
    const oldIndex = new File(old, "index.json");
    type Old = { bookId: number; fileId: number; title: string; authors: string; format: string; engine: BookFile["engine"]; direction: "ltr" | "rtl"; size: number; savedAt: string; pending?: ProgressPut };
    const entries = oldIndex.exists ? Object.values(JSON.parse(oldIndex.textSync()) as Record<string, Old>) : [];
    ensureDir(booksDir);
    ensureDir(coversDir);
    let moved = 0;
    for (const e of entries) {
      const src = new File(old, `${e.fileId}.${e.format}`);
      if (!src.exists) continue;
      const name = `${e.fileId}-legacy.${e.format}`;
      src.moveSync(new File(booksDir, name));
      const c = new File(old, `${e.bookId}.cover.jpg`);
      let cover: string | null = null;
      if (c.exists) {
        cover = `${e.bookId}.jpg`;
        c.moveSync(new File(coversDir, cover));
      }
      index.files[String(e.fileId)] = {
        fileId: e.fileId, bookId: e.bookId, etag: "", name, title: e.title, authors: e.authors, format: e.format, engine: e.engine,
        direction: e.direction, size: e.size, cover, pinned: true, savedAt: e.savedAt, openedAt: e.savedAt,
      };
      if (e.pending) index.pending[String(e.bookId)] = e.pending;
      moved++;
    }
    old.delete();
    saveIndex();
    log.info("migrated offline copies", { moved });
  } catch (e) {
    log.warn("offline copies not migrated", e);
  }
}

loadIndex();

const fileOf = (e: CachedFile) => new File(booksDir!, e.name);

/** file:// URL of a cached book file. */
export const fileUri = (e: CachedFile) => fileOf(e).uri;
export const coverUri = (e: CachedFile) => (e.cover && coversDir ? new File(coversDir, e.cover).uri : null);

/**
 * A copy of a cached book file named after the book ("Title - Author.epub"), for handing to another app through the
 * system share sheet: receiving apps (Books, other readers, Files) show the file name, not our id-etag name. One copy
 * at a time in <cache>/share; the previous one is removed first. APFS clones the file, so this is cheap.
 */
export function shareCopy(e: CachedFile): string {
  const dir = new Directory(Paths.cache, "share");
  deleteQuiet(dir);
  ensureDir(dir);
  const ext = e.name.slice(e.name.lastIndexOf(".") + 1); // the bytes' format (TXT is stored as EPUB)
  const clean = (s: string) => s.replace(/[\\/:*?"<>|\u0000-\u001f]+/g, " ").replace(/\s+/g, " ").trim();
  const base = clean([e.title, e.authors].filter(Boolean).join(" - ")).slice(0, 120) || `book-${e.bookId}`;
  const dst = new File(dir, `${base}.${ext}`);
  fileOf(e).copy(dst);
  return dst.uri;
}

// ---- link + download ----

const safeTag = (etag: string) => etag.replace(/[^A-Za-z0-9]/g, "").slice(0, 20) || "x";

export interface BookMeta {
  id: number;
  title: string;
  authors: string;
  direction: "ltr" | "rtl";
  coverUrl: string | null; // server path of the cover
}

export const bookMeta = (b: Book): BookMeta => ({
  id: b.id, title: b.title, authors: b.authors.map((a) => a.name).join("、"), direction: b.readingDirection, coverUrl: b.cover?.url ?? null,
});

// Which file opens when a book has several formats (text first, PDF last).
const PREFERRED = ["epub", "azw3", "mobi", "fb2", "fbz", "txt", "cbz", "cbr", "cb7", "pdf"];
export function pickFile(files: BookFile[], fileId?: number): BookFile {
  const ok = files.filter((f) => f.status === "ok");
  const byId = fileId ? ok.find((f) => f.id === fileId) : undefined;
  const best = byId ?? [...ok].sort((a, b) => (PREFERRED.indexOf(a.format) + 99) % 99 - (PREFERRED.indexOf(b.format) + 99) % 99)[0];
  if (!best) throw new Error(files.length ? "这本书的文件缺失或损坏" : "这本书没有可读的文件");
  return best;
}

/** Engines the reader can open from a local file. Comic page sets other than CBZ are read page by page. */
export const canCache = (f: BookFile) => cacheSupported && f.status === "ok" && (f.engine !== "comic" || f.format === "cbz");

/**
 * Download a book file (or return the copy already here when its etag matches). Concurrent calls for the same file
 * share one download. `link` may be passed when the caller already has it.
 */
export function download(meta: BookMeta, file: BookFile, opts: { pin?: boolean; link?: FileLink; onProgress?: (p: Progress) => void } = {}): Promise<CachedFile> {
  const running = active.get(file.id);
  if (running) {
    if (opts.onProgress) {
      const cb = opts.onProgress;
      const off = subscribeProgress(() => {
        const a = active.get(file.id);
        if (a) cb(a.progress);
      });
      void running.promise.finally(off);
    }
    if (opts.pin) void running.promise.then((e) => setPinned(e.bookId, true), () => undefined);
    return running.promise;
  }
  let cancelled = false;
  let cancelTask = () => {
    cancelled = true;
  };
  const progress: Progress = { done: 0, total: file.size };
  const promise = (async () => {
    if (!booksDir) throw new Error("网页版不缓存书籍文件");
    const link = opts.link ?? (await api.fileLink(file.id));
    const have = index.files[String(file.id)];
    if (have && have.etag === link.etag && fileOf(have).exists) {
      if (opts.pin) setPinned(have.bookId, true);
      return have;
    }
    if (cancelled) throw new Error("已取消");
    ensureDir(booksDir);
    const format = link.format || file.format; // the bytes' format (TXT is served converted to EPUB)
    const name = `${file.id}-${safeTag(link.etag)}.${format}`;
    const part = new File(booksDir, `${name}.part`);
    if (part.exists) part.delete();
    const t0 = Date.now();
    log.info("download start", { bookId: meta.id, fileId: file.id, size: link.size, direct: link.direct });
    const total = link.size || file.size;
    const report = (done: number) => {
      progress.done = done;
      progress.total = total;
      opts.onProgress?.(progress);
      emitProgress();
    };
    const segments = !link.direct && total >= SEGMENT_MIN ? SEGMENTS : 1;
    try {
      await fetchSegments(link.url, link.direct ? {} : authHeaders(), part, total, segments, report, (cancel) => {
        cancelTask = () => {
          cancelled = true;
          cancel();
        };
      });
      if (cancelled) throw new Error("已取消");
    } catch (e) {
      if (part.exists) part.delete();
      throw e;
    }
    const dest = new File(booksDir, name);
    if (dest.exists) dest.delete();
    part.moveSync(dest);
    const size = Number(dest.size ?? link.size);
    log.info("download done", { bookId: meta.id, fileId: file.id, size, segments, ms: Date.now() - t0, kbps: Math.round(size / Math.max(1, Date.now() - t0)) });
    const now = new Date().toISOString();
    const entry: CachedFile = {
      fileId: file.id, bookId: meta.id, etag: link.etag, name, title: meta.title, authors: meta.authors, format, engine: file.engine,
      direction: meta.direction, size, cover: have?.cover ?? null, pinned: !!opts.pin || !!have?.pinned, savedAt: now, openedAt: now,
    };
    if (have && have.name !== name) deleteQuiet(fileOf(have));
    index.files[String(file.id)] = entry;
    saveIndex();
    trim();
    if (!entry.cover && meta.coverUrl) void saveCover(entry, meta.coverUrl);
    return entry;
  })();
  active.set(file.id, { promise, progress, bookId: meta.id, cancel: () => cancelTask() });
  emit();
  void promise.then(
    () => undefined,
    (e: unknown) => log.warn("download failed", { bookId: meta.id, fileId: file.id, e }),
  ).finally(() => {
    active.delete(file.id);
    emit();
  });
  return promise;
}

/**
 * Download `url` into `dest`: in one stream, or as `n` byte ranges at once (`<dest>.<i>`) joined in order afterwards.
 * Every range must come back complete; a server that ignores Range fails the download with that reason.
 */
async function fetchSegments(url: string, headers: Record<string, string>, dest: File, size: number, n: number,
  report: (done: number) => void, onCancel: (cancel: () => void) => void) {
  const dir = new Directory(dest.parentDirectory.uri);
  const len = Math.ceil(size / n);
  const parts = Array.from({ length: n }, (_, i) => {
    const a = i * len;
    const b = Math.min(size, a + len) - 1;
    return { file: new File(dir, `${dest.name}.${i}`), a, b };
  });
  const done = parts.map(() => 0);
  const tasks = parts.map((p, i) => {
    if (p.file.exists) p.file.delete();
    return File.createDownloadTask(url, n === 1 ? dest : p.file, {
      headers: n === 1 ? headers : { ...headers, Range: `bytes=${p.a}-${p.b}` },
      onProgress: (x) => {
        // iOS reports these as BigInt; arithmetic on a BigInt throws and takes the screen down
        done[i] = Number(x.bytesWritten);
        report(done.reduce((s, v) => s + v, 0));
      },
    });
  });
  onCancel(() => tasks.forEach((t) => t.cancel()));
  try {
    const got = await Promise.all(tasks.map((t) => t.downloadAsync()));
    if (got.some((g) => !g)) throw new Error("已取消");
    if (n === 1) return;
    for (const p of parts) {
      const want = p.b - p.a + 1;
      if (Number(p.file.size) !== want) throw new Error(`分段下载不完整（第 ${parts.indexOf(p) + 1} 段 ${Number(p.file.size)} / ${want} 字节）`);
    }
    if (dest.exists) dest.delete();
    dest.create();
    const out = dest.open(FileMode.WriteOnly);
    try {
      for (const p of parts) {
        const h = p.file.open(FileMode.ReadOnly);
        try {
          for (;;) {
            const chunk = await h.readBytes(4 * 1024 * 1024);
            if (!chunk.length) break;
            await out.writeBytes(chunk);
          }
        } finally {
          h.close();
        }
        p.file.delete();
      }
    } finally {
      out.close();
    }
  } finally {
    if (n > 1) for (const p of parts) if (p.file.exists) p.file.delete();
  }
}

/** Books a finished download task imported are fetched to this phone in the background, one at a time, while the
 * app runs (the task.updated event), so they open without waiting. Larger files wait until they are opened. */
const AUTO_MAX = 300 * 1024 ** 2;
const autoSeen = new Set<number>();
let autoQueue: Promise<void> = Promise.resolve();
export function cacheImported(bookIds: number[]) {
  if (!cacheSupported) return;
  for (const id of bookIds) {
    if (autoSeen.has(id)) continue;
    autoSeen.add(id);
    autoQueue = autoQueue.then(async () => {
      try {
        const b = await api.book(id);
        const f = pickFile(b.files);
        if (!canCache(f) || f.size > AUTO_MAX || cachedFor(id, f.id)) return;
        await download(bookMeta(b), f);
        log.info("imported book cached", { bookId: id, fileId: f.id, size: f.size });
      } catch (e) {
        log.warn("imported book not cached", { bookId: id, e });
      }
    });
  }
}

async function saveCover(e: CachedFile, url: string) {
  if (!coversDir) return;
  try {
    ensureDir(coversDir);
    const name = `${e.bookId}.jpg`;
    await File.downloadFileAsync(`${getSettings().server}${url}${url.includes("?") ? "&" : "?"}w=320`, new File(coversDir, name), { headers: authHeaders(), idempotent: true });
    const cur = index.files[String(e.fileId)];
    if (cur) {
      cur.cover = name;
      saveIndex();
      emit();
    }
  } catch (err) {
    log.warn("cover not saved", { bookId: e.bookId, err });
  }
}

export function cancelDownload(bookId: number) {
  for (const a of active.values()) if (a.bookId === bookId) a.cancel();
}

/**
 * After opening a cached copy: ask the server whether the file changed (etag) and fetch the new version in the
 * background for the next open. Failures (offline) only log.
 */
export async function revalidate(e: CachedFile, meta: BookMeta, file: BookFile) {
  try {
    const link = await api.fileLink(e.fileId);
    if (link.etag === e.etag) return;
    log.info("file changed on server, refreshing copy", { bookId: e.bookId, fileId: e.fileId });
    await download(meta, file, { link, pin: e.pinned });
  } catch (err) {
    log.info("revalidate skipped", { bookId: e.bookId, err: err instanceof Error ? err.message : String(err) });
  }
}

// ---- lookups ----

/** The cached copy to open for a book: the requested file, else the most recently opened one. */
export function cachedFor(bookId: number, fileId?: number): CachedFile | undefined {
  const all = Object.values(index.files).filter((e) => e.bookId === bookId && (fileId === undefined || e.fileId === fileId));
  return all.sort((a, b) => b.openedAt.localeCompare(a.openedAt)).find((e) => fileOf(e).exists);
}

export function touch(e: CachedFile) {
  const cur = index.files[String(e.fileId)];
  if (!cur) return;
  cur.openedAt = new Date().toISOString();
  saveIndex();
}

export function setPinned(bookId: number, pinned: boolean) {
  for (const e of Object.values(index.files)) if (e.bookId === bookId) e.pinned = pinned;
  saveIndex();
  if (!pinned) trim();
  emit();
}

function deleteQuiet(f: File | Directory) {
  try {
    if (f.exists) f.delete();
  } catch (e) {
    log.warn("delete failed", { uri: f.uri, e });
  }
}

function removeEntry(e: CachedFile) {
  deleteQuiet(fileOf(e));
  if (e.cover && coversDir && !Object.values(index.files).some((x) => x !== e && x.cover === e.cover)) deleteQuiet(new File(coversDir, e.cover));
  delete index.files[String(e.fileId)];
}

/** Remove every copy of a book from this phone. */
export function removeBook(bookId: number) {
  for (const e of Object.values(index.files)) if (e.bookId === bookId) removeEntry(e);
  saveIndex();
  emit();
}

/** Clear cache: everything that is not pinned (books and comic pages). */
export function clearCache() {
  let n = 0;
  for (const e of Object.values(index.files)) {
    if (e.pinned || active.has(e.fileId)) continue;
    removeEntry(e);
    n++;
  }
  if (pagesDir) deleteQuiet(pagesDir);
  index.pages = {};
  saveIndex();
  emit();
  log.info("cache cleared", { books: n });
}

/** Evict unpinned books and page sets, oldest opened first, until the unpinned total fits CACHE_LIMIT. */
function trim() {
  type Item = { at: string; bytes: number; drop: () => void };
  const items: Item[] = [
    ...Object.values(index.files).filter((e) => !e.pinned && !active.has(e.fileId)).map((e) => ({ at: e.openedAt, bytes: e.size, drop: () => removeEntry(e) })),
    ...Object.entries(index.pages).map(([k, p]) => ({ at: p.openedAt, bytes: p.bytes, drop: () => { if (pagesDir) deleteQuiet(new Directory(pagesDir, k)); delete index.pages[k]; } })),
  ].sort((a, b) => a.at.localeCompare(b.at));
  let total = items.reduce((s, i) => s + i.bytes, 0);
  let dropped = 0;
  for (const i of items) {
    if (total <= CACHE_LIMIT) break;
    i.drop();
    total -= i.bytes;
    dropped++;
  }
  if (dropped) {
    saveIndex();
    log.info("cache trimmed", { dropped, remaining: total });
  }
}

// ---- comic pages that stay on the server ----

let prefetchGen = 0;

const pageExt = (url: string) => /\.(jpe?g|png|gif|webp|avif|bmp)(?:$|\?)/i.exec(url.split("#")[0])?.[0].replace("?", "").toLowerCase() ?? ".jpg";

/**
 * Page list for the reader with cached pages as file:// URLs. Waits for the `first` few pages from `start` (so the
 * book opens from this phone), then fetches the rest of the set in the background for the next open; a newer call
 * stops the previous background fetch.
 */
export async function cachePages(key: string, pages: { index: number; url: string }[], start = 0, first = 1): Promise<{ index: number; url: string }[]> {
  if (!pagesDir) return pages;
  const dir = new Directory(pagesDir, key);
  ensureDir(dir);
  const gen = ++prefetchGen;
  const set = (index.pages[key] ??= { bytes: 0, openedAt: "" });
  set.openedAt = new Date().toISOString();
  const local = (p: { index: number; url: string }) => new File(dir, `${p.index}${pageExt(p.url)}`);
  const server = getSettings().server;
  const fetchPage = async (p: { index: number; url: string }) => {
    const f = local(p);
    if (f.exists) return;
    // a reopened chapter starts another prefetch of the same pages: each download gets its own temp name, and the
    // one that finishes second leaves the saved page alone
    const part = new File(dir, `${p.index}.${Math.random().toString(36).slice(2, 8)}.part`);
    try {
      await File.downloadFileAsync(p.url, part, { headers: p.url.startsWith(server) ? authHeaders() : {}, idempotent: true });
      if (f.exists) return;
      part.moveSync(f);
      set.bytes += Number(f.size ?? 0);
    } finally {
      if (part.exists) part.delete();
    }
  };
  const head = pages.slice(Math.max(0, start), Math.max(0, start) + first);
  const t0 = Date.now();
  await Promise.all(head.map((p) => fetchPage(p).catch((e: unknown) => log.warn("page not cached", { key, index: p.index, e }))));
  log.info("pages ready", { key, start, first: head.length, ms: Date.now() - t0 });
  saveIndex();
  const list = pages.map((p) => (local(p).exists ? { index: p.index, url: local(p).uri } : p));
  // the rest in the background, three at a time, from the open position onwards
  const rest = [...pages.slice(start), ...pages.slice(0, start)].filter((p) => !local(p).exists);
  void (async () => {
    let next = 0;
    const worker = async () => {
      while (gen === prefetchGen && next < rest.length) {
        const p = rest[next++];
        try {
          await fetchPage(p);
        } catch (e) {
          log.info("page prefetch stopped", { key, index: p.index, e: e instanceof Error ? e.message : String(e) });
          return;
        }
      }
    };
    await Promise.all([worker(), worker(), worker()]);
    saveIndex();
    trim();
  })();
  return list;
}

// ---- progress made without the server ----

export function savePending(bookId: number, p: ProgressPut) {
  index.pending[String(bookId)] = p;
  saveIndex();
  emit();
}

export const pendingFor = (bookId: number): ProgressPut | undefined => index.pending[String(bookId)];

/** Send progress saved while offline. Called when the event stream connects. */
export async function flushPending() {
  for (const [id, p] of Object.entries(index.pending)) {
    try {
      const r = await api.saveProgress(Number(id), p);
      log.info("offline progress sent", { bookId: id, accepted: r.accepted });
      delete index.pending[id];
      saveIndex();
    } catch (err) {
      log.warn("offline progress not sent", { bookId: id, err });
      return;
    }
  }
  emit();
}

// ---- hooks ----

function subscribe(l: () => void) {
  listeners.add(l);
  return () => {
    listeners.delete(l);
  };
}

function subscribeProgress(l: () => void) {
  progressListeners.add(l);
  return () => {
    progressListeners.delete(l);
  };
}

const subscribeBoth = (l: () => void) => {
  const a = subscribe(l);
  const b = subscribeProgress(l);
  return () => {
    a();
    b();
  };
};

/** Downloaded to this phone (pinned): re-renders only when that answer changes. */
export function usePinnedBook(bookId: number) {
  return useSyncExternalStore(subscribe, () => isPinned(bookId));
}

export function useCachedBook(bookId: number) {
  useSyncExternalStore(subscribeBoth, () => version * 1e6 + progressVersion);
  const a = [...active.values()].find((x) => x.bookId === bookId);
  return { entry: cachedFor(bookId), pinned: Object.values(index.files).some((e) => e.bookId === bookId && e.pinned), progress: a?.progress ?? null };
}

/** Downloaded-to-phone list (pinned books). */
export function usePinned() {
  useSyncExternalStore(subscribe, () => version);
  const items = Object.values(index.files).filter((e) => e.pinned).sort((a, b) => b.savedAt.localeCompare(a.savedAt));
  return { items, total: items.reduce((s, e) => s + e.size, 0) };
}

export function useCacheStats() {
  useSyncExternalStore(subscribe, () => version);
  const files = Object.values(index.files);
  const pinned = files.filter((e) => e.pinned);
  const cached = files.filter((e) => !e.pinned);
  return {
    pinned: { count: pinned.length, bytes: pinned.reduce((s, e) => s + e.size, 0) },
    cached: { count: cached.length, bytes: cached.reduce((s, e) => s + e.size, 0) },
    pages: { count: Object.keys(index.pages).length, bytes: Object.values(index.pages).reduce((s, p) => s + p.bytes, 0) },
    pending: Object.keys(index.pending).length,
    limit: CACHE_LIMIT,
  };
}

/** Non-hook read of the same answer (action sheets build their list once). */
export const isPinned = (bookId: number) => Object.values(index.files).some((e) => e.bookId === bookId && e.pinned);
