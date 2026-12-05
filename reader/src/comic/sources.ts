// Page sources for the comic viewer: server page lists (CBZ / image folders / online chapters), a comic archive
// opened in the browser, and PDF pages rendered by PDF.js (loaded lazily from ./pdf/, docs/READER.md §1).
import type { OpenBook, TocItem } from "@shared/reader-protocol";
import { authHeaders, loadBytes, ReaderError } from "../engine";
import { openRemote, type FileLike } from "../remote";

export interface LoadedPage {
  /** Object URL for <img>. */
  url: string;
  bitmap: ImageBitmap;
  w: number;
  h: number;
}

export interface PageSource {
  count: number;
  /** Natural size when known before loading. */
  size(i: number): { w: number; h: number } | null;
  load(i: number): Promise<LoadedPage>;
  toc(): TocItem[];
  destroy(): void;
}

const IMAGE_RE = /\.(jpe?g|png|gif|webp|avif|bmp)$/i;

async function decode(blob: Blob): Promise<LoadedPage> {
  const bitmap = await createImageBitmap(blob);
  return { url: URL.createObjectURL(blob), bitmap, w: bitmap.width, h: bitmap.height };
}

/** Pages served over HTTP, one URL per page. */
class UrlPages implements PageSource {
  private sizes = new Map<number, { w: number; h: number }>();
  constructor(
    private urls: (i: number) => string,
    public count: number,
    private auth?: { header: string },
  ) {}
  size(i: number) {
    return this.sizes.get(i) ?? null;
  }
  async load(i: number) {
    const url = this.urls(i);
    let blob: Blob;
    if (url.startsWith("file:")) {
      // a page cached on the phone: fetch() does not read file: URLs in WKWebView (it reported "HTTP 0")
      blob = await loadBytes(url).catch(() => {
        throw new ReaderError("page_failed", `未能读取第 ${i + 1} 页的本机缓存`);
      });
    } else {
      const res = await fetch(url, { headers: authHeaders(this.auth), credentials: "include" });
      if (!res.ok) throw new ReaderError("page_failed", `未能加载第 ${i + 1} 页（HTTP ${res.status}）`);
      blob = await res.blob();
    }
    const p = await decode(blob);
    this.sizes.set(i, { w: p.w, h: p.h });
    return p;
  }
  toc() {
    return [];
  }
  destroy() {}
}

/** A CBZ opened in the browser (dev host, or a host that only has the file URL). */
class ArchivePages implements PageSource {
  count = 0;
  private entries: { filename: string; getData: (w: unknown) => Promise<Blob> }[] = [];
  private BlobWriter: new () => unknown = Object;
  private sizes = new Map<number, { w: number; h: number }>();
  constructor(private blob: Blob | FileLike) {}
  async init() {
    const zip = await import("foliate/vendor/zip.js");
    zip.configure({ useWebWorkers: false });
    const reader = new zip.ZipReader(new zip.BlobReader(this.blob));
    const all = await reader.getEntries();
    this.entries = all
      .filter((e: { filename: string; directory?: boolean }) => !e.directory && IMAGE_RE.test(e.filename))
      .sort((a: { filename: string }, b: { filename: string }) =>
        a.filename.localeCompare(b.filename, undefined, { numeric: true }),
      );
    this.BlobWriter = zip.BlobWriter;
    this.count = this.entries.length;
    if (!this.count) throw new ReaderError("unsupported_format", "压缩包里没有图片");
    return this;
  }
  size(i: number) {
    return this.sizes.get(i) ?? null;
  }
  async load(i: number) {
    const e = this.entries[i];
    const ext = e.filename.split(".").pop()!.toLowerCase();
    const raw = await e.getData(new this.BlobWriter());
    const blob = new Blob([raw], { type: ext === "png" ? "image/png" : ext === "webp" ? "image/webp" : "image/jpeg" });
    const p = await decode(blob);
    this.sizes.set(i, { w: p.w, h: p.h });
    return p;
  }
  toc() {
    return [];
  }
  destroy() {}
}

/* eslint-disable @typescript-eslint/no-explicit-any */
let pdfjsPromise: Promise<any> | null = null;
function loadPdfjs(): Promise<any> {
  if (!pdfjsPromise) {
    const base = new URL("./pdf/", location.href).href;
    pdfjsPromise = import(/* @vite-ignore */ `${base}pdf.min.mjs`).then((lib) => {
      lib.GlobalWorkerOptions.workerSrc = `${base}pdf.worker.min.mjs`;
      return lib;
    });
    pdfjsPromise.catch(() => (pdfjsPromise = null));
  }
  return pdfjsPromise;
}

