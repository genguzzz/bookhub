// Series page — one work: cover header, Continue reading / Check for updates / Go to source / More (share, remove the
// series from my library) at the top, related works (sequels, prequels,
// side stories...), then its books in reading order. Chapters are grouped under the volume (tankobon) they belong to,
// so a comic with 120 chapters in 12 volumes reads as volumes, not as one endless list. New chapters come from
// the linked source (POST check-updates).
import { useMemo, useState } from "react";
import { FlatList, Text, TextInput, useWindowDimensions, View } from "react-native";
import { Link, useLocalSearchParams, useRouter } from "expo-router";
import { Ionicons } from "@expo/vector-icons";
import { Cover } from "@/components/Cover";
import { openBookMenu } from "@/components/BookMenu";
import { ShareSheet } from "@/components/ShareSheet";
import { ActionSheet } from "@/components/ActionSheet";
import { Chip, ChipRow, ErrorState, FadeIn, IconButton, PillButton, Press, ProgressBar, Pull, Screen, Sheet, Tag, TopBar, confirm, styles, toast, toastError } from "@/components/ui"
import { api, type BookSummary, type Series, type SeriesRelation, type SeriesRelationKind, type SeriesSummary } from "@/lib/api";
import { RELATION_LABEL, UNIT_WORD, groupByVolume } from "@shared/api-client";
import { invalidate, mutate, useQuery } from "@/lib/query";
import { authors, pct } from "@/lib/format";
import { colors, radius } from "@/lib/theme";
import { Bone } from "@/components/Skeletons";
import { useSettings } from "@/lib/settings";
import { removeFromLibrary } from "@/lib/library";

const RELATION_KINDS: SeriesRelationKind[] = ["sequel", "prequel", "spin_off", "side_story", "adaptation", "other"];

type Row = { kind: "volume"; volume: number; count: number } | { kind: "book"; b: BookSummary };

function BookRow({ b }: { b: BookSummary }) {
  const router = useRouter();
  const p = b.progress;
  const idx = b.series?.index;
  const label = idx !== null && idx !== undefined ? `第 ${idx} ${UNIT_WORD[b.unit] ?? "卷"}` : "";
  // "Chapter 1 · Chapter 1" twice over: a title that only repeats the number says nothing
  const same = label && b.title.replace(/\s/g, "") === label.replace(/\s/g, "");
  const inVolume = b.unit === "chapter" && b.volume !== null;
  return (
    <Press onPress={() => router.push(`/read/${b.id}`)} onLongPress={() => openBookMenu(b)} scale={0.98} label={b.title}
      style={{ flexDirection: "row", alignItems: "center", gap: 12, paddingVertical: 10, paddingLeft: inVolume ? 34 : 18, paddingRight: 18, borderBottomWidth: 1, borderBottomColor: colors.border }}>
      <Cover cover={b.cover} title={b.title} width={40} radius={4} />
      <View style={{ flex: 1, gap: 3 }}>
        <Text style={{ fontSize: 15, fontWeight: "600", color: p?.finished ? colors.textFaint : colors.text }} numberOfLines={1}>{same ? label : label ? `${label} · ${b.title}` : b.title}</Text>
        {p && !p.finished ? <ProgressBar value={p.percentage} height={3} style={{ width: 120 }} /> : null}
        {!p ? <Text style={styles.faint}>未读</Text> : p.finished ? <Text style={[styles.faint, { color: colors.success }]}>已读完</Text> : null}
      </View>
      <Ionicons name={p && !p.finished ? "play-circle" : "chevron-forward"} size={p && !p.finished ? 24 : 16} color={p && !p.finished ? colors.primary : colors.textFaint} />
    </Press>
  );
}

function VolumeHeader({ volume, count }: { volume: number; count: number }) {
  return (
    <View style={{ flexDirection: "row", alignItems: "center", gap: 8, paddingHorizontal: 18, paddingTop: 16, paddingBottom: 6 }}>
      <Ionicons name="bookmark" size={14} color={colors.primary} />
      <Text style={{ fontSize: 15, fontWeight: "700", color: colors.text }}>第 {volume} 卷</Text>
      <Text style={styles.faint}>{count} 话</Text>
    </View>
  );
}

