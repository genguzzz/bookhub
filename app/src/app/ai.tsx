// 书库助手 (docs/AI.md): streamed answers with step cards (each stage folds to "思考 N 次 · M 步"), cards of books,
// series, people, online results and tasks, Markdown; model menu; history and memory panes; the page it was
// opened from as context. Presented as a sheet over the app. State and the connection: lib/ai.ts.
import { memo, useCallback, useEffect, useRef, useState } from "react";
import { ActivityIndicator, Animated, Easing, Keyboard, KeyboardAvoidingView, Platform, Pressable, ScrollView, Text, TextInput, useWindowDimensions, View, type ScrollViewInstance } from "react-native";
import { Ionicons } from "@expo/vector-icons";
import { LinearGradient } from "expo-linear-gradient";
import * as Clipboard from "expo-clipboard";
import { useFocusEffect, useRouter } from "expo-router";
import { useSafeAreaInsets } from "react-native-safe-area-context";
import { aiCostLine } from "@shared/api-client";
import { ai, clearContext, newChat, retry, send, setOpen, stop, textOf, useAi, type Msg } from "@/lib/ai";
import { api } from "@/lib/api";
import { useQuery } from "@/lib/query";
import { colors, radius } from "@/lib/theme";
import { Screen, toast, toastError } from "@/components/ui";
import { AiSteps, type StepItem } from "@/components/ai/AiSteps";
import { AiCards } from "@/components/ai/AiCards";
import { Markdown, aiSheetGone, segments } from "@/components/ai/Markdown";
import { HistoryPane, NotesPane } from "@/components/ai/AiPanes";
import { ModelChip, ModelMenu } from "@/components/ai/ModelMenu";

// consecutive thinking and tool calls form one stage
type Group = { k: "text"; v: string } | { k: "tools"; items: StepItem[] };
function groups(m: Msg): Group[] {
  const out: Group[] = [];
  for (const p of m.parts) {
    const g = out[out.length - 1];
    if (p.t === "text") {
      if (g?.k === "text") g.v += p.v;
      else if (p.v.trim()) out.push({ k: "text", v: p.v });
    } else if (g?.k === "tools") g.items.push(p);
    else out.push({ k: "tools", items: [p] });
  }
  return out;
}

function phaseOf(m: Msg, now: number): "thinking" | "typing" | "busy" | null {
  if (!m.live) return null;
  const p = m.parts[m.parts.length - 1];
  if ((p?.t === "tool" && p.ok == null) || (p?.t === "think" && p.live)) return "busy"; // the stage card shows it
  if (p?.t === "text" && now - ai.lastDelta < 1500) return "typing";
  return "thinking";
}

const clock = (ts?: number) => (ts ? new Date(ts).toLocaleTimeString("zh-CN", { hour: "2-digit", minute: "2-digit", hour12: false }) : "");

function Mark({ size }: { size: number }) {
  return (
    <LinearGradient colors={["#FFB347", colors.primary, "#E85D04"]} start={{ x: 0.15, y: 0.1 }} end={{ x: 0.9, y: 0.95 }} style={{ width: size, height: size, borderRadius: size / 2, alignItems: "center", justifyContent: "center" }}>
      <Ionicons name="sparkles" size={size * 0.45} color="#fff" />
    </LinearGradient>
  );
}

