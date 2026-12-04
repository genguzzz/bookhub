// Text engine (docs/READER.md §1, §5): the vendored foliate-js view for EPUB / MOBI / AZW3 / FB2 / FBZ /
// fixed-layout EPUB / TXT (served as EPUB). Themes and typography go through renderer.setStyles; page turns are
// ours (the paginator runs with `no-swipe` and no animation): View Transitions for curl / slide / cover.
import type { Annotation } from "@shared/api-types";
import type { Locator, ReaderSettings, TocItem } from "@shared/reader-protocol";
import { makeBook } from "foliate/view.js";
import { Overlayer } from "foliate/overlayer.js";
import * as CFI from "foliate/epubcfi.js";
import { authHeaders, ReaderError, type Engine, type EngineContext, type Relocation, type SearchHit } from "../engine";
import { HIGHLIGHT_COLORS, FONT_STACKS } from "../themes";
import { inCorner, TurnController, topPoint, type Drag } from "../turn/controller";
import { viewTransitionsSupported, ViewTransitionTurn } from "../turn/vtTurn";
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

export class TextEngine implements Engine {
  readonly kind = "text" as const;
  private view: FoliateView = null;
  private host: HTMLElement;
  private controller: TurnController;
  private flatToc: FlatToc[] = [];
  private tocTree: TocItem[] = [];
  private notes = new Map<string, Annotation>(); // cfi → annotation (highlights and notes)
  private docs = new Set<Document>();
  private turning = false;
  private lastAnnotationTap = 0;
  private wheelAt = 0;
  private lastTapAt = 0;
  private tapTimer: ReturnType<typeof setTimeout> | undefined;
  private last: { index: number; range: Range | null; cfi: string; fraction: number; href: string | null } | null = null;

  constructor(private ctx: EngineContext) {
    this.host = ctx.pageEl.querySelector(".book") as HTMLElement;
    this.controller = new TurnController({
      canDrag: (type, p, target) => this.canDrag(type, p, target),
      beginDrag: (forward, grab) => this.beginDrag(forward, grab),
      tap: (p, target, type) => this.onTap(p, target, type),
      rtl: () => this.rtl(),
      selecting: () => this.hasSelection(),
      cornerGrab: (p) => this.ctx.settings.turnMode === "curl" && inCorner(this.ctx.pageEl.getBoundingClientRect(), p),
    });
    this.controller.attach(this.host);
    this.host.addEventListener("wheel", this.onWheel, { passive: false });
  }

