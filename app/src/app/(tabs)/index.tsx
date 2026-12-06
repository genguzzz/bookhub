// Home: the "Continue reading" history as a horizontal row of wide cards, then Recently added and each library as two rows of an
// adaptive cover grid (gridColumns: 3 columns on a phone, more on wider screens) with an All link to the full list (GET /api/home + GET /api/works per library). Every shelf
// lists works, not files: a comic is one series tile ("12 new chapters" on Recently added), never a tile per chapter.
import { ScrollView, useWindowDimensions, View } from "react-native";
import { useRouter } from "expo-router";
import { ContinueCard, ShelfTile, gridColumns, workKey } from "@/components/BookCards";
import { ContinueCardSkeleton, SectionTitleSkeleton, TileGridSkeleton } from "@/components/Skeletons";
import { EmptyState, ErrorBox, ErrorState, FadeIn, IconButton, PillButton, Pull, SectionTitle, TAB_BAR_SPACE, TabHeader, useEntrance } from "@/components/ui";
import { api, type Library, type ShelfItem } from "@/lib/api";
import { useQuery } from "@/lib/query";
import { useSettings } from "@/lib/settings";
import { signedInOnly } from "@/components/SignedOut";
import { dockScroll } from "@/lib/dock";

const PAD = 18;
const ROW_GAP = 20;
const ROWS = 2; // rows per shelf

type Grid = ReturnType<typeof gridColumns>;

function useGrid(): Grid {
  const { width } = useWindowDimensions();
  return gridColumns(width - PAD * 2);
}

function Shelf({ items, g }: { items: ShelfItem[]; g: Grid }) {
  return (
    <View style={{ flexDirection: "row", flexWrap: "wrap", columnGap: g.gap, rowGap: ROW_GAP }}>
      {items.slice(0, g.cols * ROWS).map((it) => <ShelfTile key={workKey(it)} item={it} width={g.tile} />)}
    </View>
  );
}

const ShelfSkeleton = ({ g }: { g: Grid }) => <TileGridSkeleton tile={g.tile} cols={g.cols} rows={ROWS} gap={g.gap} rowGap={ROW_GAP} />;

// A library's newest works: a comic is one series tile however many chapters arrived (GET /api/works).
function LibrarySection({ lib, g }: { lib: Library; g: Grid }) {
  const router = useRouter();
  const limit = g.cols * ROWS;
  const q = useQuery(`works:home:${lib.id}:${limit}`, () => api.works({ library: lib.id, sort: lib.kind === "comic" ? "updated" : "added", limit }));
  if (q.data && !q.data.items.length) return null;
  return (
    <View>
      <SectionTitle title={lib.name} onPress={() => router.push(`/library/${lib.id}`)} />
      {q.error && !q.data ? <ErrorBox style={{ margin: 0 }} text={q.error} onRetry={() => void q.refresh()} /> : null}
      {!q.data && !q.error ? <ShelfSkeleton g={g} /> : null}
      {q.data ? <Shelf items={q.data.items} g={g} /> : null}
    </View>
  );
}

function Home() {
  const router = useRouter();
  const g = useGrid();
  const { width } = useWindowDimensions();
  const admin = useSettings((s) => s.userRole === "admin");
  const home = useQuery("home", () => api.home());
  const h = home.data;
  const enter = useEntrance("home", !!h);
  return (
    <ScrollView
      {...dockScroll}
      style={{ flex: 1 }}
      contentContainerStyle={{ paddingBottom: TAB_BAR_SPACE }}
      refreshControl={<Pull onRefresh={() => home.refresh()} />}
      contentInsetAdjustmentBehavior="never"
    >
      <TabHeader title="首页" right={<IconButton name="search" label="搜索书库" onPress={() => router.push("/search")} />} />
      <View style={{ paddingHorizontal: PAD }}>
        {home.error && !h ? <ErrorState code={home.errorCode} text={home.error} onRetry={() => void home.refresh()} /> : null}
        {!h && !home.error ? (
          <View>
            <SectionTitleSkeleton width={88} />
            <ContinueCardSkeleton width={Math.min(320, width * 0.78)} />
            <SectionTitleSkeleton width={88} />
            <ShelfSkeleton g={g} />
          </View>
        ) : null}
        {h && h.libraries.length === 0 ? (
          <EmptyState
            icon="library-outline"
            text={admin ? "还没有书库。添加一个存放电子书或漫画的文件夹，书库会自动扫描并持续监听。" : "还没有书库，请让管理员添加。"}
            action={admin ? <PillButton small icon="add" label="添加书库" onPress={() => router.push("/libraries")} /> : undefined}
          />
        ) : null}
        {h && h.libraries.length && !h.continueReading.length && !h.recent.length && h.libraries.every((l) => l.bookCount === 0) ? (
          // a new user's personal library starts empty (docs/MULTIUSER.md)
          <EmptyState
            icon="compass-outline"
            text="你的书库还是空的。在发现里找书，服务器已有的书加入后马上可以读。"
            action={<PillButton small icon="compass-outline" label="去发现" onPress={() => router.push("/discover")} />}
          />
        ) : null}
        {h ? (
          <FadeIn animate={enter}>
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
                <Shelf items={h.recent} g={g} />
              </>
            ) : null}
            {h.libraries.map((l) => <LibrarySection key={l.id} lib={l} g={g} />)}
          </FadeIn>
        ) : null}
      </View>
    </ScrollView>
  );
}

export default signedInOnly("首页", "登录书库服务器后，这里会显示继续阅读、最近添加和每个书库的新书。", Home);
