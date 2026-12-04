// 书库: every library as a card (counts, scan / watch state from SSE library.scan), then 书单 (collections).
import { ActivityIndicator, ScrollView, Text, useWindowDimensions, View } from "react-native";
import { useRouter } from "expo-router";
import { Ionicons } from "@expo/vector-icons";
import { LinearGradient } from "expo-linear-gradient";
import { Cover } from "@/components/Cover";
import { EmptyState, ErrorBox, FadeIn, IconButton, Press, Pull, SectionTitle, Skeleton, TAB_BAR_SPACE, TabHeader, styles } from "@/components/ui";
import { api, type Collection, type Library } from "@/lib/api";
import { useQuery } from "@/lib/query";
import { useSettings } from "@/lib/settings";
import { colors, radius } from "@/lib/theme";
import { ago } from "@/lib/format";
import { signedInOnly } from "@/components/SignedOut";

const GRADIENTS: Record<Library["kind"], [string, string][]> = {
  ebook: [["#A8761A", "#6B4A12"], ["#3E6B5C", "#22413A"], ["#5B4B73", "#352B47"]],
  comic: [["#B5523B", "#6E2F22"], ["#3F5E8C", "#243756"], ["#7A4E8C", "#462D52"]],
};

function LibraryCard({ lib, width, i }: { lib: Library; width: number; i: number }) {
  const router = useRouter();
  const g = GRADIENTS[lib.kind][i % 3];
  const bad = lib.state === "watch_error" || lib.state === "missing_root";
  return (
    <FadeIn delay={i * 40}>
      <Press onPress={() => router.push(`/library/${lib.id}`)} label={lib.name} style={{ width, height: width * 0.72, borderRadius: radius.lg, overflow: "hidden" }}>
        <LinearGradient colors={g} start={{ x: 0, y: 0 }} end={{ x: 1, y: 1 }} style={{ flex: 1, padding: 14, justifyContent: "space-between" }}>
          <View style={{ flexDirection: "row", alignItems: "center", justifyContent: "space-between" }}>
            <Ionicons name={lib.kind === "comic" ? "albums" : "book"} size={24} color="rgba(255,255,255,0.9)" />
            {lib.state === "scanning" ? <ActivityIndicator size="small" color="#fff" /> : bad ? <Ionicons name="warning" size={18} color="#FFD27A" /> : null}
          </View>
          <View>
            <Text style={{ color: "#fff", fontSize: 18, fontWeight: "800" }} numberOfLines={1}>{lib.name}</Text>
            <Text style={{ color: "rgba(255,255,255,0.8)", fontSize: 12, marginTop: 2 }} numberOfLines={1}>
              {lib.state === "scanning" ? "正在扫描…" : bad ? lib.stateMessage ?? "需要处理" : lib.kind === "comic" ? `${lib.seriesCount} 部 · ${lib.bookCount} 卷` : `${lib.bookCount} 本`}
            </Text>
          </View>
        </LinearGradient>
      </Press>
    </FadeIn>
  );
}

function CollectionCard({ c }: { c: Collection }) {
  const router = useRouter();
  return (
    <Press onPress={() => router.push(`/collection/${c.id}`)} label={c.name} style={{ flexDirection: "row", alignItems: "center", gap: 12, padding: 12, borderRadius: radius.md, backgroundColor: colors.card, borderWidth: 1, borderColor: colors.border }}>
      <View style={{ width: 64, height: 56 }}>
        {c.covers.slice(0, 3).reverse().map((cv, i, arr) => (
          <Cover key={i} cover={cv} title={c.name} width={36} radius={4} style={{ position: "absolute", left: (arr.length - 1 - i) * 13, top: (arr.length - 1 - i) * 1, transform: [{ rotate: `${(arr.length - 1 - i) * 4 - 4}deg` }] }} />
        ))}
        {c.covers.length === 0 ? <View style={{ width: 40, height: 56, borderRadius: 4, backgroundColor: colors.cardMuted, alignItems: "center", justifyContent: "center" }}><Ionicons name="bookmarks-outline" size={18} color={colors.textFaint} /></View> : null}
      </View>
      <View style={{ flex: 1 }}>
        <Text style={styles.title} numberOfLines={1}>{c.name}</Text>
        <Text style={styles.faint}>{c.kind === "smart" ? "智能书单 · " : ""}{c.bookCount} 本{c.shared ? " · 共享" : ""}</Text>
      </View>
      <Ionicons name="chevron-forward" size={16} color={colors.textFaint} />
    </Press>
  );
}

function LibraryTab() {
  const router = useRouter();
  const { width } = useWindowDimensions();
  const admin = useSettings((s) => s.userRole === "admin");
  const libs = useQuery("libraries", () => api.libraries());
  const cols = useQuery("collections", () => api.collections());
  const cw = Math.min(260, (width - 36 - 14) / 2);
  return (
    <ScrollView style={{ flex: 1 }} contentContainerStyle={{ paddingBottom: TAB_BAR_SPACE }} refreshControl={<Pull onRefresh={() => Promise.all([libs.refresh(), cols.refresh()])} />}>
      <TabHeader
        title="书库"
        right={
          <>
            <IconButton name="search" label="搜索书库" onPress={() => router.push("/search")} />
            {admin ? <IconButton name="settings-outline" label="管理书库" onPress={() => router.push("/libraries")} /> : null}
          </>
        }
      />
      <View style={{ paddingHorizontal: 18 }}>
        {libs.error && !libs.data ? <ErrorBox style={{ marginHorizontal: 0 }} text={libs.error} onRetry={() => void libs.refresh()} /> : null}
        {!libs.data && !libs.error ? (
          <View style={{ flexDirection: "row", flexWrap: "wrap", gap: 14, marginTop: 8 }}>
            {[0, 1, 2, 3].map((i) => <Skeleton key={i} width={cw} height={cw * 0.72} style={{ borderRadius: radius.lg }} />)}
          </View>
        ) : null}
        {libs.data?.length === 0 ? <EmptyState icon="library-outline" text={admin ? "还没有书库，点右上角的设置添加。" : "还没有书库，请让管理员添加。"} /> : null}
        <View style={{ flexDirection: "row", flexWrap: "wrap", gap: 14, marginTop: 8 }}>
          {libs.data?.map((l, i) => <LibraryCard key={l.id} lib={l} width={cw} i={i} />)}
        </View>
        {libs.data?.some((l) => l.scannedAt) ? <Text style={[styles.faint, { marginTop: 10 }]}>最近扫描 {ago(libs.data.map((l) => l.scannedAt ?? "").sort().pop())}</Text> : null}

        {cols.data && cols.data.length ? (
          <>
            <SectionTitle title="书单" />
            <View style={{ gap: 10 }}>{cols.data.map((c) => <CollectionCard key={c.id} c={c} />)}</View>
          </>
        ) : null}
        {cols.error && !cols.data ? <ErrorBox style={{ marginHorizontal: 0 }} text={cols.error} onRetry={() => void cols.refresh()} /> : null}
      </View>
    </ScrollView>
  );
}

export default signedInOnly("书库", "登录书库服务器后可以浏览所有书库、系列和书单。", LibraryTab);
