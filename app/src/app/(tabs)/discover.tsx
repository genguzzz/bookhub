// Discover, like a store front: pick Ebooks / Comics, then a source (segmented tabs, like mediahub). The source's own
// recommendation lists (explore sections: Popular, Recommended, Recently updated...) show either as cover shelves, each with All → the
// source page on that section, or (the layout button, remembered) as a two-column feed of one list at a time that
// loads more as it scrolls. A search runs every enabled source of the kind in parallel, each with its own results
// or error (API.md §7: no aggregate endpoint). Source state and settings live in the Sources sheet.
import { useCallback, useState, type ReactElement } from "react";
import { ActivityIndicator, FlatList, Pressable, ScrollView, Text, TextInput, useWindowDimensions, View } from "react-native";
import { useLocalSearchParams, useRouter } from "expo-router";
import { Ionicons } from "@expo/vector-icons";
import { Cover } from "@/components/Cover";
import { Chip, ChipRow, EmptyState, ErrorBox, ErrorState, FadeIn, IconButton, MoreFooter, Press, Pull, Segmented, SectionTitle, Sheet, TAB_BAR_SPACE, TabHeader, styles } from "@/components/ui"
import { RankBadge, RatingText, SourceCard, SourceItemCard, SourceItemRow, itemHref, runErrorAction } from "@/components/SourceParts";
import { api, type ExploreSections, type Kind, type SourceInfo, type SourceItem } from "@/lib/api";
import { discoverOrder, searchableSources } from "@shared/api-client";
import { useQuery } from "@/lib/query";
import { usePages } from "@/lib/sourcePages";
import { setSettings, useSettings } from "@/lib/settings";
import { colors, radius } from "@/lib/theme";
import { signedInOnly } from "@/components/SignedOut";
import { Bone } from "@/components/Skeletons";
import { gridColumns } from "@/components/BookCards";
import { dockScroll } from "@/lib/dock";

const PREVIEW = 5;
const TILE = 104;
const SHELF = 15;
const PAD = 18;

type Section = ExploreSections["sections"][number];

function SourceTile({ item, width = TILE }: { item: SourceItem; width?: number }) {
  const router = useRouter();
  const big = width > 140;
  return (
    <Press onPress={() => router.push(itemHref(item.sourceId, item.id))} label={item.title} style={{ width }}>
      <View>
        <Cover url={item.coverUrl} title={item.title} width={width} radius={big ? 6 : 5} />
        {item.rank ? <RankBadge rank={item.rank} /> : null}
      </View>
      <Text style={{ fontSize: big ? 14 : 13, fontWeight: "500", color: colors.text, marginTop: 7, lineHeight: big ? 19 : 17 }} numberOfLines={2}>{item.title}</Text>
      {item.authors.length ? <Text style={{ fontSize: 12, color: colors.textSoft, marginTop: 2 }} numberOfLines={1}>{item.authors.join("、")}</Text> : null}
      {item.rating ? <RatingText rating={item.rating} /> : null}
      {big && item.latestChapter ? <Text style={{ fontSize: 12, color: colors.textFaint, marginTop: 1 }} numberOfLines={1}>更新到 {item.latestChapter}</Text> : null}
    </Press>
  );
}

function ShelfSkeleton() {
  return (
    <View style={{ flexDirection: "row", gap: 14 }}>
      {[0, 1, 2, 3].map((i) => (
        <View key={i} style={{ gap: 7 }}>
          <Bone width={TILE} height={TILE * 1.5} />
          <Bone width={TILE * 0.8} height={12} />
        </View>
      ))}
    </View>
  );
}

function Shelf({ src, section }: { src: SourceInfo; section: Section }) {
  const router = useRouter();
  const r = useQuery(`srcexplore:${src.id}:${section.id}`, () => api.sourceExplore(src.id, section.id, 1), { staleMs: 10 * 60_000 });
  const items = r.data?.items ?? [];
  if (r.data && !items.length) return null;
  return (
    <View>
      <SectionTitle title={section.title} onPress={() => router.push({ pathname: "/source/[sourceId]", params: { sourceId: src.id, section: section.id } })} />
      {r.error ? <ErrorBox style={{ margin: 0 }} text={r.error} action={r.errorAction} onAction={(a) => void runErrorAction(a, { sourceId: src.id, retry: r.refresh })} onRetry={() => void r.refresh()} /> : null}
      {!r.data && !r.error ? <ShelfSkeleton /> : null}
      {items.length ? (
        <ScrollView horizontal showsHorizontalScrollIndicator={false} style={{ marginHorizontal: -PAD }} contentContainerStyle={{ gap: 14, paddingHorizontal: PAD, paddingBottom: 4 }}>
          {items.slice(0, SHELF).map((it) => <SourceTile key={it.id} item={it} />)}
        </ScrollView>
      ) : null}
    </View>
  );
}

