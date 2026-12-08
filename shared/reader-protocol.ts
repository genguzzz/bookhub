// Host <-> reader bundle protocol and the reader settings model. Explained in docs/READER.md.
// Plain TypeScript, no imports from packages: reader, web and app all import it.
import type { Annotation, AnnotationInput, AnnotationPatch, Progress, ReaderEngine } from "./api-types";

export const PROTOCOL_VERSION = 1 as const;

// ---- locator (stored as read_progress.locator and annotation.locator) ----
export type Locator =
  | { type: "cfi"; cfi: string; href?: string; fraction: number }
  | { type: "page"; page: number; pages: number; fraction: number }; // page is 0-based

// ---- settings ----
export type ReaderTheme = "day" | "sepia" | "night" | "black"; // day / eye-care / night / pure black
export type TurnMode = "curl" | "slide" | "cover" | "none" | "scroll"; // curl / slide / cover / no animation / vertical scroll
export type TapAction = "prev" | "next" | "menu" | "none";

export interface ComicSettings {
  mode: "single" | "double" | "webtoon";
  direction: "ltr" | "rtl";
  fit: "screen" | "width" | "height" | "original";
  coverAlone: boolean;
  turnMode: "curl" | "slide" | "none";
  preload: number;
  webtoonGap: number;
  /** Tap zones (docs/READER.md §5 "Comic taps"): l = L-shape, lr = left/right thirds, kindle = left edge back,
   * off = taps only toggle the menu. */
  tapLayout: "l" | "lr" | "kindle" | "off";
  /** Swap the back / forward zones. */
  tapInvert: boolean;
  /** Behind comic and PDF pages, which are images: black or white only. auto = black with a dark theme, white with
   * a light one. Older settings ("theme", "gray") are read as auto (reader main.ts withDefaults). */
  background: "auto" | "black" | "white";
  /** Page number pill while the menu is hidden. */
  pageNumber: boolean;
  doubleTapZoom: boolean;
}

export interface ReaderSettings {
  theme: ReaderTheme;
  followSystem: boolean;
  dayTheme: "day" | "sepia";
  nightTheme: "night" | "black";
  fontFamily: "system" | "serif" | "sans" | "kai" | "fangsong";
  fontSize: number;
  lineHeight: number;
  paragraphSpacing: number;
  letterSpacing: number; // em, CJK text only (Latin text keeps the font's spacing)
  marginX: number;
  /** Text to page edge, px, measured from the reader's insets (the safe area less what a hidden status bar and
   * the home indicator leave free), not from the full safe area. */
  marginY: number;
  /** 3 = margins as above and the book's own styles kept by default. Absent in older settings and in the defaults,
   * which hosts merge under stored settings: the reader migrates them once (main.ts withDefaults). */
  layout?: number;
  textAlign: "justify" | "start";
  textIndent: boolean;
  /** "Keep the book's style": the book's own fonts, spacing, indent and alignment; the typography settings above apply only
   * when it is off (docs/READER.md §4). */
  publisherStyles: boolean;
  turnMode: TurnMode;
  tapZones: TapAction[]; // 9 zones, row-major 3x3
  brightness: number | null;
  keepAwake: boolean;
  footer: { page: boolean; progress: boolean; clock: boolean; chapter: boolean };
  comic: ComicSettings;
}

export const DEFAULT_READER_SETTINGS: ReaderSettings = {
  theme: "day",
  followSystem: true,
  dayTheme: "day",
  nightTheme: "night",
  fontFamily: "system",
  fontSize: 19,
  lineHeight: 1.8,
  paragraphSpacing: 0.6,
  letterSpacing: 0.02,
  marginX: 20,
  marginY: 20,
  textAlign: "justify",
  textIndent: true,
  publisherStyles: true,
  turnMode: "curl",
  tapZones: ["prev", "menu", "next", "prev", "menu", "next", "prev", "menu", "next"],
  brightness: null,
  keepAwake: true,
  footer: { page: true, progress: true, clock: true, chapter: true },
  comic: { mode: "single", direction: "ltr", fit: "screen", coverAlone: true, turnMode: "slide", preload: 3, webtoonGap: 0,
    tapLayout: "l", tapInvert: false, background: "auto", pageNumber: true, doubleTapZoom: true },
};

