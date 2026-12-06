// Downloaded to this phone: pinned books (lib/bookCache.ts), never evicted from the cache. Every book opens from this phone once
// downloaded; Delete frees space.
import { FlatList, Text, View } from "react-native";
import { useRouter } from "expo-router";
import { Cover } from "@/components/Cover";
import { EmptyState, IconButton, Press, Screen, TopBar, confirm, styles, toast } from "@/components/ui";
import { coverUri, pendingFor, removeBook, usePinned } from "@/lib/bookCache";
import { ago, size } from "@/lib/format";
import { colors } from "@/lib/theme";

export default function Offline() {
  const router = useRouter();
  const { items, total } = usePinned();
  return (
    <Screen>
      <TopBar title="下载到本机" />
      <FlatList
        data={items}
        keyExtractor={(e) => String(e.fileId)}
        contentContainerStyle={{ paddingHorizontal: 18, paddingBottom: 40 }}
        ListHeaderComponent={items.length ? <Text style={[styles.faint, { marginBottom: 8 }]}>{items.length} 本，共 {size(total)}。这些书不会被自动清理，没有网络也能读，进度联网后同步。</Text> : undefined}
        ListEmptyComponent={<EmptyState icon="phone-portrait-outline" text="还没有下载到本机的书。在书的页面点下载按钮，没有网络时也能读。" />}
        renderItem={({ item: e }) => (
          <Press onPress={() => router.push(`/read/${e.bookId}`)} scale={0.98} style={{ flexDirection: "row", alignItems: "center", gap: 12, paddingVertical: 10, borderBottomWidth: 1, borderBottomColor: colors.border }}>
            <Cover url={coverUri(e)} title={e.title} width={46} radius={5} />
            <View style={{ flex: 1, gap: 3 }}>
              <Text style={styles.title} numberOfLines={1}>{e.title}</Text>
              <Text style={styles.faint} numberOfLines={1}>{[e.authors, e.format.toUpperCase(), size(e.size)].filter(Boolean).join(" · ")}</Text>
              <Text style={styles.faint}>下载于 {ago(e.savedAt)}{pendingFor(e.bookId) ? " · 有进度待同步" : ""}</Text>
            </View>
            <IconButton name="trash-outline" color={colors.danger} label="删除本机副本" onPress={() => confirm("删除本机副本", `《${e.title}》会从这台手机删除，书库里的书不受影响。`, "删除", () => { removeBook(e.bookId); toast("已删除本机副本", e.title); }, true)} />
          </Press>
        )}
      />
    </Screen>
  );
}
