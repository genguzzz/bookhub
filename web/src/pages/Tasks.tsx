// Tasks (downloads, scans, metadata, imports, update checks; live over SSE) and pending imports (files waiting for approval).
import { useState } from "react";
import { Link, useNavigate } from "react-router";
import type { IngestItem, Task } from "@shared/api-types";
import { newerTask } from "@shared/api-client";
import { api } from "@/api";
import { ago, bytes } from "@/lib/format";
import { useLoad, useServerEvent } from "@/lib/hooks";
import { Icon } from "@/ui/icons";
import { Button, confirm, Empty, ErrorState, Field, Modal } from "@/ui/kit";
import { TaskSkeleton } from "@/ui/skeleton";
import { toast, toastError } from "@/ui/toast";
import { STATUS_TEXT, TaskProgress } from "@/sources/parts";

const KIND: Record<Task["kind"], [string, string]> = {
  download: ["下载", "download"],
  scan: ["扫描", "scan"],
  metadata: ["元数据", "wand"],
  import: ["入库", "inbox"],
  update_check: ["检查更新", "refresh"],
};

export function TasksPage() {
  const nav = useNavigate();
  const active = useLoad(() => api.tasks({ state: "active" }), []);
  const recent = useLoad(() => api.tasks({ state: "recent", limit: 50 }), []);
  const pending = useLoad(() => api.ingest("pending"), []);
  const [removed, setRemoved] = useState<Set<number>>(new Set());
  const merge = (next: Task) => {
    const t = newerTask([...(active.data ?? []), ...(recent.data ?? [])].find((x) => x.id === next.id), next);
    const running = t.status === "queued" || t.status === "running";
    active.set((l) => {
      const rest = (l ?? []).filter((x) => x.id !== t.id);
      return running ? [t, ...rest] : rest;
    });
    recent.set((l) => {
      const rest = (l ?? []).filter((x) => x.id !== t.id);
      return running ? rest : [t, ...rest];
    });
  };
  useServerEvent((ev) => {
    if (ev.type === "task.updated") merge(ev.task);
    if (ev.type === "task.removed") setRemoved((s) => new Set(s).add(ev.taskId));
    if (ev.type === "ingest.changed") pending.reload();
    if (ev.type === "resync") {
      active.reload();
      recent.reload();
      pending.reload();
    }
  });
  const act = (active.data ?? []).filter((t) => !removed.has(t.id));
  const rec = (recent.data ?? []).filter((t) => !removed.has(t.id) && t.status !== "queued" && t.status !== "running");
  const clear = async () => {
    if (!(await confirm({ title: "清除已结束的任务？", body: "只清除记录；失败下载留下的临时文件会一起删除。", ok: "清除" }))) return;
    await api.clearTasks();
    recent.set(() => []);
    toast("已清除任务记录");
  };
  return (
    <>
      <div className="ph">
        <h1>任务</h1>
        <div className="actions">
          {pending.data?.length ? (
            <Link className="btn" to="/ingest">
              <Icon name="inbox" size="sm" />
              待入库 <span className="badge">{pending.data.length}</span>
            </Link>
          ) : null}
          <Button icon="trash" onClick={clear} disabled={!rec.length} errorTitle="未能清除">
            清除记录
          </Button>
        </div>
      </div>
      <section className="section" style={{ marginTop: 0 }}>
        <div className="section-h">
          <h2>进行中</h2>
        </div>
        {active.error ? <ErrorState error={active.error} retry={active.reload} /> : null}
        {!active.data && !active.error ? <TaskSkeleton n={1} /> : null}
        {active.data && !act.length ? <div className="card pad muted small">现在没有进行中的任务。去「找书」下载，或在书库里扫描。</div> : null}
        <div className={active.fresh ? "enter" : undefined}>
          {act.map((t) => (
            <TaskCard key={t.id} t={t} nav={nav} />
          ))}
        </div>
      </section>
      <section className="section">
        <div className="section-h">
          <h2>最近 7 天</h2>
        </div>
        {recent.error ? <ErrorState error={recent.error} retry={recent.reload} /> : null}
        {!recent.data && !recent.error ? <TaskSkeleton n={4} /> : null}
        {recent.data && !rec.length ? <Empty icon="tasks" title="没有任务记录" /> : null}
        <div className={recent.fresh ? "enter" : undefined}>
          {rec.map((t, i) => (
            <TaskCard key={t.id} t={t} i={i} nav={nav} onRemoved={() => setRemoved((s) => new Set(s).add(t.id))} />
          ))}
        </div>
      </section>
    </>
  );
}

