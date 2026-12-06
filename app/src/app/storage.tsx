// Me → Storage & cache: what lib/bookCache.ts keeps on this phone. Books opened once stay cached (evicted oldest
// first above the limit); books downloaded to this phone are never evicted; "Clear cache" removes everything that is not pinned.
import { ScrollView, Text, View } from "react-native";
import { useRouter } from "expo-router";
import { Group, ListItem, PillButton, Screen, TopBar, confirm, styles, toast } from "@/components/ui";
import { cacheSupported, clearCache, useCacheStats } from "@/lib/bookCache";
import { size } from "@/lib/format";

export default function Storage() {
  const router = useRouter();
  const st = useCacheStats();
  const cachedBytes = st.cached.bytes + st.pages.bytes;
  const clear = () =>
    confirm("清除缓存", `会删除 ${st.cached.count} 本缓存的书和漫画页面（${size(cachedBytes)}）。下载到本机的书保留，下次打开缓存的书会重新下载。`, "清除", () => {
      clearCache();
      toast("已清除缓存");
    }, true);
  return (
    <Screen>
      <TopBar title="存储与缓存" />
      <ScrollView contentContainerStyle={{ paddingHorizontal: 18, paddingBottom: 40 }}>
        {cacheSupported ? (
          <>
            <Group title="这台手机上的书">
              <ListItem icon="arrow-down-circle-outline" title="下载到本机" detail={st.pinned.count ? `${st.pinned.count} 本 · ${size(st.pinned.bytes)}` : "无"} onPress={() => router.push("/offline")} />
              <ListItem icon="albums-outline" title="缓存的书" detail={st.cached.count ? `${st.cached.count} 本 · ${size(st.cached.bytes)}` : "无"} />
              <ListItem icon="images-outline" title="漫画页面缓存" detail={st.pages.count ? `${st.pages.count} 章 · ${size(st.pages.bytes)}` : "无"} />
              <ListItem icon="sync-outline" title="待同步的进度" detail={st.pending ? `${st.pending} 本` : "无"} last />
            </Group>
            <Text style={[styles.faint, { marginTop: 6, marginLeft: 6, lineHeight: 18 }]}>
              打开过的书会留在手机上，再次打开不需要网络。缓存超过 {size(st.limit)} 时自动清理最久没读的书；下载到本机的书不会被清理。
            </Text>
            <View style={{ marginTop: 18 }}>
              <PillButton variant="soft" icon="trash-outline" label={`清除缓存（${size(cachedBytes)}）`} disabled={!cachedBytes} onPress={clear} />
            </View>
          </>
        ) : (
          <Text style={[styles.body, { marginTop: 16 }]}>网页版直接从服务器读书，不在本机缓存。</Text>
        )}
      </ScrollView>
    </Screen>
  );
}
