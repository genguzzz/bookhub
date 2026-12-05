// 系列: volumes or chapters in order, continue reading, 检查更新 at the linked source, edit.
import { useState } from "react";
import { Link, useNavigate, useParams } from "react-router";
import type { Series } from "@shared/api-types";
import { api } from "@/api";
import { authors, pct } from "@/lib/format";
import { useLoad, useLocalState, useReloadOn, useBack } from "@/lib/hooks";
import { BookCard, Cover, sharedName } from "@/ui/covers";
import { Icon } from "@/ui/icons";
import { Button, ErrorState, Field, IconButton, Modal } from "@/ui/kit";
import { toast } from "@/ui/toast";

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
  const d = s.data;
  if (s.error) return <ErrorState error={s.error} retry={s.reload} />;
  if (!d) return <div className="skeleton" style={{ height: 300, borderRadius: 16 }} />;
  const next = d.books.find((b) => !b.progress?.finished) ?? d.books[0];
  const started = d.books.some((b) => b.progress);
  const check = async () => {
    await api.checkSeriesUpdates(d.id);
    toast("已开始检查更新", "有新章节时会出现在任务里", { label: "查看任务", onClick: () => nav("/tasks") });
  };
  return (
    <>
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
            <span className={`chip${d.status === "ongoing" ? " warn" : d.status === "completed" ? " ok" : ""}`}>{STATUS[d.status]}</span>
            <span className="chip">
              {d.bookCount}
              {d.totalCount ? ` / ${d.totalCount}` : ""} {d.kind === "comic" ? "话/卷" : "本"}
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
            <Button size="lg" icon="edit" onClick={() => setEdit(true)}>
              编辑
            </Button>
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
        {layout === "grid" ? (
          <div className="bgrid">
            {d.books.map((b, i) => (
              <BookCard key={b.id} b={b} i={i} showSeries />
            ))}
          </div>
        ) : (
          <div className="list card" style={{ padding: 6 }}>
            {d.books.map((b) => (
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
        )}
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
      {edit ? <SeriesEdit s={d} onClose={() => setEdit(false)} onSaved={(n) => s.set(() => n)} /> : null}
    </>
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
