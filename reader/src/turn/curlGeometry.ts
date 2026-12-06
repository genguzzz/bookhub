// Clean-room fold geometry for curl page turns (docs/READER.md §5, research/readers.md §3).
// A page corner C is dragged to the point T. The fold is the perpendicular bisector of CT: the part of the
// page on C's side is lifted and lies mirrored across the fold (the flap). Pure functions, unit-tested.
import type { PageRect, Point } from "./types";

export type Matrix = [number, number, number, number, number, number]; // canvas transform(a, b, c, d, e, f)

export interface CurlShape {
  /** Part of the turning page that still lies flat (outside the fold). */
  visible: Point[];
  /** Part of the page that is lifted: the page underneath shows here, except where the flap covers it. */
  lifted: Point[];
  /** The lifted part mirrored across the fold line: the back of the page. */
  flap: Point[];
  /** Reflection across the fold line, mapping page points onto the flap. */
  flapTransform: Matrix;
  /** Fold line clipped to the page; `normal` points from the fold toward the lifted side. */
  fold: { from: Point; to: Point; normal: Point; shadow: number };
  /** 0 = flat, 1 = fully turned. */
  progress: number;
}

const EPS = 1e-6;

export function rectPolygon(r: PageRect): Point[] {
  return [
    { x: r.x, y: r.y },
    { x: r.x + r.width, y: r.y },
    { x: r.x + r.width, y: r.y + r.height },
    { x: r.x, y: r.y + r.height },
  ];
}

/** Sutherland–Hodgman clip of a convex polygon against the half-plane side(p) >= 0. */
export function clipHalfPlane(poly: Point[], side: (p: Point) => number): Point[] {
  const out: Point[] = [];
  for (let i = 0; i < poly.length; i++) {
    const a = poly[i];
    const b = poly[(i + 1) % poly.length];
    const sa = side(a);
    const sb = side(b);
    if (sa >= 0) out.push(a);
    if ((sa >= 0) !== (sb >= 0)) {
      const t = sa / (sa - sb);
      out.push({ x: a.x + (b.x - a.x) * t, y: a.y + (b.y - a.y) * t });
    }
  }
  return out;
}

export function polygonArea(poly: Point[]): number {
  let s = 0;
  for (let i = 0; i < poly.length; i++) {
    const a = poly[i];
    const b = poly[(i + 1) % poly.length];
    s += a.x * b.y - b.x * a.y;
  }
  return Math.abs(s) / 2;
}

export function applyMatrix(m: Matrix, p: Point): Point {
  return { x: m[0] * p.x + m[2] * p.y + m[4], y: m[1] * p.x + m[3] * p.y + m[5] };
}

/** The page corner the drag lifts: on the turning edge, top or bottom by where the finger is. */
export function nearestCorner(grab: Point, page: PageRect, forward: boolean): Point {
  const x = forward ? page.x + page.width : page.x;
  const y = grab.y < page.y + page.height / 2 ? page.y : page.y + page.height;
  return { x, y };
}

/** Paper does not stretch: the lifted corner stays within one page width of the hinge on its row. */
export function clampTouch(touch: Point, corner: Point, page: PageRect): Point {
  const hingeX = Math.abs(corner.x - page.x) < EPS ? page.x + page.width : page.x;
  const hinge = { x: hingeX, y: corner.y };
  const dx = touch.x - hinge.x;
  const dy = touch.y - hinge.y;
  const d = Math.hypot(dx, dy);
  const max = page.width;
  if (d <= max) return touch;
  return { x: hinge.x + (dx * max) / d, y: hinge.y + (dy * max) / d };
}

const flat = (page: PageRect): CurlShape => {
  const c = { x: page.x + page.width, y: page.y };
  return {
    visible: rectPolygon(page),
    lifted: [],
    flap: [],
    flapTransform: [1, 0, 0, 1, 0, 0],
    fold: { from: c, to: c, normal: { x: 1, y: 0 }, shadow: 0 },
    progress: 0,
  };
};

/**
 * Fold for corner `corner` dragged to `touch` (already clamped by the caller if wanted).
 * Works for any corner, so backward turns use the same function with the page being turned back.
 */
export function curlShape(touch: Point, corner: Point, page: PageRect): CurlShape {
  const vx = corner.x - touch.x;
  const vy = corner.y - touch.y;
  const len = Math.hypot(vx, vy);
  if (len < 0.5) return flat(page);
  const n = { x: vx / len, y: vy / len };
  const m = { x: (touch.x + corner.x) / 2, y: (touch.y + corner.y) / 2 };
  const side = (p: Point) => (p.x - m.x) * n.x + (p.y - m.y) * n.y;
  const rect = rectPolygon(page);
  const visible = clipHalfPlane(rect, (p) => -side(p));
  const lifted = clipHalfPlane(rect, side);
  const k = m.x * n.x + m.y * n.y;
  const flapTransform: Matrix = [1 - 2 * n.x * n.x, -2 * n.x * n.y, -2 * n.x * n.y, 1 - 2 * n.y * n.y, 2 * k * n.x, 2 * k * n.y];
  const flap = lifted.map((p) => applyMatrix(flapTransform, p));
  const onFold = lifted.filter((p) => Math.abs(side(p)) < 1e-3);
  const from = onFold[0] ?? m;
  const to = onFold[onFold.length - 1] ?? m;
  const shadow = Math.max(4, Math.min(len * 0.18, page.width * 0.12));
  const area = page.width * page.height;
  const progress = Math.min(1, Math.max(0, polygonArea(lifted) / area));
  return { visible, lifted, flap, flapTransform, fold: { from, to, normal: n, shadow }, progress };
}

/** CSS clip-path for a polygon, relative to the page origin. */
export function polygonCss(poly: Point[], origin: Point = { x: 0, y: 0 }): string {
  if (poly.length < 3) return "polygon(0px 0px, 0px 0px, 0px 0px)";
  return `polygon(${poly.map((p) => `${(p.x - origin.x).toFixed(2)}px ${(p.y - origin.y).toFixed(2)}px`).join(", ")})`;
}
