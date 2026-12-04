// 发现: search the online sources of one kind (电子书 / 漫画). Every enabled source is asked in parallel and
// shows its own results or its own error with the action it names (API.md §7: no aggregate endpoint).
// Without a query the page lists the sources and their state.
import { useState } from "react";
import { ActivityIndicator, Pressable, ScrollView, Text, TextInput, View } from "react-native";
import { useLocalSearchParams, useRouter } from "expo-router";
import { Ionicons } from "@expo/vector-icons";
import { EmptyState, ErrorBox, FadeIn, Pull, Segmented, SectionTitle, Skeleton, TAB_BAR_SPACE, TabHeader, styles, tap } from "@/components/ui";
import { SourceCard, SourceItemRow, StatusDot, runErrorAction } from "@/components/SourceParts";
import { api, type Kind, type SourceInfo } from "@/lib/api";
import { searchableSources } from "@shared/api-client";
import { useQuery } from "@/lib/query";
import { colors, radius } from "@/lib/theme";
import { signedInOnly } from "@/components/SignedOut";

const PREVIEW = 5;

function SourceResults({ s, q }: { s: SourceInfo; q: string }) {
  const router = useRouter();
  const r = useQuery(`srcsearch:${s.id}:${q}`, () => api.sourceSearch(s.id, q, 1), { staleMs: 5 * 60_000 });
  const items = r.data?.items ?? [];
  return (
    <View style={{ marginTop: 18 }}>
      <View style={{ flexDirection: "row", alignItems: "center", gap: 8, marginBottom: 4 }}>
        <Text style={{ fontSize: 16, fontWeight: "700", color: colors.text }}>{s.name}</Text>
        {r.loading ? <ActivityIndicator size="small" color={colors.textFaint} /> : r.data ? <Text style={styles.faint}>{r.data.total ?? items.length}{r.data.hasMore && r.data.total === null ? "+" : ""} 条</Text> : null}
        <View style={{ flex: 1 }} />
        {items.length > PREVIEW || r.data?.hasMore ? (
          <Pressable hitSlop={8} onPress={() => { tap(); router.push({ pathname: "/source/[sourceId]", params: { sourceId: s.id, q } }); }}>
            <Text style={{ color: colors.primary, fontSize: 13, fontWeight: "600" }}>查看全部</Text>
          </Pressable>
        ) : null}
      </View>
      {r.error ? (
        <ErrorBox style={{ margin: 0, marginTop: 4 }} text={r.error} action={r.errorAction} onAction={(a) => void runErrorAction(a, { sourceId: s.id, retry: r.refresh })} onRetry={() => void r.refresh()} />
      ) : null}
      {!r.data && !r.error ? (
        <View style={{ gap: 10, marginTop: 6 }}>
          {[0, 1].map((i) => (
            <View key={i} style={{ flexDirection: "row", gap: 12 }}>
              <Skeleton width={56} height={84} />
              <View style={{ flex: 1, gap: 8, paddingTop: 4 }}><Skeleton width="70%" height={15} /><Skeleton width="45%" height={12} /></View>
            </View>
          ))}
        </View>
      ) : null}
      {r.data && !items.length ? <Text style={[styles.faint, { paddingVertical: 8 }]}>没有找到</Text> : null}
      {items.slice(0, PREVIEW).map((it) => <SourceItemRow key={it.id} item={it} />)}
    </View>
  );
}

function Discover() {
  const params = useLocalSearchParams<{ q?: string }>();
  const [kind, setKind] = useState<Kind>("ebook");
  const [text, setText] = useState(params.q ?? "");
  const [q, setQ] = useState(params.q ?? "");
  // a new ?q= (from 书库 search → 去网上找) replaces the query, adjusted during render
  const [lastParam, setLastParam] = useState(params.q);
  if (params.q !== lastParam) {
    setLastParam(params.q);
    if (params.q) {
      setText(params.q);
      setQ(params.q);
    }
  }
  const sources = useQuery("sources", () => api.sources());
  const ofKind = (sources.data ?? []).filter((s) => s.kind === kind);
  const searchable = searchableSources(ofKind);
  const unusable = ofKind.filter((s) => s.enabled && s.caps.search && s.status.state !== "ok");

  return (
    <ScrollView style={{ flex: 1 }} keyboardShouldPersistTaps="handled" keyboardDismissMode="on-drag" contentContainerStyle={{ paddingBottom: TAB_BAR_SPACE }} refreshControl={<Pull onRefresh={() => sources.refresh()} />}>
      <TabHeader title="发现" />
      <View style={{ paddingHorizontal: 18, gap: 12 }}>
        <Segmented value={kind} onChange={setKind} options={[{ value: "ebook", label: "电子书" }, { value: "comic", label: "漫画" }]} />
        <View style={{ flexDirection: "row", alignItems: "center", gap: 8, height: 46, borderRadius: radius.md, paddingHorizontal: 12, backgroundColor: colors.card, borderWidth: 1, borderColor: colors.border }}>
          <Ionicons name="search" size={18} color={colors.textFaint} />
          <TextInput
            value={text}
            onChangeText={setText}
            onSubmitEditing={() => setQ(text.trim())}
            returnKeyType="search"
            placeholder={kind === "ebook" ? "在网上找书：书名、作者或 ISBN" : "在网上找漫画"}
            placeholderTextColor={colors.textFaint}
            style={{ flex: 1, fontSize: 16, color: colors.text, height: "100%" }}
            accessibilityLabel="搜索网上的书"
          />
          {text ? <Pressable hitSlop={8} onPress={() => { tap(); setText(""); setQ(""); }}><Ionicons name="close-circle" size={18} color={colors.textFaint} /></Pressable> : null}
        </View>

        {sources.error && !sources.data ? <ErrorBox style={{ margin: 0 }} text={sources.error} onRetry={() => void sources.refresh()} /> : null}
        {!sources.data && !sources.error ? <View style={{ gap: 10 }}>{[0, 1, 2].map((i) => <Skeleton key={i} width="100%" height={68} />)}</View> : null}

        {q ? (
          <FadeIn key={`${kind}:${q}`}>
            {searchable.length === 0 && sources.data ? <EmptyState icon="globe-outline" text={`没有可用的${kind === "ebook" ? "电子书" : "漫画"}来源，请在下方来源里开启或设置。`} /> : null}
            {searchable.map((s) => <SourceResults key={s.id} s={s} q={q} />)}
          </FadeIn>
        ) : sources.data ? (
          <FadeIn key={kind}>
            {unusable.length ? (
              <View style={{ padding: 12, borderRadius: radius.md, backgroundColor: colors.warning + "18", borderWidth: 1, borderColor: colors.warning + "44", gap: 6 }}>
                <Text style={{ fontWeight: "700", color: colors.text }}>有 {unusable.length} 个来源需要处理</Text>
                {unusable.map((s) => (
                  <View key={s.id} style={{ flexDirection: "row", gap: 8, alignItems: "center" }}>
                    <Text style={{ color: colors.text, fontSize: 13, width: 90 }} numberOfLines={1}>{s.name}</Text>
                    <StatusDot status={s.status} />
                  </View>
                ))}
              </View>
            ) : null}
            <SectionTitle title="来源" />
            <View style={{ gap: 10 }}>
              {ofKind.map((s) => <SourceCard key={s.id} s={s} />)}
              {ofKind.length === 0 ? <EmptyState icon="globe-outline" text="服务器上还没有这类来源" /> : null}
            </View>
          </FadeIn>
        ) : null}
      </View>
    </ScrollView>
  );
}

export default signedInOnly("发现", "登录书库服务器后可以搜索书源、下载到书库。", Discover);
