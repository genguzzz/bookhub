// 书库: the list of libraries (mobile tab) and one library's books or series, with filters, sort and paging.
import { Link, useNavigate, useParams, useSearchParams } from "react-router";
import type { BookQuery, Library } from "@shared/api-types";
import { api } from "@/api";
import { isAdmin, useMe } from "@/lib/auth";
import { ago } from "@/lib/format";
import { useLoad, useLocalState, usePaged, useReloadOn, useSentinel } from "@/lib/hooks";
import { BookCard, BookRow, SeriesCard } from "@/ui/covers";
import { Icon } from "@/ui/icons";
import { Button, Empty, ErrorState, GridSkeleton, IconButton, ListSkeleton, MenuButton, Segmented } from "@/ui/kit";
import { toast } from "@/ui/toast";

export function Libraries() {
  const me = useMe();
  const libs = useLoad(() => api.libraries(), []);
  useReloadOn(libs.reload, (ev) => ev.type === "library.changed" || ev.type === "library.scan");
  return (
    <>
      <div className="ph">
        <h1>书库</h1>
        <div className="actions">
          <Link className="btn ghost" to="/collections">
            <Icon name="collection" size="sm" />
            书单
          </Link>
          {isAdmin(me) ? (
            <Link className="btn" to="/settings/libraries">
              管理书库
            </Link>
          ) : null}
        </div>
      </div>
      {libs.error ? <ErrorState error={libs.error} retry={libs.reload} /> : null}
      {!libs.data ? <ListSkeleton n={3} /> : null}
      {libs.data && !libs.data.length ? <Empty icon="library" title="还没有书库" body="在设置里添加一个文件夹作为书库。" /> : null}
      <div className="list card" style={{ padding: 6, display: libs.data?.length ? undefined : "none" }}>
        {libs.data?.map((l) => (
          <Link key={l.id} to={`/library/${l.id}`} className="lrow">
            <span className="ibtn" style={{ background: "var(--primary-soft)", color: "var(--primary)" }}>
              <Icon name={l.kind === "comic" ? "comic" : "books"} />
            </span>
            <div className="grow">
              <div className="t">{l.name}</div>
              <div className="s">{libraryLine(l)}</div>
            </div>
            <Icon name="chevron" />
          </Link>
        ))}
      </div>
    </>
  );
}

function libraryLine(l: Library) {
  const parts = [`${l.bookCount} 本`];
  if (l.seriesCount) parts.push(`${l.seriesCount} 个系列`);
  if (l.state === "scanning") parts.push("正在扫描…");
  else if (l.stateMessage) parts.push(l.stateMessage);
  else if (l.scannedAt) parts.push(`${ago(l.scannedAt)}扫描`);
  return parts.join(" · ");
}

type View = "books" | "series";
const SORTS: [NonNullable<BookQuery["sort"]>, string][] = [
  ["added", "最近添加"],
  ["recent", "最近阅读"],
  ["title", "书名"],
  ["series", "系列"],
  ["updated", "最近更新"],
];

