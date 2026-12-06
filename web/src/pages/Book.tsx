// Book details: cover, metadata, files, series, actions (Read / Download / Edit / Scrape / More) at the top. Editing the
// shared store (edit, scrape, refresh, trash, delete) is for admins; everyone can remove the book from their own library.
import { useMemo, useState } from "react";
import { Link, useNavigate, useParams } from "react-router";
import type { Book, Candidate, MetadataField, ProviderResult } from "@shared/api-types";
import { api, ApiError } from "@/api";
import { isAdmin, useMe } from "@/lib/auth";
import { ago, bytes, date, pct } from "@/lib/format";
import { useLoad, useReloadOn, useBack } from "@/lib/hooks";
import { BookCard, Cover, sharedName } from "@/ui/covers";
import { Icon } from "@/ui/icons";
import { Button, confirm, Empty, ErrorState, Field, MenuButton, Modal, Toggle } from "@/ui/kit";
import { HeroSkeleton } from "@/ui/skeleton";
import { toast, toastError } from "@/ui/toast";
import { ShareDialog } from "@/sharing/ShareDialog";
import { removeFromLibrary } from "@/sources/library";

const LANGS: Record<string, string> = { zh: "中文", "zh-CN": "简体中文", "zh-TW": "繁体中文", en: "英文", ja: "日文", ko: "韩文", fr: "法文", de: "德文" };

