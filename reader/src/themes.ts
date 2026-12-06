// Reader themes, fonts and highlight colours, defined once (docs/READER.md §4).
import type { HighlightColor } from "@shared/api-types";
import type { ReaderSettings, ReaderTheme } from "@shared/reader-protocol";

export interface ThemeColors {
  name: string;
  bg: string;
  fg: string;
  link: string;
  /** Back of the page in curl page turns. */
  paper: string;
  dark: boolean;
  /** Reader chrome (bars, sheets). Settings sheets are grouped: `group` behind, `card` panels, `ctl` controls on a card. */
  ui: { bar: string; text: string; soft: string; line: string; accent: string; sheet: string; chip: string; group: string; card: string; ctl: string };
}

export const THEMES: Record<ReaderTheme, ThemeColors> = {
  day: {
    name: "白天", bg: "#FFFFFF", fg: "#1F1F1F", link: "#2F6FDB", paper: "#F3F1EC", dark: false,
    ui: { bar: "rgba(250,250,250,.94)", text: "#1F1F1F", soft: "#6B6B6B", line: "rgba(0,0,0,.08)", accent: "#FF8A00", sheet: "#FFFFFF", chip: "#F2F2F7", group: "#F2F2F7", card: "#FFFFFF", ctl: "#EFEFF4" },
  },
  sepia: {
    name: "护眼", bg: "#F4ECD8", fg: "#3B3127", link: "#8A5A20", paper: "#EADFC4", dark: false,
    ui: { bar: "rgba(240,231,208,.95)", text: "#3B3127", soft: "#7A6B58", line: "rgba(59,49,39,.12)", accent: "#E07800", sheet: "#F7F0DF", chip: "#EADFC6", group: "#EFE5CD", card: "#FAF4E6", ctl: "#EADFC6" },
  },
  night: {
    name: "夜间", bg: "#1C1C1E", fg: "#C8C8C8", link: "#7FA7E8", paper: "#2A2A2D", dark: true,
    ui: { bar: "rgba(36,36,40,.95)", text: "#E2E2E2", soft: "#9A9AA0", line: "rgba(255,255,255,.08)", accent: "#FF9F0A", sheet: "#1C1C1E", chip: "#2C2C2E", group: "#1C1C1E", card: "#2C2C2E", ctl: "#3A3A3C" },
  },
  black: {
    name: "纯黑", bg: "#000000", fg: "#A8A8A8", link: "#6F95D0", paper: "#151515", dark: true,
    ui: { bar: "rgba(18,18,18,.96)", text: "#D0D0D0", soft: "#8A8A8A", line: "rgba(255,255,255,.08)", accent: "#FF9F0A", sheet: "#1C1C1E", chip: "#2C2C2E", group: "#0E0E0F", card: "#1C1C1E", ctl: "#2C2C2E" },
  },
};

export const THEME_ORDER: ReaderTheme[] = ["day", "sepia", "night", "black"];

/** The theme in effect: follow system picks the day or night theme. */
export function effectiveTheme(s: ReaderSettings, systemDark: boolean): ReaderTheme {
  if (s.followSystem) return systemDark ? s.nightTheme : s.dayTheme;
  return s.theme;
}

export const FONT_STACKS: Record<ReaderSettings["fontFamily"], string> = {
  system: `-apple-system, BlinkMacSystemFont, "PingFang SC", "Hiragino Sans GB", "Noto Sans CJK SC", "Microsoft YaHei", system-ui, sans-serif`,
  serif: `"Songti SC", "STSong", "Noto Serif CJK SC", "Source Han Serif SC", "SimSun", Georgia, serif`,
  sans: `"PingFang SC", "Hiragino Sans GB", "Noto Sans CJK SC", "Source Han Sans SC", "Microsoft YaHei", "Helvetica Neue", Arial, sans-serif`,
  kai: `"Kaiti SC", "STKaiti", "KaiTi", "楷体", "AR PL UKai CN", serif`,
  fangsong: `"STFangsong", "FangSong", "仿宋", "Fangsong SC", serif`,
};

/** The same choices for Latin-script books: Latin faces first (with generic ones for machines without Apple/
 * Windows fonts, or a CJK face would set ’ “ ” full-width), the CJK face after them for any CJK text. */
export const LATIN_STACKS: Record<ReaderSettings["fontFamily"], string> = {
  system: `-apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, "Helvetica Neue", "Noto Sans", "DejaVu Sans", "PingFang SC", "Noto Sans CJK SC", system-ui, sans-serif`,
  serif: `Charter, "Iowan Old Style", "New York", Georgia, "Noto Serif", "DejaVu Serif", "Songti SC", "Noto Serif CJK SC", serif`,
  sans: `-apple-system, "Helvetica Neue", "Segoe UI", Roboto, Arial, "Noto Sans", "DejaVu Sans", "PingFang SC", "Noto Sans CJK SC", sans-serif`,
  kai: `"Iowan Old Style", Palatino, "Palatino Linotype", Georgia, "Noto Serif", "DejaVu Serif", "Kaiti SC", "STKaiti", "KaiTi", serif`,
  fangsong: `Baskerville, "Baskerville Old Face", Georgia, "Noto Serif", "DejaVu Serif", "STFangsong", "FangSong", serif`,
};

const fontChecks = new Map<string, boolean>();
/** Whether the device has a font of this family (the stacks name system fonts only; nothing is downloaded).
 * Measured on a canvas against two generic fallbacks: if both match, every named font is missing. */
export function fontInstalled(f: ReaderSettings["fontFamily"]): boolean {
  if (f === "system") return true;
  const known = fontChecks.get(f);
  if (known !== undefined) return known;
  const named = FONT_STACKS[f].replace(/,\s*(serif|sans-serif)\s*$/, "");
  const ctx = document.createElement("canvas").getContext("2d");
  let ok = true;
  if (ctx) {
    const sample = "永和九年岁在癸丑暮春之初 Reading";
    const width = (font: string) => {
      ctx.font = `32px ${font}`;
      return ctx.measureText(sample).width;
    };
    ok = ["monospace", "cursive"].some((g) => width(`${named}, ${g}`) !== width(g));
  }
  fontChecks.set(f, ok);
  return ok;
}

export const FONT_NAMES: Record<ReaderSettings["fontFamily"], string> = {
  system: "系统", serif: "宋体", sans: "黑体", kai: "楷体", fangsong: "仿宋",
};

/** The same choices as named in a Latin-script book (LATIN_STACKS). */
export const LATIN_FONT_NAMES: Record<ReaderSettings["fontFamily"], string> = {
  system: "系统", serif: "Charter", sans: "Helvetica", kai: "Palatino", fangsong: "Baskerville",
};

export const HIGHLIGHT_COLORS: Record<HighlightColor, string> = {
  yellow: "#F2C94C",
  red: "#EB6B6B",
  green: "#5FBF77",
  blue: "#5AA2EE",
  purple: "#A889EC",
};