function useSections(src: SourceInfo) {
  return useQuery(`source:${src.id}:sections`, () => api.sourceSections(src.id), { staleMs: 10 * 60_000 });
}

function Shelves({ src }: { src: SourceInfo }) {
  const sections = useSections(src);
  if (sections.error && !sections.data)
    return <ErrorState style={{ paddingTop: 48 }} code={sections.errorCode} text={sections.error} action={sections.errorAction} onAction={(a) => void runErrorAction(a, { sourceId: src.id, retry: sections.refresh })} onRetry={() => void sections.refresh()} />;
  if (!sections.data) return <View style={{ marginTop: 28, gap: 14 }}><Bone width={90} height={20} /><ShelfSkeleton /></View>;
  if (!sections.data.sections.length) return <EmptyState icon="sparkles-outline" text={`${src.name}没有推荐列表，可以直接搜索`} />;
  return <>{sections.data.sections.map((s) => <Shelf key={s.id} src={src} section={s} />)}</>;
}

/** Two-column feed of one recommendation list (chips pick the list), more pages as it scrolls. */
function Feed({ src, header }: { src: SourceInfo; header: ReactElement }) {
  const { width } = useWindowDimensions();
  const g = gridColumns(width - PAD * 2);
  const tile = g.tile;
  const sections = useSections(src);
  const [picked, setPicked] = useState<string | null>(null);
  const sec = picked ?? sections.data?.sections[0]?.id ?? null;
  const fetchPage = useCallback((p: number) => api.sourceExplore(src.id, sec ?? "", p), [src.id, sec]);
  const list = usePages(sec ? `${src.id}|feed|${sec}` : null, fetchPage);
  return (
    <FlatList
      {...dockScroll}
      key={`feed${g.cols}`}
      data={list.items}
      keyExtractor={(it) => it.id}
      numColumns={g.cols}
      columnWrapperStyle={{ gap: g.gap, paddingHorizontal: PAD, alignItems: "flex-start" }}
      contentContainerStyle={{ paddingBottom: TAB_BAR_SPACE, gap: 22 }}
      keyboardShouldPersistTaps="handled"
      keyboardDismissMode="on-drag"
      ListHeaderComponent={
        <>
          {header}
          {sections.data && sections.data.sections.length > 1 ? (
            <ChipRow style={{ marginTop: 14 }}>
              {sections.data.sections.map((s) => <Chip key={s.id} label={s.title} active={s.id === sec} onPress={() => setPicked(s.id)} />)}
            </ChipRow>
          ) : null}
          {sections.error && !sections.data ? <ErrorBox text={sections.error} action={sections.errorAction} onAction={(a) => void runErrorAction(a, { sourceId: src.id, retry: sections.refresh })} onRetry={() => void sections.refresh()} /> : null}
          {list.error && !list.items.length ? <ErrorState style={{ paddingTop: 48 }} text={list.error} action={list.action} onAction={(a) => void runErrorAction(a, { sourceId: src.id, retry: list.refresh })} onRetry={() => void list.refresh()} /> : null}
          {sections.data && !sections.data.sections.length ? <EmptyState icon="sparkles-outline" text={`${src.name}没有推荐列表，可以直接搜索`} /> : null}
          <View style={{ height: 14 }} />
          {list.loading && !list.items.length ? (
            <View style={{ flexDirection: "row", flexWrap: "wrap", gap: g.gap, paddingHorizontal: PAD }}>
              {Array.from({ length: g.cols * 2 }, (_, i) => i).map((i) => <View key={i} style={{ gap: 8 }}><Bone width={tile} height={tile * 1.5} /><Bone width={tile * 0.7} height={13} /></View>)}
            </View>
          ) : null}
        </>
      }
      renderItem={({ item }) => <SourceItemCard item={item} width={tile} />}
      onEndReachedThreshold={0.8}
      onEndReached={() => list.more()}
      ListFooterComponent={<MoreFooter show={list.items.length > 0 && (list.hasMore || (!!list.error && list.items.length > 0))} error={list.items.length ? list.error ?? undefined : undefined} onRetry={() => list.retryMore()} />}
      refreshControl={<Pull onRefresh={() => Promise.all([sections.refresh(), list.refresh()])} />}
    />
  );
}

