// Libraries: the list of libraries (mobile tab) and one library's books or series, with filters, sort and paging. A comic
// library lists works (GET /api/works: a series once, never its chapters); an ebook library has Books / Series views.
import { Link, useNavigate, useParams, useSearchParams } from "react-router";
import type { BookQuery, Library } from "@shared/api-types";
import { api } from "@/api";
import { isAdmin, useMe } from "@/lib/auth";
import { ago } from "@/lib/format";
import { useLoad, useLocalState, usePaged, useReloadOn, useSentinel } from "@/lib/hooks";
import { BookCard, BookRow, SeriesCard, WorkCard, WorkRow, workKey } from "@/ui/covers";
import { Icon } from "@/ui/icons";
import { Button, Empty, ErrorState, IconButton, MenuButton, Segmented } from "@/ui/kit";
import { BookGridSkeleton, RowsSkeleton, Text } from "@/ui/skeleton";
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
      {!libs.data && !libs.error ? <RowsSkeleton n={3} lead="icon" meta={false} /> : null}
      {libs.data && !libs.data.length ? <Empty icon="library" title="还没有书库" body="在设置里添加一个文件夹作为书库。" /> : null}
      <div className={`list card${libs.fresh ? " enter-fade" : ""}`} style={{ padding: 6, display: libs.data?.length ? undefined : "none" }}>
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

type View = "books" | "series" | "works";
const SORTS: [NonNullable<BookQuery["sort"]>, string][] = [
  ["added", "最近添加"],
  ["recent", "最近阅读"],
  ["title", "书名"],
  ["series", "系列"],
  ["updated", "最近更新"],
];

const WORK_SORTS = new Set(["added", "recent", "title", "updated"]);

