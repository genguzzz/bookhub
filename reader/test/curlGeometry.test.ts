import { describe, expect, it } from "vitest";
import { applyMatrix, clampTouch, curlShape, polygonArea, polygonCss } from "../src/turn/curlGeometry";
import { TurnMotion, type TurnFrame } from "../src/turn/motion";

const page = { x: 0, y: 0, width: 400, height: 600 };
const area = page.width * page.height;

describe("curlShape", () => {
  it("is flat when the corner has not moved", () => {
    const s = curlShape({ x: 400, y: 600 }, { x: 400, y: 600 }, page);
    expect(s.lifted).toHaveLength(0);
    expect(polygonArea(s.visible)).toBeCloseTo(area);
    expect(s.progress).toBe(0);
  });

  it("folds vertically for a flat drag, halfway between finger and edge", () => {
    const s = curlShape({ x: 200, y: 600 }, { x: 400, y: 600 }, page);
    expect(s.fold.from.x).toBeCloseTo(300);
    expect(s.fold.to.x).toBeCloseTo(300);
    expect(polygonArea(s.lifted)).toBeCloseTo(100 * 600);
    expect(polygonArea(s.visible) + polygonArea(s.lifted)).toBeCloseTo(area);
    // the flap is the lifted strip mirrored onto the flat page
    const xs = s.flap.map((p) => p.x);
    expect(Math.min(...xs)).toBeCloseTo(200);
    expect(Math.max(...xs)).toBeCloseTo(300);
  });

  it("mirrors across the fold: the lifted corner lands on the finger", () => {
    const corner = { x: 400, y: 600 };
    const touch = { x: 250, y: 480 };
    const s = curlShape(touch, corner, page);
    const m = applyMatrix(s.flapTransform, corner);
    expect(m.x).toBeCloseTo(touch.x);
    expect(m.y).toBeCloseTo(touch.y);
    expect(polygonArea(s.flap)).toBeCloseTo(polygonArea(s.lifted));
    expect(polygonArea(s.visible) + polygonArea(s.lifted)).toBeCloseTo(area);
  });

  it("is fully turned when the corner reaches one width past the hinge", () => {
    const s = curlShape({ x: -400, y: 600 }, { x: 400, y: 600 }, page);
    expect(s.progress).toBeCloseTo(1);
    expect(s.visible.length === 0 || polygonArea(s.visible) < 1).toBe(true);
  });

  it("works on an offset page (double-page spreads)", () => {
    const right = { x: 500, y: 100, width: 400, height: 600 };
    const s = curlShape({ x: 700, y: 700 }, { x: 900, y: 700 }, right);
    expect(s.fold.from.x).toBeCloseTo(800);
    expect(polygonArea(s.lifted)).toBeCloseTo(100 * 600);
  });
});

describe("corners and clamps", () => {
  it("folds an edge point pulled from mid-height: straight when level, tilted when pulled up", () => {
    const g = { x: 400, y: 300 };
    const level = curlShape({ x: 300, y: 300 }, g, page);
    expect(level.fold.from.x).toBeCloseTo(350);
    expect(level.fold.to.x).toBeCloseTo(350);
    const up = curlShape({ x: 300, y: 250 }, g, page);
    // fold through the midpoint (350, 275), perpendicular to the pull: from the right edge down to the bottom-left
    const xs = [up.fold.from, up.fold.to].sort((a, b) => a.y - b.y);
    expect(xs[0].x).toBeGreaterThan(xs[1].x);
    expect(up.lifted.some((p) => p.x === 400 && p.y === 600)).toBe(true);
  });

  it("keeps the paper attached at the hinge", () => {
    const t = clampTouch({ x: -900, y: 100 }, { x: 400, y: 600 }, page);
    expect(Math.hypot(t.x - 0, t.y - 600)).toBeCloseTo(400);
    const inside = { x: 200, y: 500 };
    expect(clampTouch(inside, { x: 400, y: 600 }, page)).toEqual(inside);
  });

  it("formats polygons for clip-path relative to the page", () => {
    expect(polygonCss([{ x: 10, y: 20 }, { x: 30, y: 20 }, { x: 30, y: 40 }], { x: 10, y: 20 })).toBe("polygon(0.00px 0.00px, 20.00px 0.00px, 20.00px 20.00px)");
  });
});

describe("TurnMotion", () => {
  const opts = { style: "curl" as const, forward: true, fromRight: true, page, grab: { x: 390, y: 300 } };
  it("follows the finger one to one for a forward curl", () => {
    let last = 0;
    const m = new TurnMotion(opts, (f) => (last = f.u));
    m.drag(-100, 0);
    expect(last).toBeCloseTo(100 / 800);
  });
  it("commits past a third of the width or on a flick, cancels when the finger last moved back", () => {
    const m = new TurnMotion(opts, () => {});
    expect(m.shouldCommit(-150, 0)).toBe(true);
    expect(m.shouldCommit(-120, 0)).toBe(false);
    expect(m.shouldCommit(-40, 0)).toBe(false);
    expect(m.shouldCommit(-200, 0.2)).toBe(false);
    expect(m.shouldCommit(-40, -0.3)).toBe(false);
    expect(m.shouldCommit(-40, -0.8)).toBe(true);
    expect(m.shouldCommit(-200, 0.8)).toBe(false);
  });
  it("stays flat when the finger moves back past its start, however far up or down", () => {
    const frames: TurnFrame[] = [];
    const m = new TurnMotion({ style: "curl", forward: true, fromRight: true, page, grab: { x: 380, y: 300 } }, (f) => frames.push(f));
    m.drag(-60, 40);
    m.drag(30, -200);
    const f = frames[frames.length - 1];
    expect(f.u).toBe(0);
    expect(f.shape!.lifted.length).toBe(0);
  });

  it("barely tilts the fold on a short travel", () => {
    const frames: TurnFrame[] = [];
    const m = new TurnMotion({ style: "curl", forward: true, fromRight: true, page, grab: { x: 380, y: 300 } }, (f) => frames.push(f));
    m.drag(-20, 15);
    const n = frames[frames.length - 1].shape!.fold.normal;
    expect(Math.abs(Math.atan2(n.y, n.x))).toBeLessThan(0.07); // < 4° (was ~24° before the phase-in)
  });

  it("mirrors for right-to-left books", () => {
    const m = new TurnMotion({ ...opts, fromRight: false, grab: { x: 10, y: 300 } }, () => {});
    expect(m.shouldCommit(150, 0)).toBe(true);
    expect(m.shouldCommit(-150, 0)).toBe(false);
  });
});
