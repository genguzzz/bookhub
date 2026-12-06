// The reader bundle shipped with the app's JS (docs/READER.md §2): scripts/sync-reader.sh copies reader/dist into
// assets/reader as `.bin` assets, so every OTA update carries the matching reader. On first use of a bundle
// version its files are copied once into <cache root>/reader/<version>/ (real names, same layout as reader/dist),
// next to the cached books, so the WebView loads reader.html from file:// with read access to both. Older
// versions are deleted. Nothing is fetched from the server. Native only: web hosts the server's reader page.
import { Platform } from "react-native";
import { Asset } from "expo-asset";
import { Directory, File } from "expo-file-system";
import { cacheRoot } from "./bookCache";
import { logger } from "./log";

const log = logger("reader-bundle");

// key "./pdf/pdf.min.mjs.bin" → module id (an asset)
const ctx = require.context("../../assets/reader", true, /\.bin$/);
const modules: { rel: string; id: number }[] = ctx.keys().map((k) => ({ rel: k.replace(/^\.\//, "").replace(/\.bin$/, ""), id: ctx(k) as number }));

export const readerBundled = modules.some((m) => m.rel === "reader.html");

/** Short id of this bundle: derived from the asset hashes, so it changes exactly when a file changes. */
function bundleVersion(): string {
  let h = 0x811c9dc5;
  for (const m of [...modules].sort((a, b) => a.rel.localeCompare(b.rel))) {
    const s = `${m.rel}:${Asset.fromModule(m.id).hash ?? ""};`;
    for (let i = 0; i < s.length; i++) h = Math.imul(h ^ s.charCodeAt(i), 0x01000193) >>> 0;
  }
  return h.toString(16).padStart(8, "0");
}

let installing: Promise<string> | null = null;

async function install(): Promise<string> {
  if (!cacheRoot) throw new Error("网页版使用服务器上的阅读器");
  if (!readerBundled) throw new Error("这个版本没有打包阅读器，请更新应用");
  const t0 = Date.now();
  const version = bundleVersion();
  const parent = new Directory(cacheRoot, "reader");
  const dir = new Directory(parent, version);
  const page = new File(dir, "reader.html");
  const done = new File(dir, ".complete");
  if (!done.exists) {
    if (dir.exists) dir.delete();
    dir.create({ intermediates: true, idempotent: true });
    for (const m of modules) {
      const a = Asset.fromModule(m.id);
      await a.downloadAsync();
      if (!a.localUri) throw new Error(`阅读器文件缺失：${m.rel}`);
      const dest = new File(dir, m.rel);
      const sub = dest.parentDirectory;
      if (!sub.exists) sub.create({ intermediates: true, idempotent: true });
      new File(a.localUri).copySync(dest);
    }
    done.create();
    done.writeSync(new Date().toISOString());
    log.info("installed", { version, files: modules.length, ms: Date.now() - t0 });
  }
  // older bundle versions are never used again
  for (const d of parent.list()) {
    if (d instanceof Directory && d.name !== version) {
      try {
        d.delete();
      } catch (e) {
        log.warn("old bundle not removed", { name: d.name, e });
      }
    }
  }
  return page.uri;
}

/** file:// URL of the installed reader page (installs this bundle version on first call). */
export function readerPageUri(): Promise<string> {
  if (!installing) {
    installing = install();
    installing.catch((e: unknown) => {
      log.error("install failed", e);
      installing = null; // the next open tries again (an explicit user action: Retry or opening a book)
    });
  }
  return installing;
}

/** Install in the background after start-up so the first book opens without the copy step. */
export function preinstallReader() {
  if (Platform.OS === "web" || !readerBundled) return;
  setTimeout(() => void readerPageUri().catch(() => undefined), 1500);
}
