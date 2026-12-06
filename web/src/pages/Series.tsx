// Series (a work): its books in order, chapters grouped under their volume, continue reading, check for updates at
// the linked source, edit (admins), share (the whole series), remove from my library, related works (sequel / prequel / side
// story …; edited by admins).
import { useState } from "react";
import { Link, useNavigate, useParams } from "react-router";
import type { BookSummary, Series, SeriesRelationKind, SeriesSummary } from "@shared/api-types";
import { groupByVolume, RELATION_LABEL, UNIT_WORD } from "@shared/api-client";
import { api, ApiError } from "@/api";
import { isAdmin, useMe } from "@/lib/auth";
import { authors, pct } from "@/lib/format";
import { useLoad, useLocalState, useReloadOn, useBack } from "@/lib/hooks";
import { BookCard, Cover, SeriesCard, sharedName } from "@/ui/covers";
import { Icon } from "@/ui/icons";
import { Button, confirm, Empty, ErrorState, Field, IconButton, MenuButton, Modal } from "@/ui/kit";
import { BookGridSkeleton, HeroSkeleton, SectionHeadSkeleton } from "@/ui/skeleton";
import { toast, toastError } from "@/ui/toast";
import { ShareDialog } from "@/sharing/ShareDialog";
import { removeFromLibrary } from "@/sources/library";

const STATUS: Record<Series["status"], string> = { ongoing: "连载中", completed: "已完结", unknown: "状态未知" };

export function SeriesPage() {
  const { id } = useParams();
  const sid = Number(id);
  const nav = useNavigate();
  const back = useBack("/");
  const s = useLoad(() => api.series(sid), [sid]);
  useReloadOn(s.reload, (ev) => (ev.type === "library.changed" && ev.seriesIds.includes(sid)) || ev.type === "progress.updated");
  const [layout, setLayout] = useLocalState<"grid" | "list">(`seriesLayout`, "grid");
  const [edit, setEdit] = useState(false);
  const [share, setShare] = useState(false);
  const [relate, setRelate] = useState(false);
  const admin = isAdmin(useMe());
  const d = s.data;
  if (s.error instanceof ApiError && s.error.status === 404)
    return <Empty icon="comic" title="书库里没有这个系列" body="它可能已从你的书库移除，或者链接已经失效。" action={<Link className="btn primary" to="/">回到首页</Link>} />;
  if (s.error) return <ErrorState error={s.error} retry={s.reload} />;
  if (!d)
    return (
      <>
        <HeroSkeleton actions={3} />
        <section className="section">
          <SectionHeadSkeleton w={72} />
          <BookGridSkeleton n={6} />
        </section>
      </>
    );
  const next = d.books.find((b) => !b.progress?.finished) ?? d.books[0];
  const started = d.books.some((b) => b.progress);
  const leave = async () => {
    const ok = await confirm({ title: `从书库移除《${d.name}》整个系列？`, body: `${d.bookCount} ${UNIT_WORD[d.unit]}都会移出你的书库。阅读进度和笔记会保留，之后可以重新加入。`, ok: "移除" });
    if (!ok) return;
    await removeFromLibrary({ seriesId: d.id });
    toast("已从书库移除", d.name);
    back();
  };
  const check = async () => {
    await api.checkSeriesUpdates(d.id);
    toast("已开始检查更新", "有新章节时会出现在任务里", { label: "查看任务", onClick: () => nav("/tasks") });
  };
  return (
    <div className={s.fresh ? "enter-fade" : undefined}>
      <div className="hero-bg" style={{ background: d.cover?.color ?? "var(--primary-soft)" }} />
      <button className="back" onClick={() => back()}>
        <Icon name="back" size="sm" />
        返回
      </button>
      <div className="hero" style={{ marginTop: 12 }}>
        <Cover cover={d.cover} title={d.name} w={640} shared={sharedName("series", d.id)} />
        <div style={{ minWidth: 0 }}>
          <h1>{d.name}</h1>
          {d.originalName ? <div className="subtitle">{d.originalName}</div> : null}
          <div className="people">
            {d.authors.map((p) => (
              <Link key={p.id} to={`/persons/${p.id}`}>
                {p.name}
              </Link>
            ))}
          </div>
          <div className="chips" style={{ marginTop: 12 }}>
            <span className="chip">{STATUS[d.status]}</span>
            <span className="chip">
              {d.bookCount}
              {d.totalCount ? ` / ${d.totalCount}` : ""} {UNIT_WORD[d.unit]}
            </span>
            {d.unreadCount ? <span className="chip">{d.unreadCount} 本未读</span> : null}
            {d.tags.map((t) => (
              <span key={t} className="chip">
                {t}
              </span>
            ))}
          </div>
          <div className="actions">
            {next ? (
              <Button kind="primary" size="lg" icon="read" onClick={() => nav(`/read/${next.id}`)}>
                {started ? `继续阅读：${next.title}` : `从${next.series?.index != null ? `第 ${next.series.index} ${d.kind === "comic" ? "话" : "卷"}` : "第一本"}开始`}
              </Button>
            ) : null}
            {d.sourceLinks.length ? (
              <Button size="lg" icon="refresh" onClick={check} errorTitle="未能检查更新">
                检查更新
              </Button>
            ) : null}
            <Button size="lg" icon="share" onClick={() => setShare(true)}>
              分享
            </Button>
            {admin ? (
              <Button size="lg" icon="edit" onClick={() => setEdit(true)}>
                编辑
              </Button>
            ) : null}
            <MenuButton items={[{ label: "从书库移除整个系列", icon: "logout", danger: true, onClick: leave }]} />
          </div>
          {d.description ? <p className="desc clamp" style={{ marginTop: 16 }}>{d.description}</p> : null}
        </div>
      </div>
      <section className="section">
        <div className="section-h">
          <h2>{d.kind === "comic" ? "全部章节" : "全部书籍"}</h2>
          <IconButton name="grid" label="网格" on={layout === "grid"} onClick={() => setLayout("grid")} />
          <IconButton name="list" label="列表" on={layout === "list"} onClick={() => setLayout("list")} />
        </div>
        {groupByVolume(d.books).map((g, gi) => (
          <div key={gi} style={{ marginTop: gi ? 22 : 0 }}>
            {g.volume != null ? <h3 className="vol-h">第 {g.volume} 卷 <span className="small faint">{g.books.length} 话</span></h3> : null}
            <BookGroup books={g.books} layout={layout} />
          </div>
        ))}
      </section>
      {d.sourceLinks.length ? (
        <section className="section">
          <div className="section-h">
            <h2>来源</h2>
          </div>
          <div className="chips">
            {d.sourceLinks.map((l) => (
              <Link key={l.sourceId + l.itemId} className="chip" to={`/discover/${encodeURIComponent(l.sourceId)}/${encodeURIComponent(l.itemId)}`}>
                <Icon name="link" size="sm" />
                {l.sourceName}
              </Link>
            ))}
          </div>
        </section>
      ) : null}
      <section className="section">
        <div className="section-h">
          <h2>关联作品</h2>
          {admin ? (
            <Button size="sm" icon="plus" onClick={() => setRelate(true)}>
              添加
            </Button>
          ) : null}
        </div>
        {d.relations.length ? (
          <div className="bgrid">
            {d.relations.map((r, i) => (
              <div key={r.series.id} className="rel">
                <SeriesCard s={r.series} i={i} tag={RELATION_LABEL[r.kind]} />
                {admin ? <button
                  className="ibtn rel-x"
                  title="取消关联"
                  aria-label="取消关联"
                  onClick={async () => {
                    if (!(await confirm({ title: `取消与「${r.series.name}」的关联？`, body: "两个系列本身不受影响。", ok: "取消关联" }))) return;
                    try {
                      const n = await api.deleteSeriesRelation(d.id, r.series.id);
                      s.set(() => n);
                    } catch (e) {
                      toastError("未能取消关联", e);
                    }
                  }}
                >
                  <Icon name="close" size="sm" />
                </button> : null}
              </div>
            ))}
          </div>
        ) : (
          <div className="small faint">还没有关联的续作、前作或外传。</div>
        )}
      </section>
      {share ? <ShareDialog kind="series" targetId={d.id} title={d.name} onClose={() => setShare(false)} /> : null}
      {relate ? <RelateDialog s={d} onClose={() => setRelate(false)} onSaved={(n) => s.set(() => n)} /> : null}
      {edit ? <SeriesEdit s={d} onClose={() => setEdit(false)} onSaved={(n) => s.set(() => n)} /> : null}
    </div>
  );
}

