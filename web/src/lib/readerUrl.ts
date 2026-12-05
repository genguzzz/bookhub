// The reader page URL. index.html carries the current one (<meta name="bookhub-reader">, written by the server):
// it is versioned and cached for good, and the browser has been told to prefetch it, so opening a book does not
// wait for a fresh download of the bundle.
export const READER_URL = document.querySelector<HTMLMetaElement>('meta[name="bookhub-reader"]')?.content || "/reader/reader.html";

// Opening /read/:id directly: ask for the book while the app is still starting, instead of after the sign-in
// check and React's first render. The reader page takes this answer if it is for the book it wants.
import type { Reading } from "@shared/api-types";

let early: { bookId: number; fileId: number | null; p: Promise<Reading> } | null = null;

/** Called from main.tsx before the app mounts. */
export function prefetchReading() {
  const m = /^\/read\/(\d+)$/.exec(location.pathname);
  if (!m) return;
  const bookId = Number(m[1]);
  const f = new URLSearchParams(location.search).get("file");
  const fileId = f ? Number(f) : null;
  const url = `/api/books/${bookId}/reading${fileId ? `?file=${fileId}` : ""}`;
  const p = fetch(url, { credentials: "include" }).then((r) => {
    if (!r.ok) throw new Error(String(r.status));
    return r.json() as Promise<Reading>;
  });
  p.catch(() => {}); // the reader page asks again through the api client, which reports the error properly
  early = { bookId, fileId, p };
}

/** The early answer for this book, used once; undefined when there is none. */
export function takeReading(bookId: number, fileId: number | null): Promise<Reading> | undefined {
  if (!early || early.bookId !== bookId || early.fileId !== fileId) return undefined;
  const { p } = early;
  early = null;
  return p;
}
