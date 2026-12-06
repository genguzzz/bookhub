// Text engine (docs/READER.md §1, §5): the vendored foliate-js view for EPUB / MOBI / AZW3 / FB2 / FBZ /
// fixed-layout EPUB / TXT (served as EPUB). Themes and typography go through renderer.setStyles; page turns are
// ours (the paginator runs with `no-swipe` and no animation): live DOM layers for curl / slide / cover — a second
// book view (the "ghost", created after the first page is on screen) stays on the current page and covers the
// page while it changes underneath (turn/layerTurn.ts).
import type { Annotation } from "@shared/api-types";
import type { Locator, ReaderSettings, TocItem } from "@shared/reader-protocol";
import { makeBook } from "foliate/view.js";
import { Overlayer } from "foliate/overlayer.js";
import * as CFI from "foliate/epubcfi.js";
import { openRemote, RemoteFile } from "../remote";
import { loadBytes, ReaderError, type Engine, type EngineContext, type OpenTiming, type Relocation, type SearchHit } from "../engine";
import { HIGHLIGHT_COLORS, FONT_STACKS, LATIN_STACKS } from "../themes";
import { inCorner, TurnController, topPoint, type Drag } from "../turn/controller";
import { LayerTurn } from "../turn/layerTurn";
import { COMMIT_DISTANCE, FLING_VELOCITY } from "../turn/motion";
import type { Point } from "../turn/types";

/* eslint-disable @typescript-eslint/no-explicit-any */
type FoliateView = any;

interface FlatToc {
  label: string;
  href: string;
  level: number;
  index: number; // section index, -1 when unresolved
}

const EDGE = 0.16; // mouse drags start a turn only from the outer page edges and off the text; elsewhere they select
const animatedMode = (m: ReaderSettings["turnMode"]) => m === "curl" || m === "slide" || m === "cover";

export class TextEngine implements Engine {
  readonly kind = "text" as const;
  private view: FoliateView = null;
  private host: HTMLElement;
  private controller: TurnController;
  private flatToc: FlatToc[] = [];
  private tocTree: TocItem[] = [];
  private notes = new Map<string, Annotation>(); // cfi → annotation (highlights and notes)
  private docs = new Set<Document>();
  /** Every loaded section of both views (the page and the ghost), for theme repaints. */
  private sections = new Set<Document>();
  private turning = false;
  private lastAnnotationTap = 0;
  private wheelAt = 0;
  private lastTapAt = 0;
  private tapTimer: ReturnType<typeof setTimeout> | undefined;
  private last: { index: number; range: Range | null; cfi: string; fraction: number; href: string | null } | null = null;
  private fbook: any = null;
  /** The book's declared language (OPF dc:language), lower case; documents without lang= get it. */
  private bookLang = "";
  // second view for animated turns (the ghost layer), kept on the page the reader shows
  private ghost: HTMLElement | null = null;
  private mirror: FoliateView = null;
  private mirrorOpen: Promise<void> | null = null;
  private mirrorSync: Promise<void> = Promise.resolve();
  private mirrorNotes = new Set<string>();
  private mirrorFailed = false;
  /** The animated turn on screen, hurried when the page is touched again. */
  private active: LayerTurn | null = null;
  /** What each renderer was last laid out with: settings that do not change the layout (turn mode between the
   * animated modes, brightness, footer items) must not re-render the book. */
  private laidOut = new WeakMap<object, string>();
  timing: OpenTiming | null = null;

  constructor(private ctx: EngineContext) {
    this.host = ctx.pageEl.querySelector(".book") as HTMLElement;
    this.controller = new TurnController({
      canDrag: (type, p, target) => this.canDrag(type, p, target),
      beginDrag: (forward, grab) => this.beginDrag(forward, grab),
      tap: (p, target, type) => this.onTap(p, target, type),
      rtl: () => this.rtl(),
      selecting: () => this.hasSelection(),
      cornerGrab: (p) => this.ctx.settings.turnMode === "curl" && inCorner(this.ctx.pageEl.getBoundingClientRect(), p),
      hurry: () => this.active?.hurry(),
    });
    this.controller.attach(this.host);
    this.host.addEventListener("wheel", this.onWheel, { passive: false });
  }

