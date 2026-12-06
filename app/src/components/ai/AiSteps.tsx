// One stage of the assistant's work — consecutive thinking and tool calls — as a collapsible card: while it is the
// live tail it stays open and the reasoning streams in; once the answer moves on it folds to one line
// ("thought 2 times · 5 steps"). Open, it lists the steps in order: a thought shows its first lines (tap for all), a tool
// call opens to its request and result.
import { useEffect, useState } from "react";
import { ActivityIndicator, Platform, Pressable, ScrollView, Text, View } from "react-native";
import { Ionicons } from "@expo/vector-icons";
import type { ThinkPart, ToolPart } from "@/lib/ai";
import { colors, radius } from "@/lib/theme";

const mono = Platform.select({ ios: "Menlo", default: "monospace" });
export type StepItem = ToolPart | ThinkPart;

const secs = (ms: number) => (ms < 10_000 ? (ms / 1000).toFixed(1) : Math.round(ms / 1000).toString()) + "s";

function summary(items: StepItem[], live: boolean) {
  const thinks = items.filter((s) => s.t === "think").length;
  const tools = items.filter((s) => s.t === "tool") as ToolPart[];
  const failed = tools.filter((s) => s.ok === false).length;
  const busy = live && (items[items.length - 1]?.t === "tool" ? (items[items.length - 1] as ToolPart).ok == null : !!(items[items.length - 1] as ThinkPart)?.live);
  const parts: string[] = [];
  if (busy) {
    const tail = items[items.length - 1];
    parts.push(tail.t === "tool" ? `正在${tail.label}` : "正在思考");
  } else {
    if (thinks) parts.push(`思考 ${thinks} 次`);
    if (tools.length) parts.push(`${tools.length} 步`);
    if (failed) parts.push(`${failed} 步失败`);
  }
  return { text: parts.join(" · "), busy };
}

function Icon({ s }: { s: StepItem }) {
  if (s.t === "think") return s.live ? <ActivityIndicator size="small" color={colors.primary} style={{ transform: [{ scale: 0.7 }] }} /> : <Ionicons name="bulb-outline" size={14} color={colors.textSoft} />;
  if (s.ok == null) return <ActivityIndicator size="small" color={colors.primary} style={{ transform: [{ scale: 0.7 }] }} />;
  if (s.ok === false) return <Ionicons name="alert-circle-outline" size={15} color={colors.danger} />;
  return <Ionicons name="checkmark" size={15} color={colors.primary} />;
}

function pretty(input: string) {
  try {
    const v = JSON.parse(input || "{}") as Record<string, unknown>;
    const kv = Object.entries(v);
    return kv.length ? kv.map(([k, x]) => `${k}: ${typeof x === "string" ? x : JSON.stringify(x)}`).join("\n") : "（无参数）";
  } catch {
    return input;
  }
}

function Box({ title, text }: { title: string; text: string }) {
  return (
    <View style={{ marginTop: 6 }}>
      <Text style={{ fontSize: 12, color: colors.textFaint, marginBottom: 3 }}>{title}</Text>
      <ScrollView nestedScrollEnabled style={{ maxHeight: 180, borderRadius: radius.sm, backgroundColor: colors.bg }} contentContainerStyle={{ padding: 8 }}>
        <Text selectable style={{ fontFamily: mono, fontSize: 12, lineHeight: 17, color: colors.textSoft }}>{text}</Text>
      </ScrollView>
    </View>
  );
}

function Step({ s }: { s: StepItem }) {
  const [open, setOpen] = useState(false);
  const [now, setNow] = useState(() => Date.now());
  const thinkingLive = s.t === "think" && !!s.live;
  useEffect(() => {
    if (!thinkingLive) return;
    const t = setInterval(() => setNow(Date.now()), 500);
    return () => clearInterval(t);
  }, [thinkingLive]);
  if (s.t === "think") {
    const ms = s.ms ?? (s.live && s.t0 ? now - s.t0 : 0);
    const text = s.v.trim();
    return (
      <Pressable onPress={() => setOpen((o) => !o)} style={({ pressed }) => ({ flexDirection: "row", gap: 8, paddingVertical: 5, opacity: pressed ? 0.6 : 1 })}>
        <View style={{ width: 16, alignItems: "center", paddingTop: 2 }}><Icon s={s} /></View>
        <View style={{ flex: 1 }}>
          <Text style={{ fontSize: 14, color: colors.textSoft }}>{s.live ? "正在思考" : "思考"}{ms ? ` · ${secs(ms)}` : ""}</Text>
          {text ? <Text numberOfLines={open || s.live ? undefined : 3} style={{ marginTop: 2, fontSize: 13, lineHeight: 19, color: colors.textFaint }}>{text}</Text> : null}
        </View>
      </Pressable>
    );
  }
  return (
    <View style={{ paddingVertical: 5 }}>
      <Pressable onPress={() => setOpen((o) => !o)} style={({ pressed }) => ({ flexDirection: "row", alignItems: "center", gap: 8, opacity: pressed ? 0.6 : 1 })}>
        <View style={{ width: 16, alignItems: "center" }}><Icon s={s} /></View>
        <Text numberOfLines={1} style={{ flex: 1, fontSize: 14, color: s.ok === false ? colors.danger : colors.text }}>{s.label}</Text>
        <Ionicons name={open ? "chevron-up" : "chevron-down"} size={14} color={colors.textFaint} />
      </Pressable>
      {open ? (
        <View style={{ marginLeft: 24 }}>
          <Box title="请求" text={pretty(s.input)} />
          {s.output != null ? <Box title={s.ok === false ? "错误" : "结果"} text={s.output || "（空）"} /> : <Text style={{ marginTop: 6, fontSize: 12, color: colors.textFaint }}>正在等结果…</Text>}
        </View>
      ) : null}
    </View>
  );
}

export function AiSteps({ items, live, tail }: { items: StepItem[]; live: boolean; tail: boolean }) {
  const active = live && tail;
  // the live tail is open, a finished stage folded; a tap overrides that until the stage's state changes
  const [pick, setPick] = useState<{ for: boolean; open: boolean } | null>(null);
  const open = pick && pick.for === active ? pick.open : active;
  const setOpen = (f: (o: boolean) => boolean) => setPick({ for: active, open: f(open) });
  const { text, busy } = summary(items, active);
  return (
    <View style={{ marginVertical: 6, borderRadius: radius.md, backgroundColor: colors.card, paddingHorizontal: 12, paddingVertical: 8 }}>
      <Pressable accessibilityRole="button" accessibilityLabel={open ? "收起步骤" : "展开步骤"} onPress={() => setOpen((o) => !o)} style={({ pressed }) => ({ flexDirection: "row", alignItems: "center", gap: 8, opacity: pressed ? 0.6 : 1 })}>
        {busy ? <ActivityIndicator size="small" color={colors.primary} style={{ transform: [{ scale: 0.75 }] }} /> : <Ionicons name="sparkles-outline" size={14} color={colors.primary} />}
        <Text numberOfLines={1} style={{ flex: 1, fontSize: 14, color: colors.textSoft }}>{text}</Text>
        <Ionicons name={open ? "chevron-up" : "chevron-down"} size={15} color={colors.textFaint} />
      </Pressable>
      {open ? (
        <View style={{ marginTop: 4 }}>
          {items.map((s, i) => <Step key={s.t === "tool" ? s.id : `think${i}`} s={s} />)}
        </View>
      ) : null}
    </View>
  );
}
