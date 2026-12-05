// One library: books (or series for comic libraries) with status / sort filters and grid/list layout.
import { useState } from "react";
import { FlatList, Text, useWindowDimensions, View } from "react-native";
import { useLocalSearchParams } from "expo-router";
import { BookList, GridSkeleton } from "@/components/BookList";
import { SeriesTile, gridColumns } from "@/components/BookCards";
import { Chip, ChipRow, EmptyState, ErrorState, IconButton, MoreFooter, Pull, Screen, Segmented, TopBar, styles, toast, toastError } from "@/components/ui";
import { api, type BookQuery } from "@/lib/api";
import { useQuery, usePaged } from "@/lib/query";
import { setSettings, useSettings } from "@/lib/settings";

type Status = NonNullable<BookQuery["status"]> | "all";
type Sort = NonNullable<BookQuery["sort"]>;
const STATUS: { value: Status; label: string }[] = [{ value: "all", label: "全部" }, { value: "unread", label: "未读" }, { value: "reading", label: "在读" }, { value: "finished", label: "已读" }];
const SORT: { value: Sort; label: string }[] = [{ value: "added", label: "最近添加" }, { value: "recent", label: "最近阅读" }, { value: "title", label: "书名" }, { value: "series", label: "系列" }, { value: "updated", label: "最近更新" }];

function SeriesGrid({ libraryId, header }: { libraryId: number; header: React.ReactElement }) {
  const { width } = useWindowDimensions();
  const { cols, gap, tile } = gridColumns(width - 36);
  const q = usePaged(`seriesList:lib:${libraryId}`, (offset, limit) => api.seriesList({ library: libraryId, sort: "updated", offset, limit }));
  return (
    <FlatList
      key={`s${cols}`}
      data={q.items}
      keyExtractor={(s) => String(s.id)}
      numColumns={cols}
      columnWrapperStyle={{ gap, paddingHorizontal: 18 }}
      contentContainerStyle={{ paddingBottom: 40, gap: 18 }}
      ListHeaderComponent={
        <>
          {header}
          {q.error && !q.hasData ? <ErrorState text={q.error} onRetry={() => void q.refresh()} style={{ paddingTop: 40 }} /> : null}
          {!q.hasData && !q.error ? <GridSkeleton width={width} /> : null}
          {q.hasData && q.items.length === 0 ? <EmptyState icon="albums-outline" text="这个书库里还没有漫画" /> : null}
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

export default function LibraryPage() {
  const id = Number(useLocalSearchParams<{ id: string }>().id);
  const lib = useQuery(`library:${id}`, () => api.library(id));
  const admin = useSettings((s) => s.userRole === "admin");
  const layout = useSettings((s) => s.layout);
  const [status, setStatus] = useState<Status>("all");
  const [sort, setSort] = useState<Sort>("added");
  const comic = lib.data?.kind === "comic";
  const [view, setView] = useState<"series" | "books">("series");
  const showSeries = comic && view === "series";
  const q = usePaged(showSeries ? null : `books:lib:${id}:${status}:${sort}`, (offset, limit) =>
    api.books({ library: id, status: status === "all" ? undefined : status, sort, offset, limit }),
  );

  const scan = async () => {
    try {
      await api.scanLibrary(id);
      toast("已开始扫描", lib.data?.name, undefined);
    } catch (e) {
      toastError("未能开始扫描", e);
    }
  };

  const header = (
    <View style={{ paddingBottom: 12, gap: 10 }}>
      {lib.data ? (
        <Text style={[styles.faint, { paddingHorizontal: 18 }]}>
          {lib.data.state === "scanning" ? "正在扫描…" : lib.data.stateMessage ?? (comic ? `${lib.data.seriesCount} 部 · ${lib.data.bookCount} 卷` : `${lib.data.bookCount} 本`)}
        </Text>
      ) : null}
      {comic ? <Segmented style={{ marginHorizontal: 18 }} value={view} onChange={setView} options={[{ value: "series", label: "按系列" }, { value: "books", label: "按单卷" }]} /> : null}
      {showSeries ? null : (
        <>
          <ChipRow>{STATUS.map((s) => <Chip key={s.value} label={s.label} active={status === s.value} onPress={() => setStatus(s.value)} />)}</ChipRow>
          <ChipRow>{SORT.map((s) => <Chip key={s.value} icon={sort === s.value ? "swap-vertical" : undefined} label={s.label} active={sort === s.value} onPress={() => setSort(s.value)} />)}</ChipRow>
        </>
      )}
    </View>
  );

  return (
    <Screen>
      <TopBar
        title={lib.data?.name ?? ""}
        right={
          <>
            {showSeries ? null : <IconButton name={layout === "grid" ? "list" : "grid-outline"} label={layout === "grid" ? "列表显示" : "网格显示"} onPress={() => setSettings({ layout: layout === "grid" ? "list" : "grid" })} />}
            {admin ? <IconButton name="refresh" label="扫描书库" onPress={() => void scan()} /> : null}
          </>
        }
      />
      {showSeries ? <SeriesGrid libraryId={id} header={header} /> : <BookList q={q} header={header} empty={status === "all" ? "这个书库里还没有书" : "没有符合条件的书"} />}
    </Screen>
  );
}
