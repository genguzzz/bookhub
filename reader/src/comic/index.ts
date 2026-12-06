// Comic + PDF viewer (docs/READER.md §6): single / double / webtoon, LTR/RTL, fit modes, pinch and double-tap
// zoom, preload, and page turns (curl / slide / none) painted on the overlay canvas from decoded bitmaps.
import type { Annotation } from "@shared/api-types";
import type { Locator, ReaderSettings, TocItem } from "@shared/reader-protocol";
import type { Engine, EngineContext } from "../engine";
import { inCorner, TurnController, type Drag } from "../turn/controller";
import { CanvasTurn } from "../turn/canvasTurn";
import { COMMIT_DISTANCE, FLING_VELOCITY } from "../turn/motion";
import type { Point } from "../turn/types";
import { openPageSource, type LoadedPage, type PageSource } from "./sources";

interface Rect {
  i: number;
  x: number;
  y: number;
  w: number;
  h: number;
}

const DEFAULT_RATIO = 1.42; // height / width before a page is loaded
const DOUBLE_TAP = 280;


/** A 1×1 transparent GIF: the src of a page image while its page is still rendering. */
const BLANK = "data:image/gif;base64,R0lGODlhAQABAIAAAAAAAP///yH5BAEAAAAALAAAAAABAAEAAAIBRAA7";
export class ComicEngine implements Engine {
  readonly kind = "comic" as const;
  private src!: PageSource;
  private cache = new Map<number, Promise<LoadedPage>>();
  private done = new Map<number, LoadedPage>();
  private thumbs = new Map<number, Promise<string>>();
  private views: number[][] = [];
  private vi = 0; // current view
  private endCard = false;
  private root: HTMLElement;
  private scroller: HTMLElement;
  private spread: HTMLElement;
  private list: HTMLElement | null = null;
  private io: IntersectionObserver | null = null;
  private controller: TurnController;
  private turning = false;
  /** The animated turn on screen, hurried when the page is touched again. */
  private active: CanvasTurn | null = null;
  private zoom = { s: 1, x: 0, y: 0 };
  private pointers = new Map<number, Point>();
  private pinch: { d0: number; s0: number; mid: Point; x0: number; y0: number } | null = null;
  private pan: { id: number; x: number; y: number; ox: number; oy: number } | null = null;
  private lastTap = { t: 0, x: 0, y: 0 };
  private tapTimer: ReturnType<typeof setTimeout> | undefined;
  private wheelAt = 0;
  private webtoonScale = 1;
  private scrollRaf = 0;
  private wtPage = 0;
  private coverSent = false;
  private resizeObs: ResizeObserver;
  private lastSize = { w: 0, h: 0 };

  constructor(private ctx: EngineContext) {
    this.root = ctx.pageEl.querySelector(".book") as HTMLElement;
    this.root.classList.add("comic");
    this.scroller = el("div", "comic-scroll");
    this.spread = el("div", "comic-spread");
    this.scroller.append(this.spread);
    this.root.append(this.scroller);
    this.controller = new TurnController({
      canDrag: () => this.mode() !== "webtoon" && this.zoom.s <= 1.01 && !this.pinch && !this.turning,
      beginDrag: (forward, grab) => this.beginDrag(forward, grab),
      tap: (p) => this.onTap(p),
      rtl: () => this.rtl(),
      selecting: () => false,
      cornerGrab: (p) => this.ctx.settings.comic.turnMode === "curl" && inCorner(this.root.getBoundingClientRect(), p),
      hurry: () => this.active?.hurry(),
    });
    this.controller.attach(this.root);
    this.root.addEventListener("pointerdown", (e) => this.zoomDown(e));
    this.root.addEventListener("pointermove", (e) => this.zoomMove(e));
    this.root.addEventListener("pointerup", (e) => this.zoomUp(e));
    this.root.addEventListener("pointercancel", (e) => this.zoomUp(e));
    this.root.addEventListener("wheel", (e) => this.onWheel(e), { passive: false });
    this.root.addEventListener("dblclick", (e) => e.preventDefault());
    this.resizeObs = new ResizeObserver(() => {
      const r = this.root.getBoundingClientRect();
      if (Math.abs(r.width - this.lastSize.w) < 1 && Math.abs(r.height - this.lastSize.h) < 1) return;
      this.lastSize = { w: r.width, h: r.height };
      if (this.src) this.relayout();
    });
    this.resizeObs.observe(this.root);
  }