// Colour only where it means something: the accent while running, red when failed; finished tasks stay neutral.
function TaskCard({ t, i = 0, nav, onRemoved }: { t: Task; i?: number; nav: ReturnType<typeof useNavigate>; onRemoved?: () => void }) {
  const [label, icon] = KIND[t.kind];
  const running = t.status === "queued" || t.status === "running";
  const bookId = t.result?.bookIds[0];
  return (
    <div className={`card task ${running ? "running" : t.status}`} style={{ "--i": Math.min(i, 20) } as React.CSSProperties}>
      <div className="top">
        <span className="task-ic">
          {running ? <span className="spin" /> : <Icon name={t.status === "failed" ? "alert" : icon} size="sm" />}
        </span>
        <div className="grow">
          <div className="title">{t.title}</div>
          <div className="msg">
            {label} · <span className="st">{STATUS_TEXT[t.status]}</span> · {ago(t.finishedAt ?? t.updatedAt)}
            {t.source ? ` · ${t.source.title}` : ""}
          </div>
        </div>
        <div className="row" style={{ gap: 6 }}>
          {running ? (
            <Button size="sm" kind="ghost" icon="stop" onClick={async () => { await api.cancelTask(t.id); toast("已取消"); }} errorTitle="未能取消">
              取消
            </Button>
          ) : null}
          {t.status === "failed" || t.status === "canceled" ? (
            <Button size="sm" icon="refresh" onClick={async () => { await api.retryTask(t.id); toast("已重新开始"); }} errorTitle="未能重试">
              重试
            </Button>
          ) : null}
          {t.status === "done" && bookId ? (
            <Button size="sm" onClick={() => nav(`/books/${bookId}`)}>
              查看
            </Button>
          ) : null}
          {t.status === "done" && t.result?.seriesId && !bookId ? (
            <Button size="sm" onClick={() => nav(`/series/${t.result!.seriesId}`)}>
              查看
            </Button>
          ) : null}
          {t.status === "done" && t.result?.ingestItemIds.length && !bookId ? (
            <Button size="sm" onClick={() => nav("/ingest")}>
              去入库
            </Button>
          ) : null}
          {!running && onRemoved ? (
            <button
              className="ibtn task-x"
              title="删除记录"
              aria-label="删除记录"
              onClick={async () => {
                try {
                  await api.deleteTask(t.id);
                  onRemoved();
                } catch (e) {
                  toastError("未能删除", e);
                }
              }}
            >
              <Icon name="close" size="sm" />
            </button>
          ) : null}
        </div>
      </div>
      {running || t.status === "failed" || ((t.steps ?? []).length > 0 && t.status !== "done") ? <TaskProgress task={t} /> : null}
      {t.status === "failed" && t.error?.action?.kind === "verify" ? (
        <div className="small" style={{ marginTop: 8 }}>
          <Link className="linkish" to={`/settings/sources?source=${encodeURIComponent(t.source?.sourceId ?? "")}`}>
            {t.error.action.label || "去重新验证"}
          </Link>
        </div>
      ) : null}
    </div>
  );
}