function SourceResults({ s, q, grid }: { s: SourceInfo; q: string; grid: boolean }) {
  const router = useRouter();
  const { width } = useWindowDimensions();
  const g = gridColumns(width - PAD * 2);
  const tile = g.tile;
  const r = useQuery(`srcsearch:${s.id}:${q}`, () => api.sourceSearch(s.id, q, 1), { staleMs: 5 * 60_000 });
  const items = r.data?.items ?? [];
  const preview = grid ? g.cols * 2 : PREVIEW;
  return (
    <View style={{ marginTop: 22 }}>
      <View style={{ flexDirection: "row", alignItems: "center", gap: 8, marginBottom: grid ? 12 : 4 }}>
        <Text style={{ fontSize: 19, fontWeight: "700", color: colors.text }}>{s.name}</Text>
        {r.loading ? <ActivityIndicator size="small" color={colors.textFaint} /> : r.data ? <Text style={styles.faint}>{r.data.total ?? items.length}{r.data.hasMore && r.data.total === null ? "+" : ""} 条</Text> : null}
        <View style={{ flex: 1 }} />
        {items.length > preview || r.data?.hasMore ? (
          <Pressable hitSlop={8} onPress={() => router.push({ pathname: "/source/[sourceId]", params: { sourceId: s.id, q } })}>
            <Text style={{ color: colors.primary, fontSize: 15 }}>全部</Text>
          </Pressable>
        ) : null}
      </View>
      {r.error ? <ErrorBox style={{ margin: 0, marginTop: 4 }} text={r.error} action={r.errorAction} onAction={(a) => void runErrorAction(a, { sourceId: s.id, retry: r.refresh })} onRetry={() => void r.refresh()} /> : null}
      {!r.data && !r.error ? (
        <View style={{ gap: 10, marginTop: 6 }}>
          {[0, 1].map((i) => (
            <View key={i} style={{ flexDirection: "row", gap: 12 }}>
              <Bone width={56} height={84} />
              <View style={{ flex: 1, gap: 8, paddingTop: 4 }}><Bone width="70%" height={15} /><Bone width="45%" height={12} /></View>
            </View>
          ))}
        </View>
      ) : null}
      {r.data && !items.length ? <Text style={[styles.faint, { paddingVertical: 8 }]}>没有找到</Text> : null}
      {grid ? (
        <View style={{ flexDirection: "row", flexWrap: "wrap", columnGap: g.gap, rowGap: 20, alignItems: "flex-start" }}>
          {items.slice(0, preview).map((it) => <SourceItemCard key={it.id} item={it} width={tile} />)}
        </View>
      ) : items.slice(0, preview).map((it) => <SourceItemRow key={it.id} item={it} />)}
    </View>
  );
}

