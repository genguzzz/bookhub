// Turn engine contracts (docs/READER.md §5). One TurnController (gestures) drives one TurnRenderer per drag.
export interface Point {
  x: number;
  y: number;
}

/** A page rectangle in stage coordinates (CSS px). Double-page spreads use the whole spread. */
export interface PageRect {
  x: number;
  y: number;
  width: number;
  height: number;
}

/** One running page turn. Created by an engine when a drag starts (or for an animated tap turn). */
export interface TurnRenderer {
  /** Finger position in stage coordinates. */
  move(p: Point): void;
  /** Let go: animate to the committed or the original page. velocity in px/ms along x. */
  finish(commit: boolean, velocity: number): Promise<void>;
}