/** Related works: the other works of this one (sequels / prequels / side stories...). Admins long press a card to remove the link. */
function RelationCard({ r, onRemove }: { r: SeriesRelation; onRemove?: () => void }) {
  const router = useRouter();
  return (
    <Press onPress={() => router.push(`/series/${r.series.id}`)} onLongPress={onRemove} label={`${RELATION_LABEL[r.kind]} ${r.series.name}`} style={{ width: 96 }}>
      <Cover cover={r.series.cover} title={r.series.name} width={96} radius={6} />
      <View style={{ position: "absolute", left: 5, top: 5 }}><Tag solid text={RELATION_LABEL[r.kind]} /></View>
      <Text style={{ fontSize: 13, color: colors.text, marginTop: 6 }} numberOfLines={2}>{r.series.name}</Text>
    </Press>
  );
}

function AddRelationSheet({ id, visible, onClose }: { id: number; visible: boolean; onClose: () => void }) {
  const [text, setText] = useState("");
  const [q, setQ] = useState("");
  const [kind, setKind] = useState<SeriesRelationKind>("sequel");
  const [busy, setBusy] = useState<number | null>(null);
  const res = useQuery(q ? `relsearch:${q}` : null, () => api.search(q, { limit: 20 }));
  const found = (res.data?.series ?? []).filter((s) => s.id !== id);
  const add = async (s: SeriesSummary) => {
    setBusy(s.id);
    try {
      const updated = await api.setSeriesRelation(id, s.id, kind);
      mutate<Series>(`series:${id}`, () => updated);
      invalidate(`series:${s.id}`);
      toast("已关联", `${RELATION_LABEL[kind]}《${s.name}》`);
      onClose();
    } catch (e) {
      toastError("未能关联", e);
    } finally {
      setBusy(null);
    }
  };
  return (
    <Sheet visible={visible} onClose={onClose} title="添加关联作品" scroll>
      <Text style={[styles.faint, { marginBottom: 8 }]}>关联类型</Text>
      <ChipRow style={{ marginHorizontal: -18 }}>
        {RELATION_KINDS.map((k) => <Chip key={k} label={RELATION_LABEL[k]} active={kind === k} onPress={() => setKind(k)} />)}
      </ChipRow>
      <View style={{ flexDirection: "row", alignItems: "center", gap: 8, height: 44, borderRadius: radius.md, paddingHorizontal: 12, backgroundColor: colors.cardMuted, marginTop: 16 }}>
        <Ionicons name="search" size={17} color={colors.textFaint} />
        <TextInput value={text} onChangeText={setText} onSubmitEditing={() => setQ(text.trim())} returnKeyType="search"
          placeholder="搜索书库里的系列" placeholderTextColor={colors.textFaint} style={{ flex: 1, fontSize: 15, color: colors.text, height: "100%" }} />
      </View>
      <View style={{ gap: 8, marginTop: 14, paddingBottom: 8 }}>
        {q && res.data && !found.length ? <Text style={styles.faint}>没有找到别的系列</Text> : null}
        {found.map((s) => (
          <Press key={s.id} onPress={() => void add(s)} disabled={busy !== null} label={s.name}
            style={{ flexDirection: "row", alignItems: "center", gap: 12, padding: 10, borderRadius: radius.md, backgroundColor: colors.card, opacity: busy && busy !== s.id ? 0.5 : 1 }}>
            <Cover cover={s.cover} title={s.name} width={34} radius={4} />
            <View style={{ flex: 1 }}>
              <Text style={{ fontSize: 15, fontWeight: "600", color: colors.text }} numberOfLines={1}>{s.name}</Text>
              <Text style={styles.faint} numberOfLines={1}>{authors(s.authors) || `${s.bookCount} 本`}</Text>
            </View>
            <Ionicons name="add-circle" size={22} color={colors.primary} />
          </Press>
        ))}
      </View>
    </Sheet>
  );
}

