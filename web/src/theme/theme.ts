// Day/night: follow the system or a manual choice, stored in localStorage.
export type ThemePref = "system" | "light" | "dark";
const KEY = "bookhub.theme";
const subs = new Set<() => void>();

export function getThemePref(): ThemePref {
  return (localStorage.getItem(KEY) as ThemePref) || "system";
}

export function isDark(pref: ThemePref = getThemePref()) {
  return pref === "dark" || (pref === "system" && matchMedia("(prefers-color-scheme: dark)").matches);
}

export function applyTheme(pref: ThemePref = getThemePref()) {
  document.documentElement.dataset.theme = isDark(pref) ? "dark" : "light";
  subs.forEach((f) => f());
}

export function setThemePref(pref: ThemePref) {
  localStorage.setItem(KEY, pref);
  const go = () => applyTheme(pref);
  // cross-fade the whole page where View Transitions exist
  if (document.startViewTransition && !matchMedia("(prefers-reduced-motion: reduce)").matches) document.startViewTransition(go);
  else go();
}

export function onThemeChange(f: () => void) {
  subs.add(f);
  return () => {
    subs.delete(f);
  };
}

matchMedia("(prefers-color-scheme: dark)").addEventListener("change", () => applyTheme());