export function BookPage() {
  const { id } = useParams();
  const bookId = Number(id);
  const me = useMe();
  const nav = useNavigate();
  const back = useBack("/");
  const book = useLoad(() => api.book(bookId), [bookId]);
  useReloadOn(book.reload, (ev) => (ev.type === "library.changed" && ev.bookIds.includes(bookId)) || (ev.type === "progress.updated" && ev.bookId === bookId));
  const series = useLoad(() => (book.data?.series ? api.series(book.data.series.id) : Promise.resolve(null)), [book.data?.series?.id]);
  const [dialog, setDialog] = useState<null | "edit" | "meta" | "collect" | "share">(null);
  const [expanded, setExpanded] = useState(false);
  const b = book.data;
  const admin = isAdmin(me);

  // a link to a book outside my library (or gone from the server) answers 404
  if (book.error instanceof ApiError && book.error.status === 404)
    return <Empty icon="books" title="书库里没有这本书" body="它可能已从你的书库移除，或者链接已经失效。" action={<Link className="btn primary" to="/">回到首页</Link>} />;
  if (book.error) return <ErrorState error={book.error} retry={book.reload} />;
  if (!b) return <HeroSkeleton actions={4} />;

  const authors = b.people.filter((p) => p.role === "author");
  const others = b.people.filter((p) => p.role !== "author");
  const readable = b.files.filter((f) => f.status === "ok");
  const progress = b.progress;

  const setFinished = async (finished: boolean) => {
    await api.setFinished(b.id, finished);
    toast(finished ? "已标记为读完" : "已标记为未读完");
    book.reload();
  };
  const clearProgress = async () => {
    if (!(await confirm({ title: "清除阅读进度？", body: "这本书会回到未读状态，其他设备上的进度也会清除。", ok: "清除" }))) return;
    await api.clearProgress(b.id);
    toast("已清除阅读进度");
    book.reload();
  };
  const remove = async (files: boolean) => {
    const ok = await confirm({
      title: files ? "删除这本书和它的文件？" : "把这本书移到回收站？",
      body: files ? "所有用户的书库都会移除它，文件会从磁盘上删除，不能恢复。" : "所有用户的书库都会移除它，可以在 设置 → 回收站 里恢复。文件不会被删除。",
      ok: files ? "删除文件" : "移到回收站",
    });
    if (!ok) return;
    await api.deleteBook(b.id, files);
    toast(files ? "已删除" : "已移到回收站");
    back();
  };
  const leave = async () => {
    const ok = await confirm({ title: `从书库移除《${b.title}》？`, body: "阅读进度和笔记会保留，之后可以重新加入。", ok: "移除" });
    if (!ok) return;
    await removeFromLibrary({ bookId: b.id });
    toast("已从书库移除", b.title);
    back();
  };
  const refresh = async () => {
    await api.refreshBook(b.id);
    toast("已开始刷新元数据", "锁定的字段不会改动", { label: "查看任务", onClick: () => nav("/tasks") });
  };

  return (
    <div className={book.fresh ? "enter-fade" : undefined}>
      <div className="hero-bg" style={{ background: b.cover?.color ?? "var(--primary-soft)" }} />
      <button className="back" onClick={() => back()}>
        <Icon name="back" size="sm" />
        返回
      </button>
      <div className="hero" style={{ marginTop: 12 }}>
        <Cover cover={b.cover} title={b.title} w={640} shared={sharedName("book", b.id)} progress={progress?.percentage} finished={progress?.finished} />
        <div style={{ minWidth: 0 }}>
          <h1>{b.title}</h1>
          {b.subtitle ? <div className="subtitle">{b.subtitle}</div> : null}
          <div className="people">
            {authors.map((p) => (
              <Link key={p.id} to={`/persons/${p.id}`}>
                {p.name}
              </Link>
            ))}
            {others.map((p) => (
              <span key={`${p.id}-${p.role}`}>
                <Link to={`/persons/${p.id}`}>{p.name}</Link> {ROLE[p.role]}
              </span>
            ))}
          </div>
          <div className="chips" style={{ marginTop: 12 }}>
            {b.series ? (
              <Link className="chip" to={`/series/${b.series.id}`}>
                {b.series.name}
                {b.series.index != null ? ` · 第 ${b.series.index} ${b.unit === "chapter" ? "话" : "卷"}` : ""}
              </Link>
            ) : null}
            {b.formats.map((f) => (
              <span key={f} className="chip">
                {f.toUpperCase()}
              </span>
            ))}
            {b.language ? <span className="chip">{LANGS[b.language] ?? b.language}</span> : null}
            {b.status !== "ok" ? <span className="chip err">{b.status === "missing" ? "文件缺失" : "出错"}</span> : null}
            {b.deletedAt ? <span className="chip warn">在回收站</span> : null}
          </div>
          <div className="actions">
            <Button kind="primary" size="lg" icon="read" disabled={!readable.length} onClick={() => nav(`/read/${b.id}`)}>
              {progress && !progress.finished ? `继续阅读 ${pct(progress.percentage)}` : progress?.finished ? "重新阅读" : "开始阅读"}
            </Button>
            {readable.length === 1 ? (
              <a className="btn lg" href={api.fileDownloadUrl(readable[0].id)} download onClick={() => toast("正在下载", `${readable[0].format.toUpperCase()} · ${bytes(readable[0].size)}`)}>
                <Icon name="download" size="sm" />
                下载
              </a>
            ) : readable.length > 1 ? (
              <MenuButton items={readable.map((f) => ({ label: `${f.format.toUpperCase()} · ${bytes(f.size)}`, icon: "download", onClick: () => window.open(api.fileDownloadUrl(f.id), "_blank") }))}>
                <Icon name="download" size="sm" />
                下载
              </MenuButton>
            ) : null}
            {admin ? (
              <Button size="lg" icon="edit" onClick={() => setDialog("edit")}>
                编辑
              </Button>
            ) : null}
            <Button size="lg" icon="share" onClick={() => setDialog("share")}>
              分享
            </Button>
            {admin ? (
              <Button size="lg" icon="wand" onClick={() => setDialog("meta")}>
                刮削
              </Button>
            ) : null}
            <MenuButton
              items={[
                { label: progress?.finished ? "标记为未读完" : "标记为读完", icon: "check", onClick: () => setFinished(!progress?.finished) },
                { label: "清除阅读进度", icon: "restore", onClick: clearProgress, hidden: !progress },
                { label: "加入书单", icon: "collection", onClick: () => setDialog("collect") },
                { label: "刷新元数据", icon: "refresh", onClick: refresh, hidden: !admin },
                "-",
                { label: "从书库移除", icon: "logout", danger: true, onClick: leave },
                { label: "移到回收站", icon: "trash", danger: true, onClick: () => remove(false), hidden: !admin || !!b.deletedAt },
                { label: "删除书和文件", icon: "trash", danger: true, onClick: () => remove(true), hidden: !admin },
              ]}
            />
          </div>
          {progress ? (
            <div className="small muted" style={{ marginTop: 10 }}>
              {progress.finished ? "已读完" : `已读 ${pct(progress.percentage)}`} · {ago(progress.updatedAt)}
            </div>
          ) : null}
          {b.errorMessage ? (
            <div className="errbox" style={{ marginTop: 14 }}>
              <Icon name="alert" />
              <div className="grow">{b.errorMessage}</div>
            </div>
          ) : null}
        </div>
      </div>

      {b.description ? (
        <section className="section">
          <div className="section-h">
            <h2>简介</h2>
          </div>
          <div className={`desc${expanded ? "" : " clamp"}`} dangerouslySetInnerHTML={{ __html: sanitize(b.description) }} />
          {b.description.length > 220 ? (
            <button className="btn ghost sm" style={{ marginTop: 6 }} onClick={() => setExpanded(!expanded)}>
              {expanded ? "收起" : "展开"}
            </button>
          ) : null}
        </section>
      ) : null}

      {series.data && series.data.books.length > 1 ? (
        <section className="section">
          <div className="section-h">
            <h2>{series.data.name}</h2>
            <Link to={`/series/${series.data.id}`}>查看系列</Link>
          </div>
          <div className="hrow">
            {series.data.books.map((x, i) => (
              <BookCard key={x.id} b={x} i={i} showSeries />
            ))}
          </div>
        </section>
      ) : null}

      <section className="section" style={{ display: "grid", gridTemplateColumns: "repeat(auto-fit, minmax(320px, 1fr))", gap: 18 }}>
        <div className="card pad">
          <div className="section-h">
            <h2>信息</h2>
          </div>
          <dl className="kv">
            {b.publisher ? <><dt>出版社</dt><dd>{b.publisher}</dd></> : null}
            {b.publishedDate ? <><dt>出版日期</dt><dd>{b.publishedDate}</dd></> : null}
            {b.isbn ? <><dt>ISBN</dt><dd className="mono">{b.isbn}</dd></> : null}
            {b.pageCount ? <><dt>页数</dt><dd>{b.pageCount}</dd></> : null}
            {b.kind === "comic" ? <><dt>阅读方向</dt><dd>{b.readingDirection === "rtl" ? "从右到左" : "从左到右"}</dd></> : null}
            <dt>添加时间</dt>
            <dd>{date(b.addedAt)}</dd>
            {b.tags.length ? (
              <>
                <dt>标签</dt>
                <dd className="chips">
                  {b.tags.map((t) => (
                    <Link key={t} className="chip" to={`/search?q=${encodeURIComponent(t)}`}>
                      {t}
                    </Link>
                  ))}
                </dd>
              </>
            ) : null}
            {b.collections.length ? (
              <>
                <dt>书单</dt>
                <dd className="chips">
                  {b.collections.map((c) => (
                    <Link key={c.id} className="chip" to={`/collections/${c.id}`}>
                      {c.name}
                    </Link>
                  ))}
                </dd>
              </>
            ) : null}
            {b.externalIds.length ? (
              <>
                <dt>外部链接</dt>
                <dd className="chips">
                  {b.externalIds.map((x) =>
                    x.url ? (
                      <a key={x.provider} className="chip" href={x.url} target="_blank" rel="noreferrer">
                        {x.provider}
                      </a>
                    ) : (
                      <span key={x.provider} className="chip">
                        {x.provider}: {x.value}
                      </span>
                    ),
                  )}
                </dd>
              </>
            ) : null}
            {b.sourceLinks.length ? (
              <>
                <dt>来源</dt>
                <dd className="chips">
                  {b.sourceLinks.map((s) => (
                    <Link key={s.sourceId + s.itemId} className="chip" to={`/discover/${encodeURIComponent(s.sourceId)}/${encodeURIComponent(s.itemId)}`}>
                      {s.sourceName}
                    </Link>
                  ))}
                </dd>
              </>
            ) : null}
            {b.lockedFields.length ? (
              <>
                <dt>已锁定</dt>
                <dd className="small muted">{b.lockedFields.map((f) => FIELD_NAMES[f] ?? f).join("、")}（刷新元数据时保留）</dd>
              </>
            ) : null}
          </dl>
        </div>
        <div className="card pad">
          <div className="section-h">
            <h2>文件</h2>
          </div>
          {b.files.map((f) => (
            <div key={f.id} className="lrow" style={{ padding: "8px 0" }}>
              <span className="chip">{f.format.toUpperCase()}</span>
              <div className="grow">
                <div className="t mono" title={f.path}>
                  {f.path}
                </div>
                <div className="s">
                  {bytes(f.size)}
                  {f.pageCount ? ` · ${f.pageCount} 页` : ""}
                  {f.status !== "ok" ? ` · ${f.errorMessage ?? (f.status === "missing" ? "文件缺失" : "出错")}` : ""}
                </div>
              </div>
              {f.status === "ok" && readable.length > 1 ? (
                <>
                  <Link className="ibtn" to={`/read/${b.id}?file=${f.id}`} title="用这个文件阅读" aria-label="用这个文件阅读">
                    <Icon name="read" />
                  </Link>
                  <a className="ibtn" href={api.fileDownloadUrl(f.id)} download title="下载" aria-label="下载">
                    <Icon name="download" />
                  </a>
                </>
              ) : null}
            </div>
          ))}
        </div>
      </section>

      {dialog === "edit" ? <EditDialog book={b} onClose={() => setDialog(null)} onSaved={(nb) => book.set(() => nb)} /> : null}
      {dialog === "meta" ? <MetadataDialog book={b} onClose={() => setDialog(null)} onApplied={(nb) => book.set(() => nb)} /> : null}
      {dialog === "share" ? <ShareDialog kind="book" targetId={b.id} title={b.title} onClose={() => setDialog(null)} /> : null}
      {dialog === "collect" ? <CollectDialog book={b} onClose={() => setDialog(null)} onChanged={book.reload} /> : null}
    </div>
  );
}