  // ---------- open ----------
  async open(locator?: Locator) {
    this.src = await openPageSource(this.ctx.book, this.ctx.auth);
    const page = locator?.type === "page" ? Math.min(this.src.count - 1, Math.max(0, locator.page)) : locator ? Math.round(locator.fraction * (this.src.count - 1)) : 0;
    this.applySettings(this.ctx.settings, this.ctx.colors, page);
    this.ctx.events.loaded({ toc: this.src.toc(), title: this.ctx.book.title, authors: [], language: null, pageCount: this.src.count });
    if (this.ctx.book.engine === "pdf") this.sendCover();
  }

  private async sendCover() {
    if (this.coverSent) return;
    this.coverSent = true;
    try {
      const p = await this.page(0);
      const w = Math.min(600, p.bitmap.width);
      const h = Math.round((p.bitmap.height * w) / p.bitmap.width);
      const c = document.createElement("canvas");
      c.width = w;
      c.height = h;
      c.getContext("2d")!.drawImage(p.bitmap, 0, 0, w, h);
      this.ctx.events.cover(c.toDataURL("image/png"));
    } catch (e) {
      console.warn("[reader] pdf cover not rendered", e);
    }
  }

  /** PDFs are books: they turn in the book's own direction; the Comics → Direction setting applies to comics only. */
  private rtl(): boolean {
    if (this.ctx.book.engine === "pdf") return this.ctx.book.direction === "rtl";
    return this.ctx.settings.comic.direction === "rtl";
  }

  private mode(): "single" | "double" | "webtoon" {
    const m = this.ctx.settings.comic.mode;
    if (m === "double") {
      const r = this.root.getBoundingClientRect();
      return r.width > r.height || r.width >= 900 ? "double" : "single";
    }
    return m;
  }

  // ---------- settings / layout ----------
  applySettings(s: ReaderSettings, colors: EngineContext["colors"], keepPage?: number) {
    const page = keepPage ?? this.currentPage();
    this.ctx.settings = s;
    this.ctx.colors = colors;
    if (!this.src) return;
    this.root.style.background = comicBackground(s.comic.background, colors.dark);
    this.root.dataset.dir = this.rtl() ? "rtl" : "ltr";
    this.relayout(page);
  }

  private currentPage(): number {
    if (this.mode() === "webtoon" || this.list) return this.wtPage;
    return this.views[this.vi]?.[0] ?? 0;
  }

  private relayout(page = this.currentPage()) {
    const mode = this.mode();
    this.resetZoom();
    if (mode === "webtoon") {
      this.scroller.hidden = true;
      this.buildWebtoon(page);
      return;
    }
    this.teardownWebtoon();
    this.scroller.hidden = false;
    this.root.style.touchAction = this.ctx.settings.comic.fit === "screen" ? "none" : "pan-x pan-y";
    this.buildViews();
    this.vi = this.viewOf(page);
    this.renderView();
  }

  private wide(i: number) {
    const s = this.src.size(i);
    return !!s && s.w > s.h * 1.1;
  }

  private buildViews() {
    const n = this.src.count;
    const v: number[][] = [];
    if (this.mode() !== "double") {
      for (let i = 0; i < n; i++) v.push([i]);
    } else {
      let i = 0;
      if (this.ctx.settings.comic.coverAlone && n > 0) {
        v.push([0]);
        i = 1;
      }
      while (i < n) {
        if (this.wide(i) || i + 1 >= n || this.wide(i + 1)) {
          v.push([i]);
          i++;
        } else {
          v.push([i, i + 1]);
          i += 2;
        }
      }
    }
    this.views = v;
  }

  private viewOf(page: number) {
    const k = this.views.findIndex((v) => v.includes(page));
    return k < 0 ? 0 : k;
  }

  private ratio(i: number) {
    const s = this.src.size(i);
    return s ? s.h / s.w : DEFAULT_RATIO;
  }