  // ---------- open ----------
  async open(locator?: Locator) {
    const { book } = this.ctx;
    if (!book.url) throw new ReaderError("bad_open", "没有书籍文件地址");
    let res: Response;
    try {
      res = await fetch(book.url, { headers: authHeaders(this.ctx.auth), credentials: "include" });
    } catch (e) {
      throw new ReaderError("network", `未能下载书籍文件：${(e as Error).message}`);
    }
    if (!res.ok) throw new ReaderError("download_failed", `未能下载书籍文件（HTTP ${res.status}）`);
    const blob = await res.blob();
    const ext = book.format === "txt" ? "epub" : book.format.toLowerCase();
    const file = new File([blob], `book.${ext}`, { type: blob.type });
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
    if (fbook.rendition?.layout !== "pre-paginated")
      for (const sec of fbook.sections ?? []) if (!sec.pageSpread) sec.pageSpread = fbook.dir === "rtl" ? "right" : "left";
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
    const r = view.renderer;
    r.setAttribute("no-swipe", "");
    r.setAttribute("data-native-paper-commit", "");
    r.removeAttribute("animated");
    this.applySettings(this.ctx.settings, this.ctx.colors);
    this.buildToc(fbook.toc ?? []);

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

  // ---------- settings ----------
  applySettings(s: ReaderSettings, colors: EngineContext["colors"]) {
    this.ctx.settings = s;
    this.ctx.colors = colors;
    const r = this.view?.renderer;
    if (!r) return;
    const scrolled = s.turnMode === "scroll";
    if (r.getAttribute("flow") !== (scrolled ? "scrolled" : "paginated")) r.setAttribute("flow", scrolled ? "scrolled" : "paginated");
    const footer = s.footer.page || s.footer.progress || s.footer.clock || s.footer.chapter;
    r.setAttribute("margin-top", `${s.marginY + (footer ? 8 : 0)}px`);
    r.setAttribute("margin-bottom", `${s.marginY + (footer ? 14 : 0)}px`);
    r.setAttribute("margin-left", `${s.marginX}px`);
    r.setAttribute("margin-right", `${s.marginX}px`);
    r.setAttribute("gap", `${Math.max(2, Math.min(10, (s.marginX / Math.max(320, window.innerWidth)) * 200))}%`);
    r.setAttribute("max-inline-size", "760px");
    r.setAttribute("max-column-count", window.innerWidth > 1000 && !scrolled ? "2" : "1");
    r.setStyles?.(bookCss(s, colors));
    for (const doc of this.docs) this.prepareDoc(doc);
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
    if (!animated || mode === "none" || mode === "scroll" || !viewTransitionsSupported()) {
      this.turning = true;
      try {
        await (forward ? this.view.next() : this.view.prev());
      } finally {
        this.turning = false;
      }
      return;
    }
    const r = this.ctx.pageEl.getBoundingClientRect();
    const t = this.makeTurn(forward, { x: forward !== this.rtl() ? r.right - 2 : r.left + 2, y: r.bottom - 2 }, true);
    this.turning = true;
    try {
      if (await t.start()) await t.play();
    } finally {
      this.turning = false;
    }
  }

  private makeTurn(forward: boolean, grab: Point, tap = false) {
    const mode = this.ctx.settings.turnMode as "curl" | "slide" | "cover";
    return new ViewTransitionTurn({
      pageEl: this.ctx.pageEl,
      fx: this.ctx.fx,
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
      onThreshold: () => this.ctx.events.haptic("light"),
    });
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
    if (mode === "none" || !viewTransitionsSupported()) {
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
          }
        },
      };
    }
    const t = this.makeTurn(forward, grab);
    this.turning = true;
    if (!(await t.start())) {
      this.turning = false;
      return null;
    }
    return {
      move: (p) => t.move(p),
      release: async (dx, v) => {
        try {
          await t.finish(t.shouldCommit(dx, v), v);
        } finally {
          this.turning = false;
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
    doc.documentElement.style.setProperty("touch-action", scrolled ? "pan-y" : "none");
    doc.documentElement.style.setProperty("-webkit-touch-callout", "none");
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
      }
    }
    for (const [cfi, a] of want) {
      if (this.notes.has(cfi)) {
        this.notes.set(cfi, a);
        continue;
      }
      this.notes.set(cfi, a);
      this.view.addAnnotation({ value: cfi }).catch?.((e: unknown) => console.warn("[reader] highlight not drawn", e));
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

export function bookCss(s: ReaderSettings, c: EngineContext["colors"]): string {
  const keep = s.publisherStyles;
  const imp = keep ? "" : " !important";
  const font = FONT_STACKS[s.fontFamily];
  const colorImp = keep && !c.dark ? "" : " !important";
  return `
@namespace epub "http://www.idpf.org/2007/ops";
html { color-scheme: ${c.dark ? "dark" : "light"}; color: ${c.fg}${colorImp}; background: ${c.bg} !important;
  -webkit-text-size-adjust: none; text-size-adjust: none; font-size: ${s.fontSize}px !important; }
body { background: transparent !important; color: inherit${colorImp}; font-size: ${s.fontSize}px !important;
  ${font ? `font-family: ${font}${imp};` : ""} line-height: ${s.lineHeight}${imp}; letter-spacing: ${s.letterSpacing}em; }
${keep ? "" : `body * { font-family: inherit !important; }`}
${keep && !c.dark ? "" : `body *:not(a) { color: inherit !important; background-color: transparent !important; }`}
p, li, blockquote, dd, div:not(:has(*)) { line-height: ${s.lineHeight}${imp}; text-align: ${s.textAlign === "justify" ? "justify" : "start"}${imp}; }
p { margin-top: 0${imp}; margin-bottom: ${s.paragraphSpacing}em${imp}; text-indent: ${s.textIndent ? "2em" : "0"}${s.textIndent ? imp : " !important"}; }
a:any-link { color: ${c.link} !important; }
img, svg, video { max-width: 100%; height: auto; }
pre { white-space: pre-wrap !important; }
::selection { background: ${c.dark ? "rgba(120,160,255,.35)" : "rgba(60,120,255,.22)"}; }
aside[epub|type~="footnote"], aside[epub|type~="endnote"] { display: none; }
`;
}