const ROLE: Record<string, string> = { author: "著", translator: "译", illustrator: "绘", editor: "编" };
const FIELD_NAMES: Record<string, string> = {
  title: "书名", subtitle: "副标题", sortTitle: "排序名", authors: "作者", description: "简介", publisher: "出版社", publishedDate: "出版日期",
  isbn: "ISBN", series: "系列", seriesId: "系列", seriesName: "系列", seriesIndex: "系列序号", tags: "标签", cover: "封面", language: "语言", readingDirection: "阅读方向", people: "人员",
};

/** Descriptions may contain simple HTML from metadata providers; keep text formatting only. */
function sanitize(html: string): string {
  const doc = new DOMParser().parseFromString(html, "text/html");
  const allowed = new Set(["P", "BR", "B", "STRONG", "I", "EM", "UL", "OL", "LI"]);
  const walk = (n: Node) => {
    for (const c of [...n.childNodes]) {
      if (c.nodeType === 1) {
        const el = c as Element;
        walk(el);
        if (!allowed.has(el.tagName)) el.replaceWith(...el.childNodes);
        else [...el.attributes].forEach((a) => el.removeAttribute(a.name));
      } else if (c.nodeType !== 3) c.remove();
    }
  };
  walk(doc.body);
  return doc.body.innerHTML;
}