  // ---------- open ----------
  async open(locator?: Locator) {
    const { book } = this.ctx;
    if (!book.url) throw new ReaderError("bad_open", "没有书籍文件地址");
    const t0 = performance.now();
    const ext = book.format === "txt" ? "epub" : book.format.toLowerCase();
    const name = `book.${ext}`;
    // the phone's copy is read whole; a server file in ranges, so a large book opens before it has downloaded
    const src = /^(file|blob|data):/.test(book.url) ? await loadBytes(book.url, this.ctx.auth) : await openRemote(book.url, this.ctx.auth, name);
    const t1 = performance.now();
    const file = src instanceof RemoteFile ? src : new File([src], name, { type: src.type });
    const blob = { size: src.size };
    let fbook: any;
    try {
      fbook = await makeBook(file);
    } catch (e) {
      console.error("[reader] open failed", e);
      throw new ReaderError("unsupported_format", `无法打开这本书：${(e as Error).message || "格式不受支持"}`);
    }
    // Every section starts on a new spread (like a printed book): in the two-page layout a chapter never shares
    // a spread with the tail of the one before, so a TOC jump shows the chapter's first page on the left and the
    // footer, progress and bookmarks name that chapter. Spine page-spread properties from the book win.
    const lang0 = fbook.metadata?.language;
    this.bookLang = String((Array.isArray(lang0) ? lang0[0] : lang0) ?? "").toLowerCase();
    if (fbook.rendition?.layout !== "pre-paginated")
      for (const sec of fbook.sections ?? []) if (!sec.pageSpread) sec.pageSpread = fbook.dir === "rtl" ? "right" : "left";
    this.fbook = fbook;
    const t2 = performance.now();
    const view: FoliateView = document.createElement("foliate-view");
    view.style.cssText = "display:block;width:100%;height:100%";
    this.host.append(view);
    this.view = view;
    view.addEventListener("load", (e: CustomEvent) => this.onLoad(e.detail));
    view.addEventListener("relocate", (e: CustomEvent) => this.onRelocate(e.detail));
    view.addEventListener("draw-annotation", (e: CustomEvent) => this.onDraw(e.detail));
    view.addEventListener("show-annotation", (e: CustomEvent) => this.onShowAnnotation(e.detail));
    view.addEventListener("external-link", (e: CustomEvent) => {
      e.preventDefault();
      this.ctx.events.link(e.detail.href);
    });
    await view.open(fbook);
    this.configure(view.renderer);
    this.applySettings(this.ctx.settings, this.ctx.colors);

    let last: string | null = null;
    if (locator?.type === "cfi" && locator.cfi) {
      try {
        if (view.resolveNavigation(locator.cfi)) last = locator.cfi;
      } catch (e) {
        console.warn("[reader] saved position not found in this file, opening by fraction", e);
      }
    }
    await view.init({ lastLocation: last, showTextStart: !locator });
    if (!last && locator && locator.fraction > 0) await view.goToFraction(locator.fraction);
    const t3 = performance.now();
    this.timing = { firstPageMs: 0, fetchMs: Math.round(t1 - t0), parseMs: Math.round(t2 - t1), layoutMs: Math.round(t3 - t2), bytes: blob.size,
      ...(src instanceof RemoteFile ? { rangeRequests: src.requests, rangeBytes: src.bytes } : {}) };
    // the TOC (each entry resolved to its section) is needed for the footer and the TOC sheet, not for the page
    this.buildToc(fbook.toc ?? []);
    // the ghost view for animated turns comes after the first page is on screen
    idle(() => this.view === view && animatedMode(this.ctx.settings.turnMode) && this.ensureMirror());

    const md = fbook.metadata ?? {};
    this.ctx.events.loaded({
      toc: this.tocTree,
      title: text(md.title) || book.title,
      authors: people(md.author),
      language: Array.isArray(md.language) ? md.language[0] ?? null : md.language ?? null,
    });
  }

  private buildToc(toc: any[]) {
    const flat: FlatToc[] = [];
    const walk = (items: any[], level: number): TocItem[] =>
      items.map((it) => {
        let index = -1;
        try {
          index = this.view.resolveNavigation(it.href)?.index ?? -1;
        } catch {
          index = -1;
        }
        const node: TocItem = { label: (it.label ?? "").trim() || "（无标题）", href: it.href, level };
        flat.push({ label: node.label, href: it.href, level, index });
        if (it.subitems?.length) node.children = walk(it.subitems, level + 1);
        return node;
      });
    this.tocTree = walk(toc, 0);
    this.flatToc = flat;
  }

  /** Renderer attributes both views share: we drive turns, so no swipe and no built-in animation. */
  private configure(r: any) {
    r.setAttribute("no-swipe", "");
    r.setAttribute("data-native-paper-commit", "");
    r.removeAttribute("animated");
  }

  // ---------- settings ----------
  applySettings(s: ReaderSettings, colors: EngineContext["colors"]) {
    this.ctx.settings = s;
    this.setColors(colors);
    const r = this.view?.renderer;
    if (!r) return;
    this.layout(r, s, colors);
    for (const doc of this.docs) this.prepareDoc(doc);
    if (animatedMode(s.turnMode)) {
      if (this.mirror) {
        this.layout(this.mirror.renderer, s, colors);
        this.syncMirror();
      } else if (this.last) idle(() => this.view && animatedMode(this.ctx.settings.turnMode) && this.ensureMirror());
    } else this.dropMirror();
  }

  private layout(r: any, s: ReaderSettings, colors: EngineContext["colors"]) {
    const scrolled = s.turnMode === "scroll";
    const footer = s.footer.page || s.footer.progress || s.footer.clock || s.footer.chapter;
    const w = this.host.clientWidth || window.innerWidth;
    const css = bookCss(s, colors);
    const key = [scrolled, footer, s.marginX, s.marginY, w, css].join("\u0000");
    if (this.laidOut.get(r) === key) return;
    this.laidOut.set(r, key);
    if (r.getAttribute("flow") !== (scrolled ? "scrolled" : "paginated")) r.setAttribute("flow", scrolled ? "scrolled" : "paginated");
    // marginY is the gap between the text and the page edge (ui/style.css --inset-*: the safe area less what a
    // hidden status bar / home indicator leaves free); the footer gets its own band below the text
    r.setAttribute("margin-top", `${s.marginY}px`);
    r.setAttribute("margin-bottom", `${s.marginY + (footer ? FOOTER_BAND : 0)}px`);
    r.setAttribute("margin-left", `${s.marginX}px`);
    r.setAttribute("margin-right", `${s.marginX}px`);
    // the gap is a percentage of the view width; pick one that comes out at whole pixels, so columns and pages
    // start on whole pixels
    const gapPx = Math.round((Math.max(2, Math.min(10, (s.marginX / Math.max(320, w)) * 200)) / 100) * w);
    r.setAttribute("gap", `${((gapPx / w) * 100).toFixed(4)}%`);
    r.setAttribute("max-inline-size", "760px");
    r.setAttribute("max-column-count", w > 1000 && !scrolled ? "2" : "1");
    r.setStyles?.(css);
  }

