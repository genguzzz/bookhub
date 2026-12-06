// "Find sources" on an index item (Douban Books, WeChat Read, Open Library, Bangumi, AniList), the same as the web page: the server
// searches every enabled download source of the item's kind (API.md §7 "Find sources") and each source shows its results
// or its own error. A result opens that source's item page, where the existing download / import actions are.
import { useState } from "react";
import { ActivityIndicator, Pressable, Text, TextInput, View } from "react-native";
import { useRouter } from "expo-router";
import { Ionicons } from "@expo/vector-icons";
import { Chip, ChipRow, ErrorBox, PillButton, Press, styles } from "./ui"
import { SourceItemRow, runErrorAction } from "./SourceParts";
import type { ErrorAction, FindGroup, FindResult } from "@/lib/api";
import { colors, fonts, radius } from "@/lib/theme";
import { addToLibrary, openInLibrary, useMembership } from "@/lib/library";
import { Bone } from "./Skeletons";

const PREVIEW = 4;

type Find = { data?: FindResult | null; error?: string | null; errorAction?: ErrorAction; loading: boolean; refresh: () => Promise<void> };

export function FindSection({ sourceId, find, onQuery }: { sourceId: string; find: Find; onQuery: (q: string | undefined) => void }) {
  const r = find.data;
  const [text, setText] = useState<string | null>(null);
  const shown = text ?? r?.query ?? "";
  const submit = (q: string) => {
    const t = q.trim();
    setText(t);
    onQuery(t && t !== r?.queries[0] ? t : undefined);
  };
  return (
    <View style={{ marginTop: 26 }}>
      <View style={{ flexDirection: "row", alignItems: "center", gap: 8, paddingHorizontal: 18 }}>
        <Text style={{ flex: 1, fontFamily: fonts.display, fontSize: 20, fontWeight: "700", color: colors.text }}>找资源</Text>
        {find.loading && r ? <ActivityIndicator size="small" color={colors.textFaint} /> : null}
      </View>
      <View style={{ marginHorizontal: 18, marginTop: 10, flexDirection: "row", alignItems: "center", gap: 8, height: 40, borderRadius: radius.md, paddingHorizontal: 10, backgroundColor: colors.card }}>
        <Ionicons name="search" size={17} color={colors.textSoft} />
        <TextInput
          value={shown}
          onChangeText={setText}
          onSubmitEditing={() => submit(shown)}
          returnKeyType="search"
          placeholder="在下载来源里搜索"
          placeholderTextColor={colors.textFaint}
          style={{ flex: 1, fontSize: 16, color: colors.text, height: "100%" }}
          accessibilityLabel="找资源的关键词"
        />
      </View>
      {r && r.queries.length > 1 ? (
        <ChipRow style={{ marginTop: 10 }}>
          {r.queries.map((q) => <Chip key={q} label={q} active={q === r.query} onPress={() => submit(q)} />)}
        </ChipRow>
      ) : null}
      {find.error && !r ? <ErrorBox style={{ marginHorizontal: 18 }} text={find.error} action={find.errorAction} onAction={(a) => void runErrorAction(a, { sourceId, retry: find.refresh })} onRetry={() => void find.refresh()} /> : null}
      {!r && !find.error ? (
        <View style={{ paddingHorizontal: 18, marginTop: 14, gap: 12 }}>
          <Text style={styles.faint}>正在各下载来源里搜索…</Text>
          {[0, 1].map((i) => (
            <View key={i} style={{ flexDirection: "row", gap: 12 }}>
              <Bone width={56} height={84} />
              <View style={{ flex: 1, gap: 8, paddingTop: 4 }}><Bone width="70%" height={15} /><Bone width="45%" height={12} /></View>
            </View>
          ))}
        </View>
      ) : null}
      {r && !r.groups.length ? <Text style={[styles.faint, { paddingHorizontal: 18, paddingVertical: 12 }]}>没有可用的{r.kind === "comic" ? "漫画" : "电子书"}下载来源，可以在来源设置里开启。</Text> : null}
      {r?.groups.map((g) => <Group key={g.sourceId} g={g} query={r.query} retry={find.refresh} />)}
    </View>
  );
}

