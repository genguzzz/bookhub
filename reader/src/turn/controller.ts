// Pointer gestures for paged reading (docs/READER.md §5): tap zones, horizontal drags that follow the finger,
// fling velocity, long-press left alone (text selection). Listens on the top document and on every book iframe;
// coordinates are converted to the top document.
import type { Point } from "./types";

export interface Drag {
  move(p: Point): void;
  /** dx: total finger travel along x; velocity px/ms. */
  release(dx: number, velocity: number): Promise<void>;
}

export interface GestureHost {
  /** Paged mode with drag turns enabled (not scroll/webtoon, not zoomed). */
  canDrag(pointerType: string, p: Point, target: EventTarget | null): boolean;
  /** Start a turn that follows the finger. null: nothing to turn to. */
  beginDrag(forward: boolean, grab: Point): Promise<Drag | null>;
  tap(p: Point, target: EventTarget | null, pointerType: string): void;
  /** Right-to-left page progression: swiping right goes forward. */
  rtl(): boolean;
  /** A text selection is in progress: no turns. */
  selecting(): boolean;
  /** The grab point is a page corner in curl mode: a diagonal pull (up to ~70° off horizontal) curls it. */
  cornerGrab?(p: Point): boolean;
  /** A touch started while a turn still animates: finish that animation now, so the next swipe is not lost. */
  hurry?(): void;
}

/** Corner zone of a page rect for cornerGrab: the outer 30 % of the width and the top/bottom 25 % of the height. */
export function inCorner(r: DOMRect, p: Point): boolean {
  const fx = (p.x - r.left) / r.width;
  const fy = (p.y - r.top) / r.height;
  return (fx < 0.3 || fx > 0.7) && (fy < 0.25 || fy > 0.75);
}

interface Track {
  id: number;
  type: string;
  x0: number;
  y0: number;
  t0: number;
  x: number;
  y: number;
  target: EventTarget | null;
  state: "pending" | "drag" | "ignore";
  drag: Promise<Drag | null> | null;
  samples: { x: number; t: number }[];
}

const SLOP = 8;
const SLANT = 0.47; // |dx| / |dy| at which a move counts as a turn (~65° off horizontal)
const LONG_PRESS = 420;

/** Event coordinates in the top document, walking up through iframes. */
export function topPoint(e: MouseEvent): Point {
  let x = e.clientX;
  let y = e.clientY;
  let w = (e.view ?? (e.target as Node | null)?.ownerDocument?.defaultView ?? null) as Window | null;
  while (w && w !== window) {
    const fe = w.frameElement as HTMLElement | null;
    if (!fe) break;
    const r = fe.getBoundingClientRect();
    x += r.left + fe.clientLeft;
    y += r.top + fe.clientTop;
    w = w.parent;
  }
  return { x, y };
}

export class TurnController {
  private track: Track | null = null;
  private busy = false;
  private detachers: (() => void)[] = [];

  constructor(private host: GestureHost) {}

  attach(target: Document | HTMLElement) {
    const opts = { passive: false } as AddEventListenerOptions;
    const down = (e: Event) => this.down(e as PointerEvent);
    const move = (e: Event) => this.move(e as PointerEvent);
    const up = (e: Event) => this.up(e as PointerEvent, false);
    const cancel = (e: Event) => this.up(e as PointerEvent, true);
    const touchmove = (e: Event) => {
      if (this.track?.state === "drag") e.preventDefault();
    };
    target.addEventListener("pointerdown", down, opts);
    target.addEventListener("pointermove", move, opts);
    target.addEventListener("pointerup", up, opts);
    target.addEventListener("pointercancel", cancel, opts);
    target.addEventListener("touchmove", touchmove, opts);
    const off = () => {
      target.removeEventListener("pointerdown", down);
      target.removeEventListener("pointermove", move);
      target.removeEventListener("pointerup", up);
      target.removeEventListener("pointercancel", cancel);
      target.removeEventListener("touchmove", touchmove);
    };
    this.detachers.push(off);
    return off;
  }