  // ---------- ghost view (animated turns) ----------
  /** Creates the second view: same book object (sections are reference-counted), same layout, no input. */
  private ensureMirror(): Promise<void> {
    if (this.mirrorOpen) return this.mirrorOpen;
    if (this.mirrorFailed || !this.fbook) return Promise.resolve();
    const ghost = document.createElement("div");
    ghost.className = "page ghost";
    ghost.setAttribute("aria-hidden", "true");
    const box = document.createElement("div");
    box.className = "book";
    ghost.append(box);
    this.ctx.pageEl.before(ghost);
    const mirror: FoliateView = document.createElement("foliate-view");
    mirror.style.cssText = "display:block;width:100%;height:100%";
    box.append(mirror);
    this.ghost = ghost;
    this.mirror = mirror;
    mirror.addEventListener("draw-annotation", (e: CustomEvent) => this.onDraw(e.detail));
    mirror.addEventListener("load", (e: CustomEvent) => this.markScript(e.detail.doc)); // same layout as the page (markScript)
    const t0 = performance.now();
    this.mirrorOpen = (async () => {
      await mirror.open(this.fbook);
      if (this.mirror !== mirror) return;
      this.configure(mirror.renderer);
      mirror.renderer.setAttribute("no-preload", "");
      this.layout(mirror.renderer, this.ctx.settings, this.ctx.colors);
      this.syncMirror();
      await this.mirrorSync;
      for (const cfi of this.notes.keys()) this.mirrorAnnotate(cfi, false);
      console.info(`[reader] turn layer ready in ${Math.round(performance.now() - t0)} ms`);
    })().catch((e) => {
      console.error("[reader] turn layer failed", e);
      this.dropMirror();
      this.mirrorFailed = true;
      this.ctx.events.error("turn_layer", `未能准备翻页动画，本次阅读不带动画翻页：${(e as Error).message}`);
    });
    return this.mirrorOpen ?? Promise.resolve();
  }

  private dropMirror() {
    if (!this.mirror) return;
    try {
      this.mirror.close();
    } catch {
      /* already closed */
    }
    this.ghost?.remove();
    this.ghost = null;
    this.mirror = null;
    this.mirrorOpen = null;
    this.mirrorNotes.clear();
  }

  /** Moves the ghost view to the page on screen (queued; a turn waits for it). */
  private syncMirror() {
    if (!this.mirror) return;
    this.mirrorSync = this.mirrorSync.then(() => this.doSync()).catch((e) => console.warn("[reader] turn layer sync failed", e));
  }

  private async doSync() {
    const m = this.mirror?.renderer;
    const r = this.view?.renderer;
    if (!m || !r || !this.last) return;
    const key: string | null = r.getPageTurnKey?.(0) ?? null;
    if (key && m.getPageTurnKey?.(0) === key) return;
    const nav = this.view.resolveNavigation(this.last.cfi);
    if (nav) await m.goTo(nav);
    // the page holding the start of the range can differ by one around blank lead pages: correct by page key
    const mk: string | null = m.getPageTurnKey?.(0) ?? null;
    if (key && mk && key !== mk) {
      const [i, p] = key.split(":").map(Number);
      const [mi, mp] = mk.split(":").map(Number);
      if (i === mi) m.containerPosition = m.containerPosition + (p - mp) * m.size * (this.rtl() ? -1 : 1);
      else console.warn("[reader] turn layer shows another section", key, mk);
    }
  }

  /** The ghost view shows the page on screen. Waits for it to open and sync (normally done long before). */
  private async mirrorReady(): Promise<boolean> {
    if (!this.mirror) await this.ensureMirror();
    await this.mirrorOpen;
    await this.mirrorSync;
    return !!this.mirror && !!this.ghost;
  }

  private mirrorAnnotate(cfi: string, remove: boolean) {
    if (!this.mirror?.renderer) return;
    if (remove) {
      if (this.mirrorNotes.delete(cfi)) this.mirror.deleteAnnotation({ value: cfi });
      return;
    }
    if (this.mirrorNotes.has(cfi)) return;
    this.mirrorNotes.add(cfi);
    this.mirror.addAnnotation({ value: cfi }).catch?.(() => undefined);
  }

  // ---------- navigation ----------
  async goto(target: Locator | { href: string } | { fraction: number }) {
    if (!this.view) return;
    let dest: string | null = null;
    if ("href" in target && !("type" in target)) dest = target.href;
    else if ("type" in target && target.type === "cfi") dest = target.cfi;
    if (dest === null) return this.view.goToFraction((target as { fraction: number }).fraction);
    const nav = await this.view.resolveNavigation(dest);
    if (!nav) return this.view.goTo(dest); // unresolvable: foliate logs it
    // A section start (a TOC entry without a fragment) anchors on offset 0 of the section's view. A section
    // starts on a new spread after blank lead pages, so offset 0 lies in the previous spread (its tail and a
    // blank page), and the paginator re-anchors there after layout. Anchor on the first content instead.
    const anchor = nav.anchor;
    await this.view.renderer.goTo({
      ...nav,
      anchor: (doc: Document) => {
        const a = typeof anchor === "function" ? anchor(doc) : anchor;
        return a === 0 || a == null ? firstContent(doc) : a;
      },
    });
    this.view.history?.pushState?.(dest);
  }

  async turn(forward: boolean, animated: boolean) {
    if (!this.view || this.turning || this.controller.dragging) return;
    const mode = this.ctx.settings.turnMode;
    if (!animated || !animatedMode(mode)) {
      this.turning = true;
      try {
        await (forward ? this.view.next() : this.view.prev());
      } finally {
        this.turning = false;
        this.syncMirror();
      }
      return;
    }
    this.turning = true;
    try {
      if (!(await this.mirrorReady())) {
        await (forward ? this.view.next() : this.view.prev());
        return;
      }
      this.cloneChrome();
      const r = this.ctx.pageEl.getBoundingClientRect();
      const t = this.makeTurn(forward, { x: forward !== this.rtl() ? r.right - 2 : r.left + 2, y: r.bottom - 2 }, true);
      this.active = t;
      if (await t.start()) await t.play();
    } finally {
      this.active = null;
      this.turning = false;
      this.syncMirror();
    }
  }

  private makeTurn(forward: boolean, grab: Point, tap = false) {
    const mode = this.ctx.settings.turnMode as "curl" | "slide" | "cover";
    return new LayerTurn({
      live: this.ctx.pageEl,
      ghost: this.ghost!,
      stage: this.ctx.fx.parentElement ?? this.ctx.pageEl.parentElement!,
      style: mode,
      forward,
      fromRight: !this.rtl(),
      grab,
      tap,
      paper: this.ctx.colors.paper,
      dark: this.ctx.colors.dark,
      update: async () => {
        const r = this.view.renderer;
        if (forward ? r.atEnd : r.atStart) return false;
        await (forward ? this.view.next() : this.view.prev());
        return true;
      },
      revert: async () => {
        await (forward ? this.view.prev() : this.view.next());
      },
    });
  }

