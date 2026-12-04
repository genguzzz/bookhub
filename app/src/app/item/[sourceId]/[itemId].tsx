// A source item: variants to download (ebooks) or chapters (comics: read online, pick and download). A
// download is one POST /api/downloads; its task then shows here live (SSE), through 下载 → 校验 → 入库 →
// 元数据 → 索引, ending with 打开 when the book is in the library.
import { useMemo, useState } from "react";
import { FlatList, Pressable, Switch, Text, View } from "react-native";
import { useLocalSearchParams, useRouter } from "expo-router";
import { Ionicons } from "@expo/vector-icons";
import { Cover } from "@/components/Cover";
import { TaskCard } from "@/components/TaskCard";
import { runErrorAction } from "@/components/SourceParts";
import { Chip, ChipRow, ErrorBox, FadeIn, PillButton, Row, Screen, SectionTitle, Skeleton, Tag, TopBar, styles, tap, toast, toastError } from "@/components/ui";
import { api, type Chapter, type ErrorAction, type SourceDetail, type Variant } from "@/lib/api";
import { useQuery } from "@/lib/query";
import { isActive, upsertTask, useSourceTasks } from "@/lib/tasks";
import { colors, radius } from "@/lib/theme";

function Target({ kind, libraryId, setLibraryId, autoImport, setAutoImport }: { kind: SourceDetail["kind"]; libraryId: number | null; setLibraryId: (n: number) => void; autoImport: boolean; setAutoImport: (b: boolean) => void }) {
  const libs = useQuery("libraries", () => api.libraries());
  const mine = (libs.data ?? []).filter((l) => l.kind === kind);
  const cur = libraryId ?? mine[0]?.id ?? null;
  return (
    <View style={{ gap: 8, marginTop: 14 }}>
      {mine.length > 1 ? (
        <ChipRow style={{ marginHorizontal: -18 }}>
          <Text style={[styles.faint, { alignSelf: "center" }]}>存到</Text>
          {mine.map((l) => <Chip key={l.id} label={l.name} active={cur === l.id} onPress={() => setLibraryId(l.id)} />)}
        </ChipRow>
      ) : mine.length === 1 ? <Text style={styles.faint}>存到「{mine[0].name}」</Text> : libs.data ? <Text style={[styles.faint, { color: colors.warning }]}>还没有{kind === "comic" ? "漫画" : "电子书"}书库，下载后会留在 待入库</Text> : null}
      <View style={{ flexDirection: "row", alignItems: "center", gap: 10 }}>
        <Text style={[styles.body, { flex: 1 }]}>下载后直接入库{autoImport ? "" : "（关闭时先放进 待入库，确认后再入库）"}</Text>
        <Switch value={autoImport} onValueChange={(v) => { tap(); setAutoImport(v); }} trackColor={{ true: colors.primary }} accessibilityLabel="下载后直接入库" />
      </View>
    </View>
  );
}

function VariantRow({ v, onDownload, busy }: { v: Variant; onDownload: () => void; busy: boolean }) {
  return (
    <View style={{ flexDirection: "row", alignItems: "center", gap: 12, padding: 12, borderRadius: radius.md, backgroundColor: colors.card, borderWidth: 1, borderColor: colors.border }}>
      <View style={{ width: 46, height: 46, borderRadius: 10, backgroundColor: colors.primarySoft, alignItems: "center", justifyContent: "center" }}>
        <Text style={{ fontSize: 12, fontWeight: "800", color: colors.primary }}>{v.format.toUpperCase()}</Text>
      </View>
      <View style={{ flex: 1, gap: 2 }}>
        <Text style={styles.title} numberOfLines={1}>{v.label}</Text>
        {v.note ? <Text style={styles.faint} numberOfLines={2}>{v.note}</Text> : null}
      </View>
      <PillButton small icon="arrow-down" label="下载" loading={busy} onPress={onDownload} />
    </View>
  );
}

