// Page turns for reflowable text (docs/READER.md §5). The text lives in iframes, so its pixels cannot be read;
// the View Transitions API gives us a snapshot of the old page (::view-transition-old) above or below the live
// new page (::view-transition-new). Curl clips the turning layer to the fold polygon and paints the flap and
// shadows on an overlay canvas that has its own transition name (its new layer is live, so it redraws per frame).
import { polygonCss } from "./curlGeometry";
import { TurnMotion, type TurnFrame, type TurnStyle } from "./motion";
import { fitCanvas, paintCurl } from "./paint";
import type { PageRect, Point, TurnRenderer } from "./types";

const PAGE = "bh-page";
const FX = "bh-fx";
const HOLD = 1e7; // ms; the holder animations keep the transition alive until we finish it

export const viewTransitionsSupported = () => typeof document.startViewTransition === "function";

let styleInjected = false;
function injectStyles() {
  if (styleInjected) return;
  styleInjected = true;
  const s = document.createElement("style");
  s.textContent = `
  :root { view-transition-name: none; }
  .bh-vt::view-transition { pointer-events: none; }
  .bh-vt::view-transition-group(*),
  .bh-vt::view-transition-image-pair(*),
  .bh-vt::view-transition-old(*),
  .bh-vt::view-transition-new(*) { animation: none; mix-blend-mode: normal; }
  .bh-vt::view-transition-group(${FX}) { z-index: 3; }
  /* the reader chrome (bars, brightness dim) stays above the turning page instead of vanishing under it */
  .bh-vt .dim { view-transition-name: bh-dim; }
  .bh-vt .bar.top { view-transition-name: bh-bar-top; }
  .bh-vt .bar.bottom { view-transition-name: bh-bar-bottom; }
  .bh-vt::view-transition-group(bh-dim) { z-index: 4; }
  .bh-vt::view-transition-group(bh-bar-top), .bh-vt::view-transition-group(bh-bar-bottom) { z-index: 5; }
  .bh-vt::view-transition-old(bh-dim), .bh-vt::view-transition-old(bh-bar-top), .bh-vt::view-transition-old(bh-bar-bottom) { display: none; }
  .bh-vt::view-transition-old(${FX}) { display: none; }
  .bh-vt::view-transition-old(${PAGE}), .bh-vt::view-transition-new(${PAGE}) { background: var(--bh-page-bg, Canvas); }
  .bh-vt-fwd::view-transition-old(${PAGE}) { z-index: 2; }
  .bh-vt-back::view-transition-new(${PAGE}) { z-index: 2; }
  .bh-vt-slide.bh-vt-fwd::view-transition-old(${PAGE}), .bh-vt-cover.bh-vt-fwd::view-transition-old(${PAGE}),
  .bh-vt-slide.bh-vt-back::view-transition-new(${PAGE}), .bh-vt-cover.bh-vt-back::view-transition-new(${PAGE}) {
    box-shadow: 0 0 22px rgba(0,0,0,.28);
  }`;
  document.head.append(s);
}

export interface VTTurnOptions {
  pageEl: HTMLElement;
  fx: HTMLCanvasElement;
  style: TurnStyle;
  forward: boolean;
  fromRight: boolean;
  grab: Point;
  tap?: boolean;
  paper: string;
  dark: boolean;
  /** Change the live page. Resolves false when there is nothing to turn to. */
  update: () => Promise<boolean>;
  /** Go back to where the turn started (cancelled drag). */
  revert: () => Promise<void>;
  onThreshold?: () => void;
}

export class ViewTransitionTurn implements TurnRenderer {
  private vt: ViewTransition | null = null;
  private anims: Animation[] = [];
  private oldAnim: Animation | null = null;
  private newAnim: Animation | null = null;
  private motion: TurnMotion;
  private page: PageRect;
  private ready = false;
  private pending: Point | null = null;
  private ctx: CanvasRenderingContext2D | null = null;

  constructor(private o: VTTurnOptions) {
    injectStyles();
    const r = o.pageEl.getBoundingClientRect();
    this.page = { x: r.left, y: r.top, width: r.width, height: r.height };
    this.motion = new TurnMotion(
      { style: o.style, forward: o.forward, fromRight: o.fromRight, page: this.page, grab: o.grab, tap: o.tap },
      (f) => this.draw(f),
      o.onThreshold,
    );
  }

