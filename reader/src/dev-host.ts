// Stand-in host for `npm run dev` (docs/READER.md §7). Opens sample files from ../data/sample (served at /sample)
// or a local file, answers annotation requests in memory and keeps settings and progress in localStorage.
// `?book=<index>` opens a sample right away, `?url=/sample/…&format=fb2` any file; `window.devHost` exposes the message log for automated tests.
import { DEFAULT_READER_SETTINGS, isReaderMessage, PROTOCOL_VERSION, type HostToReader, type OpenBook, type ReaderSettings, type ReaderToHost } from "@shared/reader-protocol";
import type { Annotation } from "@shared/api-types";

interface Sample {
  label: string;
  book: Omit<OpenBook, "bookId" | "fileId">;
}

const enc = (p: string) => "/sample/" + p.split("/").map(encodeURIComponent).join("/");
const SAMPLES: Sample[] = [
  { label: "Alice（EPUB，英文）", book: { title: "Alice's Adventures in Wonderland", format: "epub", engine: "foliate", url: enc("library-books/Lewis Carroll/Alice's Adventures in Wonderland.epub"), direction: "ltr" } },
  { label: "狂人日记（EPUB，中文）", book: { title: "狂人日记", format: "epub", engine: "foliate", url: enc("library-books/鲁迅/狂人日记.epub"), direction: "ltr" } },
  { label: "李白诗选 第一卷（EPUB）", book: { title: "李白诗选 第一卷", format: "epub", engine: "foliate", url: enc("library-books/李白/李白诗选 第一卷.epub"), direction: "ltr" } },
  { label: "Alice（PDF）", book: { title: "Alice (PDF sample)", format: "pdf", engine: "pdf", url: enc("library-books/Lewis Carroll/Alice (PDF sample).pdf"), direction: "ltr" } },
  { label: "示例漫画 1（CBZ）", book: { title: "示例漫画 第一卷", format: "cbz", engine: "comic", url: enc("library-comics/示例漫画/示例漫画 - 1.cbz"), direction: "ltr", next: { bookId: 9002, title: "示例漫画 第二卷" } } },
  { label: "示例漫画 3（CBZ，从右到左，含跨页）", book: { title: "示例漫画 第三卷", format: "cbz", engine: "comic", url: enc("library-comics/示例漫画/示例漫画 - 3.cbz"), direction: "rtl" } },
  {
    label: "星海漫游 第1话（在线页面）",
    book: { title: "星海漫游 第1话", format: "images", engine: "comic", url: null, direction: "ltr", pages: { pages: [1, 2, 3, 4].map((n, i) => ({ index: i, url: enc(`comics/星海漫游/第1话/00${n}.png`) })) } },
  },
];

const store = {
  get<T>(k: string, d: T): T {
    try {
      return JSON.parse(localStorage.getItem(`devhost.${k}`) ?? "") as T;
    } catch {
      return d;
    }
  },
  set(k: string, v: unknown) {
    localStorage.setItem(`devhost.${k}`, JSON.stringify(v));
  },
};

const log: ReaderToHost[] = [];
const params = new URLSearchParams(location.search);
let current = Number(params.get("book") ?? store.get("book", 0));
let platform: "web" | "ios" = (params.get("platform") as "web" | "ios") ?? "web";
let dark = params.get("dark") === "1";
let notes: Annotation[] = [];
let nextId = 1;

const host = document.getElementById("host")!;
host.style.cssText = "position:fixed;inset:0;display:flex;flex-direction:column";
const bar = document.createElement("div");
bar.style.cssText = "display:flex;gap:8px;align-items:center;padding:6px 10px;font:13px system-ui;background:#222;color:#eee;flex-wrap:wrap";
const sel = document.createElement("select");
SAMPLES.forEach((s, i) => sel.append(new Option(s.label, String(i), false, i === current)));
const file = document.createElement("input");
file.type = "file";
const btn = (label: string, fn: () => void) => {
  const b = document.createElement("button");
  b.textContent = label;
  b.onclick = fn;
  return b;
};
const frame = document.createElement("iframe");
frame.src = "/reader.html";
frame.style.cssText = "border:0;flex:1;width:100%";
bar.append(
  sel,
  file,
  btn("夜间切换", () => {
    dark = !dark;
    post({ type: "appearance", systemDark: dark, safeArea: { top: 0, bottom: 0, left: 0, right: 0 } });
  }),
  btn("下一页", () => post({ type: "turn", dir: "next" })),
  btn("清除数据", () => {
    Object.keys(localStorage).filter((k) => k.startsWith("devhost.")).forEach((k) => localStorage.removeItem(k));
    location.reload();
  }),
);
if (params.get("bare") !== "1") host.append(bar);
host.append(frame);

