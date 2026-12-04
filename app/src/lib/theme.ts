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

// One look (书房: warm paper / ink), light and dark. Same tokens as web/src/theme/tokens.css.
export const PALETTES: Record<Scheme, Palette> = {
  light: {
    bg: "#F6F3EC", card: "#FFFFFF", cardMuted: "#EEE9DE", border: "#E3DCCD", text: "#1B1813", textSoft: "#6B6455",
    textFaint: "#A39C8C", primary: "#A8761A", primarySoft: "#F3E6C8", onPrimary: "#FFFFFF", success: "#2E8B57",
    warning: "#B7791F", danger: "#C8483A", sheet: "#FFFFFF", backdrop: "rgba(27,24,19,0.4)", skeleton: "#E9E3D6",
  },
  dark: {
    bg: "#0B0B0D", card: "#16161B", cardMuted: "#1E1E25", border: "#2A2A33", text: "#F4F1EA", textSoft: "#ABA698",
    textFaint: "#6E6A61", primary: "#E8B04B", primarySoft: "#3A2E17", onPrimary: "#1A1306", success: "#5BC08A",
    warning: "#E8B04B", danger: "#EF6A5B", sheet: "#16161B", backdrop: "rgba(0,0,0,0.6)", skeleton: "#1E1E25",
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

export const radius = { sm: 8, md: 14, lg: 20, pill: 999 };

export function shadow() {
  if (scheme === "dark") return {};
  return Platform.select({
    ios: { shadowColor: "#000", shadowOpacity: 0.08, shadowRadius: 12, shadowOffset: { width: 0, height: 4 } },
    android: { elevation: 2 },
    default: {},
  });
}
