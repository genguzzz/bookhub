// 找书: pick a source, search or browse it; the item page downloads a variant (ebook) or chapters (comic) into the
// library through the one pipeline (download → 校验 → 入库 → 元数据 → 索引), with live progress from SSE.
import { Fragment, useMemo, useState } from "react";
import { Link, useNavigate, useParams, useSearchParams } from "react-router";
import type { Chapter, Kind, SourceDetail, SourceInfo, Task } from "@shared/api-types";
import { api } from "@/api";
import { isAdmin, useMe } from "@/lib/auth";
import { bytes, date } from "@/lib/format";
import { useLoad, useReloadOn } from "@/lib/hooks";
import { Icon } from "@/ui/icons";
import { Button, Empty, ErrorState, ListSkeleton, Segmented, Toggle } from "@/ui/kit";
import { toast } from "@/ui/toast";
import { SourceChip, SourceCover, SourceError, SourceItemCard, SourceResults, TaskProgress, useSourceSearch, useTask } from "@/sources/parts";

export function Discover() {
  const me = useMe();
  const [params, setParams] = useSearchParams();
  const kind = (params.get("kind") as Kind) || "ebook";
  const sources = useLoad(() => api.sources(), []);
  useReloadOn(sources.reload, (ev) => ev.type === "source.status");
  const list = (sources.data ?? []).filter((s) => s.kind === kind);
  const current = list.find((s) => s.id === params.get("source")) ?? list.find((s) => s.enabled) ?? list[0];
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
      {!sources.data ? <ListSkeleton n={2} /> : null}
      {sources.data && !list.length ? <Empty icon="discover" title={`还没有${kind === "comic" ? "漫画" : "电子书"}来源`} body="在 设置 → 来源 里启用或安装来源。" /> : null}
      {list.length ? (
        <div className="chips" style={{ marginBottom: 18 }}>
          {list.map((s) => (
            <button key={s.id} className={`chip${current?.id === s.id ? " on" : ""}`} style={{ height: 34, padding: "0 14px", fontSize: 14 }} onClick={() => set({ source: s.id })} disabled={!s.enabled}>
              {s.name}
              {s.status.state !== "ok" && current?.id !== s.id ? <span className={`status-dot ${s.status.state === "error" ? "err" : "warn"}`} style={{ width: 7, height: 7 }} /> : null}
            </button>
          ))}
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
      {q ? <SourceResults sourceId={s.id} s={search} /> : s.caps.explore ? <Explore s={s} /> : <Empty icon="search" title={`在「${s.name}」里找书`} body="输入书名、作者或 ISBN 搜索。" />}
    </>
  );
}

function Explore({ s }: { s: SourceInfo }) {
  const sections = useLoad(() => api.sourceSections(s.id), [s.id]);
  const [sec, setSec] = useState<string | null>(null);
  const cur = sec ?? sections.data?.sections[0]?.id ?? null;
  const page = useLoad(() => (cur ? api.sourceExplore(s.id, cur) : Promise.resolve(null)), [s.id, cur]);
  if (sections.error) return <SourceError error={sections.error} sourceId={s.id} retry={sections.reload} />;
  return (
    <>
      <div className="tabs">
        {sections.data?.sections.map((x) => (
          <button key={x.id} className={cur === x.id ? "on" : ""} onClick={() => setSec(x.id)}>
            {x.title}
          </button>
        ))}
      </div>
      {page.error ? <SourceError error={page.error} sourceId={s.id} retry={page.reload} /> : null}
      {!page.data && !page.error ? <ListSkeleton n={4} h={110} /> : null}
      <div className="sgrid">
        {page.data?.items.map((it, i) => (
          <SourceItemCard key={it.id} item={it} i={i} />
        ))}
      </div>
    </>
  );
}

// ---------- item ----------
export function SourceItemPage() {
  const { sourceId = "", itemId = "" } = useParams();
  const nav = useNavigate();
  const item = useLoad(() => api.sourceItem(sourceId, itemId), [sourceId, itemId]);
  const source = useLoad(() => api.source(sourceId), [sourceId]);
  useReloadOn(item.reload, (ev) => ev.type === "library.changed" && ev.change === "added");
  const d = item.data;
  return (
    <>
      <button className="back" onClick={() => nav(-1)}>
        <Icon name="back" size="sm" />
        返回
      </button>
      {item.error ? <div style={{ marginTop: 12 }}><SourceError error={item.error} sourceId={sourceId} retry={item.reload} /></div> : null}
      {!d && !item.error ? <ListSkeleton n={3} h={120} /> : null}
      {d ? (
        <>
          <div className="hero" style={{ marginTop: 12 }}>
            <SourceCover item={d} w={320} />
            <div style={{ minWidth: 0 }}>
              <h1>{d.title}</h1>
              <div className="people">{d.authors.join("、")}</div>
              <div className="chips" style={{ marginTop: 12 }}>
                <span className="chip">{source.data?.name ?? sourceId}</span>
                {d.year ? <span className="chip">{d.year}</span> : null}
                {d.language ? <span className="chip">{d.language}</span> : null}
                {d.publisher ? <span className="chip">{d.publisher}</span> : null}
                {d.tags.slice(0, 6).map((t) => (
                  <span key={t} className="chip">
                    {t}
                  </span>
                ))}
              </div>
              <div className="actions">
                {d.inLibrary?.bookId ? (
                  <Link className="btn primary lg" to={`/books/${d.inLibrary.bookId}`}>
                    <Icon name="books" size="sm" />
                    已在书库，去查看
                  </Link>
                ) : d.inLibrary?.seriesId ? (
                  <Link className="btn primary lg" to={`/series/${d.inLibrary.seriesId}`}>
                    <Icon name="comic" size="sm" />
                    已在书库，去查看
                  </Link>
                ) : null}
                {d.url ? (
                  <a className="btn lg" href={d.url} target="_blank" rel="noreferrer">
                    <Icon name="link" size="sm" />
                    来源网页
                  </a>
                ) : null}
              </div>
              {d.description ? <p className="desc clamp" style={{ marginTop: 14 }}>{d.description}</p> : null}
              {d.extra.length ? (
                <dl className="kv" style={{ marginTop: 14 }}>
                  {d.extra.map((x) => (
                    <Fragment key={x.label}>
                      <dt>{x.label}</dt>
                      <dd>{x.value}</dd>
                    </Fragment>
                  ))}
                </dl>
              ) : null}
            </div>
          </div>
          {d.kind === "ebook" ? <Variants d={d} /> : <Chapters d={d} pages={!!source.data?.caps.pages} />}
        </>
      ) : null}
    </>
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

function Variants({ d }: { d: SourceDetail }) {
  const nav = useNavigate();
  const [libraryId, setLibraryId] = useState<number | undefined>();
  const [auto, setAuto] = useState(true);
  const [started, setStarted] = useState<Record<string, Task>>({});
  const download = async (variantId: string, label: string) => {
    const t = await api.download({ sourceId: d.sourceId, itemId: d.id, variantId, libraryId, autoImport: auto, title: `${d.title}（${label}）` });
    setStarted((s) => ({ ...s, [variantId]: t }));
    toast("已开始下载", d.title, { label: "查看任务", onClick: () => nav("/tasks") });
  };
  return (
    <section className="section">
      <div className="section-h">
        <h2>版本</h2>
      </div>
      <DownloadOptions kind="ebook" libraryId={libraryId} setLibraryId={setLibraryId} auto={auto} setAuto={setAuto} />
      {!d.variants.length ? <Empty icon="download" title="这本书没有可下载的版本" /> : null}
      <div className="list card" style={{ padding: 6 }}>
        {d.variants.map((v) => (
          <VariantRow key={v.id} label={v.label || `${v.format.toUpperCase()}${v.size ? ` · ${bytes(v.size)}` : ""}`} note={v.note} task={started[v.id] ?? null} onDownload={() => download(v.id, v.format.toUpperCase())} />
        ))}
      </div>
    </section>
  );
}

function VariantRow({ label, note, task: initial, onDownload }: { label: string; note: string | null; task: Task | null; onDownload: () => Promise<void> }) {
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
      ) : (
        <Button kind="primary" icon="download" onClick={onDownload} errorTitle="未能开始下载">
          下载
        </Button>
      )}
    </div>
  );
}