function Group({ g, query, retry }: { g: FindGroup; query: string; retry: () => Promise<void> }) {
  const router = useRouter();
  const [all, setAll] = useState(false);
  const list = g.items ?? []; // older servers sent null for a source that found nothing
  const items = all ? list : list.slice(0, PREVIEW);
  const more = list.length > PREVIEW && !all;
  return (
    <View style={{ marginTop: 18, paddingHorizontal: 18 }}>
      <View style={{ flexDirection: "row", alignItems: "center", gap: 8, marginBottom: 2 }}>
        <Text style={{ fontSize: 17, fontWeight: "700", color: colors.text }}>{g.sourceName}</Text>
        {!g.error ? <Text style={styles.faint}>{g.total ?? list.length}{g.hasMore && g.total === null ? "+" : ""} 条</Text> : null}
        <View style={{ flex: 1 }} />
        {more || g.hasMore ? (
          <Pressable hitSlop={8} onPress={() => (more ? setAll(true) : router.push({ pathname: "/source/[sourceId]", params: { sourceId: g.sourceId, q: query } }))}>
            <Text style={{ color: colors.primary, fontSize: 15 }}>全部</Text>
          </Pressable>
        ) : null}
      </View>
      {g.error ? (
        <ErrorBox style={{ margin: 0, marginTop: 6 }} text={g.error.message} code={g.error.code} action={g.error.action} onAction={(a) => void runErrorAction(a, { sourceId: g.sourceId, retry })} onRetry={() => void retry()} />
      ) : null}
      {!g.error && !list.length ? <Text style={[styles.faint, { paddingVertical: 8 }]}>没有找到</Text> : null}
      {items.map((it) => <SourceItemRow key={it.id} item={it} />)}
    </View>
  );
}

/** An index item's place in my library: "in library" (opens it) or "on the server" with an "add to library" button. */
export function LibraryBar({ item }: { item: { sourceId: string; id: string; title: string; inLibrary: FindResult["inLibrary"]; inStore: FindResult["inStore"] } }) {
  const m = useMembership(item);
  const [busy, setBusy] = useState(false);
  if (m.inLibrary) {
    const l = m.inLibrary;
    return (
      <Press label="在书库中打开" onPress={() => openInLibrary(l)}
        style={{ marginHorizontal: 18, marginTop: 14, padding: 12, borderRadius: radius.md, backgroundColor: colors.success + "1F", flexDirection: "row", alignItems: "center", gap: 10 }}>
        <Ionicons name="checkmark-circle" size={20} color={colors.success} />
        <Text style={{ flex: 1, color: colors.text, fontSize: 15 }}>这本书已在书库</Text>
        <Ionicons name="chevron-forward" size={16} color={colors.textFaint} />
      </Press>
    );
  }
  if (!m.inStore) return null;
  const store = m.inStore;
  return (
    <View style={{ marginHorizontal: 18, marginTop: 14, padding: 12, paddingLeft: 14, borderRadius: radius.md, backgroundColor: colors.primarySoft, flexDirection: "row", alignItems: "center", gap: 10 }}>
      <Ionicons name="cloud-done-outline" size={20} color={colors.primary} />
      <View style={{ flex: 1, gap: 2 }}>
        <Text style={{ color: colors.text, fontSize: 15, fontWeight: "600" }}>服务器已有</Text>
        <Text style={styles.faint} numberOfLines={1}>不用下载，加入后马上可以读</Text>
      </View>
      <PillButton small icon="add" label="加入书库" loading={busy} onPress={() => { setBusy(true); void addToLibrary(item, store).finally(() => setBusy(false)); }} />
    </View>
  );
}
