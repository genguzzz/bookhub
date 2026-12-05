// 首页: the 继续阅读 history as a horizontal row of wide cards, then 最近添加 and each library as two-column
// grids of covers with a 全部 link to the full list (GET /api/home + GET /api/works per library). Every shelf
// lists works, not files: a comic is one series tile (「新增 12 话」 on 最近添加), never a tile per chapter.
import { ScrollView, useWindowDimensions, View } from "react-native";
import { useRouter } from "expo-router";
import { ContinueCard, ShelfTile, workKey } from "@/components/BookCards";
import { ContinueCardSkeleton, SectionTitleSkeleton, TileGridSkeleton } from "@/components/Skeletons";
import { EmptyState, ErrorBox, ErrorState, FadeIn, IconButton, PillButton, Pull, SectionTitle, TAB_BAR_SPACE, TabHeader, useEntrance } from "@/components/ui";
import { api, type Library, type ShelfItem } from "@/lib/api";
import { useQuery } from "@/lib/query";
import { useSettings } from "@/lib/settings";
import { signedInOnly } from "@/components/SignedOut";

const PAD = 18;
const GAP = 16;
const ROW_GAP = 22;
const PER_SECTION = 4; // two rows

function useTile() {
  const { width } = useWindowDimensions();
  return Math.floor((Math.min(width, 700) - PAD * 2 - GAP) / 2);
}

function Shelf({ items, tile }: { items: ShelfItem[]; tile: number }) {
  return (
    <View style={{ flexDirection: "row", flexWrap: "wrap", columnGap: GAP, rowGap: ROW_GAP }}>
      {items.slice(0, PER_SECTION).map((it) => <ShelfTile key={workKey(it)} item={it} width={tile} />)}
    </View>
  );
}

const ShelfSkeleton = ({ tile }: { tile: number }) => <TileGridSkeleton tile={tile} cols={2} rows={2} gap={GAP} rowGap={ROW_GAP} />;

// A library's newest works: a comic is one series tile however many chapters arrived (GET /api/works).
function LibrarySection({ lib, tile }: { lib: Library; tile: number }) {
  const router = useRouter();
  const q = useQuery(`works:home:${lib.id}`, () => api.works({ library: lib.id, sort: lib.kind === "comic" ? "updated" : "added", limit: PER_SECTION }));
  if (q.data && !q.data.items.length) return null;
  return (
    <View>
      <SectionTitle title={lib.name} onPress={() => router.push(`/library/${lib.id}`)} />
      {q.error && !q.data ? <ErrorBox style={{ margin: 0 }} text={q.error} onRetry={() => void q.refresh()} /> : null}
      {!q.data && !q.error ? <ShelfSkeleton tile={tile} /> : null}
      {q.data ? <Shelf items={q.data.items} tile={tile} /> : null}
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
  const enter = useEntrance("home", !!h);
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
          <View>
            <SectionTitleSkeleton width={88} />
            <ContinueCardSkeleton width={Math.min(320, width * 0.78)} />
            <SectionTitleSkeleton width={88} />
            <ShelfSkeleton tile={tile} />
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
