// Panes that slide over the chat inside the assistant sheet: a step's full text, chat history (GET /api/ai/chats: open, delete) and
// preferences and memory (GET /api/ai/notes: what the assistant remembers, by kind; the user adds and deletes entries).
import { useEffect, useState } from "react";
import { KeyboardAvoidingView, Platform, Pressable, ScrollView, Text, TextInput, View } from "react-native";
import * as Clipboard from "expo-clipboard";
import { useSafeAreaInsets } from "react-native-safe-area-context";
import { Ionicons } from "@expo/vector-icons";
import type { AiMemoryKind } from "@shared/api-types";
import { addNote, ai, deleteChat, deleteNote, loadChats, loadNotes, MEMORY_KIND_LABEL, openChat, useAi } from "@/lib/ai";
import { ago } from "@/lib/format";
import { colors, radius } from "@/lib/theme";
import { confirm, EmptyState, ErrorBox, PillButton, Pull, toast, toastError } from "@/components/ui"
import { Bone } from "@/components/Skeletons";

function Head({ title, onClose, right }: { title: string; onClose: () => void; right?: React.ReactNode }) {
  return (
    <View style={{ flexDirection: "row", alignItems: "center", gap: 8, paddingHorizontal: 12, paddingTop: 14, paddingBottom: 10, borderBottomWidth: 1, borderColor: colors.border }}>
      <Pressable hitSlop={10} accessibilityLabel="返回" onPress={onClose} style={({ pressed }) => ({ width: 36, height: 36, borderRadius: 18, alignItems: "center", justifyContent: "center", backgroundColor: pressed ? colors.cardMuted : colors.card })}>
        <Ionicons name="chevron-back" size={20} color={colors.text} />
      </Pressable>
      <Text style={{ flex: 1, fontSize: 17, fontWeight: "700", color: colors.text }}>{title}</Text>
      {right}
    </View>
  );
}

function Skeletons() {
  return (
    <View style={{ padding: 16, gap: 12 }}>
      {[0, 1, 2, 3].map((i) => <Bone key={i} width="100%" height={52} />)}
    </View>
  );
}

export function HistoryPane({ onClose }: { onClose: () => void }) {
  const s = useAi();
  const [state, setState] = useState<"loading" | "ok" | string>("loading");
  const fetchIt = () => loadChats().then(() => setState("ok"), (e) => setState(e instanceof Error ? e.message : String(e)));
  const load = () => {
    setState("loading");
    void fetchIt();
  };
  useEffect(() => {
    void fetchIt();
  }, []);
  return (
    <View style={{ flex: 1 }}>
      <Head title="历史对话" onClose={onClose} />
      {state === "loading" && !s.chats.length ? <Skeletons /> : state !== "ok" && state !== "loading" && !s.chats.length ? (
        <View style={{ padding: 16 }}><ErrorBox text={`未能读取历史对话：${state}`} onRetry={load} /></View>
      ) : !s.chats.length ? (
        <EmptyState icon="chatbubbles-outline" text="还没有对话" />
      ) : (
        <ScrollView contentContainerStyle={{ padding: 12, paddingBottom: 40, gap: 6 }} refreshControl={<Pull onRefresh={fetchIt} />}>
          {s.chats.map((c) => (
            <Pressable
              key={c.id}
              onPress={() => {
                onClose();
                void openChat(c.id).catch((e) => toastError("未能打开对话", e));
              }}
              style={({ pressed }) => ({ flexDirection: "row", alignItems: "center", gap: 10, paddingVertical: 11, paddingLeft: 14, paddingRight: 6, borderRadius: radius.md, backgroundColor: pressed ? colors.cardMuted : c.id === ai.chatId ? colors.primarySoft : colors.card })}
            >
              <View style={{ flex: 1 }}>
                <Text numberOfLines={1} style={{ fontSize: 15, color: colors.text, fontWeight: c.id === ai.chatId ? "600" : "400" }}>{c.title || "新对话"}</Text>
                <Text style={{ fontSize: 12, color: colors.textSoft, marginTop: 2 }}>
                  {ago(c.updatedAt)}{c.costUsd ? ` · $${c.costUsd.toFixed(3)}` : ""}{c.running ? " · 正在回答" : ""}
                </Text>
              </View>
              <Pressable
                hitSlop={8}
                accessibilityLabel="删除对话"
                onPress={() => confirm("删除这个对话？", c.title, "删除", () => {
                  deleteChat(c.id).then(() => toast("已删除对话"), (e) => toastError("未能删除对话", e));
                }, true)}
                style={({ pressed }) => ({ width: 36, height: 36, borderRadius: 18, alignItems: "center", justifyContent: "center", opacity: pressed ? 0.5 : 1 })}
              >
                <Ionicons name="trash-outline" size={17} color={colors.textSoft} />
              </Pressable>
            </Pressable>
          ))}
        </ScrollView>
      )}
    </View>
  );
}

const KINDS: AiMemoryKind[] = ["profile", "fact", "reading", "event", "plan"];

