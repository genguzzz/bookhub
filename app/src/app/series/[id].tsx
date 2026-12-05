// Series page (comic series or a book series): cover header, 继续阅读 / 检查更新 / 去来源 at the top, then
// volumes or chapters in order with read state. New chapters come from the linked source (POST check-updates).
import { useMemo, useState } from "react";
import { FlatList, Text, useWindowDimensions, View } from "react-native";
import { Link, useLocalSearchParams, useRouter } from "expo-router";
import { Ionicons } from "@expo/vector-icons";
import { Cover } from "@/components/Cover";
import { openBookMenu } from "@/components/BookMenu";
import { ErrorState, FadeIn, IconButton, PillButton, Press, ProgressBar, Pull, Screen, Skeleton, Tag, TopBar, styles, toast, toastError } from "@/components/ui";
import { api, type BookSummary } from "@/lib/api";
import { useQuery } from "@/lib/query";
import { authors, pct } from "@/lib/format";
import { colors, radius } from "@/lib/theme";

function VolumeRow({ b, comic }: { b: BookSummary; comic: boolean }) {
  const router = useRouter();
  const p = b.progress;
  const label = b.series?.index !== null && b.series?.index !== undefined ? (comic ? `第 ${b.series.index} 话` : `第 ${b.series.index} 卷`) : "";
  return (
    <Press onPress={() => router.push(`/read/${b.id}`)} onLongPress={() => openBookMenu(b)} scale={0.98} label={b.title}
      style={{ flexDirection: "row", alignItems: "center", gap: 12, paddingVertical: 10, paddingHorizontal: 18, borderBottomWidth: 1, borderBottomColor: colors.border }}>
      <Cover cover={b.cover} title={b.title} width={40} radius={4} />
      <View style={{ flex: 1, gap: 3 }}>
        <Text style={{ fontSize: 15, fontWeight: "600", color: p?.finished ? colors.textFaint : colors.text }} numberOfLines={1}>{label ? `${label} · ` : ""}{b.title}</Text>
        {p && !p.finished ? <ProgressBar value={p.percentage} height={3} style={{ width: 120 }} /> : null}
        {!p ? <Text style={styles.faint}>未读</Text> : p.finished ? <Text style={[styles.faint, { color: colors.success }]}>已读完</Text> : null}
      </View>
      <Ionicons name={p && !p.finished ? "play-circle" : "chevron-forward"} size={p && !p.finished ? 24 : 16} color={p && !p.finished ? colors.primary : colors.textFaint} />
    </Press>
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
  const s = q.data;
  const books = useMemo(() => (s ? (asc ? s.books : [...s.books].reverse()) : []), [s, asc]);
  const next = s?.books.find((b) => !b.progress?.finished);
  const comic = s?.kind === "comic";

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

  const link = s?.sourceLinks[0];
  const header = s ? (
    <FadeIn>
      <View style={{ flexDirection: "row", gap: 16, paddingHorizontal: 18 }}>
        <Link.AppleZoomTarget>
          {/* target of the series card's Link.AppleZoom (shared-element zoom from the grid) */}
          <Link.AppleZoomTarget>
            <View><Cover cover={s.cover} title={s.name} width={Math.min(120, width * 0.3)} radius={8} size={640} /></View>
          </Link.AppleZoomTarget>
        </Link.AppleZoomTarget>
        <View style={{ flex: 1, gap: 4, justifyContent: "flex-end" }}>
          <Text style={styles.h2} numberOfLines={3}>{s.name}</Text>
          {s.originalName ? <Text style={styles.faint} numberOfLines={1}>{s.originalName}</Text> : null}
          <Text style={styles.body} numberOfLines={1}>{authors(s.authors)}</Text>
          <View style={{ flexDirection: "row", gap: 6, marginTop: 4 }}>
            <Tag text={s.status === "completed" ? "已完结" : s.status === "ongoing" ? "连载中" : "状态未知"} color={s.status === "ongoing" ? colors.success : colors.textSoft} />
            <Tag text={`${s.bookCount}${s.totalCount ? ` / ${s.totalCount}` : ""} ${comic ? "话" : "卷"}`} color={colors.textSoft} />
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
      <View style={{ flexDirection: "row", alignItems: "center", paddingHorizontal: 18, marginTop: 20, marginBottom: 4 }}>
        <Text style={{ flex: 1, fontSize: 17, fontWeight: "700", color: colors.text }}>{comic ? "章节" : "分卷"}</Text>
        <IconButton name={asc ? "arrow-down" : "arrow-up"} label={asc ? "正序" : "倒序"} size={18} onPress={() => setAsc(!asc)} />
        <Text style={[styles.faint, { marginLeft: 4 }]}>{asc ? "正序" : "倒序"}</Text>
      </View>
    </FadeIn>
  ) : q.error ? undefined : (
    <View style={{ flexDirection: "row", gap: 16, paddingHorizontal: 18 }}>
      <Skeleton width={110} height={165} />
      <View style={{ gap: 8, flex: 1, justifyContent: "flex-end" }}><Skeleton width="80%" height={22} /><Skeleton width="50%" height={14} /></View>
    </View>
  );

  return (
    <Screen>
      <TopBar title="" />
      {q.error && !s ? <ErrorState back code={q.errorCode} text={q.error} onRetry={() => void q.refresh()} /> : null}
      <FlatList
        data={books}
        keyExtractor={(b) => String(b.id)}
        ListHeaderComponent={header}
        renderItem={({ item }) => <VolumeRow b={item} comic={comic} />}
        contentContainerStyle={{ paddingBottom: 40 }}
        refreshControl={<Pull onRefresh={() => q.refresh()} />}
        style={{ borderRadius: radius.md }}
      />
    </Screen>
  );
}
