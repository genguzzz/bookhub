import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { App } from "./App";
import { applyTheme } from "./theme/theme";
import { prefetchReading } from "./lib/readerUrl";
import "./theme/tokens.css";
import "./styles.css";

applyTheme();
prefetchReading(); // opening a book: its data is on the way before React mounts
createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <App />
  </StrictMode>,
);
