// One stage of the assistant's work — consecutive thinking and tool calls — as a collapsible card (same behaviour as
// mediahub's): while it is the live tail it stays open and the reasoning streams in with a timer; once the answer moves
// on it folds to one line (thoughts · steps · seconds, then the tools used). Open, it is a timeline in order: each
// thought shows its first lines (tap for all), each call opens to its request and result.
import { useEffect, useState } from "react";
import { ActivityIndicator, Platform, Pressable, Text, View } from "react-native";
import { Ionicons } from "@expo/vector-icons";
import type { ThinkPart, ToolPart } from "@/lib/ai";
import { colors, fs, tnum } from "@/components/ai/look";
import { showFullText } from "./AiPanes";
import { InnerScroll } from "./InnerScroll";

const mono = Platform.select({ ios: "Menlo", default: "monospace" });
export type StepItem = ToolPart | ThinkPart;
const key = (s: StepItem, i: number) => (s.t === "tool" ? s.id : `think${i}`);
/** The tool's own name (library_search, WebSearch …) and where it lives; the server sends our tools without a prefix. */
const toolId = (s: ToolPart) => ({ kind: /^Web(Search|Fetch)$/.test(s.name) ? "联网工具" : "书库工具", id: s.name.split("__").pop() ?? s.name });
function parseArgs(a?: string): Record<string, unknown> | null {
  try {
    const v = JSON.parse(a || "{}");
    return v && typeof v === "object" && !Array.isArray(v) ? v : null;
  } catch {
    return null;
  }
}
const argVal = (v: unknown) => (typeof v === "string" ? v : JSON.stringify(v));
/** The call on one line: `name(k=v, …)`. */
function toolSub(s: ToolPart) {
  const a = parseArgs(s.input);
  return `${toolId(s).id}(${a ? Object.entries(a).map(([k, v]) => `${k}=${argVal(v)}`).join(", ") : s.input})`;
}
/** The expanded request: one parameter per line. */
function requestText(s: ToolPart) {
  const a = parseArgs(s.input);
  if (!a) return s.input;
  const kv = Object.entries(a);
  return kv.length ? kv.map(([k, v]) => `${k}: ${typeof v === "string" ? v : JSON.stringify(v, null, 1)}`).join("\n") : "（无参数）";
}
const secs = (ms: number) => (ms < 10_000 ? (ms / 1000).toFixed(1) : Math.round(ms / 1000).toString()) + "s";

function thinkMs(s: ThinkPart, now: number) {
  return s.ms ?? (s.live && s.t0 ? now - s.t0 : 0);
}

function Status({ s, size = 14 }: { s: StepItem | "busy" | "ok" | "fail"; size?: number }) {
  const busy = s === "busy" || (typeof s === "object" && (s.t === "tool" ? s.ok == null : !!s.live));
  const fail = s === "fail" || (typeof s === "object" && s.t === "tool" && s.ok === false);
  const think = typeof s === "object" && s.t === "think";
  return (
    <View style={{ width: 16, alignItems: "center" }}>
      {busy ? (
        <ActivityIndicator size="small" color={colors.primary} style={{ transform: [{ scale: 0.7 }] }} />
      ) : think ? (
        <Ionicons name="bulb-outline" size={size - 1} color={colors.textSoft} />
      ) : fail ? (
        <Ionicons name="alert-circle-outline" size={size} color={colors.danger} />
      ) : (
        <Ionicons name="checkmark" size={size} color={colors.primary} />
      )}
    </View>
  );
}

// The full text scrolls inside its box (InnerScroll locks the chat list while a finger is in it);
// the full-screen button opens it in a full-height pane.
function Block({ k, text }: { k: string; text: string }) {
  const lines = text.split("\n").length;
  const long = lines > 14 || text.length > 1400;
  return (
    <View style={{ gap: 3 }}>
      <View style={{ flexDirection: "row", alignItems: "center" }}>
        <Text style={{ flex: 1, fontSize: fs.xs, color: colors.textSoft }}>{k}{long ? ` · ${lines} 行` : ""}</Text>
        {long ? (
          <Pressable hitSlop={8} onPress={() => { showFullText(k, text); }} style={{ flexDirection: "row", alignItems: "center", gap: 3 }}>
            <Ionicons name="expand-outline" size={12} color={colors.primary} />
            <Text style={{ fontSize: fs.xs, color: colors.primary }}>全屏</Text>
          </Pressable>
        ) : null}
      </View>
      <InnerScroll maxHeight={300} style={{ borderRadius: 8, backgroundColor: colors.bg }} contentStyle={{ paddingHorizontal: 10, paddingVertical: 8 }}>
        <Text style={{ fontFamily: mono, fontSize: 11, lineHeight: 16, color: colors.textSoft }}>{text}</Text>
      </InnerScroll>
    </View>
  );
}