  /** Starts the transition and changes the page underneath. False: nothing to turn to (or no animation possible). */
  async start(): Promise<boolean> {
    const { pageEl, fx, style, forward } = this.o;
    const root = document.documentElement;
    root.classList.add("bh-vt", `bh-vt-${style}`, forward ? "bh-vt-fwd" : "bh-vt-back");
    pageEl.style.setProperty("view-transition-name", PAGE);
    fx.style.setProperty("view-transition-name", FX);
    this.ctx = fitCanvas(fx, this.page.width, this.page.height);
    fx.style.left = `${this.page.x}px`;
    fx.style.top = `${this.page.y}px`;
    fx.style.display = "block";
    let changed = false;
    try {
      this.vt = document.startViewTransition(async () => {
        changed = await this.o.update();
      });
      await this.vt.updateCallbackDone;
      if (!changed) {
        this.vt.skipTransition();
        await this.cleanup();
        return false;
      }
      await this.vt.ready;
    } catch (e) {
      console.warn("[reader] page turn animation skipped:", e);
      await this.cleanup();
      return changed ? true : false;
    }
    const hold = (pseudo: string) =>
      root.animate([{ opacity: 1 }, { opacity: 1 }], { duration: HOLD, fill: "both", pseudoElement: pseudo });
    this.oldAnim = hold(`::view-transition-old(${PAGE})`);
    this.newAnim = hold(`::view-transition-new(${PAGE})`);
    this.anims = [this.oldAnim, this.newAnim];
    this.ready = true;
    this.motion.render();
    if (this.pending) this.move(this.pending);
    return true;
  }

  move(p: Point) {
    if (!this.ready) {
      this.pending = p;
      return;
    }
    const g = this.o.grab;
    this.motion.drag(p.x - g.x, p.y - g.y);
  }

  shouldCommit(dx: number, v: number) {
    return this.motion.shouldCommit(dx, v);
  }

  async finish(commit: boolean, velocity: number) {
    if (!this.ready) {
      // the transition never got going: settle without animation
      if (!commit) await this.o.revert();
      await this.cleanup();
      return;
    }
    await this.motion.settle(commit, velocity);
    if (!commit) await this.o.revert();
    await this.end();
  }

  async play() {
    if (!this.ready) return;
    await this.motion.play();
    await this.end();
  }

  private draw(f: TurnFrame) {
    if (!this.ready || !this.ctx) return;
    const { style, forward } = this.o;
    const W = this.page.width;
    const s = this.o.fromRight ? 1 : -1;
    const ctx = this.ctx;
    ctx.clearRect(0, 0, this.page.width, this.page.height);
    if (style === "curl" && f.shape) {
      // shapes are in stage coordinates; the pseudo layers are in page coordinates
      const origin = { x: this.page.x, y: this.page.y };
      const clip = polygonCss(f.shape.visible, origin);
      const turning = forward ? this.oldAnim : this.newAnim;
      setKeyframes(turning, [{ clipPath: clip }, { clipPath: clip }]);
      ctx.save();
      ctx.translate(-origin.x, -origin.y);
      paintCurl(ctx, { shape: f.shape, page: this.page, paper: this.o.paper, dark: this.o.dark });
      ctx.restore();
      return;
    }
    // slide / cover: the moving layer is the old page going forward, the new page coming back
    const moving = forward ? this.oldAnim : this.newAnim;
    const other = forward ? this.newAnim : this.oldAnim;
    const x = f.offset;
    setKeyframes(moving, [{ transform: `translateX(${x}px)` }, { transform: `translateX(${x}px)` }]);
    if (style === "slide") {
      const ox = x + s * W; // slide: the other page travels next to it; cover: it stays still
      setKeyframes(other, [{ transform: `translateX(${ox}px)` }, { transform: `translateX(${ox}px)` }]);
    }
  }

  private async end() {
    for (const a of this.anims) a.cancel();
    try {
      await this.vt?.finished;
    } catch {
      /* skipped */
    }
    await this.cleanup();
  }

  private async cleanup() {
    const root = document.documentElement;
    root.classList.remove("bh-vt", "bh-vt-curl", "bh-vt-slide", "bh-vt-cover", "bh-vt-fwd", "bh-vt-back");
    this.o.pageEl.style.removeProperty("view-transition-name");
    this.o.fx.style.removeProperty("view-transition-name");
    this.ctx?.clearRect(0, 0, this.page.width, this.page.height);
    this.motion.stop();
    this.ready = false;
  }
}

function setKeyframes(a: Animation | null, frames: Keyframe[]) {
  const effect = a?.effect as KeyframeEffect | null | undefined;
  effect?.setKeyframes(frames);
}
