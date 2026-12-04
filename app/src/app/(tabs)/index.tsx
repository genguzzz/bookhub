// 首页: 继续阅读, 最近添加, 系列更新, then one row per library (GET /api/home + per-library lists).
import { ScrollView, useWindowDimensions, View } from "react-native";
import { useRouter } from "expo-router";
import { BookTile, ContinueCard, SeriesTile } from "@/components/BookCards";
import { EmptyState, ErrorBox, FadeIn, IconButton, PillButton, Pull, SectionTitle, Skeleton, TAB_BAR_SPACE, TabHeader } from "@/components/ui";
import { api, type Library } from "@/lib/api";
import { useQuery } from "@/lib/query";
import { useSettings } from "@/lib/settings";
import { signedInOnly } from "@/components/SignedOut";

const TILE = 108;

function Row({ children }: { children: React.ReactNode }) {
  return (
    <ScrollView horizontal showsHorizontalScrollIndicator={false} contentContainerStyle={{ gap: 14, paddingHorizontal: 18 }} style={{ marginHorizontal: -18 }}>
      {children}
    </ScrollView>
  );
}

function RowSkeleton() {
  return (
    <View style={{ flexDirection: "row", gap: 14 }}>
      {[0, 1, 2, 3].map((i) => (
        <View key={i} style={{ gap: 6 }}>
          <Skeleton width={TILE} height={TILE * 1.5} />
          <Skeleton width={TILE * 0.8} height={12} />
        </View>
      ))}
    </View>
  );
}

function LibraryRow({ lib }: { lib: Library }) {
  const router = useRouter();
  const comic = lib.kind === "comic";
  const books = useQuery(comic ? null : `books:home:${lib.id}`, () => api.books({ library: lib.id, sort: "added", limit: 20 }));
  const series = useQuery(comic ? `seriesList:home:${lib.id}` : null, () => api.seriesList({ library: lib.id, sort: "updated", limit: 20 }));
  const q = comic ? series : books;
  const count = comic ? series.data?.items.length : books.data?.items.length;
  if (q.data && !count) return null;
  return (
    <View>
      <SectionTitle title={lib.name} onPress={() => router.push(`/library/${lib.id}`)} />
      {q.error && !q.data ? <ErrorBox style={{ margin: 0 }} text={q.error} onRetry={() => void q.refresh()} /> : null}
      {!q.data && !q.error ? <RowSkeleton /> : null}
      <Row>
        {comic
          ? series.data?.items.map((s) => <SeriesTile key={s.id} series={s} width={TILE} />)
          : books.data?.items.map((b) => <BookTile key={b.id} book={b} width={TILE} />)}
      </Row>
    </View>
  );
}

function Home() {
  const router = useRouter();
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
      <View style={{ paddingHorizontal: 18 }}>
        {home.error && !h ? <ErrorBox style={{ marginHorizontal: 0 }} text={home.error} onRetry={() => void home.refresh()} /> : null}
        {!h && !home.error ? (
          <View style={{ gap: 12, marginTop: 12 }}>
            <Skeleton width={120} height={18} />
            <View style={{ flexDirection: "row", gap: 12 }}><Skeleton width={width * 0.78} height={120} /></View>
            <Skeleton width={100} height={18} style={{ marginTop: 16 }} />
            <RowSkeleton />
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
                <Row>{h.continueReading.map((b) => <ContinueCard key={b.id} book={b} width={Math.min(340, width * 0.78)} />)}</Row>
              </>
            ) : null}
            {h.recentlyAdded.length ? (
              <>
                <SectionTitle title="最近添加" />
                <Row>{h.recentlyAdded.map((b) => <BookTile key={b.id} book={b} width={TILE} />)}</Row>
              </>
            ) : null}
            {h.recentSeries.length ? (
              <>
                <SectionTitle title="系列更新" />
                <Row>{h.recentSeries.map((s) => <SeriesTile key={s.id} series={s} width={TILE} />)}</Row>
              </>
            ) : null}
            {h.libraries.map((l) => <LibraryRow key={l.id} lib={l} />)}
          </FadeIn>
        ) : null}
      </View>
    </ScrollView>
  );
}

export default signedInOnly("首页", "登录书库服务器后，这里会显示继续阅读、最近添加和每个书库的新书。", Home);
