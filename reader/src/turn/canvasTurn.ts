// Page turns for bitmaps (comics, PDF): everything is painted on one canvas above the page view.
// Curl shows the real back of the page: the turning page mirrored across the fold, washed out like paper.
import { TurnMotion, type TurnFrame, type TurnStyle } from "./motion";
import { drawImageIn, fitCanvas, paintCurl, paintEdgeShadow } from "./paint";
import type { PageRect, Point, TurnRenderer } from "./types";

export interface CanvasTurnOptions {
  canvas: HTMLCanvasElement;
  style: TurnStyle;
  forward: boolean;
  fromRight: boolean;
  grab: Point;
  tap?: boolean;
  stage: PageRect; // the canvas covers the stage; snapshots are stage-sized
  /** The turning page (curl hinges on its edges); stage coordinates. */
  page: PageRect;
  paper: string;
  dark: boolean;
  /** What is on screen now, and what the turn reveals; both rendered at stage size. */
  current: CanvasImageSource;
  target: CanvasImageSource;
}

export class CanvasTurn implements TurnRenderer {
  private motion: TurnMotion;
  private ctx: CanvasRenderingContext2D;

  constructor(private o: CanvasTurnOptions) {
    this.ctx = fitCanvas(o.canvas, o.stage.width, o.stage.height);
    o.canvas.style.left = `${o.stage.x}px`;
    o.canvas.style.top = `${o.stage.y}px`;
    o.canvas.style.display = "block";
    this.motion = new TurnMotion(
      { style: o.style, forward: o.forward, fromRight: o.fromRight, page: o.style === "curl" ? o.page : o.stage, grab: o.grab, tap: o.tap },
      (f) => this.draw(f),
    );
    this.motion.render();
  }

  move(p: Point) {
    this.motion.drag(p.x - this.o.grab.x, p.y - this.o.grab.y);
  }

  shouldCommit(dx: number, v: number) {
    return this.motion.shouldCommit(dx, v);
  }

  async finish(commit: boolean, velocity: number) {
    await this.motion.settle(commit, velocity);
  }

  /** Finish the running animation now. */
  hurry() {
    this.motion.hurry();
  }

  play() {
    return this.motion.play();
  }

  close() {
    this.motion.stop();
    this.ctx.clearRect(0, 0, this.o.stage.width, this.o.stage.height);
    this.o.canvas.style.display = "none";
  }

  private draw(f: TurnFrame) {
    const { ctx, o } = this;
    const page = { x: 0, y: 0, width: o.stage.width, height: o.stage.height };
    ctx.clearRect(0, 0, page.width, page.height);
    const turning = o.forward ? o.current : o.target;
    const under = o.forward ? o.target : o.current;
    if (o.style === "curl" && f.shape) {
      ctx.save();
      ctx.translate(-o.stage.x, -o.stage.y);
      paintCurl(ctx, { shape: f.shape, page: o.page, imageRect: o.stage, paper: o.paper, dark: o.dark, front: turning, under, mirrorFront: true });
      ctx.restore();
      return;
    }
    const s = o.fromRight ? 1 : -1;
    const x = f.offset;
    if (o.style === "slide") {
      drawImageIn(ctx, under, { ...page, x: x + s * page.width });
    } else {
      drawImageIn(ctx, under, page);
    }
    drawImageIn(ctx, turning, { ...page, x });
    paintEdgeShadow(ctx, s > 0 ? x + page.width : x, page, s > 0, Math.min(1, Math.abs(x) / 40));
  }
}