// ---------- edit ----------
function EditDialog({ book: b, onClose, onSaved }: { book: Book; onClose: () => void; onSaved: (b: Book) => void }) {
  const [f, setF] = useState({
    title: b.title,
    subtitle: b.subtitle ?? "",
    sortTitle: b.sortTitle,
    authors: b.authors.map((a) => a.name).join("、"),
    seriesName: b.series?.name ?? "",
    seriesIndex: b.series?.index != null ? String(b.series.index) : "",
    publisher: b.publisher ?? "",
    publishedDate: b.publishedDate ?? "",
    isbn: b.isbn ?? "",
    language: b.language ?? "",
    readingDirection: b.readingDirection,
    tags: b.tags.join("、"),
    description: b.description ?? "",
  });
  const [coverUrl, setCoverUrl] = useState("");
  const up = (k: keyof typeof f) => (e: React.ChangeEvent<HTMLInputElement | HTMLTextAreaElement | HTMLSelectElement>) => setF({ ...f, [k]: e.target.value });
  const split = (s: string) => s.split(/[、,，;；\n]/).map((x) => x.trim()).filter(Boolean);
  const save = async () => {
    const patch: Record<string, unknown> = {};
    const orig: Record<string, string> = {
      title: b.title, subtitle: b.subtitle ?? "", sortTitle: b.sortTitle, authors: b.authors.map((a) => a.name).join("、"),
      seriesName: b.series?.name ?? "", seriesIndex: b.series?.index != null ? String(b.series.index) : "", publisher: b.publisher ?? "",
      publishedDate: b.publishedDate ?? "", isbn: b.isbn ?? "", language: b.language ?? "", readingDirection: b.readingDirection, tags: b.tags.join("、"), description: b.description ?? "",
    };
    for (const k of Object.keys(f) as (keyof typeof f)[]) {
      if (f[k] === orig[k]) continue;
      const v = f[k].trim();
      if (k === "authors" || k === "tags") patch[k] = split(v);
      else if (k === "seriesIndex") patch[k] = v ? Number(v) : null;
      else if (k === "title" || k === "sortTitle" || k === "readingDirection") patch[k] = v;
      else patch[k] = v || null;
    }
    if (patch.title === "") throw new Error("书名不能为空");
    let nb = b;
    if (Object.keys(patch).length) nb = await api.updateBook(b.id, patch);
    if (coverUrl.trim()) {
      await api.setCoverUrl(b.id, coverUrl.trim());
      nb = await api.book(b.id);
    }
    onSaved(nb);
    toast("已保存", Object.keys(patch).length ? "改过的字段已锁定，刷新元数据时会保留" : undefined);
    onClose();
  };
  const uploadCover = async (file: File) => {
    try {
      await api.uploadCover(b.id, file, "upload");
      onSaved(await api.book(b.id));
      toast("已更换封面");
    } catch (e) {
      toastError("未能更换封面", e);
    }
  };
  return (
    <Modal
      title="编辑信息"
      wide
      onClose={onClose}
      footer={
        <>
          <button className="btn" onClick={onClose}>
            取消
          </button>
          <Button kind="primary" onClick={save} errorTitle="未能保存">
            保存
          </Button>
        </>
      }
    >
      <div className="grid2">
        <Field label="书名">
          <input className="input" value={f.title} onChange={up("title")} />
        </Field>
        <Field label="副标题">
          <input className="input" value={f.subtitle} onChange={up("subtitle")} />
        </Field>
        <Field label="作者" help="多位作者用顿号或逗号分开">
          <input className="input" value={f.authors} onChange={up("authors")} />
        </Field>
        <Field label="排序名">
          <input className="input" value={f.sortTitle} onChange={up("sortTitle")} />
        </Field>
        <Field label="系列">
          <input className="input" value={f.seriesName} onChange={up("seriesName")} placeholder="不属于系列就留空" />
        </Field>
        <Field label="系列序号">
          <input className="input" inputMode="decimal" value={f.seriesIndex} onChange={up("seriesIndex")} />
        </Field>
        <Field label="出版社">
          <input className="input" value={f.publisher} onChange={up("publisher")} />
        </Field>
        <Field label="出版日期" help="例如 2008 或 2008-01-15">
          <input className="input" value={f.publishedDate} onChange={up("publishedDate")} />
        </Field>
        <Field label="ISBN">
          <input className="input" value={f.isbn} onChange={up("isbn")} />
        </Field>
        <Field label="语言" help="例如 zh、en、ja">
          <input className="input" value={f.language} onChange={up("language")} />
        </Field>
        {b.kind === "comic" ? (
          <Field label="阅读方向">
            <select className="select" value={f.readingDirection} onChange={up("readingDirection")}>
              <option value="ltr">从左到右</option>
              <option value="rtl">从右到左（日漫）</option>
            </select>
          </Field>
        ) : null}
        <Field label="标签" help="用顿号或逗号分开">
          <input className="input" value={f.tags} onChange={up("tags")} />
        </Field>
      </div>
      <Field label="简介">
        <textarea className="textarea" rows={5} value={f.description} onChange={up("description")} />
      </Field>
      <div className="grid2">
        <Field label="封面图片地址" help="填写后保存即更换">
          <input className="input" value={coverUrl} onChange={(e) => setCoverUrl(e.target.value)} placeholder="https://…" />
        </Field>
        <Field label="上传封面">
          <div className="row">
            <label className="btn">
              <Icon name="upload" size="sm" />
              选择图片
              <input type="file" accept="image/*" className="sr" onChange={(e) => e.target.files?.[0] && uploadCover(e.target.files[0])} />
            </label>
            {b.cover ? (
              <Button
                kind="ghost"
                onClick={async () => {
                  await api.resetCover(b.id);
                  onSaved(await api.book(b.id));
                  toast("已恢复原来的封面");
                }}
                errorTitle="未能恢复封面"
              >
                恢复书里的封面
              </Button>
            ) : null}
          </div>
        </Field>
      </div>
    </Modal>
  );
}

