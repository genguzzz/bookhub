// "Find books": pick a source, search or browse it; the item page downloads a variant (ebook) or chapters (comic) into the
// library through the one pipeline (download → verify → import → metadata → index), with live progress from SSE.
import { Fragment, useMemo, useState } from "react";
import { Link, useNavigate, useParams, useSearchParams } from "react-router";
import type { Chapter, InStore, Kind, SourceDetail, SourceInfo, SourceItem, Task } from "@shared/api-types";
import { discoverOrder } from "@shared/api-client";
import { api } from "@/api";
import { isAdmin, useMe } from "@/lib/auth";
import { bytes, date } from "@/lib/format";
import { useLoad, useReloadOn, useBack } from "@/lib/hooks";
import { lastChapter } from "@/lib/readMarks";
import { Icon } from "@/ui/icons";
import { Button, Empty, ErrorState, Modal, Segmented, Toggle } from "@/ui/kit";
import { ChipsSkeleton, HeroSkeleton, SourceGridSkeleton, TabsSkeleton } from "@/ui/skeleton";
import { toast } from "@/ui/toast";
import { AutoMore, SourceChip, SourceCover, SourceError, SourceItemCard, SourceResults, TaskProgress, useSourceSearch, useTask } from "@/sources/parts";
import { FindSection } from "@/sources/find";
import { AddToLibraryButton, addToLibrary, useMembership } from "@/sources/library";

export function Discover() {
  const me = useMe();
  const [params, setParams] = useSearchParams();
  const kind = (params.get("kind") as Kind) || "ebook";
  const sources = useLoad(() => api.sources(), []);
  useReloadOn(sources.reload, (ev) => ev.type === "source.status");
  const list = discoverOrder((sources.data ?? []).filter((s) => s.kind === kind));
  const current = list.find((s) => s.id === params.get("source")) ?? list.find((s) => s.enabled) ?? list[0];
  const chip = (s: SourceInfo) => (
    <button key={s.id} className={`chip${current?.id === s.id ? " on" : ""}`} style={{ height: 34, padding: "0 14px", fontSize: 14 }} onClick={() => set({ source: s.id })} disabled={!s.enabled}>
      {s.name}
      {s.status.state !== "ok" && current?.id !== s.id ? <span className={`status-dot ${s.status.state === "error" ? "err" : "warn"}`} style={{ width: 7, height: 7 }} /> : null}
    </button>
  );
  const indexes = list.filter((s) => s.caps.index);
  const downloads = list.filter((s) => !s.caps.index);
  const [q, setQ] = useState(params.get("q") ?? "");
  const query = params.get("q") ?? "";
  const set = (patch: Record<string, string | null>) => {
    const p = new URLSearchParams(params);
    for (const [k, v] of Object.entries(patch)) {
      if (v) p.set(k, v);
      else p.delete(k);
    }
    setParams(p, { replace: true });
  };
  return (
    <>
      <div className="ph">
        <h1>找书</h1>
        <div className="actions">
          {isAdmin(me) ? (
            <Link className="btn" to="/settings/sources">
              <Icon name="settings" size="sm" />
              管理来源
            </Link>
          ) : null}
        </div>
      </div>
      <div className="toolbar">
        <Segmented<Kind> value={kind} options={[["ebook", "电子书"], ["comic", "漫画"]]} onChange={(k) => set({ kind: k === "ebook" ? null : k, source: null })} />
        <form
          className="gsearch"
          style={{ maxWidth: 460 }}
          onSubmit={(e) => {
            e.preventDefault();
            set({ q: q.trim() || null });
          }}
        >
          <Icon name="search" size="sm" />
          <input value={q} onChange={(e) => setQ(e.target.value)} placeholder={current ? `在「${current.name}」里搜索` : "搜索"} enterKeyHint="search" />
        </form>
      </div>
      {sources.error ? <ErrorState error={sources.error} retry={sources.reload} /> : null}
      {!sources.data && !sources.error ? (
        <>
          <ChipsSkeleton n={4} big />
          <TabsSkeleton />
          <SourceGridSkeleton />
        </>
      ) : null}
      {sources.data && !list.length ? <Empty icon="discover" title={`还没有${kind === "comic" ? "漫画" : "电子书"}来源`} body="在 设置 → 来源 里启用或安装来源。" /> : null}
      {list.length ? (
        <div className="chips" style={{ marginBottom: 18, gap: "10px 18px" }}>
          {indexes.length ? (
            <div className="src-group">
              <span className="lbl">榜单</span>
              {indexes.map(chip)}
            </div>
          ) : null}
          {downloads.length ? (
            <div className="src-group">
              {indexes.length ? <span className="lbl">下载</span> : null}
              {downloads.map(chip)}
            </div>
          ) : null}
        </div>
      ) : null}
      {current ? <SourceView s={current} q={query} /> : null}
    </>
  );
}

