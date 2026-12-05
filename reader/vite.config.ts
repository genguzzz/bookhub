import { defineConfig, type Plugin } from "vite";
import { viteSingleFile } from "vite-plugin-singlefile";
import { fileURLToPath } from "node:url";
import { createReadStream, existsSync, statSync } from "node:fs";
import { join, normalize } from "node:path";

// Builds dist/reader.html as one self-contained file (docs/READER.md §1). PDF.js is not part of it:
// src/comic/sources.ts loads it lazily from ./pdf/ (copied by scripts/postbuild.mjs).
// Dev: `npm run dev` serves dev.html, a stand-in host; /api is proxied to the Go server and /sample serves
// ../data/sample (scripts/sample-library.sh) so the reader can be tried without a server.
const vendor = fileURLToPath(new URL("vendor/foliate-js", import.meta.url));

/** foliate-js modules we replace: its PDF book (PDFs go through our PDF engine) and a polyfill modern engines don't need. */
function foliateStubs(): Plugin {
  return {
    name: "foliate-stubs",
    enforce: "pre",
    resolveId(source, importer) {
      if (source === "construct-style-sheets-polyfill") return "\0empty";
      if (source === "./pdf.js" && importer?.includes("vendor/foliate-js")) return "\0foliate-pdf";
      return null;
    },
    load(id) {
      if (id === "\0empty") return "export {}";
      if (id === "\0foliate-pdf") return 'export const makePDF = () => { throw new Error("PDF 由 PDF 引擎打开") }';
      return null;
    },
  };
}

/** Dev only: /sample → ../data/sample, /pdf → PDF.js from node_modules (the build copies it to dist/pdf). */
function devFiles(): Plugin {
  const serve = (root: string, types: Record<string, string> = {}) => (req: { url?: string }, res: import("node:http").ServerResponse, next: () => void) => {
    const rel = normalize(decodeURIComponent((req.url ?? "/").split("?")[0])).replace(/^(\.\.[/\\])+/, "");
    const file = join(root, rel);
    if (!file.startsWith(root) || !existsSync(file) || !statSync(file).isFile()) return next();
    const ext = file.split(".").pop() ?? "";
    if (types[ext]) res.setHeader("Content-Type", types[ext]);
    res.setHeader("Content-Length", statSync(file).size);
    createReadStream(file).pipe(res);
  };
  const pdfjs = fileURLToPath(new URL("node_modules/pdfjs-dist", import.meta.url));
  return {
    name: "dev-files",
    apply: "serve",
    configureServer(server) {
      server.middlewares.use("/sample", serve(fileURLToPath(new URL("../data/sample", import.meta.url))));
      server.middlewares.use("/pdf/cmaps", serve(join(pdfjs, "cmaps")));
      server.middlewares.use("/pdf/standard_fonts", serve(join(pdfjs, "standard_fonts")));
      server.middlewares.use("/pdf/wasm", serve(join(pdfjs, "wasm"), { wasm: "application/wasm" }));
      server.middlewares.use("/pdf", serve(join(pdfjs, "legacy/build"), { mjs: "text/javascript" })); // polyfilled pdf.js, see scripts/postbuild.mjs
    },
  };
}

export default defineConfig({
  resolve: {
    alias: {
      "@shared": fileURLToPath(new URL("../shared", import.meta.url)),
      foliate: vendor,
    },
  },
  server: {
    port: 5174,
    fs: { allow: [".."] },
    proxy: { "/api": "http://127.0.0.1:8090" },
  },
  build: {
    outDir: "dist",
    emptyOutDir: true,
    rollupOptions: { input: fileURLToPath(new URL("reader.html", import.meta.url)) },
  },
  plugins: [foliateStubs(), devFiles(), viteSingleFile({ removeViteModuleLoader: true })],
});