function Chapters({ d, pages }: { d: SourceDetail; pages: boolean }) {
  const nav = useNavigate();
  const [sel, setSel] = useState<Set<string>>(new Set());
  const [libraryId, setLibraryId] = useState<number | undefined>();
  const [auto, setAuto] = useState(true);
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
  const download = async () => {
    const ids = d.chapters.filter((c) => sel.has(c.id)).map((c) => c.id);
    const t = await api.download({ sourceId: d.sourceId, itemId: d.id, chapterIds: ids, libraryId, autoImport: auto, title: `${d.title}（${ids.length} 话）` });
    setTask(t);
    setSel(new Set());
    toast(`已开始下载 ${ids.length} 话`, d.title, { label: "查看任务", onClick: () => nav("/tasks") });
  };
  return (
    <section className="section">
      <div className="section-h">
        <h2>章节（{d.chapters.length}）</h2>
        <Segmented<"asc" | "desc"> value={order} options={[["desc", "最新在前"], ["asc", "最早在前"]]} onChange={setOrder} />
      </div>
      <DownloadOptions kind="comic" libraryId={libraryId} setLibraryId={setLibraryId} auto={auto} setAuto={setAuto} />
      <div className="toolbar">
        <Button kind="primary" icon="download" disabled={!sel.size} onClick={download} errorTitle="未能开始下载">
          下载选中的 {sel.size} 话
        </Button>
        <button className="btn" onClick={() => setSel(sel.size === notDownloaded.length ? new Set() : new Set(notDownloaded.map((c) => c.id)))} disabled={!notDownloaded.length}>
          {sel.size === notDownloaded.length && sel.size ? "取消全选" : "全选未下载"}
        </button>
        <span className="spacer" />
        {pages ? <span className="small muted">点章节右侧的眼睛可以在线阅读</span> : null}
      </div>
      {live ? (
        <div className="card task" style={{ marginBottom: 14 }}>
          <div className="title">{live.title}</div>
          <TaskProgress task={live} />
        </div>
      ) : null}
      <div className="chapters">
        {list.map((c) => (
          <div key={c.id} className={`chap${sel.has(c.id) ? " sel" : ""}${c.downloaded ? " dl" : ""}`} role="checkbox" aria-checked={sel.has(c.id)} tabIndex={0} onClick={() => toggle(c)} onKeyDown={(e) => e.key === " " && toggle(c)} style={{ cursor: c.downloaded ? "default" : "pointer" }}>
            <span className="tick">{sel.has(c.id) ? <Icon name="check" size="sm" /> : null}</span>
            <span className="grow" title={c.title}>
              {c.title}
              {c.date ? <span className="faint small"> · {date(c.date).split(" ")[0]}</span> : null}
            </span>
            {c.downloaded ? (
              <Link className="chip ok" to={`/books/${c.downloaded.bookId}`} onClick={(e) => e.stopPropagation()}>
                已下载
              </Link>
            ) : pages ? (
              <Link className="ibtn" style={{ width: 30, height: 30 }} to={`/read-online/${encodeURIComponent(d.sourceId)}/${encodeURIComponent(d.id)}/${encodeURIComponent(c.id)}?title=${encodeURIComponent(`${d.title} ${c.title}`)}`} onClick={(e) => e.stopPropagation()} title="在线阅读" aria-label="在线阅读">
                <Icon name="eye" size="sm" />
              </Link>
            ) : null}
          </div>
        ))}
      </div>
    </section>
  );
}
