// Page turns for reflowable text (docs/READER.md §5) with live DOM layers: no snapshots, so text stays text.
// Two full-page layers take part: `live` (the reader's page, whose book view changes page) and `ghost` (a second
// book view kept on the page the turn starts from). At the start the ghost covers the live page, the live page
// changes underneath, then the layer that moves is driven per frame:
//   slide / cover — translate3d on whole device pixels; curl — clip-path along the fold, with the flap (back of
//   the paper) and shadows as gradient layers above (turn/curlDom.ts, no text on them).
// When the turn ends every transform, clip and will-change is removed, so the page at rest is plain DOM again and
// the browser renders its text at full resolution.
import { CurlDom } from "./curlDom";
import { polygonCss } from "./curlGeometry";
import { TurnMotion, type TurnFrame, type TurnStyle } from "./motion";
import type { PageRect, Point, TurnRenderer } from "./types";

export interface LayerTurnOptions {
  /** The reader's page (holds the main book view). */
  live: HTMLElement;
  /** Same box, holds the second book view, already showing the page the turn starts from. */
  ghost: HTMLElement;
  /** The stage the curl's flap layers go into (above both pages, under the reader chrome). */
  stage: HTMLElement;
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
}

/** Device-pixel rounding: a layer moved by whole device pixels keeps its text on the pixel grid. */
const snap = (x: number) => {
  const d = window.devicePixelRatio || 1;
  return Math.round(x * d) / d;
};

const SHADOW = "0 0 22px rgba(0,0,0,.28)";

export class LayerTurn implements TurnRenderer {
  private motion: TurnMotion;
  private page: PageRect;
  private ready = false;
  private pending: Point | null = null;
  private curl: CurlDom | null = null;
  /** The layer that moves (slide/cover) or is clipped (curl): the old page forward, the new page backward. */
  private moving: HTMLElement;
  private other: HTMLElement;

  constructor(private o: LayerTurnOptions) {
    const r = o.live.getBoundingClientRect();
    this.page = { x: r.left, y: r.top, width: r.width, height: r.height };
    this.moving = o.forward ? o.ghost : o.live;
    this.other = o.forward ? o.live : o.ghost;
    this.motion = new TurnMotion(
      { style: o.style, forward: o.forward, fromRight: o.fromRight, page: this.page, grab: o.grab, tap: o.tap },
      (f) => this.draw(f),
    );
  }

  /** Covers the page with the ghost and changes the live page underneath. False: nothing to turn to. */
  async start(): Promise<boolean> {
    const { live, ghost } = this.o;
    ghost.style.visibility = "visible";
    ghost.style.zIndex = "2";
    live.style.zIndex = "1";
    let changed = false;
    try {
      changed = await this.o.update();
    } catch (e) {
      console.warn("[reader] page turn failed:", e);
    }
    if (!changed) {
      this.cleanup();
      return false;
    }
    // curl: own layers too (transform), so a clip-path change per frame only redraws the clip, not the page's text
    for (const el of [live, ghost]) el.style.willChange = this.o.style === "curl" ? "transform, clip-path" : "transform";
    if (this.o.style === "curl") this.curl = new CurlDom(this.o.stage, this.page, this.o.paper, this.o.dark);
    this.ready = true;
    // backward: the incoming (live) page is the moving layer; place it at u = 0 before it goes on top
    this.motion.render();
    if (!this.o.forward) {
      ghost.style.zIndex = "1";
      live.style.zIndex = "2";
    }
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
      if (!commit) await this.o.revert();
      this.cleanup();
      return;
    }
    await this.motion.settle(commit, velocity);
    if (!commit) {
      // the page the turn started from is on the ghost: cover the live page with it while the live page goes back
      this.o.ghost.style.zIndex = "2";
      this.o.live.style.zIndex = "1";
      this.reset(this.o.ghost);
      await this.o.revert();
    }
    this.cleanup();
  }

  /** Finish the running animation now. */
  hurry() {
    this.motion.hurry();
  }

  async play() {
    if (!this.ready) return;
    await this.motion.play();
    this.cleanup();
  }

  private draw(f: TurnFrame) {
    if (!this.ready) return;
    const { style } = this.o;
    if (style === "curl") {
      if (!f.shape) return;
      // shapes are in stage coordinates; the layers' clip-path is in their own box
      this.moving.style.clipPath = polygonCss(f.shape.visible, this.page);
      this.curl?.draw(f.shape, this.o.dark);
      return;
    }
    const W = this.page.width;
    const s = this.o.fromRight ? 1 : -1;
    const x = snap(f.offset);
    this.moving.style.transform = `translate3d(${x}px,0,0)`;
    this.moving.style.boxShadow = SHADOW;
    // slide: the other page travels next to the moving one; cover: it stays still
    if (style === "slide") this.other.style.transform = `translate3d(${snap(x + s * W)}px,0,0)`;
  }

  private reset(el: HTMLElement) {
    el.style.transform = "";
    el.style.clipPath = "";
    el.style.boxShadow = "";
    el.style.willChange = "";
  }

  /** Back to rest: no transforms, clips or layer hints left, the ghost hidden under the page. */
  private cleanup() {
    const { live, ghost } = this.o;
    this.motion.stop();
    this.reset(live);
    this.reset(ghost);
    live.style.zIndex = "";
    ghost.style.zIndex = "";
    ghost.style.visibility = "";
    this.curl?.destroy();
    this.curl = null;
    this.ready = false;
  }
}