function ChapterRow({ c, selecting, selected, onToggle, onOpen }: { c: Chapter; selecting: boolean; selected: boolean; onToggle: () => void; onOpen: () => void }) {
  return (
    <Pressable
      onPress={() => { tap(); if (selecting) onToggle(); else onOpen(); }}
      onLongPress={() => { tap(); onToggle(); }}
      style={({ pressed }) => ({ flexDirection: "row", alignItems: "center", gap: 12, paddingVertical: 12, paddingHorizontal: 18, borderBottomWidth: 1, borderBottomColor: colors.border, backgroundColor: pressed ? colors.cardMuted : selected ? colors.primarySoft : "transparent" })}
    >
      {selecting ? <Ionicons name={selected ? "checkmark-circle" : "ellipse-outline"} size={22} color={selected ? colors.primary : colors.textFaint} /> : null}
      <View style={{ flex: 1, gap: 2 }}>
        <Text style={{ fontSize: 15, color: c.downloaded ? colors.textSoft : colors.text }} numberOfLines={1}>{c.title}</Text>
        <Text style={styles.faint} numberOfLines={1}>{[c.group, c.pages ? `${c.pages} 页` : null, c.date?.slice(0, 10)].filter(Boolean).join(" · ")}</Text>
      </View>
      {c.downloaded ? <Tag text="已下载" color={colors.success} /> : null}
      {!selecting ? <Ionicons name="chevron-forward" size={16} color={colors.textFaint} /> : null}
    </Pressable>
  );
}