  /** Page rectangles of a view at the current fit, relative to the spread box, plus the box size. */
  private layout(view: number[]): { w: number; h: number; rects: Rect[] } {
    const r = this.root.getBoundingClientRect();
    const SW = r.width;
    const SH = r.height;
    const widths = view.map((i) => 1 / this.ratio(i)); // width at height 1
    const R = widths.reduce((a, b) => a + b, 0);
    const fit = this.ctx.settings.comic.fit;
    let h: number;
    if (fit === "width") h = SW / R;
    else if (fit === "height") h = SH;
    else if (fit === "original") {
      const s = this.src.size(view[0]);
      h = s ? s.h : SH;
    } else h = Math.min(SH, SW / R);
    const order = this.rtl() ? [...view].reverse() : view;
    let x = 0;
    const rects: Rect[] = order.map((i) => {
      const w = h / this.ratio(i);
      const rect = { i, x, y: 0, w, h };
      x += w;
      return rect;
    });
    return { w: x, h, rects };
  }

  private renderView() {
    const view = this.views[this.vi];
    if (!view) return;
    const L = this.layout(view);
    const r = this.root.getBoundingClientRect();
    this.spread.style.width = `${L.w}px`;
    this.spread.style.height = `${L.h}px`;
    this.spread.style.left = `${Math.max(0, (r.width - L.w) / 2)}px`;
    this.spread.style.top = `${Math.max(0, (r.height - L.h) / 2)}px`;
    const keep = new Set<number>();
    for (const rect of L.rects) {
      keep.add(rect.i);
      let img = this.spread.querySelector<HTMLImageElement>(`img[data-i="${rect.i}"]`);
      if (!img) {
        img = document.createElement("img");
        img.dataset.i = String(rect.i);
        img.draggable = false;
        this.spread.append(img);
      }
      Object.assign(img.style, { left: `${rect.x}px`, top: `${rect.y}px`, width: `${rect.w}px`, height: `${rect.h}px` });
      const done = this.done.get(rect.i);
      if (done) {
        if (img.src !== done.url) img.src = done.url;
        img.alt = `第 ${rect.i + 1} 页`;
        img.classList.remove("loading");
      } else {
        // not rendered yet: a transparent placeholder, not a missing src — browsers draw an img without src as a
        // broken image (icon, alt text, border) over the shimmer skeleton
        img.src = BLANK;
        img.alt = "";
        img.classList.add("loading");
        const want = this.vi;
        this.page(rect.i).then(
          () => {
            if (this.vi !== want) return;
            const before = this.views.length;
            if (this.mode() === "double") this.buildViews();
            if (this.views.length !== before) this.vi = this.viewOf(view[0]);
            this.renderView();
          },
          (e) => this.ctx.events.error("page_failed", (e as Error).message),
        );
      }
    }
    for (const img of [...this.spread.querySelectorAll<HTMLImageElement>("img")]) if (!keep.has(Number(img.dataset.i))) img.remove();
    this.scroller.scrollTo({ top: 0, left: this.rtl() ? this.scroller.scrollWidth : 0 });
    this.preload();
    this.report();
  }

  /** A small image of page i for the page grid (object URL, kept until the engine closes). */
  thumbnail(i: number): Promise<string> {
    let t = this.thumbs.get(i);
    if (!t) {
      t = (async () => {
        const held = this.done.get(i);
        const lp = held ?? (await this.src.load(i));
        const w = 180;
        const c = document.createElement("canvas");
        c.width = w;
        c.height = Math.max(1, Math.round((lp.bitmap.height * w) / lp.bitmap.width));
        c.getContext("2d")!.drawImage(lp.bitmap, 0, 0, c.width, c.height);
        if (!held) {
          lp.bitmap.close();
          URL.revokeObjectURL(lp.url);
        }
        const blob: Blob = await new Promise((res, rej) => c.toBlob((b) => (b ? res(b) : rej(new Error("toBlob"))), "image/jpeg", 0.8));
        return URL.createObjectURL(blob);
      })();
      t.catch(() => this.thumbs.delete(i));
      this.thumbs.set(i, t);
    }
    return t;
  }

  private page(i: number): Promise<LoadedPage> {
    let p = this.cache.get(i);
    if (!p) {
      p = this.src.load(i).then((lp) => {
        this.done.set(i, lp);
        // a wide page found while preloading changes how double pages pair up
        if (lp.w > lp.h * 1.1 && this.mode() === "double" && !this.list) {
          const first = this.views[this.vi]?.[0] ?? 0;
          this.buildViews();
          this.vi = this.viewOf(first);
        }
        return lp;
      });
      p.catch(() => this.cache.delete(i));
      this.cache.set(i, p);
    }
    return p;
  }

