// One library with status / sort filters and grid/list layout. An ebook library lists its books; a comic library
// lists works (GET /api/works): each comic once as its series, its chapters only inside the series page.
import { useState } from "react";
import { Text, View } from "react-native";
import { useLocalSearchParams } from "expo-router";
import { BookList, WorkList } from "@/components/BookList";
import { Line } from "@/components/Skeletons";
import { Chip, ChipRow, ErrorState, IconButton, Screen, TopBar, styles, toast, toastError } from "@/components/ui";
import { api, type BookQuery } from "@/lib/api";
import { useQuery, usePaged } from "@/lib/query";
import { setSettings, useSettings } from "@/lib/settings";
import { workKey } from "@/components/BookCards";

type Status = NonNullable<BookQuery["status"]> | "all";
type Sort = NonNullable<BookQuery["sort"]>;
type WorkSort = "added" | "updated" | "title" | "recent";
const STATUS: { value: Status; label: string }[] = [{ value: "all", label: "全部" }, { value: "unread", label: "未读" }, { value: "reading", label: "在读" }, { value: "finished", label: "已读" }];
const SORT: { value: Sort; label: string }[] = [{ value: "added", label: "最近添加" }, { value: "recent", label: "最近阅读" }, { value: "title", label: "书名" }, { value: "series", label: "系列" }, { value: "updated", label: "最近更新" }];
const WORK_SORT: { value: WorkSort; label: string }[] = [{ value: "updated", label: "最近更新" }, { value: "added", label: "最近添加" }, { value: "recent", label: "最近阅读" }, { value: "title", label: "名称" }];

export default function LibraryPage() {
  const id = Number(useLocalSearchParams<{ id: string }>().id);
  const lib = useQuery(`library:${id}`, () => api.library(id));
  const admin = useSettings((s) => s.userRole === "admin");
  const layout = useSettings((s) => s.layout);
  const [status, setStatus] = useState<Status>("all");
  const [sort, setSort] = useState<Sort>("added");
  const [workSort, setWorkSort] = useState<WorkSort>("updated");
  const kind = lib.data?.kind;
  const comic = kind === "comic";
  const st = status === "all" ? undefined : status;
  const books = usePaged(kind === "ebook" ? `books:lib:${id}:${status}:${sort}` : null, (offset, limit) => api.books({ library: id, status: st, sort, offset, limit }));
  const works = usePaged(comic ? `works:lib:${id}:${status}:${workSort}` : null, (offset, limit) =>
    api.works({ library: id, status: st, sort: workSort, order: workSort === "title" ? "asc" : "desc", offset, limit }), 60, workKey);

  const scan = async () => {
    try {
      await api.scanLibrary(id);
      toast("已开始扫描", lib.data?.name, undefined);
    } catch (e) {
      toastError("未能开始扫描", e);
    }
  };

  const header = (
    <View style={{ paddingBottom: 12, gap: 10 }}>
      {lib.data ? (
        <Text style={[styles.faint, { paddingHorizontal: 18 }]}>
          {lib.data.state === "scanning" ? "正在扫描…" : lib.data.stateMessage ?? (comic ? `${lib.data.seriesCount} 部` : `${lib.data.bookCount} 本`)}
        </Text>
      ) : <Line size={13} lineHeight={17} width={90} style={{ marginHorizontal: 18 }} />}
      <ChipRow>{STATUS.map((s) => <Chip key={s.value} label={s.label} active={status === s.value} onPress={() => setStatus(s.value)} />)}</ChipRow>
      {comic ? (
        <ChipRow>{WORK_SORT.map((s) => <Chip key={s.value} icon={workSort === s.value ? "swap-vertical" : undefined} label={s.label} active={workSort === s.value} onPress={() => setWorkSort(s.value)} />)}</ChipRow>
      ) : (
        <ChipRow>{SORT.map((s) => <Chip key={s.value} icon={sort === s.value ? "swap-vertical" : undefined} label={s.label} active={sort === s.value} onPress={() => setSort(s.value)} />)}</ChipRow>
      )}
    </View>
  );

  const empty = status === "all" ? (comic ? "这个书库里还没有漫画" : "这个书库里还没有书") : comic ? "没有符合条件的漫画" : "没有符合条件的书";
  return (
    <Screen>
      <TopBar
        title={lib.data?.name ?? ""}
        right={
          <>
            <IconButton name={layout === "grid" ? "list" : "grid-outline"} label={layout === "grid" ? "列表显示" : "网格显示"} onPress={() => setSettings({ layout: layout === "grid" ? "list" : "grid" })} />
            {admin ? <IconButton name="refresh" label="扫描书库" onPress={() => void scan()} /> : null}
          </>
        }
      />
      {lib.error && !lib.data ? <ErrorState back code={lib.errorCode} text={lib.error} onRetry={() => void lib.refresh()} /> : comic ? <WorkList q={works} header={header} empty={empty} emptyIcon="albums-outline" /> : <BookList q={books} header={header} empty={empty} />}
    </Screen>
  );
}
