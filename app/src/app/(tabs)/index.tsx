// 首页: the 继续阅读 history as a horizontal row of wide cards, then 最近添加 and each library as two-column
// grids of covers with a 全部 link to the full list (GET /api/home + per-library lists). 最近添加 lists works,
// not files: a comic imported with its chapters is one series tile saying 「新增 12 话」 (home.recent).
import { ScrollView, useWindowDimensions, View } from "react-native";
import { useRouter } from "expo-router";
import { BookTile, ContinueCard, SeriesTile, ShelfTile } from "@/components/BookCards";
import { EmptyState, ErrorBox, ErrorState, FadeIn, IconButton, PillButton, Pull, SectionTitle, Skeleton, TAB_BAR_SPACE, TabHeader } from "@/components/ui";
import { api, type BookSummary, type Library, type SeriesSummary, type ShelfItem } from "@/lib/api";
import { useQuery } from "@/lib/query";
import { useSettings } from "@/lib/settings";
import { signedInOnly } from "@/components/SignedOut";

const PAD = 18;
const GAP = 16;
const PER_SECTION = 4; // two rows

function useTile() {
  const { width } = useWindowDimensions();
  return Math.floor((Math.min(width, 700) - PAD * 2 - GAP) / 2);
}

function Grid({ children }: { children: React.ReactNode }) {
  return <View style={{ flexDirection: "row", flexWrap: "wrap", columnGap: GAP, rowGap: 22 }}>{children}</View>;
}

function GridSkeleton({ tile, rows = 1 }: { tile: number; rows?: number }) {
  return (
    <Grid>
      {Array.from({ length: rows * 2 }, (_, i) => (
        <View key={i} style={{ gap: 8 }}>
          <Skeleton width={tile} height={tile * 1.5} />
          <Skeleton width={tile * 0.7} height={13} />
        </View>
      ))}
    </Grid>
  );
}

function Books({ items, tile }: { items: BookSummary[]; tile: number }) {
  return <Grid>{items.slice(0, PER_SECTION).map((b) => <BookTile key={b.id} book={b} width={tile} />)}</Grid>;
}

function SeriesItems({ items, tile }: { items: SeriesSummary[]; tile: number }) {
  return <Grid>{items.slice(0, PER_SECTION).map((s) => <SeriesTile key={s.id} series={s} width={tile} />)}</Grid>;
}

function Shelf({ items, tile }: { items: ShelfItem[]; tile: number }) {
  return (
    <Grid>
      {items.slice(0, PER_SECTION).map((it) => (
        <ShelfTile key={it.series ? `s${it.series.id}` : `b${it.book?.id}`} item={it} width={tile} />
      ))}
    </Grid>
  );
}

function LibrarySection({ lib, tile }: { lib: Library; tile: number }) {
  const router = useRouter();
  const comic = lib.kind === "comic";
  const books = useQuery(comic ? null : `books:home:${lib.id}`, () => api.books({ library: lib.id, sort: "added", limit: PER_SECTION }));
  const series = useQuery(comic ? `seriesList:home:${lib.id}` : null, () => api.seriesList({ library: lib.id, sort: "updated", limit: PER_SECTION }));
  const q = comic ? series : books;
  if (q.data && !q.data.items.length) return null;
  return (
    <View>
      <SectionTitle title={lib.name} onPress={() => router.push(`/library/${lib.id}`)} />
      {q.error && !q.data ? <ErrorBox style={{ margin: 0 }} text={q.error} onRetry={() => void q.refresh()} /> : null}
      {!q.data && !q.error ? <GridSkeleton tile={tile} /> : null}
      {comic && series.data ? <SeriesItems items={series.data.items} tile={tile} /> : null}
      {!comic && books.data ? <Books items={books.data.items} tile={tile} /> : null}
    </View>
  );
}

function Home() {
  const router = useRouter();
  const tile = useTile();
  const { width } = useWindowDimensions();
  const admin = useSettings((s) => s.userRole === "admin");
  const home = useQuery("home", () => api.home());
  const h = home.data;
  return (
    <ScrollView
      style={{ flex: 1 }}
      contentContainerStyle={{ paddingBottom: TAB_BAR_SPACE }}
      refreshControl={<Pull onRefresh={() => home.refresh()} />}
      contentInsetAdjustmentBehavior="never"
    >
      <TabHeader title="首页" right={<IconButton name="search" label="搜索书库" onPress={() => router.push("/search")} />} />
      <View style={{ paddingHorizontal: PAD, width: "100%", maxWidth: 700, alignSelf: "center" }}>
        {home.error && !h ? <ErrorState code={home.errorCode} text={home.error} onRetry={() => void home.refresh()} /> : null}
        {!h && !home.error ? (
          <View style={{ gap: 14, marginTop: 18 }}>
            <Skeleton width={96} height={18} />
            <GridSkeleton tile={tile} rows={2} />
          </View>
        ) : null}
        {h && h.libraries.length === 0 ? (
          <EmptyState
            icon="library-outline"
            text={admin ? "还没有书库。添加一个存放电子书或漫画的文件夹，书库会自动扫描并持续监听。" : "还没有书库，请让管理员添加。"}
            action={admin ? <PillButton small icon="add" label="添加书库" onPress={() => router.push("/libraries")} /> : undefined}
          />
        ) : null}
        {h ? (
          <FadeIn>
            {h.continueReading.length ? (
              <>
                <SectionTitle title="继续阅读" />
                <ScrollView horizontal showsHorizontalScrollIndicator={false} style={{ marginHorizontal: -PAD }} contentContainerStyle={{ gap: 12, paddingHorizontal: PAD }}>
                  {h.continueReading.map((b) => <ContinueCard key={b.id} book={b} width={Math.min(320, width * 0.78)} />)}
                </ScrollView>
              </>
            ) : null}
            {h.recent.length ? (
              <>
                <SectionTitle title="最近添加" />
                <Shelf items={h.recent} tile={tile} />
              </>
            ) : null}
            {h.libraries.map((l) => <LibrarySection key={l.id} lib={l} tile={tile} />)}
          </FadeIn>
        ) : null}
      </View>
    </ScrollView>
  );
}

export default signedInOnly("首页", "登录书库服务器后，这里会显示继续阅读、最近添加和每个书库的新书。", Home);
