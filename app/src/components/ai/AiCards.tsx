// A ```cards block of an answer: the refs it lists, drawn from the card data the server sent (`card` events, or
// the stored answer's `cards`). Consecutive cards of one shape share a row: covers (books, series, online results)
// scroll sideways, people are round avatars, tasks are list lines. A card still coming shows a skeleton; a ref
// the server could not draw (null) is left out. Tap opens the page (the sheet closes first).
import { ScrollView, Text, View } from "react-native";
import { Image } from "expo-image";
import { Ionicons } from "@expo/vector-icons";
import { aiTargetPath } from "@shared/api-client";
import type { AiCard } from "@shared/api-types";
import type { CardMap } from "@/lib/ai";
import { imgSource } from "@/lib/api";
import { colors, radius } from "@/lib/theme";
import { Press } from "@/components/ui"
import { Cover } from "@/components/Cover";
import { appRoute, goFromAi } from "./Markdown";
import { Bone } from "@/components/Skeletons";

const W = 96;

function open(c: AiCard) {
  const r = appRoute(aiTargetPath(c.target));
  if (r) goFromAi(r);
}

function Badge({ b }: { b: NonNullable<AiCard["badge"]> }) {
  const bg = b.tone === "success" ? colors.success : b.tone === "warn" ? colors.danger : colors.primary;
  return (
    <View style={{ position: "absolute", top: 4, left: 4, paddingHorizontal: 5, paddingVertical: 1, borderRadius: 5, backgroundColor: bg }}>
      <Text style={{ fontSize: 10, fontWeight: "700", color: "#fff" }}>{b.text}</Text>
    </View>
  );
}

function CoverCard({ c, note }: { c: AiCard; note: string }) {
  return (
    <Press label={c.title} onPress={() => open(c)} style={{ width: W }}>
      <View>
        <Cover url={c.image} title={c.title} width={W} />
        {c.badge ? <Badge b={c.badge} /> : null}
      </View>
      <Text numberOfLines={2} style={{ marginTop: 6, fontSize: 13, fontWeight: "600", lineHeight: 17, color: colors.text }}>{c.title}</Text>
      {c.sub ? <Text numberOfLines={1} style={{ fontSize: 12, color: colors.textSoft }}>{c.sub}</Text> : null}
      {note ? <Text numberOfLines={3} style={{ fontSize: 12, lineHeight: 16, color: colors.textSoft, marginTop: 2 }}>{note}</Text> : null}
    </Press>
  );
}

function AvatarCard({ c, note }: { c: AiCard; note: string }) {
  const src = imgSource(c.image);
  return (
    <Press label={c.title} onPress={() => open(c)} style={{ width: 76, alignItems: "center" }}>
      <View style={{ width: 64, height: 64, borderRadius: 32, overflow: "hidden", backgroundColor: colors.cardMuted, alignItems: "center", justifyContent: "center" }}>
        {src ? <Image source={src} style={{ width: 64, height: 64 }} contentFit="cover" transition={150} /> : <Text style={{ fontSize: 24, fontWeight: "600", color: colors.textSoft }}>{c.title.slice(0, 1)}</Text>}
      </View>
      <Text numberOfLines={1} style={{ marginTop: 6, fontSize: 13, fontWeight: "600", color: colors.text }}>{c.title}</Text>
      {c.sub ? <Text numberOfLines={1} style={{ fontSize: 12, color: colors.textSoft }}>{c.sub}</Text> : null}
      {note ? <Text numberOfLines={2} style={{ fontSize: 12, lineHeight: 16, color: colors.textSoft, textAlign: "center" }}>{note}</Text> : null}
    </Press>
  );
}

function RowCard({ c, note }: { c: AiCard; note: string }) {
  return (
    <Press label={c.title} onPress={() => open(c)} scale={0.98} style={{ flexDirection: "row", alignItems: "center", gap: 10, paddingVertical: 10, paddingHorizontal: 12, borderRadius: radius.md, backgroundColor: colors.card }}>
      <Ionicons name={c.target.kind === "task" ? "arrow-down-circle-outline" : "document-text-outline"} size={20} color={c.badge?.tone === "warn" ? colors.danger : colors.primary} />
      <View style={{ flex: 1 }}>
        <Text numberOfLines={1} style={{ fontSize: 14, fontWeight: "600", color: colors.text }}>{c.title}</Text>
        {c.sub || note ? <Text numberOfLines={2} style={{ fontSize: 12, lineHeight: 17, color: colors.textSoft }}>{[c.sub, note].filter(Boolean).join(" · ")}</Text> : null}
      </View>
      {c.badge ? <Text style={{ fontSize: 12, fontWeight: "600", color: c.badge.tone === "success" ? colors.success : c.badge.tone === "warn" ? colors.danger : colors.primary }}>{c.badge.text}</Text> : null}
      <Ionicons name="chevron-forward" size={16} color={colors.textFaint} />
    </Press>
  );
}

/** A card still coming: the cover and its two text lines, so nothing jumps when it arrives. */
function CoverBone() {
  return (
    <View style={{ width: W, gap: 6 }}>
      <Bone width={W} height={W * 1.5} />
      <Bone width={W * 0.8} height={12} />
      <Bone width={W * 0.5} height={10} />
    </View>
  );
}

export function AiCards({ refs, cards, open: streaming, live }: { refs: { ref: string; note: string }[]; cards?: CardMap; open: boolean; live: boolean }) {
  // runs of one shape; a card still coming (undefined) is a cover-shaped skeleton
  const runs: { shape: AiCard["shape"] | "wait"; items: { c?: AiCard; ref: string; note: string }[] }[] = [];
  for (const r of refs) {
    const c = cards?.[r.ref];
    if (c === null || (!c && !live)) continue; // not drawable, or the answer ended without it
    const shape = c ? c.shape : "wait";
    const lastRun = runs[runs.length - 1];
    const sameRow = lastRun && (lastRun.shape === shape || (lastRun.shape === "wait" && shape === "cover") || (lastRun.shape === "cover" && shape === "wait"));
    if (sameRow) {
      lastRun.items.push({ c: c ?? undefined, ref: r.ref, note: r.note });
      if (lastRun.shape === "wait" && c) lastRun.shape = c.shape;
    } else runs.push({ shape, items: [{ c: c ?? undefined, ref: r.ref, note: r.note }] });
  }
  if (!runs.length) return streaming ? <View style={{ marginVertical: 8 }}><CoverBone /></View> : null;
  return (
    <View style={{ marginVertical: 8, gap: 10 }}>
      {runs.map((run, i) =>
        run.shape === "row" ? (
          <View key={i} style={{ gap: 6 }}>
            {run.items.map((x) => (x.c ? <RowCard key={x.ref} c={x.c} note={x.note} /> : null))}
          </View>
        ) : (
          <ScrollView key={i} horizontal showsHorizontalScrollIndicator={false} style={{ marginHorizontal: -16 }} contentContainerStyle={{ gap: 12, paddingHorizontal: 16 }}>
            {run.items.map((x) =>
              !x.c ? (
                <CoverBone key={x.ref} />
              ) : x.c.shape === "avatar" ? (
                <AvatarCard key={x.ref} c={x.c} note={x.note} />
              ) : (
                <CoverCard key={x.ref} c={x.c} note={x.note} />
              ),
            )}
          </ScrollView>
        ),
      )}
    </View>
  );
}