function SourceView({ s, q }: { s: SourceInfo; q: string }) {
  const search = useSourceSearch(s.id, q, {}, s.enabled);
  return (
    <>
      {s.status.state !== "ok" ? (
        <div className="notice" style={{ marginBottom: 16 }}>
          <SourceChip s={s} />
          <span className="grow" style={{ flex: 1 }}>{s.status.message ?? "这个来源现在不能用"}</span>
          <Link className="btn sm" to={`/settings/sources?source=${encodeURIComponent(s.id)}`}>
            打开设置
          </Link>
        </div>
      ) : null}
      {q ? <SourceResults sourceId={s.id} s={search} /> : s.caps.explore ? <Explore key={s.id} s={s} /> : <Empty icon="search" title={`在「${s.name}」里找书`} body="输入书名、作者或 ISBN 搜索。" />}
    </>
  );
}

function Explore({ s }: { s: SourceInfo }) {
  const sections = useLoad(() => api.sourceSections(s.id), [s.id]);
  const [sec, setSec] = useState<string | null>(null);
  const cur = sec ?? sections.data?.sections[0]?.id ?? null;
  const page = useLoad(() => (cur ? api.sourceExplore(s.id, cur) : Promise.resolve(null)), [s.id, cur]);
  const [more, setMore] = useState<{ key: string; items: SourceItem[]; page: number; hasMore: boolean; busy: boolean; failed: boolean }>({ key: "", items: [], page: 1, hasMore: false, busy: false, failed: false });
  const key = `${s.id}|${cur}`;
  const extra = more.key === key ? more : null;
  const hasMore = extra ? extra.hasMore : !!page.data?.hasMore;
  const loadMore = async () => {
    if (!cur || extra?.busy) return;
    const next = (extra?.page ?? 1) + 1;
    setMore({ key, items: extra?.items ?? [], page: next - 1, hasMore: true, busy: true, failed: false });
    try {
      const p = await api.sourceExplore(s.id, cur, next);
      setMore({ key, items: [...(extra?.items ?? []), ...p.items], page: next, hasMore: p.hasMore, busy: false, failed: false });
    } catch (e) {
      console.warn("[web] explore page failed", s.id, cur, next, e);
      setMore({ key, items: extra?.items ?? [], page: next - 1, hasMore: true, busy: false, failed: true });
    }
  };
  if (sections.error) return <SourceError error={sections.error} sourceId={s.id} retry={sections.reload} />;
  return (
    <>
      {!sections.data ? <TabsSkeleton /> : null}
      <div className="tabs" style={sections.data ? undefined : { display: "none" }}>
        {sections.data?.sections.map((x) => (
          <button key={x.id} className={cur === x.id ? "on" : ""} onClick={() => setSec(x.id)}>
            {x.title}
          </button>
        ))}
      </div>
      {page.error ? <SourceError error={page.error} sourceId={s.id} retry={page.reload} /> : null}
      {!page.data && !page.error ? <SourceGridSkeleton /> : null}
      <div className={`sgrid${page.fresh ? " enter" : ""}`}>
        {[...(page.data?.items ?? []), ...(extra?.items ?? [])].map((it, i) => (
          <SourceItemCard key={`${it.id}-${i}`} item={it} i={i} />
        ))}
      </div>
      {page.data ? <AutoMore hasMore={hasMore} busy={!!extra?.busy} failed={!!extra?.failed} load={() => void loadMore()} /> : null}
    </>
  );
}

// ---------- item ----------
// Same interaction as the app (docs/DESIGN.md §7 "Source item page"): comics read first — "Start reading" / "Continue reading" and a
// click on a chapter reads it; Download opens a dialog (all not yet downloaded / pick chapters, the library, import directly). Ebooks list their
// versions to download.
const readHref = (d: SourceDetail, c: Chapter) =>
  c.downloaded
    ? `/books/${c.downloaded.bookId}`
    : `/read-online/${encodeURIComponent(d.sourceId)}/${encodeURIComponent(d.id)}/${encodeURIComponent(c.id)}?title=${encodeURIComponent(`${d.title} ${c.title}`)}`;

