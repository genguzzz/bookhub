// One collection (书单): its books (GET /api/books?collection=).
import { Text, View } from "react-native";
import { useLocalSearchParams } from "expo-router";
import { BookList } from "@/components/BookList";
import { IconButton, Screen, TopBar, styles } from "@/components/ui";
import { api } from "@/lib/api";
import { getCached, usePaged } from "@/lib/query";
import { setSettings, useSettings } from "@/lib/settings";
import type { Collection } from "@/lib/api";

export default function CollectionPage() {
  const id = Number(useLocalSearchParams<{ id: string }>().id);
  const c = getCached<Collection[]>("collections")?.find((x) => x.id === id);
  const layout = useSettings((s) => s.layout);
  const q = usePaged(`books:col:${id}`, (offset, limit) => api.books({ collection: id, offset, limit }));
  return (
    <Screen>
      <TopBar title={c?.name ?? "书单"} right={<IconButton name={layout === "grid" ? "list" : "grid-outline"} label="切换显示方式" onPress={() => setSettings({ layout: layout === "grid" ? "list" : "grid" })} />} />
      <BookList
        q={q}
        empty="这个书单还是空的。在书的 更多 里可以加入书单。"
        header={c ? <View style={{ paddingHorizontal: 18, paddingBottom: 12 }}><Text style={styles.faint}>{c.kind === "smart" ? "智能书单，按规则自动更新" : "手动书单"} · {q.total ?? c.bookCount} 本</Text></View> : undefined}
      />
    </Screen>
  );
}
