// The system tab bar (Liquid Glass dock, iOS 26) minimizes while the user scrolls down a tab screen
// (minimizeBehavior "onScrollDown"). UIKit was meant to expand it again on scrolling back up, but with React
// Native scroll views it stays minimized. So the tab screens report their scrolling here: after scrolling back up
// by EXPAND_AFTER points (or near the top) the tabs switch to "never", which expands the bar; the first
// RELEASE_AFTER points of scrolling down switch back to "onScrollDown", so it minimizes again as before.
import { useSyncExternalStore } from "react";
import type { NativeScrollEvent, NativeSyntheticEvent } from "react-native";

const EXPAND_AFTER = 72;
const RELEASE_AFTER = 24;
const NEAR_TOP = 40;

let expanded = false;
let last = 0;
let anchor = 0; // where the current scroll direction started
let dir: 1 | -1 = 1;
const listeners = new Set<() => void>();

function set(v: boolean) {
  if (v === expanded) return;
  expanded = v;
  listeners.forEach((l) => l());
}

/** onScroll of a tab screen's main scroll view (with scrollEventThrottle={16}). */
export function onDockScroll(e: NativeSyntheticEvent<NativeScrollEvent>) {
  const y = e.nativeEvent.contentOffset.y;
  const d = y > last ? 1 : y < last ? -1 : dir;
  if (d !== dir) {
    dir = d;
    anchor = last;
  }
  last = y;
  if (dir === -1 && (anchor - y >= EXPAND_AFTER || y <= NEAR_TOP)) set(true);
  else if (dir === 1 && y > NEAR_TOP && y - anchor >= RELEASE_AFTER) set(false);
}

/** Props for a tab screen's main scroll view. */
export const dockScroll = { onScroll: onDockScroll, scrollEventThrottle: 16 } as const;

/** True while the dock should be held expanded (the tabs layout passes minimizeBehavior "never"). */
export function useDockExpanded(): boolean {
  return useSyncExternalStore(
    (l) => {
      listeners.add(l);
      return () => listeners.delete(l);
    },
    () => expanded,
  );
}
