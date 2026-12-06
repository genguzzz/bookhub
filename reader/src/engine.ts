// What main.ts and the UI need from an engine (text = foliate-js, comic = our page viewer, also used for PDF).
import type { Annotation } from "@shared/api-types";
import type { Locator, OpenBook, OpenTiming, ReaderSettings, TocItem } from "@shared/reader-protocol";
export type { OpenTiming };

export interface Relocation {
  locator: Locator;
  percentage: number;
  chapter: string | null;
  /** Page within the chapter (text) or the book (comics). */
  page: { current: number; total: number } | null;
  atEnd: boolean;
  /** Short text at the start of the page, for bookmarks. */
  excerpt: string | null;
}

export interface SearchHit {
  /** Locator to jump to. */
  target: Locator;
  chapter: string;
  pre: string;
  match: string;
  post: string;
}

export interface SelectionInfo {
  text: string;
  cfi: string;
  fraction: number;
  chapter: string | null;
  /** Selection bounds in top-document coordinates, for the menu. */
  rect: DOMRect;
}

export interface EngineEvents {
  relocate(r: Relocation): void;
  loaded(info: { toc: TocItem[]; title: string; authors: string[]; language: string | null; pageCount?: number }): void;
  tap(zone: number, p: { x: number; y: number }): void;
  selection(s: SelectionInfo | null): void;
  annotationTap(id: number, rect: DOMRect | null): void;
  link(url: string): void;
  error(code: string, message: string): void;
  cover(dataUrl: string): void;
  /** The user zoomed (comics): the UI hides itself. */
  interacted(): void;
}

export interface EngineContext {
  book: OpenBook;
  auth?: { header: string };
  settings: ReaderSettings;
  /** Effective theme colours. */
  colors: { bg: string; fg: string; link: string; paper: string; dark: boolean };
  /** Element that holds the book (named for view transitions). */
  pageEl: HTMLElement;
  /** Overlay canvas for turn effects. */
  fx: HTMLCanvasElement;
  events: EngineEvents;
}

export interface Engine {
  readonly kind: "text" | "comic";
  open(locator?: Locator): Promise<void>;
  applySettings(settings: ReaderSettings, colors: EngineContext["colors"]): void;
  goto(target: Locator | { href: string } | { fraction: number }): Promise<void>;
  turn(forward: boolean, animated: boolean): Promise<void>;
  toc(): TocItem[];
  /** Chapter label at a book fraction (progress slider preview). */
  chapterAt(fraction: number): string | null;
  /** Current chapter's href, to step chapters. */
  currentHref(): string | null;
  /** Theme colours only, applied at once without layout (text books). */
  setColors?(colors: EngineContext["colors"]): void;
  /** Text books: whether the page on screen is Latin-script text (the settings sheet adapts its font names). */
  latin?(): boolean;
  search?(query: string, onHit: (h: SearchHit) => void, signal: AbortSignal): Promise<void>;
  clearSearch?(): void;
  setAnnotations(list: Annotation[]): void;
  /** Bookmarks on the current page. */
  bookmarksHere(list: Annotation[]): Annotation[];
  clearSelection?(): void;
  resize?(): void;
  /** Comics: a small image of page i (object URL) for the page grid. */
  thumbnail?(i: number): Promise<string>;
  /** Set by open(): where the time went. */
  timing?: OpenTiming | null;
  destroy(): void;
}

/** Request headers for book files: Bearer in the app, cookie on the web. */
export function authHeaders(auth?: { header: string }): HeadersInit {
  return auth?.header ? { authorization: auth.header } : {};
}


/**
 * The book file as a Blob. `file:` URLs (the app's local copy) are read with XMLHttpRequest, which WKWebView allows
 * for file pages with file access (fetch() does not take file: URLs); `blob:`, `data:` and http(s) use fetch.
 * `auth` is sent when the host gave it; cookies only go to the reader's own origin (direct links are cross-origin).
 */
export async function loadBytes(url: string, auth?: { header: string }): Promise<Blob> {
  if (url.startsWith("file:")) {
    return new Promise((resolve, reject) => {
      const x = new XMLHttpRequest();
      x.open("GET", url);
      x.responseType = "blob";
      x.onload = () => {
        if ((x.status === 200 || x.status === 0) && x.response instanceof Blob && x.response.size > 0) resolve(x.response);
        else reject(new ReaderError("local_file", `未能读取本机的书籍文件（${x.status || "空文件"}）`));
      };
      x.onerror = () => reject(new ReaderError("local_file", "未能读取本机的书籍文件"));
      x.send();
    });
  }
  let res: Response;
  try {
    res = await fetch(url, { headers: authHeaders(auth), credentials: "same-origin" });
  } catch (e) {
    throw new ReaderError("network", `未能下载书籍文件：${(e as Error).message}`);
  }
  if (!res.ok) throw new ReaderError("download_failed", `未能下载书籍文件（HTTP ${res.status}）`);
  return res.blob();
}

export class ReaderError extends Error {
  constructor(public code: string, message: string) {
    super(message);
  }
}