  /** The ghost carries a copy of the page's footer and bookmark ribbon, so they turn with the old page. */
  private cloneChrome() {
    const g = this.ghost;
    if (!g) return;
    g.querySelectorAll(":scope > .ftr, :scope > .ribbon").forEach((n) => n.remove());
    this.ctx.pageEl.querySelectorAll(":scope > .ftr, :scope > .ribbon").forEach((n) => g.append(n.cloneNode(true)));
  }

  private canDrag(type: string, p: Point, target: EventTarget | null) {
    const mode = this.ctx.settings.turnMode;
    if (!this.view || mode === "scroll" || this.turning) return false;
    if (type !== "mouse") return true;
    // A mouse drag turns the page only from the outer edges, and never when it starts on the book's text:
    // there it selects (lines of the left page start inside the edge zone on a wide window).
    if (this.onBookText(target)) return false;
    const r = this.ctx.pageEl.getBoundingClientRect();
    const fx = (p.x - r.left) / r.width;
    return fx < EDGE || fx > 1 - EDGE;
  }

  /** The node is inside a book document's content (not its html/body background). */
  private onBookText(target: EventTarget | null): boolean {
    const n = target as Node | null;
    if (!n || !n.ownerDocument || !this.docs.has(n.ownerDocument)) return false;
    const el = n.nodeType === 1 ? (n as Element) : n.parentElement;
    return !!el && el !== n.ownerDocument.documentElement && el !== n.ownerDocument.body;
  }

  private async beginDrag(forward: boolean, grab: Point): Promise<Drag | null> {
    const mode = this.ctx.settings.turnMode;
    // the turn layer normally opened right after the first page; if it could not (logged), turn without animation
    if (!animatedMode(mode) || !(await this.mirrorReady())) {
      // no animation: the page changes on release, with the same distance / fling rule as the animated modes
      const along = forward === this.rtl() ? 1 : -1; // finger direction that completes the turn
      const width = this.ctx.pageEl.getBoundingClientRect().width || 1;
      return {
        move() {},
        release: async (dx, v) => {
          const fv = v * along;
          const commit = fv > FLING_VELOCITY || (fv >= -FLING_VELOCITY && (dx * along) / width > COMMIT_DISTANCE);
          if (!commit) return;
          this.turning = true;
          try {
            await (forward ? this.view.next() : this.view.prev());
          } finally {
            this.turning = false;
            this.syncMirror();
          }
        },
      };
    }
    this.turning = true;
    this.cloneChrome();
    const t = this.makeTurn(forward, grab);
    if (!(await t.start())) {
      this.turning = false;
      return null;
    }
    return {
      move: (p) => t.move(p),
      release: async (dx, v) => {
        this.active = t;
        try {
          await t.finish(t.shouldCommit(dx, v), v);
        } finally {
          this.active = null;
          this.turning = false;
          this.syncMirror();
        }
      },
    };
  }

  private onTap(p: Point, target: EventTarget | null, type: string) {
    const el = target as Element | null;
    if (el?.closest?.("a[href]")) return;
    // A mouse double click selects a word: neither click turns the page or opens the menu.
    const now = performance.now();
    if (type === "mouse" && now - this.lastTapAt < 300) {
      clearTimeout(this.tapTimer);
      this.lastTapAt = 0;
      return;
    }
    this.lastTapAt = now;
    clearTimeout(this.tapTimer);
    // a tap on a highlight opens it (foliate's click handler fires right after pointerup)
    this.tapTimer = setTimeout(() => {
      if (performance.now() - this.lastAnnotationTap < 400 || this.hasSelection()) return;
      const r = this.ctx.pageEl.getBoundingClientRect();
      const col = Math.min(2, Math.max(0, Math.floor(((p.x - r.left) / r.width) * 3)));
      const row = Math.min(2, Math.max(0, Math.floor(((p.y - r.top) / r.height) * 3)));
      this.ctx.events.tap(row * 3 + col, p);
    }, type === "mouse" ? 260 : 40);
  }

  private rtl() {
    return this.view?.book?.dir === "rtl";
  }

  // ---------- sections ----------
  private onLoad({ doc }: { doc: Document; index: number }) {
    this.docs.add(doc);
    doc.defaultView?.addEventListener("unload", () => this.docs.delete(doc));
    this.prepareDoc(doc);
    this.controller.attach(doc);
    doc.addEventListener("keydown", (e) => window.dispatchEvent(new KeyboardEvent("keydown", e)));
    doc.addEventListener(
      "mousedown",
      (e) => {
        const p = topPoint(e);
        if (this.ctx.settings.turnMode !== "scroll" && this.canDrag("mouse", p, e.target)) e.preventDefault();
      },
      true,
    );
    doc.addEventListener("wheel", this.onWheel, { passive: false });
    let selTimer: ReturnType<typeof setTimeout> | undefined;
    const report = () => {
      clearTimeout(selTimer);
      selTimer = setTimeout(() => this.reportSelection(doc), 180);
    };
    doc.addEventListener("selectionchange", report);
    doc.addEventListener("pointerup", report);
  }

  /** Paged mode: one wheel gesture turns one page. */
  private onWheel = (e: WheelEvent) => {
    if (this.ctx.settings.turnMode === "scroll" || e.ctrlKey) return;
    e.preventDefault();
    const now = performance.now();
    if (now - this.wheelAt < 380 || Math.abs(e.deltaY) + Math.abs(e.deltaX) < 4) return;
    this.wheelAt = now;
    this.turn((Math.abs(e.deltaY) > Math.abs(e.deltaX) ? e.deltaY : e.deltaX) > 0, true);
  };