  private preload() {
    const ahead = Math.max(1, this.ctx.settings.comic.preload);
    const cur = this.currentPage();
    const want = new Set<number>();
    for (let i = cur - 2; i <= cur + 2 + ahead; i++) if (i >= 0 && i < this.src.count) want.add(i);
    for (const i of want) this.page(i).catch(() => {});
    // free pages far away
    const keepRange = ahead + 8;
    for (const [i, lp] of this.done) {
      if (Math.abs(i - cur) > keepRange) {
        lp.bitmap.close();
        URL.revokeObjectURL(lp.url);
        this.done.delete(i);
        this.cache.delete(i);
      }
    }
  }

  private report() {
    const n = this.src.count;
    const page = this.endCard ? n - 1 : this.currentPage();
    const last = this.views.length ? this.views[this.views.length - 1] : [n - 1];
    const atEnd = this.mode() === "webtoon" ? page >= n - 1 : last.includes(page) || this.views[this.vi] === last;
    const fraction = n > 1 ? page / (n - 1) : 1;
    this.ctx.events.relocate({
      locator: { type: "page", page, pages: n, fraction },
      percentage: fraction,
      chapter: this.chapterAtPage(page),
      page: { current: page + 1, total: n },
      atEnd,
      excerpt: `第 ${page + 1} 页`,
    });
  }

  // ---------- turning ----------
  private canGo(forward: boolean) {
    const t = this.vi + (forward ? 1 : -1);
    return t >= 0 && t < this.views.length;
  }

  private async go(vi: number) {
    this.endCard = false;
    this.hideEnd();
    this.vi = Math.max(0, Math.min(this.views.length - 1, vi));
    this.renderView();
  }

  async turn(forward: boolean, animated: boolean) {
    if (this.turning) return;
    if (this.mode() === "webtoon") {
      const h = this.list!.clientHeight;
      this.list!.scrollBy({ top: (forward ? 1 : -1) * h * 0.85, behavior: animated ? "smooth" : "auto" });
      return;
    }
    if (this.endCard) {
      if (!forward) {
        this.endCard = false;
        this.hideEnd();
        this.report();
      }
      return;
    }
    if (!this.canGo(forward)) {
      if (forward) this.showEnd();
      return;
    }
    const target = this.vi + (forward ? 1 : -1);
    const style = this.ctx.settings.comic.turnMode;
    if (!animated || style === "none" || this.zoom.s > 1.01) {
      await this.go(target);
      return;
    }
    this.turning = true;
    try {
      const r = this.root.getBoundingClientRect();
      const fromRight = !this.rtl();
      const t = await this.makeTurn(forward, target, { x: fromRight ? r.right - 2 : r.left + 2, y: r.bottom - 2 }, true);
      this.active = t;
      await t.play();
      await this.go(target);
      await nextFrame();
      t.close();
    } finally {
      this.active = null;
      this.turning = false;
    }
  }

  private async makeTurn(forward: boolean, target: number, grab: Point, tap = false) {
    const r = this.root.getBoundingClientRect();
    const current = this.snapshotCurrent();
    const next = await this.snapshotView(target);
    const style = this.ctx.settings.comic.turnMode === "curl" ? "curl" : "slide";
    const stage = { x: r.left, y: r.top, width: r.width, height: r.height };
    // the curl hinges on the edges of the turning spread when it fits the screen
    const turningView = forward ? this.views[this.vi] : this.views[target];
    const L = this.layout(turningView);
    const fits = L.w <= r.width + 1 && L.h <= r.height + 1 && this.zoom.s <= 1.01;
    const page = fits ? { x: r.left + (r.width - L.w) / 2, y: r.top + (r.height - L.h) / 2, width: L.w, height: L.h } : stage;
    return new CanvasTurn({
      stage,
      canvas: this.ctx.fx,
      style,
      forward,
      fromRight: !this.rtl(),
      grab,
      tap,
      page,
      paper: this.ctx.colors.paper,
      dark: this.ctx.colors.dark,
      current,
      target: next,
    });
  }

