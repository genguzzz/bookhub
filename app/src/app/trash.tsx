// 回收站: books moved out of the library; restore, or (admin) delete for good.
import { FlatList, View } from "react-native";
import { BookRow } from "@/components/BookCards";
import { EmptyState, ErrorBox, IconButton, MoreFooter, PillButton, Pull, Screen, Skeleton, TopBar, confirm, toast, toastError } from "@/components/ui";
import { api } from "@/lib/api";
import { invalidate, usePaged } from "@/lib/query";
import { useSettings } from "@/lib/settings";
import { colors } from "@/lib/theme";

export default function Trash() {
  const admin = useSettings((s) => s.userRole === "admin");
  const q = usePaged("trash", (offset, limit) => api.trash({ offset, limit }));
  const restore = async (id: number, title: string) => {
    try {
      await api.restore(id);
      invalidate("trash");
      invalidate("home");
      invalidate("books");
      toast("已恢复", title);
    } catch (e) {
      toastError("未能恢复", e);
    }
  };
  const purge = () =>
    confirm("清空回收站", "回收站里的书会从书库删除，你移进来的书连同文件一起删除，不能撤销。", "清空", async () => {
      try {
        await api.purgeTrash();
        invalidate("trash");
        toast("已清空回收站");
      } catch (e) {
        toastError("未能清空", e);
      }
    }, true);
  return (
    <Screen>
      <TopBar title="回收站" right={admin && q.items.length ? <IconButton name="trash-outline" color={colors.danger} label="清空回收站" onPress={purge} /> : null} />
      <FlatList
        data={q.items}
        keyExtractor={(b) => String(b.id)}
        contentContainerStyle={{ paddingHorizontal: 18, paddingBottom: 40 }}
        refreshControl={<Pull onRefresh={() => q.refresh()} />}
        onEndReached={() => void q.more()}
        ListHeaderComponent={
          <>
            {q.error && !q.hasData ? <ErrorBox style={{ margin: 0 }} text={q.error} onRetry={() => void q.refresh()} /> : null}
            {!q.hasData && !q.error ? <View style={{ gap: 10 }}>{[0, 1, 2].map((i) => <Skeleton key={i} width="100%" height={70} />)}</View> : null}
          </>
        }
        ListEmptyComponent={q.hasData ? <EmptyState icon="trash-outline" text="回收站是空的" /> : undefined}
        ListFooterComponent={<MoreFooter show={q.hasMore || !!q.moreError} error={q.moreError} onRetry={q.retryMore} />}
        renderItem={({ item }) => <BookRow book={item} right={<PillButton small variant="soft" label="恢复" onPress={() => void restore(item.id, item.title)} />} />}
      />
    </Screen>
  );
}