/** PDF pages rendered to bitmaps at the screen's width. */
class PdfPages implements PageSource {
  count = 0;
  private doc: any;
  private sizes = new Map<number, { w: number; h: number }>();
  private outline: TocItem[] = [];
  constructor(private url: string, private auth?: { header: string }) {}
  async init() {
    let lib: any;
    try {
      lib = await loadPdfjs();
    } catch (e) {
      throw new ReaderError("pdf_engine", `未能加载 PDF 组件：${(e as Error).message}`);
    }
    const base = new URL("./pdf/", location.href).href;
    try {
      // file: (the app's local copy) is read here, PDF.js cannot fetch it; other URLs stream with range requests
      const src = this.url.startsWith("file:")
        ? { data: new Uint8Array(await (await loadBytes(this.url)).arrayBuffer()) }
        : { url: this.url, httpHeaders: authHeaders(this.auth), withCredentials: new URL(this.url, location.href).origin === location.origin };
      this.doc = await lib.getDocument({
        ...src,
        cMapUrl: `${base}cmaps/`,
        cMapPacked: true,
        standardFontDataUrl: `${base}standard_fonts/`,
        // JBIG2 / JPEG 2000 / ICC decoders (scanned books): without wasmUrl every such page renders blank
        wasmUrl: `${base}wasm/`,
      }).promise;
    } catch (e) {
      throw new ReaderError("download_failed", `未能打开 PDF：${(e as Error).message}`);
    }
    this.count = this.doc.numPages;
    try {
      const outline = (await this.doc.getOutline()) ?? [];
      this.outline = await this.mapOutline(outline, 0);
    } catch (e) {
      console.warn("[reader] pdf outline unreadable", e);
    }
    return this;
  }
  private async mapOutline(items: any[], level: number): Promise<TocItem[]> {
    const out: TocItem[] = [];
    for (const it of items) {
      let page = -1;
      try {
        const dest = typeof it.dest === "string" ? await this.doc.getDestination(it.dest) : it.dest;
        if (dest?.[0]) page = await this.doc.getPageIndex(dest[0]);
      } catch {
        page = -1;
      }
      const node: TocItem = { label: it.title || "（无标题）", href: page >= 0 ? `#page=${page}` : "", level };
      if (it.items?.length) node.children = await this.mapOutline(it.items, level + 1);
      out.push(node);
    }
    return out;
  }
  size(i: number) {
    return this.sizes.get(i) ?? null;
  }
  async load(i: number) {
    const page = await this.doc.getPage(i + 1);
    const base = page.getViewport({ scale: 1 });
    const dpr = Math.min(window.devicePixelRatio || 1, 2.5);
    const target = Math.max(window.innerWidth, window.innerHeight * (base.width / base.height)) * dpr;
    const scale = Math.min(4, Math.max(0.5, target / base.width));
    const vp = page.getViewport({ scale });
    const canvas = document.createElement("canvas");
    canvas.width = Math.ceil(vp.width);
    canvas.height = Math.ceil(vp.height);
    const ctx = canvas.getContext("2d")!;
    ctx.fillStyle = "#fff";
    ctx.fillRect(0, 0, canvas.width, canvas.height);
    await page.render({ canvasContext: ctx, canvas, viewport: vp }).promise;
    const blob: Blob = await new Promise((res, rej) => canvas.toBlob((b) => (b ? res(b) : rej(new Error("toBlob"))), "image/jpeg", 0.92));
    const bitmap = await createImageBitmap(canvas);
    this.sizes.set(i, { w: base.width, h: base.height });
    page.cleanup();
    return { url: URL.createObjectURL(blob), bitmap, w: canvas.width, h: canvas.height };
  }
  toc() {
    return this.outline;
  }
  destroy() {
    this.doc?.destroy?.();
  }
}

export async function openPageSource(book: OpenBook, auth?: { header: string }): Promise<PageSource> {
  if (book.engine === "pdf") {
    if (!book.url) throw new ReaderError("bad_open", "没有 PDF 文件地址");
    return new PdfPages(book.url, auth).init();
  }
  const pl = book.pages;
  if (pl && "count" in pl) return new UrlPages((i) => pl.url.replace("{index}", String(i)), pl.count, auth);
  if (pl && "pages" in pl) {
    const sorted = [...pl.pages].sort((a, b) => a.index - b.index);
    return new UrlPages((i) => sorted[i].url, sorted.length, auth);
  }
  if (book.url) {
    const src = /^(file|blob|data):/.test(book.url) ? await loadBytes(book.url, auth) : await openRemote(book.url, auth, `book.${book.format}`);
    return new ArchivePages(src).init();
  }
  throw new ReaderError("bad_open", "没有页面列表");
}
