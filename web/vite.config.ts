import { defineConfig, type Plugin } from "vite";
import { rmSync } from "node:fs";
import react from "@vitejs/plugin-react";
import { fileURLToPath } from "node:url";

// Build output goes straight into the Go server's embed dir (server/internal/webui/dist).
// Dev: the Go server runs on :8090 (BOOKHUB_DEV_SERVER overrides); /api, /reader, /opds are proxied to it.
const outDir = fileURLToPath(new URL("../server/internal/webui/dist", import.meta.url));

/** emptyOutDir is off (it would delete .gitkeep); remove the previous build's hashed assets instead. */
function cleanAssets(): Plugin {
  return { name: "clean-assets", apply: "build", buildStart: () => rmSync(`${outDir}/assets`, { recursive: true, force: true }) };
}

const target = process.env.BOOKHUB_DEV_SERVER ?? "http://127.0.0.1:8090";
export default defineConfig({
  plugins: [react(), cleanAssets()],
  resolve: {
    alias: {
      "@shared": fileURLToPath(new URL("../shared", import.meta.url)),
      "@": fileURLToPath(new URL("./src", import.meta.url)),
    },
  },
  server: {
    port: 5173,
    fs: { allow: [".."] },
    proxy: { "/api": target, "/reader": target, "/opds": target },
  },
  build: {
    outDir,
    emptyOutDir: false, // keep .gitkeep; vite overwrites index.html and assets/
  },
});
