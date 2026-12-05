// 书单: manual lists and smart lists (rules), shared or private.
import { useState } from "react";
import { Link, useNavigate, useParams } from "react-router";
import type { Collection, RuleTerm, SmartRule } from "@shared/api-types";
import { api } from "@/api";
import { useLoad, usePaged, useSentinel, useBack } from "@/lib/hooks";
import { BookCard, Cover } from "@/ui/covers";
import { Icon } from "@/ui/icons";
import { Button, confirm, Empty, ErrorState, Field, GridSkeleton, MenuButton, Modal, Segmented, Toggle } from "@/ui/kit";
import { toast } from "@/ui/toast";
import { ShareDialog } from "@/sharing/ShareDialog";

export function Collections() {
  const cols = useLoad(() => api.collections(), []);
  const [edit, setEdit] = useState<Collection | "new" | null>(null);
  return (
    <>
      <div className="ph">
        <h1>书单</h1>
        <div className="actions">
          <Button kind="primary" icon="plus" onClick={() => setEdit("new")}>
            新建书单
          </Button>
        </div>
      </div>
      {cols.error ? <ErrorState error={cols.error} retry={cols.reload} /> : null}
      {!cols.data && !cols.error ? <GridSkeleton n={6} /> : null}
      {cols.data && !cols.data.length ? <Empty icon="collection" title="还没有书单" body="把想一起读的书放进一个书单；智能书单按规则自动收集。" /> : null}
      <div className="bgrid" style={{ gridTemplateColumns: "repeat(auto-fill, minmax(200px, 1fr))" }}>
        {cols.data?.map((c, i) => (
          <Link key={c.id} to={`/collections/${c.id}`} viewTransition className="bcard" style={{ "--i": i } as React.CSSProperties}>
            <div style={{ display: "grid", gridTemplateColumns: "1fr 1fr", gap: 4, aspectRatio: "4/3", padding: 8, borderRadius: 14, background: "var(--card-muted)" }}>
              {[0, 1, 2, 3].map((k) => (c.covers[k] ? <Cover key={k} cover={c.covers[k]} title="" w={160} className="mini" /> : <div key={k} style={{ borderRadius: 6, background: "var(--border)", opacity: 0.5 }} />))}
            </div>
            <div className="t">{c.name}</div>
            <div className="a">
              {c.bookCount} 本{c.kind === "smart" ? " · 智能" : ""}
              {c.shared ? " · 共享" : ""}
            </div>
          </Link>
        ))}
      </div>
      {edit ? <CollectionEdit c={edit === "new" ? null : edit} onClose={() => setEdit(null)} onSaved={cols.reload} /> : null}
    </>
  );
}

export function CollectionPage() {
  const { id } = useParams();
  const cid = Number(id);
  const nav = useNavigate();
  const back = useBack("/collections");
  const cols = useLoad(() => api.collections(), [cid]);
  const c = cols.data?.find((x) => x.id === cid);
  const books = usePaged((offset, limit) => api.books({ collection: cid, offset, limit }), [cid]);
  const sentinel = useSentinel(books.more);
  const [edit, setEdit] = useState(false);
  const [share, setShare] = useState(false);
  const remove = async () => {
    if (!(await confirm({ title: `删除书单「${c?.name}」？`, body: "书单里的书不会被删除。", ok: "删除" }))) return;
    await api.deleteCollection(cid);
    toast("已删除书单");
    nav("/collections");
  };
  return (
    <>
      <button className="back" onClick={() => back()}>
        <Icon name="back" size="sm" />
        返回
      </button>
      <div className="ph">
        <h1>{c?.name ?? "书单"}</h1>
        <div className="actions">
          <Button icon="share" onClick={() => setShare(true)} disabled={!c}>
            分享
          </Button>
          <Button icon="edit" onClick={() => setEdit(true)} disabled={!c}>
            编辑
          </Button>
          <MenuButton items={[{ label: "删除书单", icon: "trash", danger: true, onClick: remove }]} />
        </div>
        {c ? <div className="sub">{`${c.bookCount} 本${c.kind === "smart" ? " · 智能书单，按规则自动收集" : ""}${c.shared ? " · 所有用户可见" : ""}`}</div> : null}
      </div>
      {books.error ? <ErrorState error={books.error} retry={books.reload} /> : null}
      {!books.items ? <GridSkeleton /> : !books.items.length ? <Empty icon="collection" title="书单是空的" body={c?.kind === "smart" ? "没有符合规则的书。" : "在图书详情页的「更多 → 加入书单」添加。"} /> : (
        <div className="bgrid">
          {books.items.map((b, i) => (
            <BookCard key={b.id} b={b} i={i} />
          ))}
        </div>
      )}
      <div ref={sentinel} />
      {share && c ? <ShareDialog kind="collection" targetId={c.id} title={c.name} onClose={() => setShare(false)} /> : null}
      {edit && c ? <CollectionEdit c={c} onClose={() => setEdit(false)} onSaved={() => { cols.reload(); books.reload(); }} /> : null}
    </>
  );
}

