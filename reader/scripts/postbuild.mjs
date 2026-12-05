// After `vite build`: record the sha256 of every inline <script> of dist/reader.html in
// dist/csp-hashes.txt (the server's CSP allows inline scripts by hash only), copy PDF.js (+ cmaps,
// standard fonts and wasm decoders) into dist/pdf/, then copy dist/ to server/internal/webui/reader/ for embedding.
import { createHash } from "node:crypto";
import { cpSync, mkdirSync, readFileSync, rmSync, writeFileSync, existsSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

const root = join(dirname(fileURLToPath(import.meta.url)), "..");
const dist = join(root, "dist");
const html = readFileSync(join(dist, "reader.html"), "utf8");
const hashes = [...html.matchAll(/<script\b[^>]*>([\s\S]*?)<\/script>/g)]
  .map((m) => m[1])
  .filter((s) => s.trim())
  .map((s) => `sha256-${createHash("sha256").update(s, "utf8").digest("base64")}`);
writeFileSync(join(dist, "csp-hashes.txt"), hashes.join("\n") + "\n");

// legacy/build: the same pdf.js with polyfills. The plain build calls Map.prototype.getOrInsertComputed (2025+)
// and similar new built-ins, which iOS Safari before 26.2 lacks: "this._requestsByChunk.getOrInsertComputed is not a function".
const pdfjs = join(root, "node_modules/pdfjs-dist/legacy/build");
if (existsSync(pdfjs)) {
  mkdirSync(join(dist, "pdf"), { recursive: true });
  for (const f of ["pdf.min.mjs", "pdf.worker.min.mjs"]) cpSync(join(pdfjs, f), join(dist, "pdf", f));
  // character maps and standard fonts: PDFs (CJK ones especially) that do not embed their fonts need them;
  // wasm/: JBIG2, JPEG 2000 and ICC decoders, which scanned PDFs need (PdfPages passes wasmUrl)
  for (const d of ["cmaps", "standard_fonts", "wasm"]) cpSync(join(pdfjs, "..", "..", d), join(dist, "pdf", d), { recursive: true });
} else {
  console.error("pdfjs-dist not installed: dist/pdf/ not written");
  process.exitCode = 1;
}

const target = join(root, "../server/internal/webui/reader");
rmSync(target, { recursive: true, force: true });
cpSync(dist, target, { recursive: true });
writeFileSync(join(target, ".gitkeep"), "");
console.log(`reader: ${hashes.length} inline script hash(es); copied to server/internal/webui/reader`);
