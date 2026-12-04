// Offline copies of books (我的 → 离线阅读): the original file under documents/offline/, plus a copy of
// the reader page so a downloaded book opens without the server. Index in documents/offline/index.json.
// Progress made while offline is kept per book and sent when the server answers again (the server keeps
// the newest by updatedAt, API.md §6); each send is logged. Native only: the web build has no file system.
import { useSyncExternalStore } from "react";
import { Platform } from "react-native";
import { Directory, File, Paths } from "expo-file-system";
import { api, authHeaders, type Book, type BookFile, type ProgressPut } from "./api";
import { getSettings } from "./settings";
import { logger } from "./log";

const log = logger("offline");

export const offlineSupported = Platform.OS !== "web";
// Engines the reader can open from a local file: text books, and CBZ through foliate's comic-book support.
// PDF needs the lazily loaded PDF.js files from the server, so PDFs are read online only.
export const canKeepOffline = (f: BookFile) => offlineSupported && f.engine !== "pdf" && f.status === "ok";

export interface OfflineEntry {
  bookId: number;
  fileId: number;
  title: string;
  authors: string;
  format: string;
  engine: BookFile["engine"];
  direction: "ltr" | "rtl";
  size: number;
  uri: string;
  coverUri: string | null;
  savedAt: string;
  pending?: ProgressPut; // progress not yet accepted by the server
}

type Progress = { done: number; total: number };

let index: Record<string, OfflineEntry> = {};
const active = new Map<number, { progress: Progress; cancel: () => void }>();
let version = 0;
const listeners = new Set<() => void>();
const emit = () => {
  version++;
  listeners.forEach((l) => l());
};

const root = offlineSupported ? new Directory(Paths.document, "offline") : null;
const indexFile = root ? new File(root, "index.json") : null;

try {
  if (indexFile?.exists) index = JSON.parse(indexFile.textSync()) as Record<string, OfflineEntry>;
} catch (e) {
  log.warn("index unreadable, starting empty", e);
}

function saveIndex() {
  if (!root || !indexFile) return;
  try {
    if (!root.exists) root.create({ intermediates: true, idempotent: true });
    if (!indexFile.exists) indexFile.create();
    indexFile.write(JSON.stringify(index));
  } catch (e) {
    log.error("index save failed", e);
  }
}

export const readerPage = root ? new File(root, "reader", "reader.html") : null;

async function refreshReaderPage() {
  if (!root || !readerPage) return;
  const dir = new Directory(root, "reader");
  if (!dir.exists) dir.create({ intermediates: true, idempotent: true });
  const tmp = new File(dir, "reader.html.part");
  if (tmp.exists) tmp.delete();
  await File.downloadFileAsync(`${getSettings().server}/reader/reader.html`, tmp, { headers: authHeaders() });
  if (readerPage.exists) readerPage.delete();
  tmp.move(readerPage);
}

export async function keepOffline(book: Book, file: BookFile) {
  if (!root) throw new Error("网页版不支持离线阅读");
  if (active.has(book.id)) return;
  if (!root.exists) root.create({ intermediates: true, idempotent: true });
  const dest = new File(root, `${file.id}.${file.format}`);
  const part = new File(root, `${file.id}.${file.format}.part`);
  if (part.exists) part.delete();
  const task = File.createDownloadTask(api.fileContentUrl(file.id), part, {
    headers: authHeaders(),
    onProgress: (p) => {
      const a = active.get(book.id);
      if (a) {
        a.progress = { done: p.bytesWritten, total: p.totalBytes > 0 ? p.totalBytes : file.size };
        emit();
      }
    },
  });
  active.set(book.id, { progress: { done: 0, total: file.size }, cancel: () => task.cancel() });
  emit();
  log.info("download start", { bookId: book.id, fileId: file.id, size: file.size });
  try {
    const got = await task.downloadAsync();
    if (!got) throw new Error("已取消");
    if (dest.exists) dest.delete();
    part.move(dest);
    let coverUri: string | null = null;
    if (book.cover) {
      try {
        const c = new File(root, `${book.id}.cover.jpg`);
        if (c.exists) c.delete();
        await File.downloadFileAsync(`${getSettings().server}${book.cover.url}&w=320`, c, { headers: authHeaders() });
        coverUri = c.uri;
      } catch (e) {
        log.warn("cover not saved", { bookId: book.id, e });
      }
    }
    await refreshReaderPage();
    index[String(book.id)] = {
      bookId: book.id, fileId: file.id, title: book.title, authors: book.authors.map((a) => a.name).join("、"), format: file.format,
      engine: file.engine, direction: book.readingDirection, size: dest.size ?? file.size, uri: dest.uri, coverUri, savedAt: new Date().toISOString(),
    };
    saveIndex();
    log.info("download done", { bookId: book.id });
  } catch (e) {
    log.warn("download failed", { bookId: book.id, e });
    if (part.exists) part.delete();
    throw e;
  } finally {
    active.delete(book.id);
    emit();
  }
}

export function cancelOffline(bookId: number) {
  active.get(bookId)?.cancel();
}

export function removeOffline(bookId: number) {
  const e = index[String(bookId)];
  if (!e) return;
  for (const uri of [e.uri, e.coverUri]) {
    if (!uri) continue;
    try {
      const f = new File(uri);
      if (f.exists) f.delete();
    } catch (err) {
      log.warn("delete failed", { uri, err });
    }
  }
  delete index[String(bookId)];
  saveIndex();
  emit();
}

export function offlineEntry(bookId: number): OfflineEntry | undefined {
  return index[String(bookId)];
}

export function savePending(bookId: number, p: ProgressPut) {
  const e = index[String(bookId)];
  if (!e) return;
  e.pending = p;
  saveIndex();
}

/** Send progress saved while offline. Called when the event stream connects. */
export async function flushPending() {
  for (const e of Object.values(index)) {
    if (!e.pending) continue;
    try {
      const r = await api.saveProgress(e.bookId, e.pending);
      log.info("offline progress sent", { bookId: e.bookId, accepted: r.accepted });
      delete e.pending;
      saveIndex();
    } catch (err) {
      log.warn("offline progress not sent", { bookId: e.bookId, err });
      return;
    }
  }
}

const subscribe = (l: () => void) => {
  listeners.add(l);
  return () => listeners.delete(l);
};

export function useOffline(bookId: number) {
  useSyncExternalStore(subscribe, () => version);
  return { entry: index[String(bookId)], progress: active.get(bookId)?.progress ?? null };
}

export function useOfflineList() {
  useSyncExternalStore(subscribe, () => version);
  const items = Object.values(index).sort((a, b) => b.savedAt.localeCompare(a.savedAt));
  return { items, total: items.reduce((s, e) => s + e.size, 0) };
}