// ---------- Pending imports ----------
export function IngestPage() {
  const items = useLoad(() => api.ingestQueue(), []);
  const libs = useLoad(() => api.libraries(), []);
  const [edit, setEdit] = useState<IngestItem | null>(null);
  const [over, setOver] = useState(false);
  const [uploading, setUploading] = useState(false);
  useServerEvent((ev) => {
    if (ev.type === "ingest.changed" || ev.type === "resync") items.reload();
  });
  const upload = async (files: FileList | File[]) => {
    const list = [...files];
    if (!list.length) return;
    setUploading(true);
    try {
      const r = await api.uploadIngest(list);
      const failed = r.filter((x) => x.status === "failed");
      if (failed.length) toast(`${failed.length} 个文件未能识别`, failed.map((x) => `${x.filename}：${x.message ?? "不是支持的格式"}`).join("\n"), undefined, true);
      else toast(`已上传 ${r.length} 个文件`, "确认信息后点「入库」");
      items.reload();
    } catch (e) {
      toastError("未能上传", e);
    } finally {
      setUploading(false);
    }
  };
  const approve = async (it: IngestItem, addAsFormatOf?: number) => {
    await api.approveIngest(it.id, { libraryId: it.libraryId ?? undefined, addAsFormatOf });
    toast(addAsFormatOf ? "已作为新格式加入" : "已开始入库", it.detected.title ?? it.filename);
    items.set((l) => l?.filter((x) => x.id !== it.id));
  };
  const reject = async (it: IngestItem) => {
    const failed = it.status === "failed";
    if (!(await confirm({ title: failed ? "移除这一项？" : "不入库这个文件？", body: "临时文件会被删除。", ok: failed ? "移除" : "不入库" }))) return;
    await api.rejectIngest(it.id);
    toast("已移除");
    items.set((l) => l?.filter((x) => x.id !== it.id));
  };
  return (
    <>
      <div className="ph">
        <h1>待入库</h1>
        <div className="actions">
          <label className="btn primary">
            {uploading ? <span className="spin" /> : <Icon name="upload" size="sm" />}
            上传文件
            <input type="file" multiple className="sr" onChange={(e) => e.target.files && upload(e.target.files)} />
          </label>
        </div>
        <div className="sub">关闭了「自动入库」的下载、收件箱里的文件和上传的文件会在这里等你确认。</div>
      </div>
      <div
        className={`dropzone${over ? " over" : ""}`}
        style={{ marginBottom: 18 }}
        onDragOver={(e) => {
          e.preventDefault();
          setOver(true);
        }}
        onDragLeave={() => setOver(false)}
        onDrop={(e) => {
          e.preventDefault();
          setOver(false);
          upload(e.dataTransfer.files);
        }}
      >
        <Icon name="upload" />
        <div style={{ marginTop: 6 }}>把电子书或漫画文件拖到这里上传</div>
      </div>
      {items.error ? <ErrorState error={items.error} retry={items.reload} /> : null}
      {!items.data && !items.error ? <TaskSkeleton n={3} tall /> : null}
      {items.data && !items.data.length ? <Empty icon="inbox" title="没有待入库的文件" /> : null}
      <div className={items.fresh ? "enter" : undefined}>
      {items.data?.map((it, i) => (
        <div key={it.id} className="card task" style={{ "--i": Math.min(i, 20) } as React.CSSProperties}>
          <div className="top" style={{ alignItems: "flex-start" }}>
            {it.coverUrl ? <img src={api.url(it.coverUrl)} alt="" className="task-cover" style={{ aspectRatio: "2/3", objectFit: "cover", boxShadow: "var(--cover-shadow)" }} /> : <span className="task-ic"><Icon name="books" size="sm" /></span>}
            <div className="grow">
              <div className="title">{it.detected.title ?? it.filename}</div>
              <div className="msg">
                {[it.detected.authors.join("、"), it.detected.series ? `${it.detected.series}${it.detected.seriesIndex != null ? ` #${it.detected.seriesIndex}` : ""}` : null, it.format.toUpperCase(), bytes(it.size), ORIGIN[it.origin]].filter(Boolean).join(" · ")}
              </div>
              <div className="msg mono" style={{ marginTop: 4 }}>
                {libs.data?.find((l) => l.id === it.libraryId)?.name ?? "未选书库"} / {it.targetPath ?? it.filename}
              </div>
              {it.duplicateOf ? (
                <div className="notice" style={{ marginTop: 8, padding: "8px 12px" }}>
                  <Icon name="info" size="sm" />
                  书库里已经有《<Link to={`/books/${it.duplicateOf.bookId}`} className="linkish">{it.duplicateOf.title}</Link>》
                </div>
              ) : null}
              {it.message ? <div className="msg" style={{ color: it.status === "failed" ? "var(--danger)" : undefined }}>{it.message}</div> : null}
            </div>
          </div>
          <div className="row" style={{ marginTop: 12, flexWrap: "wrap", justifyContent: "flex-end" }}>
            <Button kind={it.status === "failed" ? "primary" : "ghost"} icon={it.status === "failed" ? "trash" : undefined} onClick={() => reject(it)} errorTitle="未能移除">
              {it.status === "failed" ? "移除" : "不入库"}
            </Button>
            {it.status === "failed" ? null : (
              <Button icon="edit" onClick={() => setEdit(it)}>
                修改
              </Button>
            )}
            {it.status === "failed" ? null : it.duplicateOf ? (
              <Button onClick={() => approve(it, it.duplicateOf!.bookId)} errorTitle="未能加入">
                作为新格式加入
              </Button>
            ) : null}
            {it.status === "failed" ? null : (
              <Button kind="primary" icon="check" onClick={() => approve(it)} disabled={!it.libraryId} errorTitle="未能入库">
                入库
              </Button>
            )}
          </div>
        </div>
      ))}
      </div>
      {edit ? <IngestEdit it={edit} libs={libs.data ?? []} onClose={() => setEdit(null)} onSaved={(n) => items.set((l) => l?.map((x) => (x.id === n.id ? n : x)))} /> : null}
    </>
  );
}

const ORIGIN: Record<IngestItem["origin"], string> = { download: "下载", inbox: "收件箱", upload: "上传" };

function IngestEdit({ it, libs, onClose, onSaved }: { it: IngestItem; libs: { id: number; name: string; kind: string }[]; onClose: () => void; onSaved: (i: IngestItem) => void }) {
  const [f, setF] = useState({
    libraryId: it.libraryId ?? libs[0]?.id ?? 0,
    title: it.detected.title ?? "",
    authors: it.detected.authors.join("、"),
    series: it.detected.series ?? "",
    seriesIndex: it.detected.seriesIndex != null ? String(it.detected.seriesIndex) : "",
  });
  const save = async () => {
    const n = await api.updateIngest(it.id, {
      libraryId: f.libraryId || undefined,
      title: f.title.trim() || undefined,
      authors: f.authors.split(/[、,，]/).map((x) => x.trim()).filter(Boolean),
      series: f.series.trim() || null,
      seriesIndex: f.seriesIndex ? Number(f.seriesIndex) : null,
    });
    onSaved(n);
    toast("已修改");
    onClose();
  };
  return (
    <Modal title="修改入库信息" onClose={onClose} footer={<><button className="btn" onClick={onClose}>取消</button><Button kind="primary" onClick={save} errorTitle="未能修改">保存</Button></>}>
      <Field label="放入书库">
        <select className="select" value={f.libraryId} onChange={(e) => setF({ ...f, libraryId: Number(e.target.value) })}>
          {libs.map((l) => (
            <option key={l.id} value={l.id}>
              {l.name}
            </option>
          ))}
        </select>
      </Field>
      <Field label="书名">
        <input className="input" value={f.title} onChange={(e) => setF({ ...f, title: e.target.value })} />
      </Field>
      <Field label="作者">
        <input className="input" value={f.authors} onChange={(e) => setF({ ...f, authors: e.target.value })} />
      </Field>
      <div className="grid2">
        <Field label="系列">
          <input className="input" value={f.series} onChange={(e) => setF({ ...f, series: e.target.value })} />
        </Field>
        <Field label="序号">
          <input className="input" inputMode="decimal" value={f.seriesIndex} onChange={(e) => setF({ ...f, seriesIndex: e.target.value })} />
        </Field>
      </div>
    </Modal>
  );
}
