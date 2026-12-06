// One collection (reading list): its books (GET /api/books?collection=).
import { useState } from "react";
import { Text, View } from "react-native";
import { useLocalSearchParams } from "expo-router";
import { BookList } from "@/components/BookList";
import { ShareSheet } from "@/components/ShareSheet";
import { IconButton, Screen, TopBar, styles } from "@/components/ui";
import { api } from "@/lib/api";
import { getCached, usePaged } from "@/lib/query";
import { setSettings, useSettings } from "@/lib/settings";
import type { Collection } from "@/lib/api";

export default function CollectionPage() {
  const id = Number(useLocalSearchParams<{ id: string }>().id);
  const c = getCached<Collection[]>("collections")?.find((x) => x.id === id);
  const layout = useSettings((s) => s.layout);
  const [share, setShare] = useState(false);
  const q = usePaged(`books:col:${id}`, (offset, limit) => api.books({ collection: id, offset, limit }));
  return (
    <Screen>
      <TopBar title={c?.name ?? "书单"} right={
          <View style={{ flexDirection: "row" }}>
            {c ? <IconButton name="share-outline" label="分享书单" onPress={() => setShare(true)} /> : null}
            <IconButton name={layout === "grid" ? "list" : "grid-outline"} label="切换显示方式" onPress={() => setSettings({ layout: layout === "grid" ? "list" : "grid" })} />
          </View>
        } />
      <BookList
        q={q}
        empty="这个书单还是空的。在书的 更多 里可以加入书单。"
        header={c ? <View style={{ paddingHorizontal: 18, paddingBottom: 12 }}><Text style={styles.faint}>{c.kind === "smart" ? "智能书单，按规则自动更新" : "手动书单"} · {q.total ?? c.bookCount} 本</Text></View> : undefined}
      />
      {c ? <ShareSheet kind="collection" targetId={c.id} title={c.name} visible={share} onClose={() => setShare(false)} /> : null}
    </Screen>
  );
}
