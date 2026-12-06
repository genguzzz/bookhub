// The chat header's model chip and the menu it opens: model, thinking effort, web search for the next questions.
// The choices come from GET /api/ai/options, so every client shows the same menu; this phone keeps only what it
// picked (lib/ai.ts). Nothing picked = nothing sent: the server's default applies (efforts start with Default = "").
import { useEffect } from "react";
import { Pressable, Switch, Text, View } from "react-native";
import { Ionicons } from "@expo/vector-icons";
import type { AiChoice } from "@shared/api-types";
import { ai, setEffort, setModel, setWebSearch, useAiSelect } from "@/lib/ai";
import { api } from "@/lib/api";
import { useQuery } from "@/lib/query";
import { colors, radius } from "@/lib/theme";
import { Sheet } from "@/components/ui";

export function useModelChoice() {
  const opts = useQuery("ai:options", () => api.aiOptions(), { staleMs: 10 * 60_000 }).data;
  const pickedModel = useAiSelect((a) => a.model);
  const pickedEffort = useAiSelect((a) => a.effort);
  const pickedWeb = useAiSelect((a) => a.webSearch);
  // a pick the server no longer offers falls back to its default
  useEffect(() => {
    if (!opts) return;
    if (ai.model && !opts.models.some((m) => m.value === ai.model)) setModel(null);
    if (ai.effort && !opts.efforts.some((e) => e.value === ai.effort)) setEffort(null);
  }, [opts]);
  const model = opts?.models.find((m) => m.value === (pickedModel ?? opts.defaults.model)) ?? null;
  const effort = opts?.efforts.find((e) => e.value === (pickedEffort ?? opts.defaults.effort)) ?? null;
  return { opts, model, effort, webSearch: pickedWeb ?? opts?.webSearch.default ?? true };
}

/** "Sonnet · thinking low" (the level only when one is picked); tap opens the menu. */
export function ModelChip({ onPress }: { onPress: () => void }) {
  const { model, effort } = useModelChoice();
  const level = effort?.value ? ` · 思考${effort.label}` : "";
  return (
    <Pressable hitSlop={8} accessibilityRole="button" accessibilityLabel="模型与思考程度" onPress={onPress} style={({ pressed }) => ({ flexDirection: "row", alignItems: "center", gap: 3, alignSelf: "flex-start", opacity: pressed ? 0.55 : 1 })}>
      <Text style={{ fontSize: 12, color: colors.textSoft }}>{model?.label ?? "模型"}{level}</Text>
      <Ionicons name="chevron-down" size={11} color={colors.textSoft} />
    </Pressable>
  );
}

function Option({ o, on, onPress }: { o: AiChoice; on: boolean; onPress: () => void }) {
  return (
    <Pressable accessibilityRole="radio" accessibilityState={{ selected: on }} onPress={onPress}
      style={({ pressed }) => ({ flexDirection: "row", alignItems: "center", gap: 10, paddingVertical: 9, paddingHorizontal: 12, borderRadius: radius.sm, backgroundColor: on || pressed ? colors.cardMuted : "transparent" })}>
      <View style={{ flex: 1 }}>
        <Text style={{ fontSize: 15, color: colors.text, fontWeight: on ? "600" : "400" }}>{o.label}</Text>
        {o.hint ? <Text style={{ fontSize: 12, color: colors.textSoft, marginTop: 1 }}>{o.hint}</Text> : null}
      </View>
      {on ? <Ionicons name="checkmark" size={17} color={colors.primary} /> : null}
    </Pressable>
  );
}

const Title = ({ children }: { children: string }) => <Text style={{ fontSize: 12, color: colors.textSoft, marginTop: 10, marginBottom: 2, marginLeft: 12 }}>{children}</Text>;

export function ModelMenu({ visible, onClose }: { visible: boolean; onClose: () => void }) {
  const { opts, model, effort, webSearch } = useModelChoice();
  return (
    <Sheet visible={visible} onClose={onClose} title="模型与思考" scroll>
      {!opts ? (
        <Text style={{ fontSize: 14, color: colors.textSoft, padding: 12 }}>正在读取选项…</Text>
      ) : (
        <View style={{ paddingBottom: 8 }}>
          <Title>模型</Title>
          {opts.models.map((m) => <Option key={m.value} o={m} on={m.value === model?.value} onPress={() => setModel(m.value === opts.defaults.model ? null : m.value)} />)}
          <Title>思考程度</Title>
          {opts.efforts.map((e) => <Option key={e.value || "default"} o={e} on={e.value === effort?.value} onPress={() => setEffort(e.value || null)} />)}
          <View style={{ height: 1, backgroundColor: colors.border, marginVertical: 10, marginHorizontal: 12 }} />
          <View style={{ flexDirection: "row", alignItems: "center", paddingHorizontal: 12, gap: 10 }}>
            <View style={{ flex: 1 }}>
              <Text style={{ fontSize: 15, color: colors.text }}>联网搜索</Text>
              <Text style={{ fontSize: 12, color: colors.textSoft, marginTop: 1 }}>{opts.webSearch.hint}</Text>
            </View>
            <Switch value={webSearch} onValueChange={setWebSearch} trackColor={{ true: colors.primary }} />
          </View>
        </View>
      )}
    </Sheet>
  );
}
