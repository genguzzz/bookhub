// Reader entry (docs/READER.md): wires the host channel to an engine (text / comic / pdf) and the chrome.
import type { Annotation, AnnotationInput, HighlightColor, Progress } from "@shared/api-types";
import { DEFAULT_READER_SETTINGS, type HostToReader, type Locator, type ReaderSettings, type TapAction } from "@shared/reader-protocol";
import { onHostMessage, send } from "./bridge";
import { comicBackground, ComicEngine } from "./comic";
import type { Engine, EngineContext, EngineEvents, Relocation, SearchHit, SelectionInfo } from "./engine";
import { TextEngine } from "./text";
import { effectiveTheme, THEMES } from "./themes";
import { Chrome, type ReaderApi } from "./ui";
import { comicTap } from "./ui/comic";

const VERSION = "0.2.0";
const LAST_THEME = "bookhub.reader.lastTheme";
const LAST_BG = "bookhub.reader.lastBg"; // read by reader.html's boot script before the first paint

/** Dark before the host says: the web app's day/night choice (same origin), else the system's. */
function bootDark(): boolean {
  try {
    const pref = localStorage.getItem("bookhub.theme");
    if (pref === "dark" || pref === "light") return pref === "dark";
  } catch {
    /* no storage */
  }
  return matchMedia("(prefers-color-scheme: dark)").matches;
}
type OpenMsg = Extract<HostToReader, { type: "open" }>;

class Reader implements ReaderApi {
  private chrome: Chrome;
  private open: OpenMsg | null = null;
  private engine: Engine | null = null;
  private s: ReaderSettings = DEFAULT_READER_SETTINGS;
  private systemDark = bootDark(); // until the host's `open` says what it uses
  private platformName: "web" | "ios" = "web";
  private sentBg = ""; // the last `theme` told to the host
  private notes: Annotation[] = [];
  private rel: Relocation | null = null;
  private sentFinished = false;
  private openedAt: string | null = null;
  private moved = false;
  private relTimer: ReturnType<typeof setTimeout> | undefined;
  private pendingRel: Relocation | null = null;
  private pending = new Map<string, { tempId: number; timer: ReturnType<typeof setTimeout> }>();
  private seq = 0;
  private bookTitle = "";
  private wakeLock: WakeLockSentinel | null = null;
  private opening = 0;
  private openAt = 0;
  private loadedInfo: Parameters<EngineEvents["loaded"]>[0] | null = null;
  private applyTimer: ReturnType<typeof setTimeout> | undefined;
  bookScope = false;

  constructor(mount: HTMLElement) {
    this.chrome = new Chrome(this, mount);
    this.chrome.onMenu = (visible) => send({ type: "menu", visible });
    // the loading screen in the theme the last book was read in, not a default that flips once the book opens
    const last = localStorage.getItem(LAST_THEME) as ReaderSettings["theme"] | null;
    if (last && last in THEMES) this.s = { ...this.s, followSystem: false, theme: last };
    this.applyAppearance();
    this.chrome.showLoading("正在等待书籍…");
    onHostMessage((m) => this.handle(m));
    window.addEventListener("keydown", (e) => this.onKey(e));
    document.addEventListener("visibilitychange", () => {
      if (document.visibilityState === "visible") this.updateWakeLock();
      else this.flushProgress();
    });
    window.addEventListener("pagehide", () => this.flushProgress());
  }