export function SourceItemPage() {
  const { sourceId = "", itemId = "" } = useParams();
  const back = useBack("/discover");
  const item = useLoad(() => api.sourceItem(sourceId, itemId), [sourceId, itemId]);
  const source = useLoad(() => api.source(sourceId), [sourceId]);
  useReloadOn(item.reload, (ev) => ev.type === "library.changed" && ev.change === "added");
  const [dlg, setDlg] = useState(false);
  const [selecting, setSelecting] = useState(false);
  const [target, setTarget] = useState<{ libraryId: number | undefined; auto: boolean }>({ libraryId: undefined, auto: true });
  const d = item.data;
  const canRead = !!source.data?.caps.pages;
  const lastId = lastChapter(sourceId, itemId);
  const last = d?.chapters.find((c) => c.id === lastId);
  const next = last ?? d?.chapters[0];
  const status = d?.extra.find((x) => x.label === "状态")?.value;
  const index = !!source.data?.caps.index;
  // Find sources for index items: the download sources' results, library match and author links (one request)
  const [findQ, setFindQ] = useState<string | undefined>(undefined);
  const find = useLoad(() => (index ? api.sourceItemFind(sourceId, itemId, findQ) : Promise.resolve(null)), [sourceId, itemId, index, findQ]);
  const m = useMembership(sourceId, itemId, d?.inLibrary ?? find.data?.inLibrary ?? null, d?.inStore ?? find.data?.inStore ?? null);
  const inLibrary = m.inLibrary;
  // on the server: an ebook's editions join my library instead of downloading; a comic joins as a series (top action)
  const inStore = d && !index ? m.inStore : null;
  return (
    <>
      <button className="back" onClick={() => back()}>
        <Icon name="back" size="sm" />
        返回
      </button>
      {item.error ? <div style={{ marginTop: 12 }}><SourceError error={item.error} sourceId={sourceId} retry={item.reload} /></div> : null}
      {!d && !item.error ? <HeroSkeleton back={false} actions={2} /> : null}
      {d ? (
        <div className={item.fresh ? "enter-fade" : undefined}>
          {d.coverUrl ? <div className="hero-bg" style={{ backgroundImage: `url("${d.coverUrl.startsWith("/") ? api.url(d.coverUrl) : d.coverUrl}")`, backgroundSize: "cover", backgroundPosition: "center" }} /> : null}
          <div className="hero" style={{ marginTop: 12 }}>
            <SourceCover item={d} w={320} />
            <div style={{ minWidth: 0 }}>
              <h1>{d.title}</h1>
              {inLibrary || inStore ? (
                <div className="chips" style={{ marginTop: 8 }}>
                  {inLibrary ? <span className="chip ok">已在书库</span> : <span className="chip store">服务器已有</span>}
                </div>
              ) : null}
              <div className="people">
                {index && find.data ? find.data.authors.map((a) => (a.personId ? <Link key={a.name} to={`/persons/${a.personId}`}>{a.name}</Link> : <span key={a.name}>{a.name}</span>)) : d.authors.join("、")}
              </div>
              {d.rating ? (
                <div className="rating-line">
                  <b>{d.rating.text}</b>
                  {d.rating.count ? <span className="muted"> · {d.rating.count} 人评价</span> : null}
                  {d.rank ? <span className="muted"> · 第 {d.rank} 名</span> : null}
                </div>
              ) : null}
              <div className="small muted" style={{ marginTop: 6 }}>
                {[status, d.year, d.publisher, d.language?.toUpperCase(), source.data?.name ?? sourceId].filter(Boolean).join(" · ")}
              </div>
              {d.torrent ? (
                <div className="small muted" style={{ marginTop: 4 }}>
                  {[`做种 ${d.torrent.seeders} · 下载 ${d.torrent.leechers}`, d.torrent.indexer, d.size ? bytes(d.size) : null].filter(Boolean).join(" · ")}
                </div>
              ) : null}
              <div className="actions">
                {!index && d.kind === "comic" && next && (canRead || next.downloaded) ? (
                  <Link className="btn primary lg" to={readHref(d, next)}>
                    <Icon name="read" size="sm" />
                    {last ? "继续阅读" : "开始阅读"} · {next.title}
                  </Link>
                ) : null}
                {inStore && d.kind === "comic" ? <AddToLibraryButton sourceId={sourceId} itemId={itemId} inStore={inStore} title={d.title} size="lg" primary={!(next && (canRead || next.downloaded))} /> : null}
                {!index && d.kind === "comic" && !inStore ? (
                  <button className="btn lg" onClick={() => setDlg(true)}>
                    <Icon name="download" size="sm" />
                    下载
                  </button>
                ) : null}
                {inLibrary?.bookId ? (
                  <Link className="btn lg" to={`/books/${inLibrary.bookId}`}>
                    <Icon name="books" size="sm" />
                    打开
                  </Link>
                ) : inLibrary?.seriesId ? (
                  <Link className="btn lg" to={`/series/${inLibrary.seriesId}`}>
                    <Icon name="comic" size="sm" />
                    打开
                  </Link>
                ) : null}
                {d.url ? (
                  <a className="btn ghost lg" href={d.url} target="_blank" rel="noreferrer">
                    <Icon name="link" size="sm" />
                    来源网页
                  </a>
                ) : null}
              </div>
              {d.description ? <p className="desc clamp" style={{ marginTop: 14 }}>{d.description}</p> : null}
              {d.tags.length ? (
                <div className="chips" style={{ marginTop: 12 }}>
                  {d.tags.slice(0, 12).map((t) => <span key={t} className="chip">{t}</span>)}
                </div>
              ) : null}
            </div>
          </div>
          {index ? (
            <>
              {d.extra.length ? (
                <section className="section">
                  <dl className="kv">
                    {d.extra.map((x) => (
                      <Fragment key={x.label}>
                        <dt>{x.label}</dt>
                        <dd>{x.value}</dd>
                      </Fragment>
                    ))}
                  </dl>
                </section>
              ) : null}
              <FindSection sourceId={sourceId} itemId={itemId} find={find} onQuery={setFindQ} />
            </>
          ) : d.kind === "ebook" ? (
            <Variants d={d} target={target} setTarget={setTarget} inStore={inStore} />
          ) : (
            <Chapters d={d} canRead={canRead} lastId={lastId} selecting={selecting} setSelecting={setSelecting} target={target} openSettings={() => setDlg(true)} />
          )}
          {dlg ? (
            <DownloadDialog d={d} selecting={selecting} target={target} setTarget={setTarget} onClose={() => setDlg(false)} onSelect={() => { setDlg(false); setSelecting(true); }} />
          ) : null}
        </div>
      ) : null}
    </>
  );
}