/** One volume group (or the whole series) as cards or numbered rows; a row opens the reader. */
function BookGroup({ books, layout }: { books: BookSummary[]; layout: "grid" | "list" }) {
  const nav = useNavigate();
  if (layout === "grid")
    return (
      <div className="bgrid">
        {books.map((b, i) => (
          <BookCard key={b.id} b={b} i={i} showSeries />
        ))}
      </div>
    );
  return (
    <div className="list card" style={{ padding: 6 }}>
      {books.map((b) => (
        <div key={b.id} className="lrow" role="link" tabIndex={0} style={{ cursor: "pointer" }} onClick={() => nav(`/read/${b.id}`)} onKeyDown={(e) => e.key === "Enter" && nav(`/read/${b.id}`)}>
          <span className="chip" style={{ minWidth: 48, justifyContent: "center" }}>
            {b.series?.index ?? "–"}
          </span>
          <div className="grow">
            <div className="t">{b.title}</div>
            <div className="s">{authors(b.authors) || b.formats.join(" / ").toUpperCase()}</div>
          </div>
          <span className="meta">{b.progress ? (b.progress.finished ? "已读完" : pct(b.progress.percentage)) : "未读"}</span>
          <Link className="ibtn" to={`/books/${b.id}`} onClick={(e) => e.stopPropagation()} aria-label="详情" title="详情">
            <Icon name="info" />
          </Link>
        </div>
      ))}
    </div>
  );
}

const RELATION_KINDS = Object.keys(RELATION_LABEL) as SeriesRelationKind[];

