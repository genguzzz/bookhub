// The flap and shadows of a text curl turn as a few DOM layers (no canvas, no text): every frame only changes
// clip-paths, transforms and an opacity, which the compositor applies without repainting. The gradients are
// drawn once per turn in a fixed box along the x axis and rotated / stretched onto the fold.
//   lifted shadow — the shadow the lifted page throws on the page underneath, next to the fold (+n side)
//   flap          — the back of the paper (-n side): paper colour, darker at the fold, a soft highlight, darker
//                   toward the free edge; plus a thin crease line along the fold
// Same look as paint.ts paintCurl (which the bitmap turns keep), minus the blurred drop shadow.
import type { CurlShape } from "./curlGeometry";
import type { PageRect, Point } from "./types";

const BOX = 100; // px: gradients are laid out over this width and scaled to the wanted length

const el = (css: string, parent?: HTMLElement) => {
  const d = document.createElement("div");
  d.style.cssText = css;
  parent?.append(d);
  return d;
};

export class CurlDom {
  readonly root: HTMLDivElement;
  private liftedClip: HTMLDivElement;
  private liftedShade: HTMLDivElement;
  private flapClip: HTMLDivElement;
  private flapShade: HTMLDivElement;
  private crease: HTMLDivElement;
  private half: number;

  constructor(parent: HTMLElement, private page: PageRect, paper: string, dark: boolean) {
    this.half = Math.ceil(Math.hypot(page.width, page.height)) + 2;
    const full = `position:absolute;left:0;top:0;width:${page.width}px;height:${page.height}px;`;
    this.root = el(`${full}left:${page.x}px;top:${page.y}px;z-index:5;pointer-events:none;overflow:hidden;contain:strict;`, parent);
    const band = (bg: string, p: HTMLElement) =>
      el(`position:absolute;left:0;top:0;width:${BOX}px;height:${2 * this.half}px;transform-origin:0 0;will-change:transform;background:${bg};`, p);

    // shadow on the page underneath
    this.liftedClip = el(full, this.root);
    this.liftedShade = band("linear-gradient(to right, rgba(0,0,0,.32), rgba(0,0,0,.12) 35%, rgba(0,0,0,0))", this.liftedClip);

    // the back of the paper: base colour beyond the shading, the shading band from the fold outward
    const k = dark ? 0.5 : 0.22;
    const mix = (a: number) => `color-mix(in srgb, ${paper}, black ${Math.round(a * 100)}%)`;
    const hi = dark ? `color-mix(in srgb, ${paper}, white 4%)` : `color-mix(in srgb, ${paper}, white 22%)`;
    this.flapClip = el(`${full}background:${mix(k * 0.35)};`, this.root);
    this.flapShade = band(`linear-gradient(to right, ${mix(k)}, ${mix(k * 0.25)} 18%, ${hi} 45%, ${mix(k * 0.35)})`, this.flapClip);
    this.crease = el(`position:absolute;left:0;top:0;width:${BOX}px;height:1px;transform-origin:0 0;will-change:transform;background:${dark ? "rgba(255,255,255,.06)" : "rgba(0,0,0,.10)"};`, this.root);
  }

  draw(shape: CurlShape, dark: boolean) {
    const o = { x: this.page.x, y: this.page.y };
    if (shape.lifted.length < 3) {
      this.root.style.visibility = "hidden";
      return;
    }
    this.root.style.visibility = "";
    const { from, to, normal: n, shadow } = shape.fold;
    const mid = { x: (from.x + to.x) / 2 - o.x, y: (from.y + to.y) / 2 - o.y };
    const strength = Math.min(1, shape.progress * 6) * (dark ? 1.4 : 1);
    this.liftedClip.style.clipPath = poly(shape.lifted, o);
    this.place(this.liftedShade, mid, n, shadow * 1.6);
    this.liftedShade.style.opacity = String(Math.min(1, strength));
    this.flapClip.style.clipPath = poly(shape.flap, o);
    this.place(this.flapShade, mid, { x: -n.x, y: -n.y }, Math.max(shadow * 3, 40));
    const a = { x: from.x - o.x, y: from.y - o.y };
    const len = Math.hypot(to.x - from.x, to.y - from.y);
    const ang = Math.atan2(to.y - from.y, to.x - from.x);
    this.crease.style.transform = `translate(${a.x}px,${a.y}px) rotate(${ang}rad) scaleX(${len / BOX})`;
  }

  /** Band whose x axis starts on the fold at `at`, points along `dir` and is `len` long, covering the fold's length. */
  private place(band: HTMLElement, at: Point, dir: Point, len: number) {
    const ang = Math.atan2(dir.y, dir.x);
    band.style.transform = `translate(${at.x}px,${at.y}px) rotate(${ang}rad) scaleX(${len / BOX}) translateY(${-this.half}px)`;
  }

  destroy() {
    this.root.remove();
  }
}

function poly(points: Point[], o: Point) {
  return `polygon(${points.map((p) => `${(p.x - o.x).toFixed(1)}px ${(p.y - o.y).toFixed(1)}px`).join(",")})`;
}