  // ---------- host messages ----------
  private handle(m: HostToReader) {
    switch (m.type) {
      case "open":
        this.start(m, m.locator);
        break;
      case "settings":
        this.s = withDefaults(m.settings);
        this.applySettings();
        this.chrome.refreshSettings();
        break;
      case "goto":
        this.goto(m.target);
        break;
      case "turn":
        if (m.dir === "next") this.turnNext();
        else this.engine?.turn(false, true);
        break;
      case "search":
        this.chrome.openSearch(m.query);
        break;
      case "annotations":
        this.notes = m.annotations;
        this.engine?.setAnnotations(this.notes);
        this.refreshBookmark();
        break;
      case "annotationSaved": {
        const p = this.pending.get(m.replyTo);
        if (p) {
          clearTimeout(p.timer);
          this.pending.delete(m.replyTo);
          this.notes = this.notes.filter((a) => a.id !== p.tempId && a.id !== m.annotation.id).concat(m.annotation);
        } else {
          this.notes = this.notes.map((a) => (a.id === m.annotation.id ? m.annotation : a));
        }
        this.engine?.setAnnotations(this.notes);
        this.refreshBookmark();
        break;
      }
      case "progressRemote":
        this.offerJump(m.progress);
        break;
      case "appearance":
        this.systemDark = m.systemDark;
        this.chrome.setSafeArea(m.safeArea);
        this.applySettings();
        this.engine?.resize?.();
        break;
      case "toast":
        this.chrome.toast(m.title, m.body, m.error);
        break;
      case "close":
        this.close();
        break;
      default:
        console.info("[reader] unknown host message", m);
    }
  }

  private async start(m: OpenMsg, locator?: Locator) {
    const my = ++this.opening;
    this.openAt = performance.now();
    this.loadedInfo = null;
    this.engine?.destroy();
    this.engine = null;
    this.open = m;
    this.s = withDefaults(m.settings);
    if ((m.settings?.layout ?? 1) < 3) {
      // save the migrated settings once (withDefaults), so the host's copy and other devices agree
      const { layout, marginX, marginY, publisherStyles } = this.s;
      send({ type: "settingsChanged", settings: this.s, scope: "global", changed: { layout, marginX, marginY, publisherStyles } });
    }
    this.bookScope = !!m.override && Object.keys(m.override).some((k) => k !== "comic");
    this.systemDark = m.device.systemDark;
    this.platformName = m.device.platform;
    this.notes = m.annotations ?? [];
    this.rel = null;
    this.sentFinished = false;
    this.openedAt = null;
    this.moved = false;
    this.bookTitle = m.book.title;
    this.chrome.setTitle(m.book.title);
    this.chrome.setSafeArea(m.device.safeArea);
    this.chrome.setEnd();
    this.applyAppearance();
    this.chrome.showLoading(`正在打开《${m.book.title}》…`);

    // If another device is ahead, open where this device was and offer the jump.
    const server = m.serverProgress;
    let start = locator;
    if (!start && server) start = server.locator;

    const ctx: EngineContext = {
      book: m.book,
      auth: m.auth,
      settings: this.s,
      colors: this.colors(),
      pageEl: this.chrome.page,
      fx: this.chrome.fx,
      events: this.events(),
    };
    try {
      const engine: Engine = m.book.engine === "foliate" ? new TextEngine(ctx) : new ComicEngine(ctx);
      this.engine = engine;
      this.chrome.setKind(engine.kind);
      await engine.open(start);
      if (my !== this.opening) return;
      engine.setAnnotations(this.notes);
      this.chrome.hideLoading();
      this.applySettings();
      this.firstPage(engine, my);
      if (server && start && Math.abs(server.locator.fraction - start.fraction) > 0.005 && server.locator !== start) this.offerJump(server);
      this.updateWakeLock();
      if (this.platformName === "ios") send({ type: "brightness", value: this.s.brightness });
    } catch (e) {
      if (my !== this.opening) return;
      const msg = (e as Error).message || String(e);
      const code = (e as { code?: string }).code ?? "open_failed";
      console.error("[reader] open failed", e);
      this.chrome.showError(msg);
      send({ type: "error", code, message: msg });
    }
  }

  private events(): EngineEvents {
    return {
      relocate: (r) => this.onRelocate(r),
      loaded: (info) => {
        if (info.title && this.open?.book.engine === "foliate") this.chrome.setTitle(info.title);
        this.loadedInfo = info; // sent with the timing once the first page is painted
      },
      tap: (zone) => this.onTap(zone),
      selection: (sel) => (sel ? this.chrome.showSelection(sel) : this.chrome.selectionCleared()),
      annotationTap: (id, rect) => {
        const a = this.notes.find((x) => x.id === id);
        if (a) this.chrome.showAnnotation(a, rect);
      },
      link: (url) => send({ type: "link", url }),
      error: (code, message) => {
        this.chrome.toast("出错了", message, true);
        send({ type: "error", code, message });
      },
      cover: (dataUrl) => send({ type: "cover", dataUrl }),
      interacted: () => this.chrome.toggleMenu(false),
    };
  }