export function LibraryPage() {
  const nav = useNavigate();
  const { id } = useParams();
  const libId = Number(id);
  const me = useMe();
  const [params, setParams] = useSearchParams();
  const view = (params.get("view") as View) || "books";
  const sort = (params.get("sort") as BookQuery["sort"]) || "added";
  const status = (params.get("status") as BookQuery["status"]) || undefined;
  const format = params.get("format") || undefined;
  const [layout, setLayout] = useLocalState<"grid" | "list">("libraryLayout", "grid");
  const lib = useLoad(() => api.library(libId), [libId]);
  const fmts = useLoad(() => api.formats(), []);
  const set = (k: string, v: string | undefined) => {
    const p = new URLSearchParams(params);
    if (v) p.set(k, v);
    else p.delete(k);
    setParams(p, { replace: true });
  };
  const books = usePaged((offset, limit) => (view === "books" ? api.books({ library: libId, sort, status, format, offset, limit }) : Promise.resolve({ items: [], total: 0 })), [libId, view, sort, status, format]);
  const series = usePaged((offset, limit) => (view === "series" ? api.seriesList({ library: libId, sort: sort === "title" ? "name" : sort === "updated" ? "updated" : "added", offset, limit }) : Promise.resolve({ items: [], total: 0 })), [libId, view, sort]);
  useReloadOn(
    () => {
      lib.reload();
      if (view === "books") books.reload();
      else series.reload();
    },
    (ev) => (ev.type === "library.changed" || ev.type === "library.scan") && ev.libraryId === libId,
  );
  const sentinel = useSentinel(view === "books" ? books.more : series.more);
  const l = lib.data;
  const list = view === "books" ? books : series;

  const scan = async (full: boolean) => {
    await api.scanLibrary(libId, full);
    toast(full ? "已开始完整扫描" : "已开始扫描", "可以在任务里看进度");
  };

  return (
    <>
      <div className="ph">
        <h1>
          {l?.name ?? <span className="skeleton" style={{ width: 160, height: 28, display: "inline-block" }} />}
          {l?.state === "scanning" ? <span className="chip warn"><span className="spin" style={{ width: 12, height: 12 }} />正在扫描</span> : null}
        </h1>
        <div className="actions">
          {isAdmin(me) ? (
            <>
              <Button icon="scan" onClick={() => scan(false)} errorTitle="未能开始扫描" disabled={l?.state === "scanning"}>
                扫描
              </Button>
              <MenuButton
                items={[
                  { label: "完整重新扫描", icon: "refresh", onClick: () => scan(true) },
                  { label: "书库设置", icon: "settings", onClick: () => nav("/settings/libraries") },
                ]}
              />
            </>
          ) : null}
        </div>
        {l ? <div className="sub">{libraryLine(l)}</div> : null}
      </div>
      {l?.state === "watch_error" || l?.state === "missing_root" ? (
        <div className="notice" style={{ marginBottom: 16 }}>
          <Icon name="alert" />
          {l.stateMessage ?? (l.state === "missing_root" ? "书库文件夹不存在" : "未能监听书库文件夹")}
        </div>
      ) : null}
      <div className="toolbar">
        <Segmented<View> value={view} options={[["books", "书籍"], ["series", "系列"]]} onChange={(v) => set("view", v === "books" ? undefined : v)} />
        <select className="select" style={{ width: "auto" }} value={sort} onChange={(e) => set("sort", e.target.value === "added" ? undefined : e.target.value)} aria-label="排序">
          {SORTS.filter(([k]) => view === "books" || ["added", "title", "updated"].includes(k)).map(([k, label]) => (
            <option key={k} value={k}>
              {label}
            </option>
          ))}
        </select>
        {view === "books" ? (
          <>
            <Segmented<string>
              value={status ?? "all"}
              options={[["all", "全部"], ["unread", "未读"], ["reading", "在读"], ["finished", "已读"]]}
              onChange={(v) => set("status", v === "all" ? undefined : v)}
            />
            <select className="select" style={{ width: "auto" }} value={format ?? ""} onChange={(e) => set("format", e.target.value || undefined)} aria-label="格式">
              <option value="">全部格式</option>
              {/* every registered format (a library takes any book file); the library's own kind first */}
              {[...(fmts.data ?? [])].filter((f) => f.id !== "folder" || l?.kind === "comic").sort((a, b) => Number(b.kind === l?.kind) - Number(a.kind === l?.kind)).map((f) => (
                <option key={f.id} value={f.id}>
                  {f.label}
                </option>
              ))}
            </select>
          </>
        ) : null}
        <span className="spacer" />
        <span className="small muted">{list.items ? `共 ${list.total} ${view === "books" ? "本" : "个系列"}` : ""}</span>
        <IconButton name="grid" label="网格" on={layout === "grid"} onClick={() => setLayout("grid")} />
        <IconButton name="list" label="列表" on={layout === "list"} onClick={() => setLayout("list")} />
      </div>
      {list.error ? <ErrorState error={list.error} retry={list.reload} /> : null}
      {!list.items && !list.error ? layout === "grid" ? <GridSkeleton /> : <ListSkeleton /> : null}
      {list.items && !list.items.length ? (
        <Empty icon={l?.kind === "comic" ? "comic" : "books"} title={status || format ? "没有符合条件的书" : "这个书库还是空的"} body={status || format ? "换个筛选条件试试。" : "把文件放进书库文件夹，或者去「找书」下载。"} />
      ) : null}
      {view === "books" && books.items ? (
        layout === "grid" ? (
          <div className="bgrid">
            {books.items.map((b, i) => (
              <BookCard key={b.id} b={b} i={i} showSeries={sort === "series"} />
            ))}
          </div>
        ) : (
          <div className="list card" style={{ padding: 6 }}>
            {books.items.map((b) => (
              <BookRow key={b.id} b={b} />
            ))}
          </div>
        )
      ) : null}
      {view === "series" && series.items ? (
        <div className="bgrid">
          {series.items.map((s, i) => (
            <SeriesCard key={s.id} s={s} i={i} />
          ))}
        </div>
      ) : null}
      <div ref={sentinel} style={{ height: 1 }} />
      {list.busy && list.items ? <div className="empty small"><span className="spin" /></div> : null}
    </>
  );
}