  private async beginDrag(forward: boolean, grab: Point): Promise<Drag | null> {
    if (this.endCard) {
      if (!forward) this.turn(false, false);
      return null;
    }
    if (!this.canGo(forward)) {
      if (forward) this.showEnd();
      return null;
    }
    const target = this.vi + (forward ? 1 : -1);
    if (this.ctx.settings.comic.turnMode === "none") {
      // no animation: turn on release, with the same distance / fling rule as the animated modes
      const along = forward === this.rtl() ? 1 : -1;
      const width = this.root.getBoundingClientRect().width || 1;
      return {
        move() {},
        release: async (dx, v) => {
          const fv = v * along;
          if (fv > FLING_VELOCITY || (fv >= -FLING_VELOCITY && (dx * along) / width > COMMIT_DISTANCE)) await this.go(target);
        },
      };
    }
    this.turning = true;
    let t: CanvasTurn;
    try {
      t = await this.makeTurn(forward, target, grab);
    } catch (e) {
      this.turning = false;
      this.ctx.events.error("page_failed", (e as Error).message);
      return null;
    }
    return {
      move: (p) => t.move(p),
      release: async (dx, v) => {
        this.active = t;
        try {
          const commit = t.shouldCommit(dx, v);
          await t.finish(commit, v);
          if (commit) await this.go(target);
          await nextFrame();
          t.close();
        } finally {
          this.active = null;
          this.turning = false;
        }
      },
    };
  }

  /** What the screen shows now, as a stage-sized canvas. */
  private snapshotCurrent(): HTMLCanvasElement {
    const r = this.root.getBoundingClientRect();
    const c = stageCanvas(r.width, r.height, this.ctx.colors.bg);
    const g = c.getContext("2d")!;
    const dpr = c.width / r.width;
    for (const img of this.spread.querySelectorAll<HTMLImageElement>("img")) {
      const lp = this.done.get(Number(img.dataset.i));
      if (!lp) continue;
      const b = img.getBoundingClientRect();
      g.drawImage(lp.bitmap, (b.left - r.left) * dpr, (b.top - r.top) * dpr, b.width * dpr, b.height * dpr);
    }
    return c;
  }

  /** A view as it will appear (scrolled to its start), as a stage-sized canvas. */
  private async snapshotView(vi: number): Promise<HTMLCanvasElement> {
    const view = this.views[vi];
    await Promise.all(view.map((i) => this.page(i)));
    const r = this.root.getBoundingClientRect();
    const L = this.layout(view);
    const c = stageCanvas(r.width, r.height, this.ctx.colors.bg);
    const g = c.getContext("2d")!;
    const dpr = c.width / r.width;
    const ox = Math.max(0, (r.width - L.w) / 2);
    const oy = Math.max(0, (r.height - L.h) / 2);
    const shiftX = this.rtl() && L.w > r.width ? r.width - L.w : 0;
    for (const rect of L.rects) {
      const lp = this.done.get(rect.i);
      if (lp) g.drawImage(lp.bitmap, (ox + shiftX + rect.x) * dpr, (oy + rect.y) * dpr, rect.w * dpr, rect.h * dpr);
    }
    return c;
  }

  private onTap(p: Point) {
    const now = performance.now();
    const near = Math.hypot(p.x - this.lastTap.x, p.y - this.lastTap.y) < 40;
    if (now - this.lastTap.t < DOUBLE_TAP && near && this.ctx.settings.comic.doubleTapZoom) {
      clearTimeout(this.tapTimer);
      this.lastTap.t = 0;
      this.toggleZoom(p);
      return;
    }
    this.lastTap = { t: now, x: p.x, y: p.y };
    clearTimeout(this.tapTimer);
    this.tapTimer = setTimeout(() => {
      const r = this.root.getBoundingClientRect();
      let col = Math.min(2, Math.max(0, Math.floor(((p.x - r.left) / r.width) * 3)));
      const row = Math.min(2, Math.max(0, Math.floor(((p.y - r.top) / r.height) * 3)));
      if (this.rtl()) col = 2 - col; // RTL swaps the turn zones
      if (this.zoom.s > 1.01 || this.webtoonScale > 1.01) {
        this.ctx.events.tap(4, p); // zoomed: taps only toggle the menu
        return;
      }
      this.ctx.events.tap(row * 3 + col, p);
    }, DOUBLE_TAP);
  }