  // ---------- settings ----------
  private colors(): EngineContext["colors"] {
    const t = THEMES[effectiveTheme(this.s, this.systemDark)];
    return { bg: t.bg, fg: t.fg, link: t.link, paper: t.paper, dark: t.dark };
  }

  private applyAppearance() {
    const id = effectiveTheme(this.s, this.systemDark);
    const t = THEMES[id];
    // comics and PDFs are images: the page around them (and what the host paints around the reader) is black or
    // white, never a text theme's colour; the chrome keeps the theme
    const bg = this.open && this.open.book.engine !== "foliate" ? comicBackground(this.s.comic.background, t.dark) : t.bg;
    this.chrome.applyTheme(bg === t.bg ? t : { ...t, bg }, this.s, this.platformName);
    if (this.sentBg !== bg) {
      this.sentBg = bg;
      send({ type: "theme", bg, dark: bg === "#000000" || t.dark });
    }
    if (this.open) {
      try {
        localStorage.setItem(LAST_THEME, id);
        localStorage.setItem(LAST_BG, bg);
      } catch {
        /* storage unavailable: the next loading screen uses the default */
      }
    }
  }

  private applySettings() {
    clearTimeout(this.applyTimer);
    this.applyAppearance();
    this.engine?.applySettings(this.s, this.colors());
  }

  /** A change from the settings sheet: the sheet and the bars update now; the book (a relayout can take a while)
   * after the next paint, once for a burst of changes (a slider drag). */
  /** A change from the settings sheet: chrome and theme colours at once (no layout), the rest once the taps pause,
   * so stepping the line height five times lays the book out once. */
  private applySettingsSoon() {
    this.applyAppearance();
    this.engine?.setColors?.(this.colors());
    clearTimeout(this.applyTimer);
    this.applyTimer = setTimeout(() => this.engine?.applySettings(this.s, this.colors()), 160);
  }
  /** After the first page has painted: mark it, log where the time went and send `loaded`. */
  private firstPage(engine: Engine, my: number) {
    requestAnimationFrame(() =>
      requestAnimationFrame(() => {
        if (my !== this.opening) return;
        const firstPageMs = Math.round(performance.now() - this.openAt);
        performance.mark("bh:first-page");
        const timing = { ...engine.timing, firstPageMs };
        console.info(`[reader] first page in ${firstPageMs} ms`, timing);
        const info = this.loadedInfo;
        if (info) send({ type: "loaded", toc: info.toc, meta: { title: info.title, authors: info.authors, language: info.language }, pageCount: info.pageCount, timing });
      }),
    );
  }

  settings() {
    return this.s;
  }

  setSettings(next: ReaderSettings, comicAuto = false) {
    const prev = this.s;
    const changed: Partial<ReaderSettings> = {};
    for (const k of Object.keys(next) as (keyof ReaderSettings)[]) {
      if (JSON.stringify(prev[k]) !== JSON.stringify(next[k])) (changed as Record<string, unknown>)[k] = next[k];
    }
    if (!Object.keys(changed).length) return;
    this.s = next;
    this.applySettingsSoon();
    if ("keepAwake" in changed) this.updateWakeLock();
    if ("brightness" in changed && this.platformName === "ios") send({ type: "brightness", value: next.brightness });
    send({ type: "settingsChanged", settings: next, scope: comicAuto || this.bookScope ? "book" : "global", changed });
  }