// ---------- metadata search ----------
const APPLY_FIELDS: [MetadataField, string][] = [
  ["title", "书名"], ["subtitle", "副标题"], ["authors", "作者"], ["description", "简介"], ["publisher", "出版社"], ["publishedDate", "出版日期"],
  ["isbn", "ISBN"], ["series", "系列"], ["tags", "标签"], ["cover", "封面"], ["language", "语言"],
];

function MetadataDialog({ book: b, onClose, onApplied }: { book: Book; onClose: () => void; onApplied: (b: Book) => void }) {
  const [q, setQ] = useState(`${b.title} ${b.authors.map((a) => a.name).join(" ")}`.trim());
  const [results, setResults] = useState<ProviderResult[] | null>(null);
  const [busy, setBusy] = useState(false);
  const [pick, setPick] = useState<Candidate | null>(null);
  const [fields, setFields] = useState<Set<MetadataField>>(new Set());
  const search = async () => {
    setBusy(true);
    setPick(null);
    try {
      setResults((await api.metadataSearch(b.id, { query: q.trim() || undefined })).results);
    } catch (e) {
      toastError("未能搜索元数据", e);
    } finally {
      setBusy(false);
    }
  };
  const choose = (c: Candidate) => {
    setPick(c);
    const has = (k: MetadataField) => {
      const v = k === "cover" ? c.coverUrl : (c as unknown as Record<string, unknown>)[k];
      return v !== null && v !== undefined && !(Array.isArray(v) && !v.length) && v !== "";
    };
    setFields(new Set(APPLY_FIELDS.map(([k]) => k).filter((k) => has(k) && !b.lockedFields.includes(k))));
  };
  const apply = async () => {
    if (!pick) return;
    const nb = await api.metadataApply(b.id, { provider: pick.provider, candidateId: pick.id, fields: [...fields] });
    onApplied(nb);
    toast("已应用元数据", `来自 ${pick.provider}`);
    onClose();
  };
  const total = useMemo(() => results?.reduce((n, r) => n + r.candidates.length, 0) ?? 0, [results]);
  return (
    <Modal
      title={pick ? "选择要使用的字段" : "刮削元数据"}
      wide
      onClose={onClose}
      footer={
        pick ? (
          <>
            <button className="btn" onClick={() => setPick(null)}>
              返回结果
            </button>
            <Button kind="primary" onClick={apply} disabled={!fields.size} errorTitle="未能应用元数据">
              应用 {fields.size} 项
            </Button>
          </>
        ) : undefined
      }
    >
      {!pick ? (
        <>
          <form
            className="row"
            style={{ marginBottom: 14 }}
            onSubmit={(e) => {
              e.preventDefault();
              search();
            }}
          >
            <input className="input" value={q} onChange={(e) => setQ(e.target.value)} placeholder="书名、作者或 ISBN" autoFocus />
            <button className="btn primary" disabled={busy}>
              {busy ? <span className="spin" /> : <Icon name="search" size="sm" />}
              搜索
            </button>
          </form>
          {busy && !results ? <div className="empty small"><span className="spin" /> 正在向各个来源查询…</div> : null}
          {results && !total && !busy ? <Empty icon="search" title="没有找到匹配的书" body="换个关键词，或者直接用书名搜索。" /> : null}
          {results?.map((r) => (
            <div key={r.provider} style={{ marginBottom: 16 }}>
              <div className="row" style={{ marginBottom: 8 }}>
                <span className={`status-dot ${r.ok ? "ok" : "err"}`} />
                <b>{r.providerName}</b>
                <span className="small muted">{r.ok ? `${r.candidates.length} 个结果` : r.error}</span>
              </div>
              <div className="list">
                {r.candidates.map((c) => (
                  <button key={c.id} className="lrow" style={{ border: 0, background: "none", textAlign: "left", width: "100%" }} onClick={() => choose(c)}>
                    {c.coverUrl ? <img src={c.coverUrl} alt="" style={{ width: 44, borderRadius: 5, aspectRatio: "2/3", objectFit: "cover", flex: "none" }} referrerPolicy="no-referrer" /> : <Cover cover={null} title={c.title} w={160} />}
                    <div className="grow">
                      <div className="t">{c.title}</div>
                      <div className="s">{[c.authors.join("、"), c.publisher, c.publishedDate, c.isbn].filter(Boolean).join(" · ")}</div>
                    </div>
                    <span className="chip">{Math.round(c.score * 100)}% 匹配</span>
                  </button>
                ))}
              </div>
            </div>
          ))}
        </>
      ) : (
        <div className="list">
          {APPLY_FIELDS.map(([k, label]) => {
            const v = k === "cover" ? pick.coverUrl : (pick as unknown as Record<string, unknown>)[k];
            const shown = Array.isArray(v) ? v.join("、") : k === "series" && v ? `${(v as { name: string }).name} ${(v as { index: number | null }).index ?? ""}` : (v as string | null);
            if (!shown) return null;
            const on = fields.has(k);
            return (
              <div key={k} className="setrow">
                <div className="grow">
                  <b>
                    {label}
                    {b.lockedFields.includes(k) ? <span className="chip warn" style={{ marginLeft: 8 }}>已锁定</span> : null}
                  </b>
                  <small style={{ display: "-webkit-box", WebkitLineClamp: 3, WebkitBoxOrient: "vertical", overflow: "hidden" }}>{shown}</small>
                </div>
                <Toggle
                  on={on}
                  label={label}
                  onChange={(nv) => {
                    const n = new Set(fields);
                    if (nv) n.add(k);
                    else n.delete(k);
                    setFields(n);
                  }}
                />
              </div>
            );
          })}
        </div>
      )}
    </Modal>
  );
}