function Discover() {
  const params = useLocalSearchParams<{ q?: string }>();
  const layout = useSettings((s) => s.discoverLayout);
  const grid = layout === "grid";
  const [kind, setKind] = useState<Kind>("ebook");
  const [text, setText] = useState(params.q ?? "");
  const [q, setQ] = useState(params.q ?? "");
  const [manage, setManage] = useState(false);
  const [picked, setPicked] = useState<Partial<Record<Kind, string>>>({}); // the chosen source per kind
  // a new ?q= (from library search → "Search online", an author's timeline) replaces the query, adjusted during render
  const [lastParam, setLastParam] = useState(params.q);
  if (params.q !== lastParam) {
    setLastParam(params.q);
    if (params.q) {
      setText(params.q);
      setQ(params.q);
    }
  }
  const sources = useQuery("sources", () => api.sources());
  const ofKind = discoverOrder((sources.data ?? []).filter((s) => s.kind === kind));
  const searchable = searchableSources(ofKind);
  const browsable = searchable.filter((s) => s.caps.explore);
  const current = browsable.find((s) => s.id === picked[kind]) ?? browsable[0];
  const needAttention = ofKind.filter((s) => s.enabled && s.caps.search && s.status.state !== "ok");
  const choose = (id: string) => setPicked((p) => ({ ...p, [kind]: id }));

  const header = (
    <View>
      <TabHeader
        title="发现"
        right={
          <>
            <IconButton name={grid ? "albums-outline" : "grid-outline"} label={grid ? "按列表分行显示" : "双列显示"} onPress={() => setSettings({ discoverLayout: grid ? "shelf" : "grid" })} />
            <IconButton name="options-outline" label="来源" onPress={() => setManage(true)} />
          </>
        }
      />
      <View style={{ paddingHorizontal: PAD, gap: 12 }}>
        <Segmented value={kind} onChange={setKind} options={[{ value: "ebook", label: "电子书" }, { value: "comic", label: "漫画" }]} />
        <View style={{ flexDirection: "row", alignItems: "center", gap: 8, height: 40, borderRadius: radius.md, paddingHorizontal: 10, backgroundColor: colors.card }}>
          <Ionicons name="search" size={17} color={colors.textSoft} />
          <TextInput
            value={text}
            onChangeText={setText}
            onSubmitEditing={() => setQ(text.trim())}
            returnKeyType="search"
            placeholder={kind === "ebook" ? "书名、作者或 ISBN" : "漫画名或作者"}
            placeholderTextColor={colors.textFaint}
            style={{ flex: 1, fontSize: 16, color: colors.text, height: "100%" }}
            accessibilityLabel="搜索网上的书"
          />
          {text ? <Pressable hitSlop={8} accessibilityLabel="清除" onPress={() => { setText(""); setQ(""); }}><Ionicons name="close-circle" size={17} color={colors.textFaint} /></Pressable> : null}
        </View>
      </View>
      {sources.error && !sources.data ? <ErrorState code={sources.errorCode} text={sources.error} onRetry={() => void sources.refresh()} /> : null}
      {!q && browsable.length > 1 && current ? (
        // Charts (recommendation indexes) first, then the download sources' own lists
        <ChipRow style={{ marginTop: 14 }}>
          {browsable.map((s, i) => (
            <View key={s.id} style={{ flexDirection: "row", alignItems: "center", gap: 8 }}>
              {i === 0 && s.caps.index ? <Text style={styles.faint}>榜单</Text> : null}
              {i > 0 && !s.caps.index && browsable[i - 1].caps.index ? <Text style={[styles.faint, { marginLeft: 6 }]}>下载</Text> : null}
              <Chip label={s.name} active={s.id === current.id} onPress={() => choose(s.id)} />
            </View>
          ))}
        </ChipRow>
      ) : null}
    </View>
  );

  const attention = needAttention.length ? (
    <Press onPress={() => setManage(true)} label="来源需要处理" style={{ marginTop: 28, padding: 14, borderRadius: radius.md, backgroundColor: colors.card, flexDirection: "row", alignItems: "center", gap: 10 }}>
      <Ionicons name="alert-circle-outline" size={20} color={colors.warning} />
      <Text style={{ flex: 1, color: colors.text, fontSize: 15 }}>{needAttention.map((s) => s.name).join("、")} 需要处理</Text>
      <Ionicons name="chevron-forward" size={16} color={colors.textFaint} />
    </Press>
  ) : null;

  const sheet = (
    <Sheet visible={manage} onClose={() => setManage(false)} title={`${kind === "ebook" ? "电子书" : "漫画"}来源`} scroll>
      <View style={{ gap: 10, paddingBottom: 8 }}>
        {ofKind.map((s) => <SourceCard key={s.id} s={s} onOpen={() => setManage(false)} />)}
        {ofKind.length === 0 ? <EmptyState icon="globe-outline" text="服务器上还没有这类来源" /> : null}
      </View>
    </Sheet>
  );

  if (!q && grid && current) {
    return (
      <View style={{ flex: 1 }}>
        <Feed key={current.id} src={current} header={header} />
        {sheet}
      </View>
    );
  }

  return (
    <ScrollView {...dockScroll} style={{ flex: 1 }} keyboardShouldPersistTaps="handled" keyboardDismissMode="on-drag" contentContainerStyle={{ paddingBottom: TAB_BAR_SPACE }} refreshControl={<Pull onRefresh={() => sources.refresh()} />}>
      {header}
      {!sources.data && !sources.error ? <View style={{ paddingHorizontal: PAD, marginTop: 24, gap: 14 }}><ShelfSkeleton /><ShelfSkeleton /></View> : null}
      {q ? (
        <FadeIn key={`${kind}:${q}`} style={{ paddingHorizontal: PAD }}>
          {searchable.length === 0 && sources.data ? <EmptyState icon="globe-outline" text={`没有可用的${kind === "ebook" ? "电子书" : "漫画"}来源，点右上角的来源开启或设置。`} /> : null}
          {searchable.map((s) => <SourceResults key={s.id} s={s} q={q} grid={grid} />)}
        </FadeIn>
      ) : sources.data ? (
        <FadeIn key={kind} style={{ paddingHorizontal: PAD }}>
          {current ? <Shelves key={current.id} src={current} /> : (
            <EmptyState icon="sparkles-outline" text={searchable.length ? "这些来源没有推荐列表，可以直接搜索。" : "还没有可用的来源，点右上角的来源开启或设置。"} />
          )}
          {attention}
        </FadeIn>
      ) : null}
      {sheet}
    </ScrollView>
  );
}

export default signedInOnly("发现", "登录书库服务器后可以浏览各来源的推荐、搜索并下载到书库。", Discover);