export default function ItemPage() {
  const params = useLocalSearchParams<{ sourceId: string; itemId: string }>();
  const sourceId = decodeURIComponent(params.sourceId);
  const itemId = params.itemId;
  const router = useRouter();
  const q = useQuery(`srcitem:${sourceId}:${itemId}`, () => api.sourceItem(sourceId, itemId));
  const src = useQuery("sources", () => api.sources());
  const caps = src.data?.find((s) => s.id === sourceId)?.caps;
  const tasks = useSourceTasks(sourceId, itemId);
  const [libraryId, setLibraryId] = useState<number | null>(null);
  const [autoImport, setAutoImport] = useState(true);
  const [busy, setBusy] = useState<string | null>(null);
  const [selecting, setSelecting] = useState(false);
  const [sel, setSel] = useState<Set<string>>(new Set());
  const [desc, setDesc] = useState(false);
  const [asc, setAsc] = useState(false);
  const d = q.data;
  const chapters = useMemo(() => (d ? (asc ? d.chapters : [...d.chapters].reverse()) : []), [d, asc]);
  const [opened] = useState(() => Date.now());
  // this item's running tasks, and those finished since shortly before the page opened
  const shown = tasks.filter((t) => isActive(t) || Date.parse(t.updatedAt) > opened - 30 * 60_000).slice(0, 3);

  const download = async (key: string, body: { variantId?: string; chapterIds?: string[] }) => {
    if (!d) return;
    setBusy(key);
    try {
      const t = await api.download({ sourceId, itemId, ...body, libraryId: libraryId ?? undefined, autoImport, title: d.title });
      upsertTask(t);
      toast("已加入下载", t.title, { label: "查看任务", onPress: () => router.push("/tasks") });
      setSelecting(false);
      setSel(new Set());
    } catch (e) {
      const err = e as { action?: ErrorAction };
      if (err.action) toast("未能开始下载", e instanceof Error ? e.message : String(e), { label: err.action.label, onPress: () => void runErrorAction(err.action!, { sourceId }) }, true);
      else toastError("未能开始下载", e);
    } finally {
      setBusy(null);
    }
  };

  const openChapter = (c: Chapter) => {
    if (c.downloaded) router.push(`/read/${c.downloaded.bookId}`);
    else if (caps?.pages) router.push({ pathname: "/read/online", params: { sourceId, itemId, chapterId: c.id, title: `${d?.title ?? ""} ${c.title}` } });
    else toast("这个来源不支持在线阅读", "下载后可以阅读");
  };

  const toggle = (id: string) => setSel((s) => {
    const n = new Set(s);
    if (n.has(id)) n.delete(id);
    else n.add(id);
    setSelecting(true);
    return n;
  });
  const notDownloaded = d?.chapters.filter((c) => !c.downloaded) ?? [];

  const header = d ? (
    <FadeIn style={{ paddingHorizontal: 18 }}>
      <View style={{ flexDirection: "row", gap: 16 }}>
        <Cover url={d.coverUrl} title={d.title} width={110} radius={8} />
        <View style={{ flex: 1, gap: 4, justifyContent: "flex-end" }}>
          <Text style={styles.h2} numberOfLines={3} selectable>{d.title}</Text>
          <Text style={styles.body} numberOfLines={2}>{d.authors.join("、")}</Text>
          <Text style={styles.faint}>{[d.year, d.language, d.publisher].filter(Boolean).join(" · ")}</Text>
          {d.inLibrary ? <Tag solid color={colors.success} text="已在书库" /> : null}
        </View>
      </View>

      {d.inLibrary ? (
        <PillButton style={{ marginTop: 16 }} variant="soft" icon="library-outline" label="在书库中打开" onPress={() => d.inLibrary?.bookId ? router.push(`/book/${d.inLibrary.bookId}`) : router.push(`/series/${d.inLibrary!.seriesId}`)} />
      ) : null}

      {shown.length ? <View style={{ gap: 10, marginTop: 16 }}>{shown.map((t) => <TaskCard key={t.id} task={t} onSourcePage />)}</View> : null}

      <Target kind={d.kind} libraryId={libraryId} setLibraryId={setLibraryId} autoImport={autoImport} setAutoImport={setAutoImport} />

      {d.kind === "ebook" ? (
        <>
          <SectionTitle title="版本" />
          <View style={{ gap: 8 }}>
            {d.variants.map((v) => <VariantRow key={v.id} v={v} busy={busy === v.id} onDownload={() => void download(v.id, { variantId: v.id })} />)}
            {d.variants.length === 0 ? <Text style={styles.faint}>这个条目没有可下载的文件</Text> : null}
          </View>
        </>
      ) : null}

      {d.description ? (
        <Text onPress={() => { tap(); setDesc(!desc); }} style={[styles.body, { marginTop: 18 }]} numberOfLines={desc ? undefined : 4}>{d.description}</Text>
      ) : null}
      {d.tags.length ? <View style={{ flexDirection: "row", flexWrap: "wrap", gap: 6, marginTop: 12 }}>{d.tags.map((t) => <Tag key={t} text={t} color={colors.textSoft} />)}</View> : null}
      {d.extra.length ? <View style={{ marginTop: 10 }}>{d.extra.map((x) => <Row key={x.label} label={x.label} value={x.value} />)}</View> : null}

      {d.kind === "comic" ? (
        <>
          <View style={{ flexDirection: "row", alignItems: "center", marginTop: 22, marginBottom: 8, gap: 8 }}>
            <Text style={{ flex: 1, fontSize: 17, fontWeight: "700", color: colors.text }}>章节 · {d.chapters.length}</Text>
            <Pressable hitSlop={8} onPress={() => { tap(); setAsc(!asc); }}><Text style={{ color: colors.textSoft, fontSize: 13 }}>{asc ? "正序" : "倒序"}</Text></Pressable>
            <Pressable hitSlop={8} onPress={() => { tap(); setSelecting(!selecting); setSel(new Set()); }}><Text style={{ color: colors.primary, fontSize: 14, fontWeight: "600" }}>{selecting ? "完成" : "选择"}</Text></Pressable>
          </View>
          <View style={{ flexDirection: "row", gap: 8, marginBottom: 6 }}>
            {selecting ? (
              <>
                <PillButton small style={{ flex: 1 }} icon="arrow-down" label={`下载所选 ${sel.size}`} disabled={!sel.size} loading={busy === "sel"} onPress={() => void download("sel", { chapterIds: [...sel] })} />
                <PillButton small variant="soft" label="全选未下载" onPress={() => setSel(new Set(notDownloaded.map((c) => c.id)))} />
              </>
            ) : notDownloaded.length ? (
              <PillButton small style={{ flex: 1 }} variant="soft" icon="arrow-down" label={`下载全部未下载 ${notDownloaded.length} 章`} loading={busy === "all"} onPress={() => void download("all", { chapterIds: notDownloaded.map((c) => c.id) })} />
            ) : null}
          </View>
        </>
      ) : null}
    </FadeIn>
  ) : null;

  return (
    <Screen>
      <TopBar title="" />
      {q.error && !d ? <ErrorBox text={q.error} action={q.errorAction} onAction={(a) => void runErrorAction(a, { sourceId, retry: q.refresh })} onRetry={() => void q.refresh()} /> : null}
      {!d && !q.error ? (
        <View style={{ flexDirection: "row", gap: 16, paddingHorizontal: 18 }}>
          <Skeleton width={110} height={165} />
          <View style={{ flex: 1, gap: 8, justifyContent: "flex-end" }}><Skeleton width="85%" height={22} /><Skeleton width="50%" height={14} /></View>
        </View>
      ) : null}
      {d ? (
        <FlatList
          data={d.kind === "comic" ? chapters : []}
          keyExtractor={(c) => c.id}
          ListHeaderComponent={header ?? undefined}
          renderItem={({ item }) => <ChapterRow c={item} selecting={selecting} selected={sel.has(item.id)} onToggle={() => toggle(item.id)} onOpen={() => openChapter(item)} />}
          contentContainerStyle={{ paddingBottom: 60 }}
          initialNumToRender={30}
        />
      ) : null}
    </Screen>
  );
}