// ---- message payloads ----
export interface SafeArea {
  top: number;
  bottom: number;
  left: number;
  right: number;
}
export type PageList =
  | { count: number; url: string } // template with "{index}", e.g. "/api/files/12/pages/{index}"
  | { pages: { index: number; url: string }[] };
export interface OpenBook {
  bookId: number | null; // null = online reading of a source chapter (no progress saved)
  fileId: number | null;
  title: string;
  format: string;
  engine: ReaderEngine;
  url: string | null; // file content URL (foliate / pdf engines)
  pages?: PageList; // comic engine
  direction: "ltr" | "rtl";
  next?: { bookId: number; title: string } | null; // next book in the series (comic transition page)
}
export interface TocItem {
  label: string;
  href: string;
  level: number;
  children?: TocItem[];
}
export interface OpenTiming {
  firstPageMs: number; // `open` received → first page painted
  fetchMs?: number; // text books: book bytes (network or the app's local copy)
  parseMs?: number; // container: zip, OPF, TOC
  layoutMs?: number; // first section laid out
  bytes?: number;
  rangeRequests?: number; // a large server file read in ranges: requests and bytes read before the first page
  rangeBytes?: number;
}
export type HapticStyle = "light" | "medium" | "selection" | "success" | "warning";

interface Base {
  v: typeof PROTOCOL_VERSION;
}

export type HostToReader = Base &
  (
    | {
        type: "open";
        book: OpenBook;
        auth?: { header: string };
        locator?: Locator;
        settings: ReaderSettings; // global merged with the book's override
        override?: Partial<ReaderSettings> | null; // the book's override as stored (shows "This book only" on)
        annotations: Annotation[];
        serverProgress?: Progress;
        device: { platform: "web" | "ios"; safeArea: SafeArea; systemDark: boolean };
      }
    | { type: "settings"; settings: ReaderSettings }
    | { type: "goto"; target: Locator | { href: string } | { fraction: number } }
    | { type: "turn"; dir: "next" | "prev" }
    | { type: "search"; query: string }
    | { type: "annotations"; annotations: Annotation[] }
    | { type: "annotationSaved"; replyTo: string; annotation: Annotation }
    | { type: "progressRemote"; progress: Progress }
    | { type: "appearance"; systemDark: boolean; safeArea: SafeArea }
    | { type: "toast"; title: string; body?: string; error?: boolean }
    | { type: "close" }
  );

export type ReaderToHost = Base &
  (
    | { type: "ready"; version: string }
    // timing: where opening went (ms; bytes = book size), sent once the first page is painted
    | { type: "loaded"; toc: TocItem[]; meta: { title: string; authors: string[]; language: string | null }; pageCount?: number; timing?: OpenTiming }
    | { type: "relocate"; locator: Locator; percentage: number; chapter: string | null; page: { current: number; total: number } | null }
    // `changed`: the fields that changed; the host merges them into the global settings or the book's override
    | { type: "settingsChanged"; settings: ReaderSettings; scope: "global" | "book"; changed: Partial<ReaderSettings> }
    | { type: "annotationCreate"; id: string; annotation: AnnotationInput }
    | { type: "annotationUpdate"; id: string; annotationId: number; patch: AnnotationPatch }
    | { type: "annotationDelete"; annotationId: number }
    | { type: "finished" }
    | { type: "cover"; dataUrl: string }
    | { type: "haptic"; style: HapticStyle }
    | { type: "brightness"; value: number | null }
    | { type: "keepAwake"; on: boolean }
    | { type: "menu"; visible: boolean }
    // the page colour of the current theme, on open and on every change: the host paints what lies outside the
    // reader (browser status bar / toolbar tint, the area behind them) in the same colour
    | { type: "theme"; bg: string; dark: boolean }
    | { type: "link"; url: string }
    | { type: "error"; code: string; message: string }
    | { type: "turnFallback"; from: TurnMode; to: TurnMode; reason: string } // no longer sent (turns need no View Transitions); hosts may drop their handler
    | { type: "openBook"; bookId: number } // open another book (next in the series, from the end page)
    | { type: "closed" }
  );

export function isReaderMessage(x: unknown): x is ReaderToHost {
  return typeof x === "object" && x !== null && (x as Base).v === PROTOCOL_VERSION && typeof (x as { type?: unknown }).type === "string";
}
export function isHostMessage(x: unknown): x is HostToReader {
  return isReaderMessage(x);
}
