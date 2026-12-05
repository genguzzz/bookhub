// 分享管理: every share link of the user (an admin: everyone's) — share again, copy, revoke (GET/DELETE /api/shares).
import { FlatList, Text, View } from "react-native";
import { Ionicons } from "@expo/vector-icons";
import { useRouter } from "expo-router";
import { copyShare, openShare, shareState } from "@/components/ShareSheet";
import { EmptyState, ErrorBox, IconButton, Press, Pull, Screen, Skeleton, TopBar, confirm, styles, toast, toastError } from "@/components/ui";
import { api, type Share } from "@/lib/api";
import { invalidate, useQuery } from "@/lib/query";
import { colors, radius } from "@/lib/theme";

function ShareItem({ s }: { s: Share }) {
  const router = useRouter();
  const revoke = () =>
    confirm("撤销这个分享？", "链接会立即失效，已经打开的人也无法继续访问。", "撤销", async () => {
      try {
        await api.deleteShare(s.id);
        invalidate("shares");
        toast("已撤销分享");
      } catch (e) {
        toastError("未能撤销", e);
      }
    }, true);
  const open = () => {
    if (s.title === "（已删除）") return;
    router.push(s.kind === "collection" ? `/collection/${s.targetId}` : `/book/${s.targetId}`);
  };
  return (
    <View style={{ backgroundColor: colors.card, borderRadius: radius.md, paddingLeft: 14, paddingRight: 4, paddingVertical: 10, flexDirection: "row", alignItems: "center", gap: 4 }}>
      <Press onPress={open} style={{ flex: 1, minWidth: 0, flexDirection: "row", alignItems: "center", gap: 12 }}>
        <Ionicons name={s.kind === "collection" ? "albums-outline" : "book-outline"} size={22} color={s.expired ? colors.textFaint : colors.primary} />
        <View style={{ flex: 1, minWidth: 0 }}>
          <Text style={{ color: colors.text, fontSize: 16, fontWeight: "600" }} numberOfLines={1}>{s.kind === "collection" ? "书单 · " : ""}{s.title}</Text>
          <Text style={[styles.faint, s.expired ? { color: colors.danger } : null]} numberOfLines={2}>{shareState(s)}</Text>
        </View>
      </Press>
      {!s.expired ? <IconButton name="copy-outline" size={20} label="复制链接" onPress={() => void copyShare(s)} /> : null}
      {!s.expired ? <IconButton name="share-outline" size={20} label="分享" onPress={() => void openShare(s).catch((e) => toastError("未能打开分享", e))} /> : null}
      <IconButton name="trash-outline" size={20} color={colors.danger} label="撤销" onPress={revoke} />
    </View>
  );
}

export default function Shares() {
  const q = useQuery("shares", () => api.shares());
  return (
    <Screen>
      <TopBar title="分享管理" />
      <FlatList
        data={q.data ?? []}
        keyExtractor={(s) => String(s.id)}
        contentContainerStyle={{ paddingHorizontal: 18, paddingBottom: 40, gap: 12 }}
        refreshControl={<Pull onRefresh={() => q.refresh()} />}
        ListHeaderComponent={
          <>
            <Text style={[styles.faint, { marginBottom: 4 }]}>分享链接不需要登录就能打开，撤销后立即失效。在书或书单的「分享」里生成新的链接。</Text>
            {q.error && !q.data ? <ErrorBox style={{ margin: 0 }} text={q.error} onRetry={() => void q.refresh()} /> : null}
            {!q.data && !q.error ? <View style={{ gap: 10 }}>{[0, 1, 2].map((i) => <Skeleton key={i} width="100%" height={96} />)}</View> : null}
          </>
        }
        ListEmptyComponent={q.data ? <EmptyState icon="share-outline" text="还没有分享过" /> : undefined}
        renderItem={({ item }) => <ShareItem s={item} />}
      />
    </Screen>
  );
}