  // ---------- progress ----------
  private onRelocate(r: Relocation) {
    this.rel = r;
    this.chrome.relocate(r, this.isBookmarked());
    // Opening a book is not reading it: progress (and "finished") is reported only once the position moves away
    // from where the book opened, so an unread book stays "unread" at 0 % and a short one is not marked finished.
    const key = r.locator.type === "cfi" ? r.locator.cfi : `p${r.locator.page}`;
    if (this.openedAt === null) this.openedAt = key;
    if (!this.moved && key === this.openedAt) return;
    this.moved = true;
    this.pendingRel = r;
    clearTimeout(this.relTimer);
    this.relTimer = setTimeout(() => this.flushProgress(), 300);
    if (r.atEnd) this.markFinished();
  }

  /** The reader reached the end: by turning onto the last page, or by turning forward on it (a book that fits on
   * the first screen). */
  private markFinished() {
    if (this.sentFinished || this.open?.book.bookId == null || !this.rel) return;
    this.sentFinished = true;
    this.moved = true;
    this.pendingRel = this.rel;
    this.flushProgress();
    send({ type: "finished" });
  }

  private flushProgress() {
    clearTimeout(this.relTimer);
    const r = this.pendingRel;
    if (!r) return;
    this.pendingRel = null;
    send({ type: "relocate", locator: r.locator, percentage: r.percentage, chapter: r.chapter, page: r.page });
  }

  private offerJump(p: Progress) {
    if (this.rel && Math.abs(this.rel.percentage - p.percentage) < 0.005) return;
    const where = p.device ? `「${p.device}」` : "另一台设备";
    this.chrome.prompt(`已在${where}读到 ${(p.percentage * 100).toFixed(1)}%，要跳转过去吗？`, [
      { label: "留在这里", run: () => {} },
      { label: "跳转", primary: true, run: () => this.goto(p.locator) },
    ]);
  }

  // ---------- input ----------
  private onTap(zone: number) {
    if (this.chrome.layerOpen) {
      this.chrome.dismiss();
      return;
    }
    if (this.chrome.menuVisible) {
      this.chrome.toggleMenu(false);
      return;
    }
    let action: TapAction;
    if (this.engine?.kind === "comic") action = comicTap(this.s.comic, zone); // comic layouts (ui/comic.ts)
    else {
      const z = this.textRtl() ? zone - (zone % 3) + (2 - (zone % 3)) : zone;
      action = this.s.tapZones[z] ?? "menu";
    }
    if (action === "menu") this.chrome.toggleMenu(true);
    else if (action === "next") this.turnNext();
    else if (action === "prev") this.engine?.turn(false, true);
  }

  private turnNext() {
    if (this.rel?.atEnd) this.markFinished();
    this.engine?.turn(true, true);
  }

  private textRtl() {
    return this.open?.book.direction === "rtl";
  }