export default function SeriesPage() {
  const id = Number(useLocalSearchParams<{ id: string }>().id);
  const router = useRouter();
  const { width } = useWindowDimensions();
  const q = useQuery(`series:${id}`, () => api.series(id));
  const [desc, setDesc] = useState(false);
  const [asc, setAsc] = useState(true);
  const [checking, setChecking] = useState(false);
  const [share, setShare] = useState(false);
  const [addRel, setAddRel] = useState(false);
  const [more, setMore] = useState(false);
  // series data (relations) is shared by every user: editing it is for admins (docs/MULTIUSER.md §6)
  const admin = useSettings((x) => x.userRole === "admin");
  const s = q.data;

  // volumes with their chapters indented under a "Volume N" header; everything else stays a plain row
  const rows = useMemo<Row[]>(() => {
    if (!s) return [];
    const books = asc ? s.books : [...s.books].reverse();
    const out: Row[] = [];
    for (const g of groupByVolume(books)) {
      if (g.volume !== null) out.push({ kind: "volume", volume: g.volume, count: g.books.length });
      for (const b of g.books) out.push({ kind: "book", b });
    }
    return out;
  }, [s, asc]);
  const next = s?.books.find((b) => !b.progress?.finished);

  const check = async () => {
    setChecking(true);
    try {
      await api.checkSeriesUpdates(id);
      toast("正在检查更新", "有新章节时会出现在任务里");
    } catch (e) {
      toastError("未能检查更新", e);
    } finally {
      setChecking(false);
    }
  };
  const removeRelation = (r: SeriesRelation) =>
    confirm(`取消关联《${r.series.name}》？`, "两边的关联都会去掉，作品本身不受影响。", "取消关联", async () => {
      try {
        const updated = await api.deleteSeriesRelation(id, r.series.id);
        mutate<Series>(`series:${id}`, () => updated);
        invalidate(`series:${r.series.id}`);
        toast("已取消关联");
      } catch (e) {
        toastError("未能取消关联", e);
      }
    }, true);

  const link = s?.sourceLinks[0];
  const header = s ? (
    <FadeIn>
      <View style={{ flexDirection: "row", gap: 16, paddingHorizontal: 18 }}>
        {/* target of the series card's Link.AppleZoom (shared-element zoom from the grid) */}
        <Link.AppleZoomTarget>
          <View><Cover cover={s.cover} title={s.name} width={Math.min(120, width * 0.3)} radius={8} size={640} /></View>
        </Link.AppleZoomTarget>
        <View style={{ flex: 1, gap: 4, justifyContent: "flex-end" }}>
          <Text style={styles.h2} numberOfLines={3}>{s.name}</Text>
          {s.originalName ? <Text style={styles.faint} numberOfLines={1}>{s.originalName}</Text> : null}
          <Text style={styles.body} numberOfLines={1}>{authors(s.authors)}</Text>
          <View style={{ flexDirection: "row", gap: 6, marginTop: 4 }}>
            <Tag text={s.status === "completed" ? "已完结" : s.status === "ongoing" ? "连载中" : "状态未知"} color={s.status === "ongoing" ? colors.success : colors.textSoft} />
            <Tag text={`${s.bookCount}${s.totalCount ? ` / ${s.totalCount}` : ""} ${UNIT_WORD[s.unit]}`} color={colors.textSoft} />
            {s.unreadCount ? <Tag text={`${s.unreadCount} 未读`} /> : null}
          </View>
        </View>
      </View>
      <View style={{ gap: 10, paddingHorizontal: 18, marginTop: 18 }}>
        <PillButton icon="book" label={next ? (next.progress ? `继续阅读《${next.title}》 · ${pct(next.progress.percentage)}` : `开始阅读《${next.title}》`) : "已全部读完"} disabled={!next} onPress={() => next && router.push(`/read/${next.id}`)} />
        {link ? (
          <View style={{ flexDirection: "row", gap: 10 }}>
            <PillButton small style={{ flex: 1 }} variant="soft" icon="refresh" label="检查更新" loading={checking} onPress={() => void check()} />
            <PillButton small style={{ flex: 1 }} variant="soft" icon="globe-outline" label={`来源 · ${link.sourceName}`} onPress={() => router.push(`/item/${encodeURIComponent(link.sourceId)}/${link.itemId}`)} />
          </View>
        ) : null}
      </View>
      {s.description ? (
        <Text onPress={() => { setDesc(!desc); }} style={[styles.body, { paddingHorizontal: 18, marginTop: 16 }]} numberOfLines={desc ? undefined : 3}>{s.description}</Text>
      ) : null}
      <View style={{ flexDirection: "row", alignItems: "center", paddingHorizontal: 18, marginTop: 22, marginBottom: 2 }}>
        <Text style={{ flex: 1, fontSize: 17, fontWeight: "700", color: colors.text }}>关联作品</Text>
        {admin ? <IconButton name="add" label="添加关联作品" size={20} onPress={() => setAddRel(true)} /> : null}
      </View>
      {s.relations.length ? (
        <ChipRow style={{ marginTop: 6 }}>
          {s.relations.map((r) => <RelationCard key={r.series.id} r={r} onRemove={admin ? () => removeRelation(r) : undefined} />)}
        </ChipRow>
      ) : (
        <Text style={[styles.faint, { paddingHorizontal: 18 }]}>{admin ? "还没有关联作品。续作、前作、外传和改编可以在这里关联。" : "还没有关联作品。"}</Text>
      )}
      <View style={{ flexDirection: "row", alignItems: "center", paddingHorizontal: 18, marginTop: 22, marginBottom: 4 }}>
        <Text style={{ flex: 1, fontSize: 17, fontWeight: "700", color: colors.text }}>{s.unit === "chapter" ? "章节" : s.unit === "volume" ? "分卷" : "书目"}</Text>
        <IconButton name={asc ? "arrow-down" : "arrow-up"} label={asc ? "正序" : "倒序"} size={18} onPress={() => setAsc(!asc)} />
        <Text style={[styles.faint, { marginLeft: 4 }]}>{asc ? "正序" : "倒序"}</Text>
      </View>
    </FadeIn>
  ) : q.error ? undefined : (
    <View style={{ flexDirection: "row", gap: 16, paddingHorizontal: 18 }}>
      <Bone width={110} height={165} />
      <View style={{ gap: 8, flex: 1, justifyContent: "flex-end" }}><Bone width="80%" height={22} /><Bone width="50%" height={14} /></View>
    </View>
  );

  return (
    <Screen>
      <TopBar title="" right={s ? <IconButton name="ellipsis-horizontal" label="更多" onPress={() => setMore(true)} /> : null} />
      {q.error && !s ? <ErrorState back code={q.errorCode} text={q.error} onRetry={() => void q.refresh()} /> : null}
      <FlatList
        data={rows}
        keyExtractor={(r) => (r.kind === "volume" ? `v${r.volume}` : `b${r.b.id}`)}
        ListHeaderComponent={header}
        renderItem={({ item }) => (item.kind === "volume" ? <VolumeHeader volume={item.volume} count={item.count} /> : <BookRow b={item.b} />)}
        contentContainerStyle={{ paddingBottom: 40 }}
        refreshControl={<Pull onRefresh={() => q.refresh()} />}
        style={{ borderRadius: radius.md }}
      />
      {s ? <ShareSheet kind="series" targetId={s.id} title={s.name} visible={share} onClose={() => setShare(false)} /> : null}
      {s ? (
        <ActionSheet visible={more} onClose={() => setMore(false)} title={s.name} actions={[
          { label: "分享", icon: "share-outline", note: "生成免登录的链接，发到其他应用", run: () => { setTimeout(() => setShare(true), 350); } },
          {
            label: "从书库移除整个系列", icon: "remove-circle-outline", destructive: true, note: "阅读进度和笔记会保留",
            confirm: { title: "从书库移除整个系列", message: `从书库移除《${s.name}》的全部 ${s.bookCount} ${UNIT_WORD[s.unit]}？阅读进度和笔记会保留，之后可以重新加入。`, ok: "移除" },
            run: async () => {
              await removeFromLibrary({ seriesId: s.id });
              toast("已从书库移除", s.name);
              if (router.canGoBack()) router.back();
            },
          },
        ]} />
      ) : null}
      {admin ? <AddRelationSheet id={id} visible={addRel} onClose={() => setAddRel(false)} /> : null}
    </Screen>
  );
}
