// Canvas painting for page turns. The text engine paints only the flap and shadows (the pages are View
// Transition layers); the comic engine also paints the page bitmaps.
import type { CurlShape } from "./curlGeometry";
import type { PageRect, Point } from "./types";

export interface CurlPaint {
  shape: CurlShape;
  page: PageRect;
  /** Back of the page. */
  paper: string;
  dark: boolean;
  /** Turning page (drawn where it still lies flat). Comic engine only. */
  front?: CanvasImageSource | null;
  /** Page underneath. Comic engine only. */
  under?: CanvasImageSource | null;
  /** Show the turning page's own image mirrored on the flap, washed out (ink seen through paper). */
  mirrorFront?: boolean;
  /** Where front/under images are drawn (default: the page). Comic snapshots cover the whole stage. */
  imageRect?: PageRect;
}

export function trace(ctx: CanvasRenderingContext2D, poly: Point[]) {
  ctx.beginPath();
  poly.forEach((p, i) => (i ? ctx.lineTo(p.x, p.y) : ctx.moveTo(p.x, p.y)));
  ctx.closePath();
}

/** Size the canvas backing store to its CSS box at device pixel ratio; returns the context in CSS px. */
export function fitCanvas(canvas: HTMLCanvasElement, width: number, height: number): CanvasRenderingContext2D {
  const dpr = Math.min(window.devicePixelRatio || 1, 3);
  const w = Math.round(width * dpr);
  const h = Math.round(height * dpr);
  if (canvas.width !== w || canvas.height !== h) {
    canvas.width = w;
    canvas.height = h;
  }
  canvas.style.width = `${width}px`;
  canvas.style.height = `${height}px`;
  const ctx = canvas.getContext("2d")!;
  ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
  ctx.clearRect(0, 0, width, height);
  return ctx;
}

export function drawImageIn(ctx: CanvasRenderingContext2D, img: CanvasImageSource, r: PageRect) {
  ctx.drawImage(img, r.x, r.y, r.width, r.height);
}

export function paintCurl(ctx: CanvasRenderingContext2D, o: CurlPaint) {
  const { shape, page } = o;
  const img = o.imageRect ?? page;
  if (o.under) drawImageIn(ctx, o.under, img);
  if (o.front) {
    ctx.save();
    trace(ctx, shape.visible);
    ctx.clip();
    drawImageIn(ctx, o.front, img);
    ctx.restore();
  }
  if (shape.lifted.length < 3) return;
  const { from, to, normal: n, shadow } = shape.fold;
  const mid = { x: (from.x + to.x) / 2, y: (from.y + to.y) / 2 };
  const strength = Math.min(1, shape.progress * 6) * (o.dark ? 1.4 : 1);

  // Shadow the lifted page throws onto the page underneath, next to the fold.
  ctx.save();
  trace(ctx, shape.lifted);
  ctx.clip();
  const g1 = ctx.createLinearGradient(mid.x, mid.y, mid.x + n.x * shadow * 1.6, mid.y + n.y * shadow * 1.6);
  g1.addColorStop(0, `rgba(0,0,0,${0.32 * strength})`);
  g1.addColorStop(0.35, `rgba(0,0,0,${0.12 * strength})`);
  g1.addColorStop(1, "rgba(0,0,0,0)");
  ctx.fillStyle = g1;
  trace(ctx, shape.lifted);
  ctx.fill();
  ctx.restore();

  // Flap: drop shadow onto the flat page, then the back of the paper.
  ctx.save();
  ctx.shadowColor = `rgba(0,0,0,${0.28 * strength})`;
  ctx.shadowBlur = Math.max(6, shadow * 0.9);
  ctx.shadowOffsetX = -n.x * 3;
  ctx.shadowOffsetY = -n.y * 3;
  ctx.fillStyle = o.paper;
  trace(ctx, shape.flap);
  ctx.fill();
  ctx.restore();

  ctx.save();
  trace(ctx, shape.flap);
  ctx.clip();
  if (o.mirrorFront && o.front) {
    ctx.save();
    ctx.transform(...shape.flapTransform);
    drawImageIn(ctx, o.front, img);
    ctx.restore();
    ctx.globalAlpha = 0.8;
    ctx.fillStyle = o.paper;
    trace(ctx, shape.flap);
    ctx.fill();
    ctx.globalAlpha = 1;
  }
  // Curvature shading across the flap: darker at the fold, a soft highlight, darker toward the free edge.
  const far = Math.max(shadow * 3, 40);
  const g2 = ctx.createLinearGradient(mid.x, mid.y, mid.x - n.x * far, mid.y - n.y * far);
  const k = o.dark ? 0.5 : 0.22;
  g2.addColorStop(0, `rgba(0,0,0,${k})`);
  g2.addColorStop(0.18, `rgba(0,0,0,${k * 0.25})`);
  g2.addColorStop(0.45, o.dark ? "rgba(255,255,255,0.04)" : "rgba(255,255,255,0.22)");
  g2.addColorStop(1, `rgba(0,0,0,${k * 0.35})`);
  ctx.fillStyle = g2;
  trace(ctx, shape.flap);
  ctx.fill();
  ctx.restore();

  // Thin crease line along the fold.
  ctx.save();
  ctx.strokeStyle = o.dark ? "rgba(255,255,255,0.06)" : "rgba(0,0,0,0.10)";
  ctx.lineWidth = 1;
  ctx.beginPath();
  ctx.moveTo(from.x, from.y);
  ctx.lineTo(to.x, to.y);
  ctx.stroke();
  ctx.restore();
}

/** Edge shadow for slide/cover: a soft shadow on the moving page's edge at x. */
export function paintEdgeShadow(ctx: CanvasRenderingContext2D, x: number, page: PageRect, towardRight: boolean, alpha: number) {
  const w = 24;
  const g = ctx.createLinearGradient(x, 0, towardRight ? x + w : x - w, 0);
  g.addColorStop(0, `rgba(0,0,0,${0.3 * alpha})`);
  g.addColorStop(1, "rgba(0,0,0,0)");
  ctx.fillStyle = g;
  ctx.fillRect(towardRight ? x : x - w, page.y, w, page.height);
}