type Target = { libraryId: number | undefined; auto: boolean };

function DownloadDialog({ d, selecting, target, setTarget, onClose, onSelect }: { d: SourceDetail; selecting: boolean; target: Target; setTarget: (t: Target) => void; onClose: () => void; onSelect: () => void }) {
  const nav = useNavigate();
  const todo = d.chapters.filter((c) => !c.downloaded);
  const all = async () => {
    await api.download({ sourceId: d.sourceId, itemId: d.id, chapterIds: todo.map((c) => c.id), libraryId: target.libraryId, autoImport: target.auto, title: `${d.title}（${todo.length} 话）` });
    toast(`已开始下载 ${todo.length} 话`, d.title, { label: "查看任务", onClick: () => nav("/tasks") });
    onClose();
  };
  return (
    <Modal
      title={selecting ? "下载设置" : "下载到书库"}
      onClose={onClose}
      footer={
        selecting ? (
          <button className="btn primary" onClick={onClose}>完成</button>
        ) : (
          <>
            <button className="btn" onClick={onSelect}>选择章节下载</button>
            <Button kind="primary" icon="download" disabled={!todo.length} onClick={all} errorTitle="未能开始下载">
              {todo.length ? `下载全部未下载的 ${todo.length} 话` : "已全部下载"}
            </Button>
          </>
        )
      }
    >
      <DownloadOptions kind="comic" libraryId={target.libraryId} setLibraryId={(libraryId) => setTarget({ ...target, libraryId })} auto={target.auto} setAuto={(auto) => setTarget({ ...target, auto })} />
    </Modal>
  );
}