// ---------- collections ----------
function CollectDialog({ book: b, onClose, onChanged }: { book: Book; onClose: () => void; onChanged: () => void }) {
  const cols = useLoad(() => api.collections(), []);
  const [name, setName] = useState("");
  const inIds = new Set(b.collections.map((c) => c.id));
  const toggle = async (id: number, on: boolean) => {
    if (on) await api.addToCollection(id, [b.id]);
    else await api.removeFromCollection(id, [b.id]);
    toast(on ? "已加入书单" : "已移出书单");
    onChanged();
    onClose();
  };
  const create = async () => {
    if (!name.trim()) return;
    const c = await api.createCollection({ name: name.trim(), kind: "manual" });
    await api.addToCollection(c.id, [b.id]);
    toast(`已加入新书单「${c.name}」`);
    onChanged();
    onClose();
  };
  return (
    <Modal title="加入书单" onClose={onClose}>
      {cols.error ? <ErrorState error={cols.error} retry={cols.reload} /> : null}
      <div className="list" style={{ marginBottom: 12 }}>
        {cols.data
          ?.filter((c) => c.kind === "manual")
          .map((c) => (
            // the whole row toggles membership, not only the switch
            <div
              key={c.id}
              className="setrow"
              role="button"
              tabIndex={0}
              style={{ cursor: "pointer" }}
              onClick={() => toggle(c.id, !inIds.has(c.id)).catch((e) => toastError("未能修改书单", e))}
              onKeyDown={(e) => {
                if (e.key !== "Enter" && e.key !== " ") return;
                e.preventDefault();
                toggle(c.id, !inIds.has(c.id)).catch((err) => toastError("未能修改书单", err));
              }}
            >
              <div className="grow">
                <b>{c.name}</b>
                <small>{c.bookCount} 本</small>
              </div>
              <span onClick={(e) => e.stopPropagation()}>
                <Toggle on={inIds.has(c.id)} label={c.name} onChange={(v) => toggle(c.id, v).catch((e) => toastError("未能修改书单", e))} />
              </span>
            </div>
          ))}
      </div>
      <form
        className="row"
        onSubmit={(e) => {
          e.preventDefault();
          create().catch((er) => toastError("未能新建书单", er));
        }}
      >
        <input className="input" placeholder="新书单名称" value={name} onChange={(e) => setName(e.target.value)} />
        <button className="btn primary" disabled={!name.trim()}>
          新建并加入
        </button>
      </form>
    </Modal>
  );
}
