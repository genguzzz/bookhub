import { useSyncExternalStore } from "react";
import { Platform } from "react-native";

export type Scheme = "light" | "dark";

type Palette = {
  bg: string; card: string; cardMuted: string; border: string;
  text: string; textSoft: string; textFaint: string;
  primary: string; primarySoft: string; onPrimary: string;
  success: string; warning: string; danger: string;
  sheet: string; backdrop: string; skeleton: string;
};

// Apple Books look: system backgrounds (white / pure black), grouped cards in the secondary grouped colour,
// orange accent. Same tokens as web/src/theme/tokens.css.
export const PALETTES: Record<Scheme, Palette> = {
  light: {
    bg: "#FFFFFF", card: "#F2F2F7", cardMuted: "#E9E9EE", border: "#D8D8DC", text: "#000000", textSoft: "#6C6C70",
    textFaint: "#AEAEB2", primary: "#FF8A00", primarySoft: "#FFF0DB", onPrimary: "#FFFFFF", success: "#34C759",
    warning: "#FF9500", danger: "#FF3B30", sheet: "#FFFFFF", backdrop: "rgba(0,0,0,0.32)", skeleton: "#EFEFF4",
  },
  dark: {
    bg: "#000000", card: "#1C1C1E", cardMuted: "#2C2C2E", border: "#38383A", text: "#FFFFFF", textSoft: "#98989F",
    textFaint: "#636366", primary: "#FF9F0A", primarySoft: "#3A2810", onPrimary: "#FFFFFF", success: "#30D158",
    warning: "#FF9F0A", danger: "#FF453A", sheet: "#1C1C1E", backdrop: "rgba(0,0,0,0.55)", skeleton: "#1C1C1E",
  },
};

// Mutable palette: the root layout applies the scheme before rendering and remounts on change, so
// components read `colors.x` during render (never at module scope).
export const colors: Palette = { ...PALETTES.dark };
export let scheme: Scheme = "dark";

export function applyTheme(s: Scheme) {
  scheme = s;
  Object.assign(colors, PALETTES[s]);
}

// While the reader is open a theme change must not remount the app (the root layout keys its tree on the
// scheme): the reader follows the change itself through the `appearance` message.
let readerOpen = false;
const readerListeners = new Set<() => void>();
export function setReaderOpen(open: boolean) {
  readerOpen = open;
  readerListeners.forEach((l) => l());
}
export const useReaderOpen = () =>
  useSyncExternalStore(
    (l) => {
      readerListeners.add(l);
      return () => readerListeners.delete(l);
    },
    () => readerOpen,
  );

// Type: the system font (SF Pro + PingFang SC) everywhere; large titles and section headings in Apple's serif
// (New York, as in Apple Books; Chinese falls back to PingFang). iOS resolves "ui-serif" to the system serif design.
export const fonts = {
  display: Platform.select({ ios: "ui-serif", android: "serif", default: '"New York", "Iowan Old Style", "Songti SC", Georgia, serif' }),
};

export const radius = { sm: 8, md: 12, lg: 16, pill: 999 };

export function shadow() {
  if (scheme === "dark") return {};
  return Platform.select({
    ios: { shadowColor: "#000", shadowOpacity: 0.08, shadowRadius: 12, shadowOffset: { width: 0, height: 4 } },
    android: { elevation: 2 },
    default: {},
  });
}
