// 书库: one index over every library. 图书 / 漫画 / 作者; books and comics filter by 分类 (genres derived from the
// books' tags, GET /api/genres), 状态 and 排序; 书单 sit above the grid. ?kind=&genre= (a genre on a book page)
// opens a filtered view. Library folders are managed behind the gear (admin).
import { useState } from "react";
import { FlatList, ScrollView, Text, useWindowDimensions, View } from "react-native";
import { useLocalSearchParams, useRouter } from "expo-router";
import { Ionicons } from "@expo/vector-icons";
import { BookList } from "@/components/BookList";
import { Cover } from "@/components/Cover";
import { PersonAvatar } from "@/components/PersonAvatar";
import { SeriesTile, gridColumns } from "@/components/BookCards";
import { Chip, ChipRow, EmptyState, ErrorState, IconButton, MoreFooter, Press, Pull, Segmented, Skeleton, TAB_BAR_SPACE, TabHeader, styles } from "@/components/ui";
import { api, type BookQuery, type Collection, type Kind, type PersonSummary } from "@/lib/api";
import { usePaged, useQuery } from "@/lib/query";
import { useSettings } from "@/lib/settings";
import { colors, radius } from "@/lib/theme";
import { signedInOnly } from "@/components/SignedOut";

type View3 = Kind | "person";
type Status = NonNullable<BookQuery["status"]> | "all";
type Sort = "added" | "title" | "recent";
const STATUS: { value: Status; label: string }[] = [{ value: "all", label: "全部" }, { value: "unread", label: "未读" }, { value: "reading", label: "在读" }, { value: "finished", label: "已读" }];
const SORT: { value: Sort; label: string }[] = [{ value: "added", label: "最近添加" }, { value: "recent", label: "最近阅读" }, { value: "title", label: "书名" }];

function Collections() {
  const router = useRouter();
  const cols = useQuery("collections", () => api.collections());
  if (!cols.data?.length) return null;
  return (
    <ScrollView horizontal showsHorizontalScrollIndicator={false} contentContainerStyle={{ gap: 10, paddingHorizontal: 18, paddingTop: 12 }}>
      {cols.data.map((c: Collection) => (
        <Press key={c.id} onPress={() => router.push(`/collection/${c.id}`)} label={c.name} style={{ flexDirection: "row", alignItems: "center", gap: 10, paddingVertical: 8, paddingHorizontal: 10, borderRadius: radius.md, backgroundColor: colors.card }}>
          {c.covers[0] ? <Cover cover={c.covers[0]} title={c.name} width={26} radius={3} /> : <Ionicons name="bookmarks-outline" size={18} color={colors.textSoft} />}
          <View>
            <Text style={{ fontSize: 14, fontWeight: "600", color: colors.text }} numberOfLines={1}>{c.name}</Text>
            <Text style={styles.faint}>{c.bookCount} 本</Text>
          </View>
        </Press>
      ))}
    </ScrollView>
  );
}

/** 分类 chips (genres with books of this kind) and, for books, 状态 / 排序. */
function Filters({ kind, genre, setGenre, status, setStatus, sort, setSort }: {
  kind: Kind; genre: string | null; setGenre: (g: string | null) => void; status: Status; setStatus: (s: Status) => void; sort: Sort; setSort: (s: Sort) => void;
}) {
  const genres = useQuery(`genres:${kind}`, () => api.genres(kind));
  return (
    <View style={{ gap: 10, paddingTop: 12, paddingBottom: 14 }}>
      <ChipRow>
        <Chip label="全部分类" active={!genre} onPress={() => setGenre(null)} />
        {genres.data?.map((g) => <Chip key={g.name} label={g.name} count={g.bookCount} active={genre === g.name} onPress={() => setGenre(genre === g.name ? null : g.name)} />)}
      </ChipRow>
      {kind === "ebook" ? (
        <ChipRow>
          {STATUS.map((s) => <Chip key={s.value} label={s.label} active={status === s.value} onPress={() => setStatus(s.value)} />)}
          <View style={{ width: 1, height: 20, alignSelf: "center", backgroundColor: colors.border, marginHorizontal: 4 }} />
          {SORT.map((s) => <Chip key={s.value} label={s.label} active={sort === s.value} icon={sort === s.value ? "swap-vertical" : undefined} onPress={() => setSort(s.value)} />)}
        </ChipRow>
      ) : null}
    </View>
  );
}

function SeriesGrid({ header, genre }: { header: React.ReactElement; genre: string | null }) {
  const { width } = useWindowDimensions();
  const { cols, gap, tile } = gridColumns(width - 36);
  const q = usePaged(`seriesList:index:${genre ?? ""}`, (offset, limit) => api.seriesList({ kind: "comic", genre: genre ?? undefined, sort: "updated", offset, limit }));
  return (
    <FlatList
      key={`s${cols}`}
      data={q.items}
      keyExtractor={(s) => String(s.id)}
      numColumns={cols}
      columnWrapperStyle={{ gap, paddingHorizontal: 18 }}
      contentContainerStyle={{ paddingBottom: TAB_BAR_SPACE, gap: 18 }}
      ListHeaderComponent={
        <>
          {header}
          {q.error && !q.hasData ? <ErrorState text={q.error} onRetry={() => void q.refresh()} style={{ paddingTop: 40 }} /> : null}
          {!q.hasData && !q.error ? <View style={{ flexDirection: "row", gap, paddingHorizontal: 18 }}>{[0, 1, 2].map((i) => <Skeleton key={i} width={tile} height={tile * 1.5} />)}</View> : null}
          {q.hasData && q.items.length === 0 ? <EmptyState icon="albums-outline" text={genre ? `没有「${genre}」类的漫画` : "还没有漫画，到发现里找找"} /> : null}
        </>
      }
      renderItem={({ item }) => <SeriesTile series={item} width={tile} />}
      onEndReachedThreshold={0.6}
      onEndReached={() => void q.more()}
      ListFooterComponent={<MoreFooter show={q.hasMore || !!q.moreError} error={q.moreError} onRetry={q.retryMore} />}
      refreshControl={<Pull onRefresh={() => q.refresh()} />}
    />
  );
}

