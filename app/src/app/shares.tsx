// 分享管理: every share link of the user (an admin: everyone's) — share again, copy, revoke (GET/DELETE
// /api/shares). Same rows and copy as 设置 → 分享管理 on the web (web/src/sharing/ShareDialog.tsx ShareList).
import { FlatList, Text, View } from "react-native";
import { useRouter } from "expo-router";
import { ShareRow } from "@/components/ShareSheet";
import { EmptyState, ErrorBox, Pull, Screen, Skeleton, TopBar, styles } from "@/components/ui";
import { api, type Share } from "@/lib/api";
import { useQuery } from "@/lib/query";

export default function Shares() {
  const router = useRouter();
  const q = useQuery("shares", () => api.shares());
  const open = (s: Share) => {
    if (s.title === "（已删除）") return;
    router.push(s.kind === "collection" ? `/collection/${s.targetId}` : s.kind === "series" ? `/series/${s.targetId}` : `/book/${s.targetId}`);
  };
  return (
    <Screen>
      <TopBar title="分享管理" />
      <FlatList
        data={q.data ?? []}
        keyExtractor={(s) => String(s.id)}
        contentContainerStyle={{ paddingHorizontal: 18, paddingBottom: 40, gap: 10 }}
        refreshControl={<Pull onRefresh={() => q.refresh()} />}
        ListHeaderComponent={
          <>
            <Text style={[styles.faint, { marginBottom: 6 }]}>分享链接不需要登录就能打开，撤销后立即失效。在图书、系列或书单页点「分享」生成新的链接。</Text>
            {q.error && !q.data ? <ErrorBox style={{ margin: 0 }} text={q.error} onRetry={() => void q.refresh()} /> : null}
            {!q.data && !q.error ? <View style={{ gap: 10 }}>{[0, 1, 2].map((i) => <Skeleton key={i} width="100%" height={56} />)}</View> : null}
          </>
        }
        ListEmptyComponent={q.data ? <EmptyState icon="share-outline" text="还没有分享" action={<Text style={styles.faint}>在图书、系列或书单页点「分享」。</Text>} /> : undefined}
        renderItem={({ item }) => <ShareRow s={item} showTitle onOpen={() => open(item)} />}
      />
    </Screen>
  );
}