  private onKey(e: KeyboardEvent) {
    const t = e.target as HTMLElement | null;
    if (t && (t.tagName === "INPUT" || t.tagName === "TEXTAREA")) return;
    if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === "f") {
      e.preventDefault();
      this.chrome.openSearch();
      return;
    }
    if (e.key === "Escape") {
      if (!this.chrome.dismiss()) this.chrome.toggleMenu(true);
      return;
    }
    if (this.chrome.layerOpen || !this.engine) return;
    // comics follow the Comics → Direction setting; text books and PDFs follow the book's own direction
    const rtl = this.engine.kind === "comic" && this.open?.book.engine !== "pdf" ? this.s.comic.direction === "rtl" : this.textRtl();
    let dir = 0;
    switch (e.key) {
      case "ArrowRight":
        dir = rtl ? -1 : 1;
        break;
      case "ArrowLeft":
        dir = rtl ? 1 : -1;
        break;
      case "PageDown":
      case "ArrowDown":
        dir = 1;
        break;
      case " ":
        dir = e.shiftKey ? -1 : 1;
        break;
      case "PageUp":
      case "ArrowUp":
        dir = -1;
        break;
      case "Enter":
        this.chrome.toggleMenu();
        return;
    }
    if (!dir) return;
    e.preventDefault();
    if (this.chrome.menuVisible) this.chrome.toggleMenu(false);
    if (dir > 0 && this.rel?.atEnd) this.markFinished();
    this.engine.turn(dir > 0, !e.repeat);
  }

  // ---------- ReaderApi ----------
  kind() {
    return this.engine?.kind ?? null;
  }
  platform() {
    return this.platformName;
  }
  title() {
    return this.bookTitle;
  }
  toc() {
    return this.engine?.toc() ?? [];
  }
  currentHref() {
    return this.engine?.currentHref() ?? null;
  }
  latin() {
    return this.engine?.latin?.() ?? false;
  }
  annotations() {
    return this.notes;
  }
  canAnnotate() {
    return this.open?.book.bookId != null && this.open?.book.fileId != null;
  }
  chapterAt(f: number) {
    return this.engine?.chapterAt(f) ?? null;
  }
  goto(target: Locator | { href: string } | { fraction: number }) {
    this.engine?.goto(target).catch((e) => this.chrome.toast("未能跳转", (e as Error).message, true));
  }
  stepChapter(dir: 1 | -1) {
    const flat: { href: string }[] = [];
    const walk = (items: ReturnType<Reader["toc"]>) => items.forEach((t) => (flat.push(t), t.children && walk(t.children)));
    walk(this.toc());
    if (!flat.length) return;
    const cur = this.currentHref();
    const strip = (x: string) => x.split("#")[0];
    let i = cur ? flat.findIndex((t) => t.href === cur) : -1;
    if (i < 0 && cur) i = flat.findIndex((t) => strip(t.href) === strip(cur));
    const j = i + dir;
    if (j < 0) return this.chrome.toast("已经是第一章");
    if (j >= flat.length) return this.chrome.toast("已经是最后一章");
    if (flat[j].href) this.goto({ href: flat[j].href });
  }
  close() {
    this.flushProgress();
    this.chrome.dismiss();
    send({ type: "closed" });
  }
  reopen() {
    if (!this.open) return;
    this.flushProgress();
    this.start(this.open, this.rel?.locator ?? this.open.locator);
  }
  next() {
    return this.open?.book.next ?? null;
  }
  openNext() {
    const n = this.next();
    if (n) send({ type: "openBook", bookId: n.bookId });
  }
  thumbnail(i: number) {
    return this.engine?.thumbnail?.(i) ?? null;
  }
  haptic(style: "light" | "selection" | "success") {
    send({ type: "haptic", style });
  }
  search(q: string, onHit: (h: SearchHit) => void, signal: AbortSignal) {
    return this.engine?.search?.(q, onHit, signal) ?? Promise.resolve();
  }
  clearSearch() {
    this.engine?.clearSearch?.();
  }
  clearSelection() {
    this.engine?.clearSelection?.();
  }

  // ---------- annotations ----------
  private isBookmarked() {
    return !!this.engine && this.engine.bookmarksHere(this.notes).length > 0;
  }

  private refreshBookmark() {
    if (this.rel) this.chrome.relocate(this.rel, this.isBookmarked());
  }

  private addPending(input: AnnotationInput) {
    const tempId = -++this.seq;
    const now = new Date().toISOString();
    const temp: Annotation = { ...input, id: tempId, bookId: this.open!.book.bookId!, createdAt: now, updatedAt: now };
    this.notes = [...this.notes, temp];
    const reqId = `c${Date.now().toString(36)}${this.seq}`;
    const timer = setTimeout(() => {
      this.pending.delete(reqId);
      this.notes = this.notes.filter((a) => a.id !== tempId);
      this.engine?.setAnnotations(this.notes);
      this.refreshBookmark();
      this.chrome.toast("未能保存", "书库没有回应，请稍后再试", true);
    }, 15000);
    this.pending.set(reqId, { tempId, timer });
    this.engine?.setAnnotations(this.notes);
    this.refreshBookmark();
    send({ type: "annotationCreate", id: reqId, annotation: input });
  }

  toggleBookmark() {
    if (!this.canAnnotate()) return this.chrome.toast("在线阅读的章节不保存书签");
    if (!this.engine || !this.rel) return;
    const here = this.engine.bookmarksHere(this.notes);
    if (here.length) {
      for (const b of here) this.deleteAnnotation(b.id, true);
      this.chrome.toast("已删除书签");
      return;
    }
    this.addPending({
      fileId: this.open!.book.fileId!,
      kind: "bookmark",
      locator: this.rel.locator,
      text: this.rel.excerpt,
      note: null,
      color: null,
      style: null,
      chapter: this.rel.chapter,
    });
    this.chrome.toast("已添加书签");
    this.haptic("success");
  }

  createAnnotation(sel: SelectionInfo, kind: "highlight" | "note", color: HighlightColor, style: Annotation["style"], note: string | null) {
    if (!this.canAnnotate()) return;
    this.addPending({
      fileId: this.open!.book.fileId!,
      kind: note ? "note" : kind,
      locator: { type: "cfi", cfi: sel.cfi, fraction: sel.fraction },
      text: sel.text,
      note,
      color,
      style,
      chapter: sel.chapter,
    });
    this.haptic("success");
  }

  updateAnnotation(id: number, patch: Partial<Pick<Annotation, "note" | "color" | "style">>) {
    if (id < 0) return this.chrome.toast("正在保存，请稍后再试");
    this.notes = this.notes.map((a) => (a.id === id ? { ...a, ...patch, kind: a.kind === "bookmark" ? a.kind : patch.note ? "note" : a.kind } : a));
    this.engine?.setAnnotations(this.notes);
    send({ type: "annotationUpdate", id: `u${Date.now().toString(36)}${++this.seq}`, annotationId: id, patch });
  }

  deleteAnnotation(id: number, quiet = false) {
    if (id < 0) return this.chrome.toast("正在保存，请稍后再试");
    this.notes = this.notes.filter((a) => a.id !== id);
    this.engine?.setAnnotations(this.notes);
    this.refreshBookmark();
    send({ type: "annotationDelete", annotationId: id });
    if (!quiet) this.chrome.toast("已删除");
  }

  // ---------- keep awake ----------
  private async updateWakeLock() {
    const want = this.s.keepAwake && !!this.engine;
    if (this.platformName === "ios") {
      send({ type: "keepAwake", on: want });
      return;
    }
    if (!("wakeLock" in navigator)) return;
    try {
      if (want && !this.wakeLock && document.visibilityState === "visible") {
        this.wakeLock = await navigator.wakeLock.request("screen");
        this.wakeLock.addEventListener("release", () => (this.wakeLock = null));
      } else if (!want && this.wakeLock) {
        await this.wakeLock.release();
        this.wakeLock = null;
      }
    } catch (e) {
      console.info("[reader] wake lock unavailable:", (e as Error).message);
    }
  }
}

/** Settings saved by an older reader may miss newer keys, and are migrated once:
 * - layout 1 margins (measured from the full safe area, defaults 24/32) → layout 2: the old defaults become the new
 *   ones, chosen values stay;
 * - layout 2 → 3: the book's own styles are kept by default ("keep the book's style" on; before, the reader overrode them). */
function withDefaults(s: Partial<ReaderSettings> | undefined): ReaderSettings {
  const d = DEFAULT_READER_SETTINGS;
  const layout = s?.layout ?? 1;
  return {
    ...d,
    ...s,
    ...(layout < 2 ? { marginX: s?.marginX === undefined || s.marginX === 24 ? d.marginX : s.marginX, marginY: s?.marginY === undefined || s.marginY === 32 ? d.marginY : s.marginY } : {}),
    ...(layout < 3 ? { layout: 3, publisherStyles: true } : {}),
    footer: { ...d.footer, ...s?.footer },
    comic: { ...d.comic, ...s?.comic, background: s?.comic?.background === "black" || s?.comic?.background === "white" ? s.comic.background : "auto" },
    tapZones: s?.tapZones?.length === 9 ? s.tapZones : d.tapZones,
  };
}

new Reader(document.getElementById("reader")!);
send({ type: "ready", version: VERSION });
