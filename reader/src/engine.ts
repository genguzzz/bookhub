// What main.ts and the UI need from an engine (text = foliate-js, comic = our page viewer, also used for PDF).
import type { Annotation } from "@shared/api-types";
import type { Locator, OpenBook, ReaderSettings, TocItem } from "@shared/reader-protocol";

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
  haptic(style: "light" | "selection"): void;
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
  search?(query: string, onHit: (h: SearchHit) => void, signal: AbortSignal): Promise<void>;
  clearSearch?(): void;
  setAnnotations(list: Annotation[]): void;
  /** Bookmarks on the current page. */
  bookmarksHere(list: Annotation[]): Annotation[];
  clearSelection?(): void;
  resize?(): void;
  destroy(): void;
}

/** Request headers for book files: Bearer in the app, cookie on the web. */
export function authHeaders(auth?: { header: string }): HeadersInit {
  return auth?.header ? { authorization: auth.header } : {};
}

export class ReaderError extends Error {
  constructor(public code: string, message: string) {
    super(message);
  }
}
