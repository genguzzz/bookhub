// The assistant's components are shared in design with mediahub's, whose palette and type scale have a few more
// names: map those onto this theme (read live, so a theme switch applies).
import { colors as base } from "@/lib/theme";

const ALIAS = { borderStrong: "border", textDim: "textFaint", raised: "cardMuted", warn: "warning" } as const;
type Colors = typeof base & Record<keyof typeof ALIAS, string>;

export const colors = new Proxy(base, {
  get: (t, k) => (t as Record<string, string>)[(ALIAS as Record<string, string>)[k as string] ?? (k as string)],
}) as Colors;
export const fs = { xs: 12, sm: 13, md: 14, lg: 16, xl: 17, x2: 20 };
export const tnum = { fontVariant: ["tabular-nums" as const] };
export const ORB_LIME = "#bcff2f";
export const ORB_CYAN = "#2fe0ff";
export const ORB_VIOLET = "#9b7df0";