function PersonRow({ p }: { p: PersonSummary }) {
  const router = useRouter();
  return (
    <Press scale={0.98} onPress={() => router.push(`/person/${p.id}`)} label={p.name} style={{ flexDirection: "row", alignItems: "center", gap: 12, paddingVertical: 10, paddingHorizontal: 18 }}>
      <PersonAvatar id={p.id} name={p.name} photo={p.photo} size={46} />
      <View style={{ flex: 1, gap: 2 }}>
        <Text style={{ fontSize: 16, fontWeight: "600", color: colors.text }} numberOfLines={1}>{p.name}</Text>
        <Text style={styles.faint} numberOfLines={1}>{[p.description, `${p.bookCount} 本`].filter(Boolean).join(" · ")}</Text>
      </View>
      <Ionicons name="chevron-forward" size={16} color={colors.textFaint} />
    </Press>
  );
}

function People({ header }: { header: React.ReactElement }) {
  const q = usePaged("persons:index", (offset, limit) => api.persons({ role: "author", offset, limit }));
  return (
    <FlatList
      data={q.items}
      keyExtractor={(p) => String(p.id)}
      contentContainerStyle={{ paddingBottom: TAB_BAR_SPACE }}
      ListHeaderComponent={
        <>
          {header}
          {q.error && !q.hasData ? <ErrorState text={q.error} onRetry={() => void q.refresh()} style={{ paddingTop: 40 }} /> : null}
          {!q.hasData && !q.error ? <View style={{ gap: 14, padding: 18 }}>{[0, 1, 2, 3].map((i) => <Skeleton key={i} width="80%" height={40} />)}</View> : null}
          {q.hasData && q.items.length === 0 ? <EmptyState icon="person-outline" text="书库里还没有作者" /> : null}
        </>
      }
      renderItem={({ item }) => <PersonRow p={item} />}
      onEndReachedThreshold={0.6}
      onEndReached={() => void q.more()}
      ListFooterComponent={<MoreFooter show={q.hasMore || !!q.moreError} error={q.moreError} onRetry={q.retryMore} />}
      refreshControl={<Pull onRefresh={() => q.refresh()} />}
    />
  );
}

function LibraryTab() {
  const router = useRouter();
  const params = useLocalSearchParams<{ kind?: Kind; genre?: string }>();
  const admin = useSettings((s) => s.userRole === "admin");
  const [view, setView] = useState<View3>(params.kind ?? "ebook");
  const [genre, setGenre] = useState<string | null>(params.genre ?? null);
  const [status, setStatus] = useState<Status>("all");
  const [sort, setSort] = useState<Sort>("added");
  // a genre tapped on a book page opens this tab filtered (adjusted during render)
  const [lastParams, setLastParams] = useState(`${params.kind}|${params.genre}`);
  if (`${params.kind}|${params.genre}` !== lastParams) {
    setLastParams(`${params.kind}|${params.genre}`);
    if (params.kind) setView(params.kind);
    setGenre(params.genre ?? null);
  }
  const switchView = (v: View3) => {
    setView(v);
    setGenre(null);
  };
  const books = usePaged(view === "ebook" ? `books:index:${genre ?? ""}:${status}:${sort}` : null, (offset, limit) =>
    api.books({ kind: "ebook", genre: genre ?? undefined, status: status === "all" ? undefined : status, sort, order: sort === "title" ? "asc" : "desc", offset, limit }));

  const header = (
    <View>
      <TabHeader
        title="书库"
        right={
          <>
            <IconButton name="search" label="搜索书库" onPress={() => router.push("/search")} />
            {admin ? <IconButton name="settings-outline" label="管理书库" onPress={() => router.push("/libraries")} /> : null}
          </>
        }
      />
      <Segmented value={view} onChange={switchView} options={[{ value: "ebook", label: "图书" }, { value: "comic", label: "漫画" }, { value: "person", label: "作者" }]} style={{ marginHorizontal: 18 }} />
      {view !== "person" ? <Collections /> : null}
      {view !== "person" ? <Filters kind={view} genre={genre} setGenre={setGenre} status={status} setStatus={setStatus} sort={sort} setSort={setSort} /> : <View style={{ height: 8 }} />}
    </View>
  );

  if (view === "person") return <People header={header} />;
  if (view === "comic") return <SeriesGrid header={header} genre={genre} />;
  return <BookList q={books} header={header} empty={genre ? `没有「${genre}」类的书` : status !== "all" ? "没有符合条件的书" : "书库里还没有书，到发现里找找"} bottom={TAB_BAR_SPACE} />;
}

export default signedInOnly("书库", "登录书库服务器后可以按分类、作者浏览所有的书。", LibraryTab);