export function NotesPane({ onClose }: { onClose: () => void }) {
  const s = useAi();
  const [state, setState] = useState<"loading" | "ok" | string>("loading");
  const [text, setText] = useState("");
  const [busy, setBusy] = useState(false);
  const fetchIt = () => loadNotes().then(() => setState("ok"), (e) => setState(e instanceof Error ? e.message : String(e)));
  const load = () => {
    setState("loading");
    void fetchIt();
  };
  useEffect(() => {
    void fetchIt();
  }, []);
  const add = () => {
    const t = text.trim();
    if (!t) return;
    setBusy(true);
    addNote(t)
      .then(() => {
        setText("");
        toast("已记住");
      }, (e) => toastError("未能保存", e))
      .finally(() => setBusy(false));
  };
  return (
    <View style={{ flex: 1 }}>
      <Head title="偏好与记忆" onClose={onClose} />
      <KeyboardAvoidingView style={{ flex: 1 }} behavior={Platform.OS === "ios" ? "padding" : undefined}>
      <ScrollView keyboardShouldPersistTaps="handled" contentContainerStyle={{ padding: 14, paddingBottom: 40, gap: 12 }} refreshControl={<Pull onRefresh={fetchIt} />}>
        <Text style={{ fontSize: 13, lineHeight: 19, color: colors.textSoft }}>助手会记住你的口味和约定，推荐和回答时参考。口味画像每次都会带上；其余按问题找出相关的几条。</Text>
        <View style={{ flexDirection: "row", gap: 8, alignItems: "center" }}>
          <TextInput
            value={text}
            onChangeText={setText}
            placeholder="写一条，例如：不看恐怖小说"
            placeholderTextColor={colors.textFaint}
            maxLength={300}
            onSubmitEditing={add}
            style={{ flex: 1, height: 42, paddingHorizontal: 12, borderRadius: radius.md, backgroundColor: colors.card, color: colors.text, fontSize: 15 }}
          />
          <PillButton small label="添加" onPress={add} loading={busy} disabled={!text.trim()} />
        </View>
        {state === "loading" && !s.notes.length ? <Skeletons /> : state !== "ok" && state !== "loading" && !s.notes.length ? (
          <ErrorBox text={`未能读取记忆：${state}`} onRetry={load} />
        ) : !s.notes.length ? (
          <EmptyState icon="bulb-outline" text="还没有记忆。聊得多了，助手会自己记下你的口味。" />
        ) : (
          KINDS.map((k) => {
            const list = s.notes.filter((n) => n.kind === k);
            if (!list.length) return null;
            return (
              <View key={k} style={{ gap: 6 }}>
                <Text style={{ fontSize: 13, fontWeight: "600", color: colors.textSoft, marginTop: 4 }}>{MEMORY_KIND_LABEL[k]}</Text>
                {list.map((n) => (
                  <View key={n.id} style={{ flexDirection: "row", alignItems: "center", gap: 8, paddingVertical: 10, paddingLeft: 12, paddingRight: 4, borderRadius: radius.md, backgroundColor: colors.card }}>
                    <View style={{ flex: 1 }}>
                      <Text selectable style={{ fontSize: 15, lineHeight: 21, color: colors.text }}>{n.text}</Text>
                      <Text style={{ fontSize: 12, color: colors.textFaint, marginTop: 2 }}>{n.by === "owner" ? "你写的" : "助手记的"} · {ago(n.updatedAt)}{n.tags.length ? ` · ${n.tags.join("、")}` : ""}</Text>
                    </View>
                    <Pressable
                      hitSlop={8}
                      accessibilityLabel="删除这条记忆"
                      onPress={() => confirm("删除这条记忆？", n.text, "删除", () => {
                        deleteNote(n.id).then(() => toast("已删除"), (e) => toastError("未能删除", e));
                      }, true)}
                      style={({ pressed }) => ({ width: 36, height: 36, borderRadius: 18, alignItems: "center", justifyContent: "center", opacity: pressed ? 0.5 : 1 })}
                    >
                      <Ionicons name="trash-outline" size={16} color={colors.textSoft} />
                    </Pressable>
                  </View>
                ))}
              </View>
            );
          })
        )}
      </ScrollView>
      </KeyboardAvoidingView>
    </View>
  );
}

// A step's full request / result, opened from AiSteps (it renders far from the sheet's pane state).
type FullText = { title: string; text: string };
const textListeners = new Set<(r: FullText) => void>();
export function showFullText(title: string, text: string) {
  textListeners.forEach((l) => l({ title, text }));
}
export function onShowFullText(l: (r: FullText) => void) {
  textListeners.add(l);
  return () => void textListeners.delete(l);
}

/** Long text as native iOS text: drag the handles to select any span, then copy / look up / share. */
export function SelectPane({ text, title, onClose }: { text: string; title: string; onClose: () => void }) {
  const insets = useSafeAreaInsets();
  return (
    <View style={{ flex: 1 }}>
      <Head title={title} onClose={onClose} right={<PillButton small variant="soft" icon="copy-outline" label="全部复制" onPress={() => void Clipboard.setStringAsync(text).then(() => toast("已复制全文"))} />} />
      <TextInput
        value={text}
        editable={false}
        multiline
        scrollEnabled
        style={{ flex: 1, paddingHorizontal: 16, paddingTop: 12, paddingBottom: insets.bottom + 24, fontFamily: Platform.select({ ios: "Menlo", default: "monospace" }), fontSize: 12, lineHeight: 18, color: colors.textSoft, textAlignVertical: "top" }}
      />
    </View>
  );
}
