// Finger → turn state mapping and the settle animation, shared by every turn renderer.
// u is the turn's completion: 0 = nothing turned yet, 1 = the turn is done.
import { clampTouch, curlShape, nearestCorner, type CurlShape } from "./curlGeometry";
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

export const COMMIT_DISTANCE = 0.22; // of the page width
export const FLING_VELOCITY = 0.3; // px/ms

const easeOut = (t: number) => 1 - Math.pow(1 - t, 3);

export class TurnMotion {
  u = 0;
  private yoff = 0;
  private corner: Point;
  private flatDrag: boolean;
  private s: number; // +1 when the turning edge is on the right
  private edge: number;
  private raf = 0;
  crossedThreshold = false;

  constructor(
    private o: MotionOptions,
    private draw: (f: TurnFrame) => void,
    private onThreshold?: () => void,
  ) {
    const { page, grab } = o;
    this.s = o.fromRight ? 1 : -1;
    this.edge = o.fromRight ? page.x + page.width : page.x;
    const third = page.height / 3;
    this.flatDrag = o.tap || (grab.y > page.y + third && grab.y < page.y + 2 * third);
    const c = nearestCorner(grab, page, o.fromRight);
    this.corner = o.tap || this.flatDrag ? { x: this.edge, y: page.y + page.height } : c;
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
    this.yoff = this.flatDrag ? 0 : dy;
    const travelled = Math.abs(dx) / W;
    if (!this.crossedThreshold && travelled > COMMIT_DISTANCE) {
      this.crossedThreshold = true;
      this.onThreshold?.();
    } else if (this.crossedThreshold && travelled < COMMIT_DISTANCE * 0.8) this.crossedThreshold = false;
    this.render();
  }

  /** Decide on release. velocity: px/ms along x. */
  shouldCommit(dx: number, velocity: number): boolean {
    const along = this.o.forward ? -this.s : this.s; // finger direction that completes the turn
    const v = velocity * along;
    if (v < -FLING_VELOCITY) return false;
    if (v > FLING_VELOCITY) return true;
    return (dx * along) / this.width > COMMIT_DISTANCE;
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
    const base = this.o.style === "curl" ? 420 : 300;
    const duration = Math.max(120, Math.min(base, dist * base * (speed > 0.0005 ? 0.7 : 1)));
    return new Promise((resolve) => {
      const t0 = performance.now();
      const step = (now: number) => {
        const t = Math.min(1, (now - t0) / duration);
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
    const duration = this.o.style === "curl" ? 520 : 320;
    return new Promise((resolve) => {
      const t0 = performance.now();
      const step = (now: number) => {
        const t = Math.min(1, (now - t0) / duration);
        this.u = this.o.style === "curl" ? 0.5 - Math.cos(Math.PI * t) / 2 : easeOut(t);
        this.render();
        if (t < 1) this.raf = requestAnimationFrame(step);
        else resolve();
      };
      this.raf = requestAnimationFrame(step);
    });
  }

  stop() {
    cancelAnimationFrame(this.raf);
  }
}