  private prepareDoc(doc: Document) {
    const scrolled = this.ctx.settings.turnMode === "scroll";
    const root = doc.documentElement;
    root.style.setProperty("touch-action", scrolled ? "pan-y" : "none");
    root.style.setProperty("-webkit-touch-callout", "none");
    this.markScript(doc);
  }

  /** bookCss styles CJK and Latin text differently (fonts, tracking, indent, line height, hyphenation), keyed on
   * `data-bh-script`; hyphenation also needs the right lang. Runs on the paginator's `load` (before the section is
   * laid out) in BOTH views: a ghost section without the mark was laid out with the CJK rules, so its pages broke
   * differently and a turn showed another page for a frame. */
  private markScript(doc: Document) {
    const root = doc.documentElement;
    if (!this.sections.has(doc)) {
      this.sections.add(doc);
      doc.defaultView?.addEventListener("unload", () => this.sections.delete(doc));
      paintDoc(doc, this.ctx.colors);
    }
    if (root.dataset.bhScript) return;
    const script = docScript(doc, this.bookLang);
    root.dataset.bhScript = script;
    const XML = "http://www.w3.org/XML/1998/namespace";
    const declared = (root.getAttribute("lang") || root.getAttributeNS(XML, "lang") || "").toLowerCase();
    const cjkLang = (l: string) => /^(zh|ja|ko)/.test(l);
    // the text decides the hyphenation language: EPUB tags are often wrong (a Calibre English book tagged "nl" was
    // hyphenated with the Dutch dictionary: "vie-wing"; Chinese-made EPUBs tag English sections zh)
    let lang = "";
    if (script === "latin") lang = looksEnglish(doc) ? "en" : declared && !cjkLang(declared) ? declared : this.bookLang && !cjkLang(this.bookLang) ? this.bookLang : "en";
    else if (!declared) lang = cjkLang(this.bookLang) ? this.bookLang : "zh";
    if (lang && lang !== declared) {
      root.setAttribute("lang", lang);
      root.removeAttributeNS(XML, "lang"); // xml:lang wins over lang in XHTML
    }
    markStructure(doc);
  }

  private hasSelection() {
    for (const d of this.docs) {
      const s = d.getSelection();
      if (s && s.rangeCount && !s.isCollapsed) return true;
    }
    return false;
  }

  private reportSelection(doc: Document) {
    const sel = doc.getSelection();
    if (!sel || !sel.rangeCount || sel.isCollapsed) {
      if (!this.hasSelection()) this.ctx.events.selection(null);
      return;
    }
    const range = sel.getRangeAt(0);
    const textValue = range.toString().trim();
    if (!textValue) return;
    const index = this.indexOfDoc(doc);
    if (index < 0) return;
    const cfi = this.view.getCFI(index, range);
    const rects = range.getClientRects();
    const first = rects[0] ?? range.getBoundingClientRect();
    const last = rects[rects.length - 1] ?? first;
    const fe = doc.defaultView?.frameElement?.getBoundingClientRect();
    const ox = fe?.left ?? 0;
    const oy = fe?.top ?? 0;
    const rect = new DOMRect(
      Math.min(first.left, last.left) + ox,
      first.top + oy,
      Math.abs(Math.max(first.right, last.right) - Math.min(first.left, last.left)),
      last.bottom - first.top,
    );
    this.ctx.events.selection({ text: textValue, cfi, fraction: this.last?.fraction ?? 0, chapter: this.chapterLabel(), rect });
  }

  clearSelection() {
    for (const d of this.docs) d.getSelection()?.removeAllRanges();
  }

  private indexOfDoc(doc: Document): number {
    const c = this.view.renderer.getContents?.() ?? [];
    return c.find((x: any) => x.doc === doc)?.index ?? -1;
  }

  // ---------- progress ----------
  private onRelocate(d: any) {
    const index = d.section?.current ?? d.index ?? 0;
    const range: Range | null = d.range ?? null;
    let startCfi = d.cfi;
    try {
      if (range) {
        const r = range.cloneRange();
        r.collapse(true);
        startCfi = this.view.getCFI(index, r);
      }
    } catch {
      /* keep the range cfi */
    }
    // Progress is where the page on screen starts (foliate's `fraction` is where it ends, which made a first
    // page read as 30–90 %), and 1 on the last page. The contract is 0..1.
    const r = this.view.renderer;
    const fraction = r.atEnd ? 1 : Math.min(1, Math.max(0, d.startFraction ?? d.fraction ?? 0));
    this.last = { index, range, cfi: startCfi, fraction, href: d.tocItem?.href ?? null };
    const scrolled = this.ctx.settings.turnMode === "scroll";
    const rel: Relocation = {
      locator: { type: "cfi", cfi: startCfi, href: d.tocItem?.href, fraction },
      percentage: fraction,
      chapter: d.tocItem?.label?.trim() ?? this.chapterLabel(),
      page: scrolled ? null : sectionPage(d.sectionPage) ?? (r.pages ? { current: Math.min(r.pages, r.page + 1), total: r.pages } : null),
      atEnd: !!r.atEnd,
      excerpt: range ? range.toString().replace(/\s+/g, " ").trim().slice(0, 80) : null,
    };
    this.ctx.events.relocate(rel);
    if (!this.turning) this.syncMirror();
  }

  private chapterLabel(): string | null {
    if (!this.last) return null;
    return this.chapterAtIndex(this.last.index);
  }

  private chapterAtIndex(index: number): string | null {
    let label: string | null = null;
    for (const t of this.flatToc) if (t.index >= 0 && t.index <= index) label = t.label;
    return label;
  }

  toc() {
    return this.tocTree;
  }

  chapterAt(fraction: number): string | null {
    const fr: number[] = this.view?.getSectionFractions?.() ?? [];
    let i = 0;
    while (i + 1 < fr.length && fr[i + 1] <= fraction) i++;
    return this.chapterAtIndex(i);
  }