  private onWheel(e: WheelEvent) {
    if (e.ctrlKey) {
      e.preventDefault();
      const r = this.root.getBoundingClientRect();
      const p = { x: e.clientX, y: e.clientY };
      if (this.mode() === "webtoon") this.setWebtoonScale(this.webtoonScale * (e.deltaY < 0 ? 1.1 : 0.9), p);
      else this.setZoom(this.zoom.s * (e.deltaY < 0 ? 1.1 : 0.9), p, r);
      return;
    }
    if (this.mode() === "webtoon" || this.zoom.s > 1.01) return;
    if (this.ctx.settings.comic.fit !== "screen" && this.scroller.scrollHeight > this.scroller.clientHeight + 2) return;
    e.preventDefault();
    const now = performance.now();
    if (now - this.wheelAt < 380 || Math.abs(e.deltaY) + Math.abs(e.deltaX) < 4) return;
    this.wheelAt = now;
    this.turn((Math.abs(e.deltaY) > Math.abs(e.deltaX) ? e.deltaY : e.deltaX) > 0, true);
  }

  // ---------- zoom ----------
  private resetZoom() {
    this.zoom = { s: 1, x: 0, y: 0 };
    this.scroller.style.transform = "";
  }

  private toggleZoom(p: Point) {
    if (this.mode() === "webtoon") {
      this.setWebtoonScale(this.webtoonScale > 1.01 ? 1 : 1.8, p);
      return;
    }
    const r = this.root.getBoundingClientRect();
    this.scroller.style.transition = "transform 220ms cubic-bezier(.2,.8,.2,1)";
    if (this.zoom.s > 1.01) this.resetZoom();
    else this.setZoom(2.2, p, r);
    setTimeout(() => (this.scroller.style.transition = ""), 240);
    this.ctx.events.interacted();
  }

  private setZoom(s: number, p: Point, r: DOMRect) {
    const ns = Math.min(5, Math.max(1, s));
    // keep the point under the finger fixed: p = origin + (q * s + t)
    const ox = p.x - r.left;
    const oy = p.y - r.top;
    const k = ns / this.zoom.s;
    this.zoom.x = ox - (ox - this.zoom.x) * k;
    this.zoom.y = oy - (oy - this.zoom.y) * k;
    this.zoom.s = ns;
    if (ns <= 1.001) this.zoom = { s: 1, x: 0, y: 0 };
    this.clampPan(r);
    this.applyZoom();
  }

  private clampPan(r: DOMRect) {
    const s = this.zoom.s;
    this.zoom.x = Math.min(0, Math.max(r.width - r.width * s, this.zoom.x));
    this.zoom.y = Math.min(0, Math.max(r.height - r.height * s, this.zoom.y));
  }

  private applyZoom() {
    const { s, x, y } = this.zoom;
    this.scroller.style.transformOrigin = "0 0";
    this.scroller.style.transform = s > 1.001 ? `translate(${x}px, ${y}px) scale(${s})` : "";
  }

  private zoomDown(e: PointerEvent) {
    this.pointers.set(e.pointerId, { x: e.clientX, y: e.clientY });
    if (this.pointers.size === 2) {
      const [a, b] = [...this.pointers.values()];
      const mid = { x: (a.x + b.x) / 2, y: (a.y + b.y) / 2 };
      this.pinch = { d0: Math.hypot(a.x - b.x, a.y - b.y), s0: this.mode() === "webtoon" ? this.webtoonScale : this.zoom.s, mid, x0: this.zoom.x, y0: this.zoom.y };
      this.pan = null;
    } else if (this.pointers.size === 1 && this.zoom.s > 1.01 && this.mode() !== "webtoon") {
      this.pan = { id: e.pointerId, x: e.clientX, y: e.clientY, ox: this.zoom.x, oy: this.zoom.y };
    }
  }

  private zoomMove(e: PointerEvent) {
    if (!this.pointers.has(e.pointerId)) return;
    this.pointers.set(e.pointerId, { x: e.clientX, y: e.clientY });
    if (this.pinch && this.pointers.size >= 2) {
      e.preventDefault();
      const [a, b] = [...this.pointers.values()];
      const d = Math.hypot(a.x - b.x, a.y - b.y);
      const target = (this.pinch.s0 * d) / Math.max(1, this.pinch.d0);
      if (this.mode() === "webtoon") this.setWebtoonScale(target, this.pinch.mid);
      else this.setZoom(target, this.pinch.mid, this.root.getBoundingClientRect());
      return;
    }
    if (this.pan && e.pointerId === this.pan.id) {
      e.preventDefault();
      this.zoom.x = this.pan.ox + (e.clientX - this.pan.x);
      this.zoom.y = this.pan.oy + (e.clientY - this.pan.y);
      this.clampPan(this.root.getBoundingClientRect());
      this.applyZoom();
    }
  }