let localFile: File | null = null;
sel.onchange = () => {
  current = Number(sel.value);
  store.set("book", current);
  localFile = null;
  frame.contentWindow?.location.reload();
};
file.onchange = () => {
  localFile = file.files?.[0] ?? null;
  frame.contentWindow?.location.reload();
};

function post(m: Record<string, unknown>) {
  frame.contentWindow?.postMessage({ v: PROTOCOL_VERSION, ...m } as HostToReader, location.origin);
}

function openBook() {
  let book: OpenBook;
  if (localFile) {
    const ext = localFile.name.split(".").pop()!.toLowerCase();
    const engine = ext === "pdf" ? "pdf" : ext === "cbz" ? "comic" : "foliate";
    book = { bookId: 9999, fileId: 9999, title: localFile.name, format: ext, engine, url: URL.createObjectURL(localFile), direction: "ltr" };
  } else if (params.get("url")) {
    const url = params.get("url")!;
    const format = params.get("format") ?? url.split(".").pop()!.toLowerCase();
    const engine = (params.get("engine") as OpenBook["engine"]) ?? (format === "pdf" ? "pdf" : format === "cbz" ? "comic" : "foliate");
    book = { bookId: 9998, fileId: 9998, title: decodeURIComponent(url.split("/").pop()!), format, engine, url, direction: "ltr" };
  } else {
    const s = SAMPLES[current] ?? SAMPLES[0];
    book = { ...s.book, bookId: 9000 + current, fileId: 9000 + current } as OpenBook;
    if (!s.book.url) book.bookId = null; // online chapter: no progress, no notes
  }
  const key = `book.${book.title}`;
  notes = store.get<Annotation[]>(`${key}.notes`, []);
  nextId = Math.max(1, ...notes.map((n) => n.id + 1));
  const progress = store.get<{ locator: unknown } | null>(`${key}.progress`, null);
  const settings = { ...DEFAULT_READER_SETTINGS, ...store.get<Partial<ReaderSettings>>("settings", {}), ...store.get<Partial<ReaderSettings>>(`${key}.override`, {}) };
  post({
    type: "open",
    book,
    settings,
    override: store.get(`${key}.override`, null),
    annotations: notes,
    locator: progress?.locator,
    device: { platform, safeArea: { top: 0, bottom: 0, left: 0, right: 0 }, systemDark: dark || matchMedia("(prefers-color-scheme: dark)").matches },
  });
  return key;
}

let key = "";
window.addEventListener("message", (e) => {
  if (!isReaderMessage(e.data)) return;
  const m = e.data;
  log.push(m);
  if (m.type !== "relocate") console.info("[host ← reader]", m);
  switch (m.type) {
    case "ready":
      key = openBook();
      break;
    case "relocate":
      store.set(`${key}.progress`, { locator: m.locator });
      break;
    case "settingsChanged":
      if (m.scope === "global") store.set("settings", { ...store.get("settings", {}), ...m.changed });
      else store.set(`${key}.override`, { ...store.get(`${key}.override`, {}), ...m.changed });
      break;
    case "annotationCreate": {
      const now = new Date().toISOString();
      const a: Annotation = { ...m.annotation, id: nextId++, bookId: 1, createdAt: now, updatedAt: now };
      notes.push(a);
      store.set(`${key}.notes`, notes);
      setTimeout(() => post({ type: "annotationSaved", replyTo: m.id, annotation: a }), 120);
      break;
    }
    case "annotationUpdate": {
      notes = notes.map((n) => (n.id === m.annotationId ? { ...n, ...m.patch, updatedAt: new Date().toISOString() } : n));
      store.set(`${key}.notes`, notes);
      const a = notes.find((n) => n.id === m.annotationId);
      if (a) post({ type: "annotationSaved", replyTo: m.id, annotation: a });
      break;
    }
    case "annotationDelete":
      notes = notes.filter((n) => n.id !== m.annotationId);
      store.set(`${key}.notes`, notes);
      break;
    case "closed":
      post({ type: "toast", title: "宿主收到 closed（真实宿主会返回上一页）" });
      break;
    case "openBook":
      post({ type: "toast", title: `宿主收到 openBook ${m.bookId}` });
      break;
  }
});

declare global {
  interface Window {
    devHost: { log: ReaderToHost[]; post: typeof post; samples: Sample[] };
  }
}
window.devHost = { log, post, samples: SAMPLES };