  /** Theme colours only: repaints every loaded section at once, no layout. */
  setColors(colors: EngineContext["colors"]) {
    this.ctx.colors = colors;
    for (const d of this.sections) paintDoc(d, colors);
  }

  latin(): boolean {
    for (const d of this.docs) if (d.documentElement.dataset.bhScript === "latin") return true;
    return this.docs.size === 0 && !!this.bookLang && !/^(zh|ja|ko)/.test(this.bookLang);
  }

  currentHref(): string | null {
    if (!this.last) return null;
    if (this.last.href) return this.last.href;
    let href: string | null = null;
    for (const t of this.flatToc) if (t.index >= 0 && t.index <= this.last.index) href = t.href;
    return href;
  }

  // ---------- annotations ----------
  setAnnotations(list: Annotation[]) {
    if (!this.view) return;
    const want = new Map<string, Annotation>();
    for (const a of list) if (a.kind !== "bookmark" && a.locator.type === "cfi") want.set(a.locator.cfi, a);
    for (const [cfi, old] of this.notes) {
      const now = want.get(cfi);
      if (!now || now.color !== old.color || now.style !== old.style) {
        this.view.deleteAnnotation({ value: cfi });
        this.notes.delete(cfi);
        this.mirrorAnnotate(cfi, true);
      }
    }
    for (const [cfi, a] of want) {
      if (this.notes.has(cfi)) {
        this.notes.set(cfi, a);
        continue;
      }
      this.notes.set(cfi, a);
      this.view.addAnnotation({ value: cfi }).catch?.((e: unknown) => console.warn("[reader] highlight not drawn", e));
      this.mirrorAnnotate(cfi, false);
    }
  }

  private onDraw({ draw, annotation }: any) {
    const a = this.notes.get(annotation.value);
    const color = HIGHLIGHT_COLORS[a?.color ?? "yellow"];
    const style = a?.style ?? "highlight";
    if (style === "underline") draw(Overlayer.underline, { color, width: 2 });
    else if (style === "squiggly") draw(Overlayer.squiggly, { color, width: 2 });
    else draw(Overlayer.highlight, { color });
  }

  private onShowAnnotation({ value, rect }: any) {
    const a = this.notes.get(value);
    if (!a) return;
    this.lastAnnotationTap = performance.now();
    this.ctx.events.annotationTap(a.id, rect ? new DOMRect(rect.left, rect.top, rect.width, rect.height) : null);
  }

  bookmarksHere(list: Annotation[]): Annotation[] {
    if (!this.last?.range) return [];
    const r = this.last.range;
    let start: string;
    let end: string;
    try {
      const a = r.cloneRange();
      a.collapse(true);
      const b = r.cloneRange();
      b.collapse(false);
      start = this.view.getCFI(this.last.index, a);
      end = this.view.getCFI(this.last.index, b);
    } catch {
      return [];
    }
    return list.filter((x) => {
      if (x.kind !== "bookmark" || x.locator.type !== "cfi") return false;
      try {
        return CFI.compare(x.locator.cfi, start) >= 0 && CFI.compare(x.locator.cfi, end) <= 0;
      } catch {
        return false;
      }
    });
  }

  // ---------- search ----------
  async search(query: string, onHit: (h: SearchHit) => void, signal: AbortSignal) {
    if (!this.view) return;
    for await (const r of this.view.search({ query })) {
      if (signal.aborted) break;
      if (r === "done") break;
      if (r.subitems) {
        // foliate joins the text of neighbouring blocks into one string, so its excerpt runs a heading into the
        // paragraph after it; the excerpt shown is cut from the block that holds the match instead
        let doc: Document | null = null;
        try {
          doc = await this.view.book.sections[r.index].createDocument();
        } catch {
          doc = null;
        }
        for (const s of r.subitems) {
          const ex = (doc && blockExcerpt(this.view, doc, s.cfi)) ?? s.excerpt ?? {};
          onHit({
            target: { type: "cfi", cfi: s.cfi, fraction: 0 },
            chapter: r.label || this.chapterAtIndex(r.index) || "",
            pre: ex.pre ?? "",
            match: ex.match ?? "",
            post: ex.post ?? "",
          });
        }
      }
    }
  }

  clearSearch() {
    this.view?.clearSearch();
  }

  destroy() {
    this.controller.destroy();
    this.dropMirror();
    try {
      this.view?.close();
    } catch {
      /* already closed */
    }
    this.view?.remove();
    this.view = null;
    this.docs.clear();
  }
}

// ---------- helpers ----------
/** Run when the page is idle (after the first page has painted). */
function idle(fn: () => unknown) {
  const ric = (window as { requestIdleCallback?: (cb: () => void, o?: { timeout: number }) => number }).requestIdleCallback;
  if (ric) ric(() => void fn(), { timeout: 600 });
  else setTimeout(() => void fn(), 120);
}

/** Page n of m within the section, from the paginator's in-section position (blank lead pages before a section
 * that starts on a new spread are not counted). */
function sectionPage(p: { fraction?: number; size?: number } | undefined): { current: number; total: number } | null {
  if (!p || !p.size || p.size <= 0 || p.fraction == null) return null;
  const total = Math.max(1, Math.ceil(1 / p.size - 1e-6));
  return { current: Math.min(total, Math.floor(p.fraction / p.size + 1e-6) + 1), total };
}

/** Range at the first visible content of a section document (first text, or the first image). */
function firstContent(doc: Document): Range {
  const range = doc.createRange();
  const body = doc.body ?? doc.documentElement;
  const walker = doc.createTreeWalker(body, NodeFilter.SHOW_TEXT | NodeFilter.SHOW_ELEMENT, {
    acceptNode: (n) =>
      n.nodeType === 3 ? (n.nodeValue?.trim() ? NodeFilter.FILTER_ACCEPT : NodeFilter.FILTER_SKIP)
      : /^(img|svg|image|video)$/i.test((n as Element).localName) ? NodeFilter.FILTER_ACCEPT : NodeFilter.FILTER_SKIP,
  });
  const n = walker.nextNode();
  if (!n) {
    range.selectNodeContents(body);
    range.collapse(true);
  } else if (n.nodeType === 3) {
    range.setStart(n, 0);
    range.setEnd(n, Math.min(1, n.nodeValue?.length ?? 0));
  } else range.selectNode(n);
  return range;
}
const BLOCK = new Set(["p", "div", "li", "dd", "dt", "td", "th", "blockquote", "pre", "section", "article", "body",
  "h1", "h2", "h3", "h4", "h5", "h6", "figcaption", "caption", "aside", "header", "footer"]);