  private zoomUp(e: PointerEvent) {
    this.pointers.delete(e.pointerId);
    if (this.pointers.size < 2 && this.pinch) {
      this.pinch = null;
      this.ctx.events.interacted();
    }
    if (this.pan?.id === e.pointerId) this.pan = null;
  }

  // ---------- webtoon ----------
  private buildWebtoon(page: number) {
    this.teardownWebtoon();
    const list = el("div", "webtoon");
    this.list = list;
    this.root.append(list);
    this.root.style.touchAction = "pan-y";
    const gap = this.ctx.settings.comic.webtoonGap;
    for (let i = 0; i < this.src.count; i++) {
      const d = el("div", "wt-page");
      d.dataset.i = String(i);
      d.style.marginBottom = `${gap}px`;
      list.append(d);
    }
    this.sizeWebtoon();
    this.io = new IntersectionObserver(
      (entries) => {
        for (const en of entries) {
          if (!en.isIntersecting) continue;
          const d = en.target as HTMLElement;
          const i = Number(d.dataset.i);
          this.fillWebtoonPage(d, i);
        }
      },
      { root: list, rootMargin: `${Math.max(1, this.ctx.settings.comic.preload) * 100}% 0px` },
    );
    for (const d of list.children) this.io.observe(d);
    list.addEventListener("scroll", () => {
      cancelAnimationFrame(this.scrollRaf);
      this.scrollRaf = requestAnimationFrame(() => this.onWebtoonScroll());
    }, { passive: true });
    const target = list.children[page] as HTMLElement | undefined;
    if (target) list.scrollTop = target.offsetTop;
    this.wtPage = page;
    this.report();
  }

  private colWidth() {
    const r = this.root.getBoundingClientRect();
    return Math.min(r.width, 900) * this.webtoonScale;
  }

  private sizeWebtoon() {
    if (!this.list) return;
    const w = this.colWidth();
    for (const d of this.list.children as HTMLCollectionOf<HTMLElement>) {
      const i = Number(d.dataset.i);
      d.style.width = `${w}px`;
      d.style.height = `${Math.round(w * this.ratio(i))}px`;
    }
  }

  private fillWebtoonPage(d: HTMLElement, i: number) {
    if (d.querySelector("img")) return;
    d.classList.add("loading");
    this.page(i).then(
      (lp) => {
        if (!this.list || !d.isConnected) return;
        const before = d.getBoundingClientRect().height;
        const img = document.createElement("img");
        img.src = lp.url;
        img.draggable = false;
        img.alt = `第 ${i + 1} 页`;
        d.replaceChildren(img);
        d.classList.remove("loading");
        const h = Math.round(this.colWidth() * (lp.h / lp.w));
        d.style.height = `${h}px`;
        // pages above the viewport that grow must not push the reading position
        if (d.offsetTop < this.list.scrollTop) this.list.scrollTop += h - before;
      },
      (e) => {
        d.classList.remove("loading");
        d.classList.add("failed");
        d.textContent = (e as Error).message;
      },
    );
  }

  private onWebtoonScroll() {
    const list = this.list;
    if (!list) return;
    const y = list.scrollTop + list.clientHeight * 0.3;
    let lo = 0;
    let hi = list.children.length - 1;
    while (lo < hi) {
      const mid = (lo + hi + 1) >> 1;
      if ((list.children[mid] as HTMLElement).offsetTop <= y) lo = mid;
      else hi = mid - 1;
    }
    if (lo !== this.wtPage) {
      this.wtPage = lo;
      this.preloadWebtoon();
      this.report();
    }
    if (list.scrollTop + list.clientHeight >= list.scrollHeight - 2 && this.wtPage !== this.src.count - 1) {
      this.wtPage = this.src.count - 1;
      this.report();
    }
  }

  private preloadWebtoon() {
    // free decoded pages far from the reading position; their boxes keep their height
    const keepRange = Math.max(1, this.ctx.settings.comic.preload) + 10;
    for (const [i, lp] of this.done) {
      if (Math.abs(i - this.wtPage) > keepRange) {
        const d = this.list?.children[i] as HTMLElement | undefined;
        d?.replaceChildren();
        lp.bitmap.close();
        URL.revokeObjectURL(lp.url);
        this.done.delete(i);
        this.cache.delete(i);
      }
    }
  }

