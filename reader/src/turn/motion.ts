// Finger → turn state mapping and the settle animation, shared by every turn renderer.
// u is the turn's completion: 0 = nothing turned yet, 1 = the turn is done.
import { clampTouch, curlShape, type CurlShape } from "./curlGeometry";
import type { PageRect, Point } from "./types";

export type TurnStyle = "curl" | "slide" | "cover";

export interface TurnFrame {
  u: number;
  /** curl only */
  shape: CurlShape | null;
  /** slide/cover: x offset (px) of the moving layer. Forward moves the old page out; backward brings the new page in. */
  offset: number;
}

export interface MotionOptions {
  style: TurnStyle;
  forward: boolean;
  /** Turning edge is on the right (LTR forward). RTL books turn from the left. */
  fromRight: boolean;
  page: PageRect;
  grab: Point;
  /** Tap turns: no grab point, curl from the bottom corner with a lift. */
  tap?: boolean;
}

// Release rule, after StPageFlip (turn past a set distance or on a quick swipe) and Legado (a finger last moving
// back cancels): back-moving finger → cancel; a real flick → turn; otherwise turn past a third of the width.
const COMMIT_DISTANCE = 0.33; // of the page width
const FLING_VELOCITY = 0.45; // px/ms along the turn: a deliberate flick
const BACK_VELOCITY = 0.12; // px/ms against the turn at release: the finger was taking it back
// Fold tilt: vertical finger travel counts TILT times, at most TILT × the turn's travel (see drag).
const TILT = 0.6;

/** The release rule for every turn style. travel: finger travel (px) and velocity (px/ms), both positive in the
 * direction that completes the turn. */
export function commitTurn(travel: number, velocity: number, width: number): boolean {
  if (velocity < -BACK_VELOCITY) return false;
  if (velocity > FLING_VELOCITY) return true;
  return travel / width > COMMIT_DISTANCE;
}

const easeOut = (t: number) => 1 - Math.pow(1 - t, 3);

export class TurnMotion {
  u = 0;
  private yoff = 0;
  /** The point of the page that follows the finger: on the turning edge, at the grab height (tap turns: the bottom
   * corner). The fold is the perpendicular bisector of this point and where it is pulled to, so a drag that starts
   * anywhere can tilt the fold either way until the finger lets go, and near a corner it lifts the corner. */
  private corner: Point;
  private s: number; // +1 when the turning edge is on the right
  private edge: number;
  private raf = 0;
  /** A new touch arrived while this turn animates: finish on the next frame. */
  private rush = false;

  constructor(
    private o: MotionOptions,
    private draw: (f: TurnFrame) => void,
  ) {
    const { page, grab } = o;
    this.s = o.fromRight ? 1 : -1;
    this.edge = o.fromRight ? page.x + page.width : page.x;
    const y = o.tap ? page.y + page.height : Math.min(page.y + page.height, Math.max(page.y, grab.y));
    this.corner = { x: this.edge, y };
  }

  get width() {
    return this.o.page.width;
  }

  /** Finger moved: dx, dy relative to the grab point. */
  drag(dx: number, dy: number) {
    const W = this.width;
    const along = -this.s * dx; // > 0: the finger moves the way a forward turn goes
    const span = this.o.style === "curl" ? 2 * W : W; // a curl's corner travels two page widths
    this.u = this.o.forward ? along / span : -along / span;
    this.u = Math.min(1, Math.max(0, this.u));
    // Capped by the turn's own travel (not the finger's dx: a finger back past its start leaves the page flat instead
    // of folding it along a horizontal line), and phased in over the first half of the width: the fold spans the
    // whole page, so a few px of jitter on a short travel would swing its far end by hundreds of px.
    const travel = this.u * span;
    const lim = TILT * travel * Math.min(1, travel / (W / 2));
    this.yoff = this.o.tap ? 0 : Math.max(-lim, Math.min(lim, TILT * dy));
    this.render();
  }

  /** Decide on release. velocity: px/ms along x. */
  shouldCommit(dx: number, velocity: number): boolean {
    const along = this.o.forward ? -this.s : this.s; // finger direction that completes the turn
    return commitTurn(dx * along, velocity * along, this.width);
  }

  frame(): TurnFrame {
    const { page, style, forward } = this.o;
    const W = page.width;
    if (style === "curl") {
      // Forward: the current page's corner travels from the edge to one page width past the hinge.
      // Backward: the previous page's corner comes back from there to the edge.
      const turned = forward ? this.u : 1 - this.u;
      const x = this.edge - this.s * 2 * W * turned;
      let y = this.corner.y + this.yoff;
      if (this.o.tap) y = this.corner.y - page.height * 0.14 * Math.sin(Math.PI * turned);
      const t = clampTouch({ x, y }, this.corner, page);
      return { u: this.u, shape: curlShape(t, this.corner, page), offset: 0 };
    }
    const offset = forward ? -this.s * W * this.u : -this.s * W * (1 - this.u);
    return { u: this.u, shape: null, offset };
  }

  render() {
    this.draw(this.frame());
  }

  /** Animate u to 1 (commit) or 0 (cancel). */
  settle(commit: boolean, velocity = 0): Promise<void> {
    cancelAnimationFrame(this.raf);
    const from = this.u;
    const to = commit ? 1 : 0;
    const yFrom = this.yoff;
    const dist = Math.abs(to - from);
    const speed = Math.abs(velocity) / this.width; // u per ms (roughly)
    const base = this.o.style === "curl" ? 340 : 240;
    const duration = Math.max(90, Math.min(base, dist * base * (speed > 0.0005 ? 0.55 : 1)));
    return new Promise((resolve) => {
      const t0 = performance.now();
      const step = (now: number) => {
        const t = this.rush ? 1 : Math.min(1, (now - t0) / duration);
        const e = easeOut(t);
        this.u = from + (to - from) * e;
        this.yoff = yFrom * (1 - e);
        this.render();
        if (t < 1) this.raf = requestAnimationFrame(step);
        else resolve();
      };
      this.raf = requestAnimationFrame(step);
    });
  }

  /** A complete turn without a finger (tap zones, keys). */
  play(): Promise<void> {
    this.u = 0;
    const duration = this.o.style === "curl" ? 420 : 260;
    return new Promise((resolve) => {
      const t0 = performance.now();
      const step = (now: number) => {
        const t = this.rush ? 1 : Math.min(1, (now - t0) / duration);
        this.u = this.o.style === "curl" ? 0.5 - Math.cos(Math.PI * t) / 2 : easeOut(t);
        this.render();
        if (t < 1) this.raf = requestAnimationFrame(step);
        else resolve();
      };
      this.raf = requestAnimationFrame(step);
    });
  }

  /** Jump to the end of the running animation (the reader is touched again mid-turn). */
  hurry() {
    this.rush = true;
  }

  stop() {
    cancelAnimationFrame(this.raf);
  }
}