const CONTEXT = 50;

/** Excerpt of a search hit from the block element that holds it (no text of neighbouring blocks). */
function blockExcerpt(view: FoliateView, doc: Document, cfi: string): { pre: string; match: string; post: string } | null {
  try {
    const range: Range | null = view.resolveNavigation(cfi)?.anchor?.(doc) ?? null;
    if (!range) return null;
    let block: Node | null = range.startContainer;
    while (block && !(block.nodeType === 1 && BLOCK.has((block as Element).localName))) block = block.parentNode;
    if (!block) return null;
    const before = doc.createRange();
    before.setStart(block, 0);
    before.setEnd(range.startContainer, range.startOffset);
    const after = doc.createRange();
    after.setStart(range.endContainer, range.endOffset);
    after.setEnd(block, block.childNodes.length);
    const norm = (x: string) => x.replace(/\s+/g, " ");
    const pre = norm(before.toString()).trimStart();
    const post = norm(after.toString()).trimEnd();
    return {
      pre: pre.length > CONTEXT ? `…${pre.slice(-CONTEXT)}` : pre,
      match: norm(range.toString()),
      post: post.length > CONTEXT ? `${post.slice(0, CONTEXT)}…` : post,
    };
  } catch {
    return null;
  }
}

function text(x: unknown): string {
  if (!x) return "";
  if (typeof x === "string") return x;
  if (typeof x === "object") {
    const o = x as Record<string, string>;
    return o["zh"] ?? o["zh-CN"] ?? o["en"] ?? Object.values(o)[0] ?? "";
  }
  return String(x);
}

function people(x: unknown): string[] {
  if (!x) return [];
  const arr = Array.isArray(x) ? x : [x];
  return arr.map((p) => (typeof p === "string" ? p : text((p as { name?: unknown }).name))).filter(Boolean);
}

/** Below the text when the footer is on: room for its one line (ui/style.css .ftr). */
const FOOTER_BAND = 22;

/** CJK or Latin, from the document's own text (EPUB lang= is often wrong: Chinese books tagged "en"); the
 * declared language decides only when there is too little text to tell. */
export function docScript(doc: Document, bookLang: string): "cjk" | "latin" {
  const XML = "http://www.w3.org/XML/1998/namespace";
  const declared = (doc.documentElement.getAttribute("lang") || doc.documentElement.getAttributeNS(XML, "lang") || doc.body?.getAttribute("lang") || bookLang || "").toLowerCase();
  const sample = (doc.body?.textContent ?? "").slice(0, 6000);
  const cjk = (sample.match(/[぀-ヿ㐀-鿿가-힯豈-﫿]/g) ?? []).length;
  const latin = (sample.match(/[A-Za-zÀ-ɏ]/g) ?? []).length;
  if (cjk + latin < 80) return /^(zh|ja|ko)/.test(declared) ? "cjk" : declared ? "latin" : cjk >= latin / 4 ? "cjk" : "latin";
  // a Latin word is ~5 letters, a CJK character is a word: compare words, not characters
  return cjk * 4 >= latin ? "cjk" : "latin";
}