const FIELDS: [RuleTerm["field"], string][] = [
  ["tag", "标签"], ["person", "作者"], ["series", "系列"], ["library", "书库"], ["format", "格式"], ["language", "语言"], ["status", "阅读状态"], ["addedWithinDays", "最近几天添加"],
];

function CollectionEdit({ c, onClose, onSaved }: { c: Collection | null; onClose: () => void; onSaved: () => void }) {
  const [name, setName] = useState(c?.name ?? "");
  const [kind, setKind] = useState<Collection["kind"]>(c?.kind ?? "manual");
  const [shared, setShared] = useState(c?.shared ?? false);
  const [terms, setTerms] = useState<RuleTerm[]>(c?.rule?.all ?? [{ field: "tag", op: "is", value: "" }]);
  const libs = useLoad(() => api.libraries(), []);
  const fmts = useLoad(() => api.formats(), []);
  // fields with a fixed set of values get a picker; the rest are typed (tag, author, series, language, days)
  const choices = (f: RuleTerm["field"]): [string, string][] | null =>
    f === "status" ? [["unread", "未读"], ["reading", "在读"], ["finished", "已读"]]
    : f === "library" ? (libs.data ?? []).map((l) => [String(l.id), l.name])
    : f === "format" ? (fmts.data ?? []).map((x) => [x.id, x.label])
    : null;
  const save = async () => {
    if (!name.trim()) throw new Error("请填写书单名称");
    const rule: SmartRule | undefined = kind === "smart" ? { all: terms.filter((t) => String(t.value).trim() !== "") } : undefined;
    if (c) await api.updateCollection(c.id, { name: name.trim(), shared, rule });
    else await api.createCollection({ name: name.trim(), kind, shared, rule });
    toast(c ? "已保存书单" : "已新建书单");
    onSaved();
    onClose();
  };
  const setTerm = (i: number, t: Partial<RuleTerm>) => setTerms(terms.map((x, k) => (k === i ? { ...x, ...t } : x)));
  return (
    <Modal title={c ? "编辑书单" : "新建书单"} onClose={onClose} footer={<><button className="btn" onClick={onClose}>取消</button><Button kind="primary" onClick={save} errorTitle="未能保存书单">保存</Button></>}>
      <Field label="名称">
        <input className="input" value={name} onChange={(e) => setName(e.target.value)} autoFocus />
      </Field>
      {!c ? (
        <div className="field">
          <span>类型</span>
          <Segmented<Collection["kind"]> value={kind} options={[["manual", "手动"], ["smart", "智能（按规则）"]]} onChange={setKind} />
        </div>
      ) : null}
      <div className="setrow">
        <div className="grow">
          <b>共享给所有用户</b>
          <small>其他用户能看到这个书单</small>
        </div>
        <Toggle on={shared} onChange={setShared} label="共享" />
      </div>
      {kind === "smart" ? (
        <div className="field" style={{ marginTop: 10 }}>
          <span>规则（全部满足）</span>
          {terms.map((t, i) => (
            <div key={i} className="row" style={{ marginBottom: 6 }}>
              <select className="select" value={t.field} onChange={(e) => setTerm(i, { field: e.target.value as RuleTerm["field"], value: "" })}>
                {FIELDS.map(([k, l]) => (
                  <option key={k} value={k}>{l}</option>
                ))}
              </select>
              <select className="select" style={{ width: 90 }} value={t.op} onChange={(e) => setTerm(i, { op: e.target.value as RuleTerm["op"] })}>
                <option value="is">是</option>
                <option value="not">不是</option>
              </select>
              {choices(t.field) ? (
                <select className="select" value={String(t.value)} onChange={(e) => setTerm(i, { value: e.target.value })}>
                  <option value="">选择</option>
                  {choices(t.field)!.map(([v, l]) => (
                    <option key={v} value={v}>{l}</option>
                  ))}
                </select>
              ) : (
                <input className="input" value={String(t.value)} onChange={(e) => setTerm(i, { value: t.field === "addedWithinDays" ? Number(e.target.value) || "" : e.target.value })} placeholder="值" />
              )}
              <button className="ibtn" aria-label="删除规则" onClick={() => setTerms(terms.filter((_, k) => k !== i))}>
                <Icon name="close" size="sm" />
              </button>
            </div>
          ))}
          <button className="btn sm ghost" style={{ alignSelf: "flex-start" }} onClick={() => setTerms([...terms, { field: "tag", op: "is", value: "" }])}>
            <Icon name="plus" size="sm" />
            添加条件
          </button>
        </div>
      ) : null}
    </Modal>
  );
}