/** A thought in the timeline: a faint quote; the live one shows its newest lines, a finished one its first. */
function Thought({ s, now }: { s: ThinkPart; now: number }) {
  const [full, setFull] = useState(false);
  const text = s.v.trim();
  const long = text.length > 220;
  const shown = full || !long ? text : s.live ? "…" + text.slice(-220) : text.slice(0, 220) + "…";
  return (
    <View style={{ paddingLeft: 12, paddingRight: 12, paddingVertical: 6 }}>
      <View style={{ flexDirection: "row", alignItems: "center", gap: 8 }}>
        <Status s={s} size={13} />
        <Text style={[{ fontSize: fs.sm, color: colors.text }, tnum]}>{s.live ? "正在思考" : "思考"}<Text style={{ color: colors.textSoft }}>{`  ${secs(thinkMs(s, now))}`}</Text></Text>
      </View>
      {text ? (
        <View style={{ marginLeft: 7, marginTop: 4, paddingLeft: 16, borderLeftWidth: 2, borderColor: "rgba(155,125,240,0.35)" }}>
          {full ? (
            <InnerScroll maxHeight={320}>
              <Text style={{ fontSize: fs.sm, lineHeight: 19, color: colors.textSoft }}>{text}</Text>
            </InnerScroll>
          ) : (
            <Pressable disabled={!long || !!s.live} onPress={() => { setFull(true); }}>
              <Text style={{ fontSize: fs.sm, lineHeight: 19, color: colors.textSoft }}>{shown}</Text>
            </Pressable>
          )}
          {long && !s.live ? (
            <Pressable hitSlop={8} onPress={() => { setFull(!full); }}>
              <Text style={{ fontSize: fs.xs, color: colors.textDim, marginTop: 3 }}>{full ? "收起" : "展开全部"}</Text>
            </Pressable>
          ) : null}
        </View>
      ) : null}
    </View>
  );
}

export function AiSteps({ items, live, tail }: { items: StepItem[]; live: boolean; tail: boolean }) {
  // open while this stage is the live tail; folds once the answer moves on, unless toggled by hand
  const active = live && tail;
  const [manual, setManual] = useState<boolean | null>(null);
  const open = manual ?? active;
  const [detail, setDetail] = useState<string | null>(null);
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    if (!active) return;
    const t = setInterval(() => setNow(Date.now()), 250);
    return () => clearInterval(t);
  }, [active]);

  const tools = items.filter((s): s is ToolPart => s.t === "tool");
  const thoughts = items.filter((s): s is ThinkPart => s.t === "think");
  const current = items[items.length - 1];
  const failed = tools.filter((s) => s.ok === false).length;
  const thinkTotal = thoughts.reduce((a, s) => a + thinkMs(s, now), 0);
  const busy = active && (current.t === "tool" ? current.ok == null : !!current.live);
  const summary = [
    thoughts.length ? `思考${thoughts.length > 1 ? ` ${thoughts.length} 次` : ""}` : "",
    tools.length ? `${tools.length} 步` : "",
    thinkTotal ? secs(thinkTotal) : "",
  ].filter(Boolean).join(" · ");
  const labels = [...new Set(tools.map((s) => s.label))].slice(0, 4).join("、");
  const headLabel = busy ? (current.t === "think" ? "正在思考" : current.label) : summary;
  const headSub = busy ? (current.t === "think" ? secs(thinkMs(current, now)) : toolSub(current)) : labels;

  return (
    <View style={{ marginTop: 6, marginBottom: 8, borderRadius: 12, backgroundColor: colors.card, overflow: "hidden" }}>
      <Pressable onPress={() => { setManual(!open); }} style={({ pressed }) => ({ flexDirection: "row", alignItems: "center", gap: 8, paddingHorizontal: 12, paddingVertical: 9, backgroundColor: pressed ? colors.raised : undefined })}>
        <Status s={busy ? "busy" : failed && !live ? "fail" : "ok"} />
        <View style={{ flex: 1, flexDirection: "row", alignItems: "baseline", gap: 6, minWidth: 0 }}>
          <Text style={[{ fontSize: fs.sm, fontWeight: "500", color: colors.text, flexShrink: 0 }, tnum]}>{headLabel}</Text>
          <Text numberOfLines={1} style={[{ flex: 1, fontSize: fs.xs, color: colors.textSoft }, tnum]}>{headSub}</Text>
        </View>
        {busy && tools.length ? <Text style={{ fontSize: fs.xs, color: colors.textDim }}>第 {tools.length} 步</Text> : null}
        <Ionicons name="chevron-forward" size={15} color={colors.textDim} style={{ transform: [{ rotate: open ? "90deg" : "0deg" }] }} />
      </Pressable>
      {open ? (
        <View style={{ borderTopWidth: 1, borderColor: colors.border, paddingVertical: 4 }}>
          {items.map((s, i) => {
            if (s.t === "think") return <Thought key={key(s, i)} s={s} now={now} />;
            const on = detail === s.id;
            return (
              <View key={key(s, i)}>
                <Pressable onPress={() => { setDetail(on ? null : s.id); }} style={({ pressed }) => ({ flexDirection: "row", alignItems: "center", gap: 8, paddingVertical: 7, paddingRight: 12, paddingLeft: 12, backgroundColor: pressed ? colors.raised : undefined })}>
                  <Status s={s} size={13} />
                  <Text style={{ fontSize: fs.sm, color: colors.text }}>{s.label}</Text>
                  <Text numberOfLines={1} style={{ flex: 1, fontSize: 11, color: colors.textSoft, fontFamily: mono }}>{toolSub(s)}</Text>
                  <Ionicons name="chevron-forward" size={13} color={colors.textDim} style={{ transform: [{ rotate: on ? "90deg" : "0deg" }] }} />
                </Pressable>
                {on ? (
                  <View style={{ paddingLeft: 34, paddingRight: 12, paddingTop: 2, paddingBottom: 10, gap: 8 }}>
                    <Text style={{ fontSize: fs.xs, color: colors.textFaint }}>
                      {toolId(s).kind} <Text style={{ fontFamily: mono, color: colors.textSoft }}>{toolId(s).id}</Text>
                    </Text>
                    {s.input ? <Block k="参数" text={requestText(s)} /> : null}
                    <Block k={s.ok === false ? "出错" : "结果"} text={s.output ?? (s.ok == null ? "正在等结果…" : "（无输出）")} />
                  </View>
                ) : null}
              </View>
            );
          })}
        </View>
      ) : null}
    </View>
  );
}