/** Related works → Add: find another series by name, pick what it is to this one (sequel / prequel / …). */
function RelateDialog({ s, onClose, onSaved }: { s: Series; onClose: () => void; onSaved: (s: Series) => void }) {
  const [q, setQ] = useState("");
  const [kind, setKind] = useState<SeriesRelationKind>("sequel");
  const [pick, setPick] = useState<SeriesSummary | null>(null);
  const [found, setFound] = useState<SeriesSummary[] | null>(null);
  const find = async () => {
    if (!q.trim()) return;
    const r = await api.search(q.trim(), { limit: 40 });
    setFound(r.series.filter((x) => x.id !== s.id && !s.relations.some((y) => y.series.id === x.id)));
  };
  const save = async () => {
    if (!pick) throw new Error("先选择一个系列");
    onSaved(await api.setSeriesRelation(s.id, pick.id, kind));
    toast("已添加关联", `${pick.name} · ${RELATION_LABEL[kind]}`);
    onClose();
  };
  return (
    <Modal title={`为「${s.name}」添加关联作品`} onClose={onClose} footer={<><button className="btn" onClick={onClose}>取消</button><Button kind="primary" onClick={save} errorTitle="未能添加关联" disabled={!pick}>添加</Button></>}>
      <Field label="关系" help={`对方是「${s.name}」的…`}>
        <div className="chips">
          {RELATION_KINDS.map((k) => (
            <button key={k} className={`chip${k === kind ? " on" : ""}`} onClick={() => setKind(k)}>
              {RELATION_LABEL[k]}
            </button>
          ))}
        </div>
      </Field>
      <Field label="系列">
        <form className="row" onSubmit={(e) => { e.preventDefault(); find().catch((err) => toastError("未能搜索", err)); }}>
          <input className="input" autoFocus value={q} onChange={(e) => setQ(e.target.value)} placeholder="输入系列名或书名" />
          <button className="btn" type="submit"><Icon name="search" size="sm" />搜索</button>
        </form>
      </Field>
      {found && !found.length ? <Empty icon="search" title="没有找到其他系列" /> : null}
      {found?.length ? (
        <div className="list" style={{ maxHeight: 300, overflow: "auto" }}>
          {found.map((x) => (
            <button key={x.id} className={`lrow${pick?.id === x.id ? " on" : ""}`} style={{ width: "100%", textAlign: "left", border: 0, background: pick?.id === x.id ? "var(--primary-soft)" : "none", font: "inherit", cursor: "pointer" }} onClick={() => setPick(x)}>
              <Cover cover={x.cover} title={x.name} w={160} />
              <div className="grow">
                <div className="t">{x.name}</div>
                <div className="s">{authors(x.authors) || " "} · {x.bookCount} {UNIT_WORD[x.unit]}</div>
              </div>
              {pick?.id === x.id ? <Icon name="check" /> : null}
            </button>
          ))}
        </div>
      ) : null}
    </Modal>
  );
}

function SeriesEdit({ s, onClose, onSaved }: { s: Series; onClose: () => void; onSaved: (s: Series) => void }) {
  const [f, setF] = useState({ name: s.name, sortName: s.sortName, originalName: s.originalName ?? "", description: s.description ?? "", status: s.status, totalCount: s.totalCount != null ? String(s.totalCount) : "", tags: s.tags.join("、") });
  const up = (k: keyof typeof f) => (e: React.ChangeEvent<HTMLInputElement | HTMLTextAreaElement | HTMLSelectElement>) => setF({ ...f, [k]: e.target.value });
  const save = async () => {
    if (!f.name.trim()) throw new Error("系列名不能为空");
    const n = await api.updateSeries(s.id, {
      name: f.name.trim(),
      sortName: f.sortName.trim(),
      originalName: f.originalName.trim() || null,
      description: f.description.trim() || null,
      status: f.status,
      totalCount: f.totalCount ? Number(f.totalCount) : null,
      tags: f.tags.split(/[、,，]/).map((x) => x.trim()).filter(Boolean),
    });
    onSaved(n);
    toast("已保存");
    onClose();
  };
  return (
    <Modal title="编辑系列" onClose={onClose} footer={<><button className="btn" onClick={onClose}>取消</button><Button kind="primary" onClick={save} errorTitle="未能保存">保存</Button></>}>
      <div className="grid2">
        <Field label="系列名"><input className="input" value={f.name} onChange={up("name")} /></Field>
        <Field label="排序名"><input className="input" value={f.sortName} onChange={up("sortName")} /></Field>
        <Field label="原名"><input className="input" value={f.originalName} onChange={up("originalName")} /></Field>
        <Field label="状态">
          <select className="select" value={f.status} onChange={up("status")}>
            <option value="ongoing">连载中</option>
            <option value="completed">已完结</option>
            <option value="unknown">未知</option>
          </select>
        </Field>
        <Field label="总数" help="知道一共有多少卷/话时填写"><input className="input" inputMode="numeric" value={f.totalCount} onChange={up("totalCount")} /></Field>
        <Field label="标签"><input className="input" value={f.tags} onChange={up("tags")} /></Field>
      </div>
      <Field label="简介"><textarea className="textarea" value={f.description} onChange={up("description")} /></Field>
    </Modal>
  );
}