function DownloadOptions({ kind, libraryId, setLibraryId, auto, setAuto }: { kind: Kind; libraryId: number | undefined; setLibraryId: (n: number | undefined) => void; auto: boolean; setAuto: (v: boolean) => void }) {
  const libs = useLoad(() => api.libraries(), []);
  const mine = (libs.data ?? []).filter((l) => l.kind === kind);
  return (
    <div className="row" style={{ flexWrap: "wrap", gap: 14, marginBottom: 14 }}>
      <label className="row small muted">
        放入
        <select className="select" style={{ width: "auto" }} value={libraryId ?? ""} onChange={(e) => setLibraryId(e.target.value ? Number(e.target.value) : undefined)}>
          <option value="">默认书库</option>
          {mine.map((l) => (
            <option key={l.id} value={l.id}>
              {l.name}
            </option>
          ))}
        </select>
      </label>
      <label className="row small muted">
        <Toggle on={auto} onChange={setAuto} label="自动入库" />
        {auto ? "下载后自动入库" : "下载后放进待入库，确认后再入库"}
      </label>
    </div>
  );
}

function Variants({ d, target, setTarget, inStore }: { d: SourceDetail; target: Target; setTarget: (t: Target) => void; inStore: InStore | null }) {
  const nav = useNavigate();
  const { libraryId, auto } = target;
  const setLibraryId = (libraryId: number | undefined) => setTarget({ ...target, libraryId });
  const setAuto = (auto: boolean) => setTarget({ ...target, auto });
  const [started, setStarted] = useState<Record<string, Task>>({});
  const download = async (variantId: string, label: string) => {
    const t = await api.download({ sourceId: d.sourceId, itemId: d.id, variantId, libraryId, autoImport: auto, title: label ? `${d.title}（${label}）` : d.title });
    setStarted((s) => ({ ...s, [variantId]: t }));
    toast("已开始下载", d.title, { label: "查看任务", onClick: () => nav("/tasks") });
  };
  return (
    <section className="section">
      <div className="section-h">
        <h2>版本</h2>
      </div>
      {inStore ? (
        <p className="small muted" style={{ margin: "-4px 0 12px" }}>服务器上已有这本书，加入书库就能阅读，不用下载。</p>
      ) : (
        <DownloadOptions kind="ebook" libraryId={libraryId} setLibraryId={setLibraryId} auto={auto} setAuto={setAuto} />
      )}
      {!d.variants.length ? <Empty icon="download" title="这本书没有可下载的版本" /> : null}
      <div className="list card" style={{ padding: 6 }}>
        {d.variants.map((v) => (
          <VariantRow key={v.id} label={v.label || `${v.format.toUpperCase()}${v.size ? ` · ${bytes(v.size)}` : ""}`} note={v.note} task={started[v.id] ?? null} onDownload={() => download(v.id, v.format.toUpperCase())}
            onAdd={inStore ? () => addToLibrary(d.sourceId, d.id, inStore, d.title, nav) : undefined} />
        ))}
      </div>
    </section>
  );
}

function VariantRow({ label, note, task: initial, onDownload, onAdd }: { label: string; note: string | null; task: Task | null; onDownload: () => Promise<void>; onAdd?: () => Promise<void> }) {
  const task = useTask(initial);
  const nav = useNavigate();
  const done = task?.status === "done";
  return (
    <div className="lrow" style={{ alignItems: "flex-start" }}>
      <span className="ibtn" style={{ background: "var(--primary-soft)", color: "var(--primary)" }}>
        <Icon name="books" />
      </span>
      <div className="grow">
        <div className="t">{label}</div>
        {note ? <div className="s">{note}</div> : null}
        {task ? <TaskProgress task={task} /> : null}
      </div>
      {done && task?.result?.bookIds[0] ? (
        <Button kind="primary" onClick={() => nav(`/books/${task.result!.bookIds[0]}`)}>
          查看
        </Button>
      ) : task && (task.status === "running" || task.status === "queued") ? (
        <Button kind="ghost" icon="stop" onClick={async () => { await api.cancelTask(task.id); toast("已取消下载"); }} errorTitle="未能取消">
          取消
        </Button>
      ) : task?.status === "failed" ? (
        <Button icon="refresh" onClick={async () => { await api.retryTask(task.id); toast("已重新开始"); }} errorTitle="未能重试">
          重试
        </Button>
      ) : onAdd ? (
        <Button kind="primary" icon="plus" onClick={onAdd} errorTitle="未能加入书库">
          加入书库
        </Button>
      ) : (
        <Button kind="primary" icon="download" onClick={onDownload} errorTitle="未能开始下载">
          下载
        </Button>
      )}
    </div>
  );
}