export function LibraryPage() {
  const nav = useNavigate();
  const { id } = useParams();
  const libId = Number(id);
  const me = useMe();
  const [params, setParams] = useSearchParams();
  const lib = useLoad(() => api.library(libId), [libId]);
  const l = lib.data;
  // a comic library shows works only; until the library is known nothing is asked for
  const comic = l ? l.kind === "comic" : null;
  const view: View | null = comic === null ? null : comic ? "works" : (params.get("view") as View) === "series" ? "series" : "books";
  const sortParam = (params.get("sort") as BookQuery["sort"]) || "added";
  const sort = view === "works" && !WORK_SORTS.has(sortParam!) ? "added" : sortParam;
  const status = (params.get("status") as BookQuery["status"]) || undefined;
  const format = params.get("format") || undefined;
  const [layout, setLayout] = useLocalState<"grid" | "list">("libraryLayout", "grid");
  const fmts = useLoad(() => api.formats(), []);
  const set = (k: string, v: string | undefined) => {
    const p = new URLSearchParams(params);
    if (v) p.set(k, v);
    else p.delete(k);
    setParams(p, { replace: true });
  };
  const none = () => Promise.resolve({ items: [], total: 0 });
  const books = usePaged((offset, limit) => (view === "books" ? api.books({ library: libId, sort, status, format, offset, limit }) : none()), [libId, view, sort, status, format]);
  const series = usePaged((offset, limit) => (view === "series" ? api.seriesList({ library: libId, sort: sort === "title" ? "name" : sort === "updated" ? "updated" : "added", offset, limit }) : none()), [libId, view, sort]);
  const works = usePaged((offset, limit) => (view === "works" ? api.works({ library: libId, sort: sort as "added" | "updated" | "title" | "recent", status, format, offset, limit }) : none()), [libId, view, sort, status, format]);
  const list = view === "works" ? works : view === "series" ? series : books;
  useReloadOn(
    () => {
      lib.reload();
      list.reload();
    },
    (ev) => (ev.type === "library.changed" || ev.type === "library.scan") && ev.libraryId === libId,
  );
  const sentinel = useSentinel(list.more);
  const ready = view !== null && !!list.items;

  const scan = async (full: boolean) => {
    await api.scanLibrary(libId, full);
    toast(full ? "已开始完整扫描" : "已开始扫描", "可以在任务里看进度");
  };

  return (
    <>
      <div className="ph">
        <h1>
          {l?.name ?? <Text w={160} />}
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
        <div className="sub">{l ? libraryLine(l) : <Text w={180} />}</div>
      </div>
      {l?.state === "watch_error" || l?.state === "missing_root" ? (
        <div className="notice" style={{ marginBottom: 16 }}>
          <Icon name="alert" />
          {l.stateMessage ?? (l.state === "missing_root" ? "书库文件夹不存在" : "未能监听书库文件夹")}
        </div>
      ) : null}
      <div className="toolbar">
        {comic === false ? (
          <Segmented<View> value={view!} options={[["books", "书籍"], ["series", "系列"]]} onChange={(v) => set("view", v === "books" ? undefined : v)} />
        ) : null}
        <select className="select" style={{ width: "auto" }} value={sort} onChange={(e) => set("sort", e.target.value === "added" ? undefined : e.target.value)} aria-label="排序">
          {SORTS.filter(([k]) => (view === "series" ? ["added", "title", "updated"].includes(k) : view === "works" ? WORK_SORTS.has(k) : true)).map(([k, label]) => (
            <option key={k} value={k}>
              {label}
            </option>
          ))}
        </select>
        {view !== "series" ? (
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
        <span className="small muted">{ready ? `共 ${list.total} ${view === "books" ? "本" : view === "works" ? "部" : "个系列"}` : ""}</span>
        {view !== "series" ? (
          <>
            <IconButton name="grid" label="网格" on={layout === "grid"} onClick={() => setLayout("grid")} />
            <IconButton name="list" label="列表" on={layout === "list"} onClick={() => setLayout("list")} />
          </>
        ) : null}
      </div>
      {lib.error ? <ErrorState error={lib.error} retry={lib.reload} /> : null}
      {list.error ? <ErrorState error={list.error} retry={list.reload} /> : null}
      {!ready && !list.error && !lib.error ? (layout === "grid" || view === "series" ? <BookGridSkeleton /> : <RowsSkeleton />) : null}
      {ready && !list.items!.length ? (
        <Empty icon={l?.kind === "comic" ? "comic" : "books"} title={status || format ? "没有符合条件的书" : "这个书库还是空的"} body={status || format ? "换个筛选条件试试。" : "把文件放进书库文件夹，或者去「找书」下载。"} />
      ) : null}
      {view === "works" && works.items ? (
        layout === "grid" ? (
          <div className={`bgrid${works.fresh ? " enter" : ""}`}>
            {works.items.map((it, i) => (
              <WorkCard key={workKey(it)} it={it} i={i} />
            ))}
          </div>
        ) : (
          <div className={`list card${works.fresh ? " enter-fade" : ""}`} style={{ padding: 6 }}>
            {works.items.map((it) => (
              <WorkRow key={workKey(it)} it={it} />
            ))}
          </div>
        )
      ) : null}
      {view === "books" && books.items ? (
        layout === "grid" ? (
          <div className={`bgrid${books.fresh ? " enter" : ""}`}>
            {books.items.map((b, i) => (
              <BookCard key={b.id} b={b} i={i} showSeries={sort === "series"} />
            ))}
          </div>
        ) : (
          <div className={`list card${books.fresh ? " enter-fade" : ""}`} style={{ padding: 6 }}>
            {books.items.map((b) => (
              <BookRow key={b.id} b={b} />
            ))}
          </div>
        )
      ) : null}
      {view === "series" && series.items ? (
        <div className={`bgrid${series.fresh ? " enter" : ""}`}>
          {series.items.map((s, i) => (
            <SeriesCard key={s.id} s={s} i={i} />
          ))}
        </div>
      ) : null}
      <div ref={sentinel} style={{ height: 1 }} />
      {list.appending ? <div className="empty small"><span className="spin" /></div> : null}
    </>
  );
}