  private setWebtoonScale(s: number, p: Point) {
    const list = this.list;
    if (!list) return;
    const ns = Math.min(3, Math.max(1, s));
    const r = list.getBoundingClientRect();
    const oy = p.y - r.top;
    const ox = p.x - r.left;
    const fy = (list.scrollTop + oy) / Math.max(1, list.scrollHeight);
    const fx = (list.scrollLeft + ox) / Math.max(1, list.scrollWidth);
    this.webtoonScale = ns;
    this.sizeWebtoon();
    list.scrollTop = fy * list.scrollHeight - oy;
    list.scrollLeft = fx * list.scrollWidth - ox;
    list.classList.toggle("zoomed", ns > 1.01);
  }

  private teardownWebtoon() {
    this.io?.disconnect();
    this.io = null;
    this.list?.remove();
    this.list = null;
    this.webtoonScale = 1;
  }

  // ---------- end of book ----------
  private showEnd() {
    this.endCard = true;
    this.ctx.pageEl.querySelector(".comic-end")?.classList.add("show");
    this.report();
  }

  private hideEnd() {
    this.ctx.pageEl.querySelector(".comic-end")?.classList.remove("show");
  }

  // ---------- Engine ----------
  async goto(target: Locator | { href: string } | { fraction: number }) {
    let page = 0;
    if ("href" in target && !("type" in target)) {
      const m = /#page=(\d+)/.exec(target.href);
      if (!m) return;
      page = Number(m[1]);
    } else if ("type" in target && target.type === "page") page = target.page;
    else page = Math.round(target.fraction * (this.src.count - 1));
    page = Math.max(0, Math.min(this.src.count - 1, page));
    if (this.mode() === "webtoon") {
      const d = this.list?.children[page] as HTMLElement | undefined;
      if (d && this.list) this.list.scrollTop = d.offsetTop;
      this.wtPage = page;
      this.report();
      return;
    }
    await this.go(this.viewOf(page));
  }

  toc(): TocItem[] {
    return this.src?.toc() ?? [];
  }

  private chapterAtPage(page: number): string | null {
    let label: string | null = null;
    const walk = (items: TocItem[]) => {
      for (const t of items) {
        const m = /#page=(\d+)/.exec(t.href);
        if (m && Number(m[1]) <= page) label = t.label;
        if (t.children) walk(t.children);
      }
    };
    walk(this.toc());
    return label;
  }

  chapterAt(fraction: number): string | null {
    const n = this.src?.count ?? 1;
    const page = Math.round(fraction * (n - 1));
    return this.chapterAtPage(page) ?? `第 ${page + 1} 页`;
  }

  currentHref(): string | null {
    return null;
  }

  setAnnotations(_list: Annotation[]) {}

  bookmarksHere(list: Annotation[]): Annotation[] {
    const view = this.mode() === "webtoon" ? [this.wtPage] : this.views[this.vi] ?? [];
    return list.filter((a) => a.kind === "bookmark" && a.locator.type === "page" && view.includes(a.locator.page));
  }

  resize() {
    this.relayout();
  }

  destroy() {
    this.controller.destroy();
    this.resizeObs.disconnect();
    this.teardownWebtoon();
    for (const lp of this.done.values()) {
      lp.bitmap.close();
      URL.revokeObjectURL(lp.url);
    }
    this.done.clear();
    this.cache.clear();
    for (const t of this.thumbs.values()) t.then((u) => URL.revokeObjectURL(u), () => undefined);
    this.thumbs.clear();
    this.src?.destroy();
    this.root.replaceChildren();
    this.root.classList.remove("comic");
  }
}

function el(tag: string, cls: string) {
  const e = document.createElement(tag);
  e.className = cls;
  return e;
}

function stageCanvas(w: number, h: number, bg: string) {
  const dpr = Math.min(window.devicePixelRatio || 1, 2.5);
  const c = document.createElement("canvas");
  c.width = Math.round(w * dpr);
  c.height = Math.round(h * dpr);
  const g = c.getContext("2d")!;
  g.fillStyle = bg;
  g.fillRect(0, 0, c.width, c.height);
  return c;
}

const nextFrame = () => new Promise<void>((r) => requestAnimationFrame(() => r()));

/** The colour behind comic and PDF pages: black or white only (settings Display → Background). */
export function comicBackground(b: ReaderSettings["comic"]["background"], dark: boolean): string {
  return b === "black" || (b === "auto" && dark) ? "#000000" : "#FFFFFF";
}
