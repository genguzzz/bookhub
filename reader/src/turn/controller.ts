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
  /** A touch started while a turn still animates: finish that animation now, so the next swipe is not lost. */
  hurry?(): void;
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

// Like StPageFlip (10 px sideways before a flip starts) and Legado (touch slop, direction fixed on the first move):
// a turn starts after SLOP px of horizontal travel that is more sideways than up/down (≤ 45°); anything else is a
// tap, a long press or a vertical move. Once it runs, the fold follows the finger (turn/motion.ts).
const SLOP = 10;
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
  private raf = 0; // the next frame's drag update (moves are drawn once per frame)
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
      if (Math.abs(dx) < SLOP && Math.abs(dy) < SLOP * 1.5) return; // undecided; past 15 px up/down it is not a turn
      const late = e.timeStamp - t.t0 > LONG_PRESS && t.type !== "mouse";
      const horizontal = Math.abs(dx) >= SLOP && Math.abs(dx) > Math.abs(dy);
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
      this.schedule(t);
    }
  }

  /** Touch events can come faster than frames (120 Hz on iOS): draw the latest finger position once per frame. */
  private schedule(t: Track) {
    if (this.raf) return;
    this.raf = requestAnimationFrame(() => {
      this.raf = 0;
      t.drag?.then((d) => {
        if (d && this.track === t) d.move({ x: t.x, y: t.y });
      });
    });
  }

  private up(e: PointerEvent, cancelled: boolean) {
    const t = this.track;
    if (!t || e.pointerId !== t.id) return;
    this.track = null;
    cancelAnimationFrame(this.raf);
    this.raf = 0;
    if (t.state === "drag") {
      // a cancelled pointer (the browser took the gesture) ends like a release without a flick, from where it was
      const v = cancelled ? 0 : velocity(t.samples);
      const dx = t.x - t.x0;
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