export default function AiScreen() {
  useEffect(() => () => aiSheetGone(), []); // a page opened from the sheet waits for this (goFromAi)
  const { width } = useWindowDimensions();
  const s = useAi();
  const router = useRouter();
  const insets = useSafeAreaInsets();
  const [input, setInput] = useState("");
  const [pane, setPane] = useState<"history" | "notes" | null>(null);
  const [menu, setMenu] = useState(false);
  const [slide] = useState(() => new Animated.Value(0));
  const scroller = useRef<ScrollViewInstance>(null);
  const stick = useRef(true);
  const status = useQuery("ai:status", () => api.aiStatus(), { staleMs: 60_000 });
  const notReady = status.data && (!status.data.configured || !status.data.reachable) ? status.data.message || "AI 暂时不可用" : "";

  const showPane = (p: "history" | "notes" | null) => {
    if (p) {
      Keyboard.dismiss();
      setPane(p);
      slide.setValue(0);
      Animated.spring(slide, { toValue: 1, useNativeDriver: Platform.OS !== "web", damping: 22, stiffness: 240 }).start();
    } else {
      Animated.timing(slide, { toValue: 0, duration: 200, easing: Easing.in(Easing.cubic), useNativeDriver: Platform.OS !== "web" }).start(() => setPane(null));
    }
  };

  useFocusEffect(
    useCallback(() => {
      setOpen(true);
      stick.current = true;
      setTimeout(() => scroller.current?.scrollToEnd({ animated: false }), 50);
      return () => setOpen(false);
    }, []),
  );

  // "still working" cues re-evaluate a few times a second while a turn runs
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    if (!s.running) return;
    const t = setInterval(() => setNow(Date.now()), 400);
    return () => clearInterval(t);
  }, [s.running]);

  const submit = (text = input) => {
    if (!text.trim() || ai.running) return;
    stick.current = true;
    void send(text);
    setInput("");
  };
  const close = () => { if (router.canGoBack()) router.back(); else router.replace("/"); };

  const suggestions = s.screen
    ? ["这本书讲了什么？不剧透地介绍一下", "推荐几本类似的", "帮我在网上找找其他版本"]
    : ["根据我读过的书推荐几本", "我最近在读什么？读到哪了", "书库里有哪些科幻小说，推荐一本我没读过的"];
  const lastMsg = s.msgs[s.msgs.length - 1];

  return (
    <View style={{ flex: 1, backgroundColor: colors.bg }}>
      <Screen>
        {/* header: close, title + model chip, memory, history, new chat */}
        <View style={{ paddingTop: Platform.OS === "web" ? insets.top + 10 : 16, paddingLeft: 14, paddingRight: 8, paddingBottom: 10, flexDirection: "row", alignItems: "center", gap: 8, borderBottomWidth: 1, borderColor: colors.border }}>
          <HeadButton icon="chevron-down" label="收起" onPress={close} />
          <View style={{ flex: 1, minWidth: 0, gap: 2 }}>
            <Text numberOfLines={1} style={{ fontSize: 17, fontWeight: "700", color: colors.text }}>{s.title || "书库助手"}</Text>
            <ModelChip onPress={() => { Keyboard.dismiss(); setMenu(true); }} />
          </View>
          <HeadButton icon="bulb-outline" label="偏好与记忆" onPress={() => showPane("notes")} />
          <HeadButton icon="time-outline" label="历史对话" onPress={() => showPane("history")} />
          <HeadButton icon="create-outline" label="新对话" onPress={newChat} />
        </View>

        <KeyboardAvoidingView style={{ flex: 1 }} behavior={Platform.OS === "ios" ? "padding" : undefined}>
          <ScrollView
            ref={scroller}
            style={{ flex: 1 }}
            contentContainerStyle={{ paddingHorizontal: 16, paddingTop: 6, paddingBottom: 16 }}
            keyboardDismissMode="interactive"
            keyboardShouldPersistTaps="handled"
            scrollEventThrottle={100}
            onScroll={(e) => {
              const { contentOffset, contentSize, layoutMeasurement } = e.nativeEvent;
              stick.current = contentSize.height - contentOffset.y - layoutMeasurement.height < 80;
            }}
            onContentSizeChange={() => { if (stick.current) scroller.current?.scrollToEnd({ animated: false }); }}
          >
            {!s.msgs.length ? (
              <View style={{ alignItems: "center", gap: 10, paddingTop: 28, paddingBottom: 8 }}>
                <Mark size={60} />
                <Text style={{ marginTop: 6, fontSize: 20, fontWeight: "700", color: colors.text }}>想读点什么？</Text>
                <Text style={{ fontSize: 14, lineHeight: 20, color: colors.textSoft, textAlign: "center", maxWidth: 340 }}>我能按你的口味推荐书，查书库、阅读进度和笔记，也能在网上找书、帮你下载入库。</Text>
                {notReady ? (
                  <View style={{ flexDirection: "row", gap: 8, alignItems: "center", marginTop: 4, padding: 12, borderRadius: radius.md, backgroundColor: colors.card, maxWidth: 380 }}>
                    <Ionicons name="alert-circle-outline" size={18} color={colors.warning} />
                    <Text style={{ flex: 1, fontSize: 13, lineHeight: 19, color: colors.textSoft }}>{notReady}</Text>
                  </View>
                ) : null}
                <View style={{ width: "100%", maxWidth: 400, gap: 8, marginTop: 6 }}>
                  {suggestions.map((q) => (
                    <Pressable key={q} onPress={() => submit(q)} style={({ pressed }) => ({ paddingHorizontal: 14, paddingVertical: 11, borderRadius: radius.md, backgroundColor: pressed ? colors.cardMuted : colors.card })}>
                      <Text style={{ fontSize: 15, color: colors.text }}>{q}</Text>
                    </Pressable>
                  ))}
                </View>
              </View>
            ) : null}

            {s.msgs.map((m, mi) => {
              const k = String(m.id ?? "m" + mi);
              return m.role === "user" ? <UserBubble key={k} text={textOf(m)} ts={m.ts} /> : <Answer key={k} m={m} now={now} saved={mi === s.msgs.length - 1 ? s.saved : ""} />;
            })}

            {s.running && lastMsg?.role === "user" ? <Thinking label="正在思考" /> : null}
            {s.reconnecting ? (
              <View style={{ flexDirection: "row", alignItems: "center", gap: 8, marginVertical: 10, padding: 12, borderRadius: radius.md, backgroundColor: colors.card }}>
                <ActivityIndicator size="small" color={colors.primary} />
                <Text style={{ flex: 1, fontSize: 13, color: colors.textSoft }}>连接断了，回答仍在服务器上继续，正在重新连接…</Text>
              </View>
            ) : !s.running && lastMsg && (s.interrupted || lastMsg.error) ? (
              <View style={{ flexDirection: "row", alignItems: "center", gap: 10, marginVertical: 10, paddingVertical: 8, paddingRight: 8, paddingLeft: 12, borderRadius: radius.md, backgroundColor: colors.card }}>
                <Text style={{ flex: 1, fontSize: 13, color: colors.textSoft }}>{s.interrupted ? "这次回答被中断了（服务重启或网络问题）" : "回答没有完成"}</Text>
                <Pressable onPress={() => void retry()} style={({ pressed }) => ({ paddingHorizontal: 16, paddingVertical: 7, borderRadius: radius.pill, backgroundColor: colors.primary, opacity: pressed ? 0.75 : 1 })}>
                  <Text style={{ color: colors.onPrimary, fontWeight: "600", fontSize: 14 }}>重试</Text>
                </Pressable>
              </View>
            ) : null}
          </ScrollView>

          {/* composer */}
          <View style={{ paddingHorizontal: 12, paddingTop: 8, paddingBottom: Platform.OS === "web" ? 10 : Math.max(insets.bottom, 10), borderTopWidth: 1, borderColor: colors.border, backgroundColor: colors.bg }}>
            {s.screen ? (
              <Pressable hitSlop={6} accessibilityLabel="移除页面上下文" onPress={clearContext} style={({ pressed }) => ({ alignSelf: "flex-start", flexDirection: "row", alignItems: "center", gap: 4, marginBottom: 8, paddingHorizontal: 10, paddingVertical: 4, borderRadius: radius.pill, backgroundColor: colors.card, opacity: pressed ? 0.6 : 1, maxWidth: "100%" })}>
                <Text numberOfLines={1} style={{ flexShrink: 1, fontSize: 12, color: colors.textSoft }}>上下文：{s.screen}</Text>
                <Ionicons name="close" size={13} color={colors.textFaint} />
              </Pressable>
            ) : null}
            <View style={{ flexDirection: "row", alignItems: "flex-end", gap: 6, paddingVertical: 5, paddingRight: 5, paddingLeft: 14, borderRadius: 22, backgroundColor: colors.card }}>
              <TextInput
                testID="ai-input"
                value={input}
                onChangeText={setInput}
                multiline
                numberOfLines={1}
                placeholder="问点什么…"
                placeholderTextColor={colors.textFaint}
                style={{ flex: 1, minHeight: 36, maxHeight: 140, paddingTop: 8, paddingBottom: 8, color: colors.text, fontSize: 16, lineHeight: 21 }}
              />
              {s.running ? (
                <RoundButton icon="stop" label="停止" bg={colors.text} color={colors.bg} onPress={() => void stop().catch((e) => toastError("未能停止", e))} />
              ) : (
                <RoundButton icon="arrow-up" label="发送" bg={input.trim() ? colors.primary : colors.cardMuted} color={input.trim() ? colors.onPrimary : colors.textFaint} disabled={!input.trim()} onPress={() => submit()} />
              )}
            </View>
          </View>
        </KeyboardAvoidingView>
      </Screen>
      <ModelMenu visible={menu} onClose={() => setMenu(false)} />
      {pane ? (
        <Animated.View style={{ position: "absolute", left: 0, right: 0, top: Platform.OS === "web" ? insets.top : 0, bottom: 0, zIndex: 10, backgroundColor: colors.bg, transform: [{ translateX: slide.interpolate({ inputRange: [0, 1], outputRange: [width, 0] }) }] }}>
          {pane === "history" ? <HistoryPane onClose={() => showPane(null)} /> : <NotesPane onClose={() => showPane(null)} />}
        </Animated.View>
      ) : null}
    </View>
  );
}

