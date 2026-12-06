// The app's full height. In the iOS home-screen app (standalone, translucent status bar) iOS sometimes reports the
// window — and 100lvh with it — a status-bar height shorter than the screen (on pages shorter than the screen, and
// it changes as pages change), which left the reader's frame short of the bottom and moved the bottom tab bar.
// There the screen itself is the app, so --app-h is the screen height; elsewhere it stays 100lvh (styles in
// theme/tokens.css), which in Safari reaches under the toolbars.
export const standalone = matchMedia("(display-mode: standalone)").matches || (navigator as Navigator & { standalone?: boolean }).standalone === true;

export function trackAppHeight() {
  if (!standalone) return;
  const set = () => {
    const long = Math.max(screen.width, screen.height);
    const short = Math.min(screen.width, screen.height);
    document.documentElement.style.setProperty("--app-h", `${innerWidth > innerHeight ? short : long}px`);
  };
  set();
  addEventListener("resize", set);
}