  destroy() {
    this.detachers.forEach((d) => d());
    this.detachers = [];
  }

  private down(e: PointerEvent) {
    if (!e.isPrimary || (e.pointerType === "mouse" && e.button !== 0)) return;
    if (this.track && this.track.state === "drag") return;
    this.host.hurry?.();
    const p = topPoint(e);
    this.track = {
      id: e.pointerId, type: e.pointerType, x0: p.x, y0: p.y, t0: e.timeStamp, x: p.x, y: p.y,
      target: e.target, state: "pending", drag: null, samples: [{ x: p.x, t: e.timeStamp }],
    };
  }

  private move(e: PointerEvent) {
    const t = this.track;
    if (!t || e.pointerId !== t.id) return;
    const p = topPoint(e);
    t.x = p.x;
    t.y = p.y;
    t.samples.push({ x: p.x, t: e.timeStamp });
    if (t.samples.length > 12) t.samples.shift();
    if (t.state === "pending") {
      const dx = p.x - t.x0;
      const dy = p.y - t.y0;
      if (Math.hypot(dx, dy) < SLOP) return;
      const late = e.timeStamp - t.t0 > LONG_PRESS && t.type !== "mouse";
      const grab = { x: t.x0, y: t.y0 };
      // A slanted swipe turns the page anywhere (up to ~65° off horizontal; a curl corner ~70°): only a mostly
      // vertical move is left alone.
      const horizontal = Math.abs(dx) >= Math.abs(dy) * SLANT ||
        (Math.abs(dx) >= Math.abs(dy) * 0.35 && !!this.host.cornerGrab?.(grab));
      if (this.busy) return; // the previous turn is finishing (hurried on pointerdown): decide on a later move
      if (late || this.host.selecting() || !horizontal ||
          !this.host.canDrag(t.type, { x: t.x0, y: t.y0 }, t.target)) {
        t.state = "ignore";
        return;
      }
      t.state = "drag";
      e.preventDefault();
      try {
        (e.target as Element).setPointerCapture?.(e.pointerId);
      } catch {
        /* element gone */
      }
      const forward = dx < 0 !== this.host.rtl();
      this.busy = true;
      t.drag = this.host.beginDrag(forward, { x: t.x0, y: t.y0 });
      t.drag.then((d) => {
        if (!d) this.busy = false;
        else if (this.track === t) d.move({ x: t.x, y: t.y });
      });
      return;
    }
    if (t.state === "drag") {
      e.preventDefault();
      t.drag?.then((d) => {
        if (d && this.track === t) d.move({ x: t.x, y: t.y });
      });
    }
  }

  private up(e: PointerEvent, cancelled: boolean) {
    const t = this.track;
    if (!t || e.pointerId !== t.id) return;
    this.track = null;
    if (t.state === "drag") {
      const v = cancelled ? 0 : velocity(t.samples);
      const dx = cancelled ? 0 : t.x - t.x0;
      t.drag?.then(async (d) => {
        if (!d) return;
        try {
          await d.release(dx, v);
        } finally {
          this.busy = false;
        }
      });
      return;
    }
    if (cancelled || t.state === "ignore") return;
    if (e.timeStamp - t.t0 > 500) return; // long press: selection or context menu
    if (this.host.selecting()) return;
    this.host.tap({ x: t.x, y: t.y }, t.target, t.type);
  }

  /** True while a drag turn runs (keys and taps wait). */
  get dragging() {
    return this.busy;
  }
}

function velocity(samples: { x: number; t: number }[]): number {
  const last = samples[samples.length - 1];
  let first = samples[0];
  for (const s of samples) if (last.t - s.t <= 90) {
    first = s;
    break;
  }
  const dt = last.t - first.t;
  if (dt <= 0) return 0;
  return (last.x - first.x) / dt;
}