function HeadButton({ icon, label, onPress }: { icon: keyof typeof Ionicons.glyphMap; label: string; onPress: () => void }) {
  return (
    <Pressable hitSlop={4} accessibilityLabel={label} onPress={onPress} style={({ pressed }) => ({ width: 36, height: 36, borderRadius: 18, alignItems: "center", justifyContent: "center", backgroundColor: pressed ? colors.cardMuted : undefined })}>
      <Ionicons name={icon} size={20} color={colors.textSoft} />
    </Pressable>
  );
}

function RoundButton({ icon, label, onPress, bg, color, disabled }: { icon: keyof typeof Ionicons.glyphMap; label: string; onPress: () => void; bg: string; color: string; disabled?: boolean }) {
  return (
    <Pressable accessibilityLabel={label} disabled={disabled} onPress={onPress} style={({ pressed }) => ({ width: 36, height: 36, borderRadius: 18, alignItems: "center", justifyContent: "center", backgroundColor: bg, opacity: pressed ? 0.7 : 1, transform: [{ scale: pressed ? 0.92 : 1 }] })}>
      <Ionicons name={icon} size={icon === "stop" ? 14 : 18} color={color} />
    </Pressable>
  );
}

const UserBubble = memo(function UserBubble({ text, ts }: { text: string; ts?: number }) {
  return (
    <View style={{ alignItems: "flex-end", marginTop: 14, marginBottom: 6 }}>
      {ts ? <Text style={{ fontSize: 11, color: colors.textFaint, marginBottom: 3 }}>{clock(ts)}</Text> : null}
      <Pressable
        onLongPress={() => void Clipboard.setStringAsync(text).then(() => toast("已复制"))}
        style={{ maxWidth: "84%", paddingHorizontal: 14, paddingVertical: 9, borderRadius: 18, borderBottomRightRadius: 5, backgroundColor: colors.primarySoft }}
      >
        <Text selectable style={{ fontSize: 16, lineHeight: 22, color: colors.text }}>{text}</Text>
      </Pressable>
    </View>
  );
});

