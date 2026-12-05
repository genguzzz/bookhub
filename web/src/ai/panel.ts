// Whether the assistant panel is open (kept across navigation; the panel stays mounted so a turn keeps streaming).
import { useSyncExternalStore } from "react";

let open = false;
const subs = new Set<() => void>();
export function setPanelOpen(v: boolean) {
  open = v;
  subs.forEach((f) => f());
}
export function usePanelOpen(): boolean {
  return useSyncExternalStore((f) => (subs.add(f), () => subs.delete(f)), () => open);
}
/** After following a link from the panel: on a narrow screen the panel covers the page, so close it. */
export function closeIfNarrow() {
  if (window.matchMedia("(max-width: 820px)").matches) setPanelOpen(false);
}
