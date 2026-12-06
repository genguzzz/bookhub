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
  const dark = isDark(pref);
  const r = document.documentElement;
  r.dataset.theme = dark ? "dark" : "light";
  // index.html set these before the first paint; keep them in step (the canvas behind the page, form controls)
  r.style.colorScheme = dark ? "dark" : "light";
  r.style.backgroundColor = dark ? "#000000" : "#ffffff";
  setThemeColor(dark ? "#000000" : "#ffffff");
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

/** The page's one theme-color (index.html), which tints Safari's bars and the status bar area: the app colour, or
 * the book's page colour while reading (pages/Reader.tsx). Updated in place: Safari keeps the last colour of a
 * removed theme-color, which left the reader's colour above the home page. */
export function setThemeColor(color: string) {
  document.querySelector<HTMLMetaElement>('meta[name="theme-color"]')!.content = color;
}
