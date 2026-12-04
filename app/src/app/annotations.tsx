// 我的笔记: every bookmark, highlight and note across books, newest first (GET /api/annotations).
import { FlatList, Text, View } from "react-native";
import { useRouter } from "expo-router";
import { EmptyState, ErrorBox, MoreFooter, Press, Pull, Screen, Skeleton, Tag, TopBar, styles } from "@/components/ui";
import { api } from "@/lib/api";
import { usePaged } from "@/lib/query";
import { ago } from "@/lib/format";
import { colors, radius } from "@/lib/theme";

const KIND = { bookmark: "书签", highlight: "划线", note: "笔记" } as const;
const COLOR: Record<string, string> = { yellow: "#E8B04B", red: "#E0625A", green: "#5BC08A", blue: "#5B9BE0", purple: "#A479D9" };

export default function Annotations() {
  const router = useRouter();
  const q = usePaged("annotations", (offset, limit) => api.allAnnotations({ offset, limit }), 50);
  return (
    <Screen>
      <TopBar title="我的笔记" />
      <FlatList
        data={q.items}
        keyExtractor={(a) => String(a.id)}
        contentContainerStyle={{ padding: 18, gap: 10, paddingBottom: 40 }}
        refreshControl={<Pull onRefresh={() => q.refresh()} />}
        onEndReached={() => void q.more()}
        ListHeaderComponent={
          <>
            {q.error && !q.hasData ? <ErrorBox style={{ margin: 0 }} text={q.error} onRetry={() => void q.refresh()} /> : null}
            {!q.hasData && !q.error ? <View style={{ gap: 10 }}>{[0, 1, 2].map((i) => <Skeleton key={i} width="100%" height={90} />)}</View> : null}
          </>
        }
        ListEmptyComponent={q.hasData ? <EmptyState icon="create-outline" text="还没有笔记。阅读时长按文字可以划线和写笔记。" /> : undefined}
        ListFooterComponent={<MoreFooter show={q.hasMore || !!q.moreError} error={q.moreError} onRetry={q.retryMore} />}
        renderItem={({ item: a }) => (
          <Press onPress={() => router.push(`/read/${a.bookId}`)} scale={0.98} style={{ padding: 14, borderRadius: radius.md, backgroundColor: colors.card, borderWidth: 1, borderColor: colors.border, borderLeftWidth: 4, borderLeftColor: a.color ? COLOR[a.color] : colors.primary, gap: 6 }}>
            <View style={{ flexDirection: "row", alignItems: "center", gap: 8 }}>
              <Tag text={KIND[a.kind]} color={a.color ? COLOR[a.color] : colors.primary} />
              <Text style={[styles.faint, { flex: 1 }]} numberOfLines={1}>{a.bookTitle}{a.chapter ? ` · ${a.chapter}` : ""}</Text>
            </View>
            {a.text ? <Text style={[styles.body, { color: colors.text }]} numberOfLines={5}>{a.text}</Text> : null}
            {a.note ? <Text style={[styles.title, { fontWeight: "500" }]}>{a.note}</Text> : null}
            <Text style={styles.faint}>{ago(a.updatedAt)}</Text>
          </Press>
        )}
      />
    </Screen>
  );
}
