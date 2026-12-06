import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { App } from "./App";
import { applyTheme } from "./theme/theme";
import { trackAppHeight } from "./lib/viewport";
import { prefetchReading } from "./lib/readerUrl";
import "./theme/tokens.css";
import "./styles.css";

applyTheme();
trackAppHeight(); // the home-screen app's full height (lib/viewport.ts)
prefetchReading(); // opening a book: its data is on the way before React mounts
// Scroll positions are restored by the app (layout/Shell.tsx), per history entry. The browser's own restoration
// scrolled the page being left as soon as Back was pressed, before the next page rendered, so the cover-morph
// transition started from a page that had jumped.
if ("scrollRestoration" in history) history.scrollRestoration = "manual";

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <App />
  </StrictMode>,
);