/** Common English function words make up well over a tenth of running English text and little of other languages'. */
function looksEnglish(doc: Document): boolean {
  const words = (doc.body?.textContent ?? "").slice(0, 6000).toLowerCase().match(/[a-z\u00c0-\u024f']+/g) ?? [];
  if (words.length < 30) return false;
  const common = new Set(["the", "and", "of", "to", "a", "in", "is", "that", "it", "was", "for", "with", "as", "his", "he", "they"]);
  return words.filter((w) => common.has(w)).length / words.length > 0.15;
}

/** Marks what bookCss needs to know about the book's own structure, before the section is laid out:
 * - `data-bh-align`: blocks the book centres or right-aligns (titles, epigraphs, signatures), so the user's
 *   justify / left alignment, which overrides paragraphs, leaves them alone;
 * - `data-bh-para`: blockquotes used as plain paragraphs (Calibre MOBI conversions put every paragraph in a
 *   blockquote with its own margins and indent), so they get the paragraph layout instead of a quote's indent. */
function markStructure(doc: Document) {
  const body = doc.body;
  if (!body) return;
  const mark = (el: Element, v: string) => {
    if (!body.contains(el) || el === body) return;
    if (v === "center" || v === "-webkit-center") el.setAttribute("data-bh-align", "center");
    else if (v === "right" || v === "end") el.setAttribute("data-bh-align", "end");
  };
  const walk = (rules: CSSRuleList) => {
    for (const r of Array.from(rules)) {
      if (r instanceof CSSStyleRule) {
        const v = r.style.getPropertyValue("text-align").trim();
        if (v && v !== "justify" && v !== "left" && v !== "start" && v !== "inherit") {
          try {
            doc.querySelectorAll(r.selectorText).forEach((el) => mark(el, v));
          } catch {
            /* a selector this engine doesn't support */
          }
        }
      } else if ("cssRules" in r) walk((r as CSSGroupingRule).cssRules);
    }
  };
  for (const sheet of Array.from(doc.styleSheets)) {
    try {
      walk(sheet.cssRules);
    } catch {
      /* a sheet we may not read */
    }
  }
  body.querySelectorAll<HTMLElement>("[style*='text-align']").forEach((el) => mark(el, el.style.textAlign));
  body.querySelectorAll("[align]").forEach((el) => mark(el, (el.getAttribute("align") ?? "").toLowerCase()));
  const quotes = body.querySelectorAll("blockquote");
  if (quotes.length >= 5 && quotes.length > body.querySelectorAll("p").length) {
    quotes.forEach((q) => {
      if (!q.hasAttribute("data-bh-align") && !q.querySelector("p, div, blockquote, ul, ol, table")) q.setAttribute("data-bh-para", "");
    });
  }
}

// Body text follows common practice in open readers (Readium CSS, KOReader, Apple Books): CJK text gets the
// user's tracking and a 2-character indent; Latin text keeps the font's own spacing (no letter-spacing — it
// breaks kerning and ligatures), a 1.5em indent with none after headings, hyphenation when justified so justify
// doesn't open gaps between words on a phone-width column, widows/orphans, and a Latin font first in the stack
// (a CJK-first stack gives Latin text the CJK font's Latin glyphs).
/** The theme colours as custom properties on a section's root: bookCss uses only these, so switching themes
 * repaints the page without laying the book out again. Sections are transparent: the page colour is the reader's
 * `.page` behind them (ui/style.css --page-bg), which the chrome switches at once; the paginator samples a
 * section's background only when it loads, so a painted one would keep the old colour. */
export function paintDoc(doc: Document, c: EngineContext["colors"]) {
  const st = doc.documentElement.style;
  st.setProperty("--bh-fg", c.fg);
  st.setProperty("--bh-link", c.link);
  st.setProperty("--bh-sel", c.dark ? "rgba(120,160,255,.35)" : "rgba(60,120,255,.22)");
  st.setProperty("color-scheme", c.dark ? "dark" : "light");
}

export function bookCss(s: ReaderSettings, c: EngineContext["colors"]): string {
  const keep = s.publisherStyles;
  const imp = keep ? "" : " !important";
  // with the book's own styles on a light theme, its colours stay; otherwise the theme's text colour wins
  const keepColors = keep && !c.dark;
  const colorImp = keepColors ? "" : " !important";
  const justify = s.textAlign === "justify";
  const L = 'html[data-bh-script="latin"]';
  const C = 'html:not([data-bh-script="latin"])';
  // CJK glyphs fill the em box; Latin text has a smaller x-height, so the same line height looks far looser. Latin
  // books use a proportionally tighter one (1.8 → 1.52, 1.5 → 1.33), as Apple Books and KOReader do by default.
  const latinLh = Math.max(1.2, Math.round((1 + (s.lineHeight - 1) * 0.65) * 100) / 100);
  const para = ":is(p, [data-bh-para])";
  return `
@namespace epub "http://www.idpf.org/2007/ops";
html { color: var(--bh-fg)${colorImp}; background: transparent !important;
  -webkit-text-size-adjust: 100%; text-size-adjust: 100%; font-size: ${s.fontSize}px !important; }
body { background: transparent !important; color: inherit${colorImp}; font-size: ${s.fontSize}px !important;
  overflow-wrap: break-word; widows: 2; orphans: 2; font-kerning: normal; text-rendering: optimizeLegibility; }
${keep ? "" : "body { margin-left: 0 !important; margin-right: 0 !important; padding-left: 0 !important; padding-right: 0 !important; }"}
${C} body { font-family: ${FONT_STACKS[s.fontFamily]}${imp}; letter-spacing: ${s.letterSpacing}em; line-height: ${s.lineHeight}${imp}; }
${L} body { font-family: ${LATIN_STACKS[s.fontFamily]}${imp}; letter-spacing: normal; line-height: ${latinLh}${imp}; font-variant-ligatures: common-ligatures;
  ${justify ? `-webkit-hyphens: auto; hyphens: auto; -webkit-hyphenate-limit-before: 3; -webkit-hyphenate-limit-after: 2; -webkit-hyphenate-limit-lines: 2; hyphenate-limit-chars: 6 3 2;` : "-webkit-hyphens: manual; hyphens: manual;"} }
${keep ? "" : `body * { font-family: inherit !important; }`}
${keepColors ? "" : `body *:not(a) { color: inherit !important; background-color: transparent !important; }`}
${C} :is(p, li, blockquote, dd, div:not(:has(*))) { line-height: ${s.lineHeight}${imp}; }
${L} :is(p, li, blockquote, dd, div:not(:has(*))) { line-height: ${latinLh}${imp}; }
:is(p, li, blockquote, dd, div:not(:has(*))) { text-align: ${justify ? "justify" : "start"}${imp}; }
[data-bh-align="center"] { text-align: center !important; text-indent: 0 !important; }
[data-bh-align="end"] { text-align: end !important; text-indent: 0 !important; }
${para} { margin-top: 0${imp}; margin-bottom: ${s.paragraphSpacing}em${imp}; }
${keep ? "" : "[data-bh-para] { margin-left: 0 !important; margin-right: 0 !important; padding-left: 0 !important; padding-right: 0 !important; border: 0 !important; }"}
${C} ${para} { text-indent: ${s.textIndent ? "2em" : "0"}${s.textIndent ? imp : " !important"}; }
${L} ${para} { text-indent: ${s.textIndent ? "1.5em" : "0"}${s.textIndent ? imp : " !important"}; }
${s.textIndent ? `${L} :is(h1, h2, h3, h4, h5, h6, hr, [data-bh-align]) + ${para}, ${L} :is(h1, h2, h3, h4, h5, h6) + div > p:first-child { text-indent: 0${imp}; }` : ""}
h1, h2, h3, h4, h5, h6 { -webkit-hyphens: manual; hyphens: manual; line-height: 1.3; }
pre, code, kbd, samp, tt { font-family: ui-monospace, Menlo, Consolas, monospace !important; letter-spacing: normal; -webkit-hyphens: none; hyphens: none; }
a:any-link { color: var(--bh-link) !important; }
img, svg, video { max-width: 100%; height: auto; }
pre { white-space: pre-wrap !important; }
::selection { background: var(--bh-sel); }
aside[epub|type~="footnote"], aside[epub|type~="endnote"] { display: none; }
`;
}