function Chapters({ d, canRead, lastId, selecting, setSelecting, target, openSettings }: {
  d: SourceDetail; canRead: boolean; lastId: string | null; selecting: boolean; setSelecting: (v: boolean) => void; target: Target; openSettings: () => void;
}) {
  const nav = useNavigate();
  const [sel, setSel] = useState<Set<string>>(new Set());
  const [task, setTask] = useState<Task | null>(null);
  const live = useTask(task);
  const [order, setOrder] = useState<"asc" | "desc">("desc");
  const list = useMemo(() => (order === "asc" ? d.chapters : [...d.chapters].reverse()), [d.chapters, order]);
  const notDownloaded = d.chapters.filter((c) => !c.downloaded);
  const toggle = (c: Chapter) => {
    if (c.downloaded) return;
    const n = new Set(sel);
    if (n.has(c.id)) n.delete(c.id);
    else n.add(c.id);
    setSel(n);
  };
  const done = () => {
    setSelecting(false);
    setSel(new Set());
  };
  const download = async () => {
    const ids = d.chapters.filter((c) => sel.has(c.id)).map((c) => c.id);
    const t = await api.download({ sourceId: d.sourceId, itemId: d.id, chapterIds: ids, libraryId: target.libraryId, autoImport: target.auto, title: `${d.title}（${ids.length} 话）` });
    setTask(t);
    done();
    toast(`已开始下载 ${ids.length} 话`, d.title, { label: "查看任务", onClick: () => nav("/tasks") });
  };
  return (
    <section className="section">
      <div className="section-h">
        <h2>{d.chapters.length} 话</h2>
        <span className="spacer" />
        {selecting ? (
          <>
            <button className="btn ghost" onClick={() => setSel(sel.size === notDownloaded.length ? new Set() : new Set(notDownloaded.map((c) => c.id)))} disabled={!notDownloaded.length}>
              {sel.size === notDownloaded.length && sel.size ? "全不选" : "全选未下载"}
            </button>
            <button className="btn" onClick={done}>完成</button>
          </>
        ) : (
          <Segmented<"asc" | "desc"> value={order} options={[["desc", "最新在前"], ["asc", "最早在前"]]} onChange={setOrder} />
        )}
      </div>
      {live ? (
        <div className="card task" style={{ marginBottom: 14 }}>
          <div className="title">{live.title}</div>
          <TaskProgress task={live} />
        </div>
      ) : null}
      {!d.chapters.length ? <Empty icon="comic" title="这部漫画在来源上还没有章节" /> : null}
      <div className="chapters">
        {list.map((c) => {
          const sub = [c.group, c.pages ? `${c.pages} 页` : null, c.date ? date(c.date).split(" ")[0] : null].filter(Boolean).join(" · ");
          const isLast = c.id === lastId;
          const body = (
            <>
              {selecting ? <span className="tick">{sel.has(c.id) ? <Icon name="check" size="sm" /> : null}</span> : null}
              <span className="grow">
                <span className={`ct${isLast ? " last" : ""}`} title={c.title}>{c.title}</span>
                {sub || isLast ? <span className="cs">{isLast ? `上次读到${sub ? " · " + sub : ""}` : sub}</span> : null}
              </span>
              {c.downloaded ? <span className="chip ok">已下载</span> : null}
            </>
          );
          if (selecting)
            return (
              <div key={c.id} className={`chap${sel.has(c.id) ? " sel" : ""}${c.downloaded ? " dl" : ""}`} role="checkbox" aria-checked={sel.has(c.id)} tabIndex={0} onClick={() => toggle(c)} onKeyDown={(e) => e.key === " " && toggle(c)}>
                {body}
              </div>
            );
          return canRead || c.downloaded ? (
            <Link key={c.id} className="chap" to={readHref(d, c)}>{body}</Link>
          ) : (
            <div key={c.id} className="chap" title="这个来源不能在线阅读，下载后可以阅读">{body}</div>
          );
        })}
      </div>
      {selecting ? (
        <div className="selbar">
          <span className="grow">已选 {sel.size} 话</span>
          <button className="btn" onClick={openSettings}><Icon name="settings" size="sm" />存到</button>
          <Button kind="primary" icon="download" disabled={!sel.size} onClick={download} errorTitle="未能开始下载">下载</Button>
        </div>
      ) : null}
    </section>
  );
}