function Answer({ m, now, saved }: { m: Msg; now: number; saved: string }) {
  const gs = groups(m);
  const phase = phaseOf(m, now);
  const live = !!m.live;
  const text = textOf(m);
  const cost = aiCostLine(m);
  return (
    <View style={{ marginTop: 8, marginBottom: 4 }}>
      {gs.map((g, gi) =>
        g.k === "tools" ? (
          <AiSteps key={gi} items={g.items} live={live} tail={gi === gs.length - 1} />
        ) : (
          <View key={gi}>
            {(() => {
              const segs = segments(g.v, live);
              return segs.map((sg, si) =>
                sg.k === "md" ? (
                  <Markdown key={sg.key} text={sg.text} caret={gi === gs.length - 1 && si === segs.length - 1 && phase === "typing"} />
                ) : (
                  <AiCards key={sg.key} refs={sg.refs} cards={m.cards} open={sg.open} />
                ),
              );
            })()}
          </View>
        ),
      )}
      {phase === "thinking" ? <Thinking label={m.parts.length ? "正在整理" : "正在思考"} /> : null}
      {saved ? (
        <View style={{ flexDirection: "row", alignItems: "center", gap: 6, marginVertical: 4 }}>
          <Ionicons name="bulb-outline" size={13} color={colors.primary} />
          <Text numberOfLines={2} style={{ flex: 1, fontSize: 12, color: colors.textSoft }}>已记住：{saved}</Text>
        </View>
      ) : null}
      {m.error ? (
        <View style={{ flexDirection: "row", alignItems: "center", gap: 6, marginVertical: 6 }}>
          <Ionicons name="alert-circle-outline" size={14} color={colors.danger} />
          <Text style={{ flex: 1, color: colors.danger, fontSize: 13 }}>{m.error}</Text>
        </View>
      ) : null}
      {!live && text ? (
        <View style={{ flexDirection: "row", alignItems: "center", gap: 6, marginTop: 2 }}>
          <Pressable hitSlop={8} accessibilityLabel="复制" onPress={() => void Clipboard.setStringAsync(text).then(() => toast("已复制"))} style={({ pressed }) => ({ width: 28, height: 28, borderRadius: 8, alignItems: "center", justifyContent: "center", backgroundColor: pressed ? colors.cardMuted : undefined })}>
            <Ionicons name="copy-outline" size={14} color={colors.textSoft} />
          </Pressable>
          <Text style={{ fontSize: 11, color: colors.textFaint }}>{[clock(m.ts), cost].filter(Boolean).join(" · ")}</Text>
        </View>
      ) : null}
    </View>
  );
}

function Thinking({ label }: { label: string }) {
  const [a] = useState(() => new Animated.Value(0));
  useEffect(() => {
    const l = Animated.loop(Animated.timing(a, { toValue: 1, duration: 1200, easing: Easing.linear, useNativeDriver: Platform.OS !== "web" }));
    l.start();
    return () => l.stop();
  }, [a]);
  const dot = (i: number) => {
    const s = i * 0.15;
    const v = a.interpolate({ inputRange: [0, s, s + 0.3, s + 0.6, 1], outputRange: [0.4, 0.4, 1, 0.4, 0.4], extrapolate: "clamp" });
    return <Animated.View key={i} style={{ width: 7, height: 7, borderRadius: 4, backgroundColor: colors.primary, opacity: v }} />;
  };
  return (
    <View style={{ flexDirection: "row", alignItems: "center", gap: 5, paddingVertical: 10 }}>
      {dot(0)}
      {dot(1)}
      {dot(2)}
      <Text style={{ marginLeft: 6, fontSize: 13, color: colors.textSoft }}>{label}</Text>
    </View>
  );
}
