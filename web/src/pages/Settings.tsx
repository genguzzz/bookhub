// Settings: Appearance, Account (password, tokens, KOReader), Libraries, Sources, Users, System, Trash.
import { useEffect, useState } from "react";
import { NavLink, useNavigate, useParams, useSearchParams } from "react-router";
import type { ApiToken, Library, LibraryStorage, SourceInfo, SourceInfoWithSettings, SourceSetting } from "@shared/api-types";
import { api } from "@/api";
import { isAdmin, useMe } from "@/lib/auth";
import { ago, bytes, date } from "@/lib/format";
import { useLoad, useReloadOn, useServerEvent } from "@/lib/hooks";
import { getThemePref, setThemePref, type ThemePref } from "@/theme/theme";
import { Cover } from "@/ui/covers";
import { Icon } from "@/ui/icons";
import { Button, confirm, Empty, ErrorState, Field, Modal, Segmented, Toggle } from "@/ui/kit";
import { KvSkeleton, SetRowsSkeleton } from "@/ui/skeleton";
import { toast, toastError } from "@/ui/toast";
import { SourceChip, STATE_LABEL } from "@/sources/parts";
import { ShareList } from "@/sharing/ShareDialog";

const SECTIONS: { id: string; label: string; icon: string; admin?: boolean }[] = [
  { id: "appearance", label: "外观", icon: "palette" },
  { id: "account", label: "账户", icon: "user" },
  { id: "libraries", label: "书库", icon: "library", admin: true },
  { id: "sources", label: "来源", icon: "discover" },
  { id: "users", label: "用户", icon: "person", admin: true },
  { id: "system", label: "系统", icon: "server", admin: true },
  { id: "shares", label: "分享管理", icon: "share" },
  { id: "trash", label: "回收站", icon: "trash" },
];

/** Sections shown this session: the content area fades in only the first time a section opens. */
const seenSections = new Set<string>();

export function SettingsPage() {
  const me = useMe();
  const { section = "appearance" } = useParams();
  const list = SECTIONS.filter((s) => !s.admin || isAdmin(me));
  const first = !seenSections.has(section);
  useEffect(() => {
    seenSections.add(section);
  }, [section]);
  return (
    <>
      <div className="ph">
        <h1>设置</h1>
      </div>
      <div className="settings">
        <nav>
          {list.map((s) => (
            <NavLink key={s.id} to={`/settings/${s.id}`} className={({ isActive }) => `nav-item${isActive || (s.id === "appearance" && section === "appearance") ? " active" : ""}`}>
              <Icon name={s.icon} />
              {s.label}
            </NavLink>
          ))}
        </nav>
        {/* only this content area changes with the section; the title and the section list stay still */}
        <div key={section} className={first ? "enter-fade" : undefined} style={{ minWidth: 0 }}>
          {section === "appearance" ? <Appearance /> : null}
          {section === "account" ? <Account /> : null}
          {section === "libraries" && isAdmin(me) ? <Libraries /> : null}
          {section === "sources" ? <Sources /> : null}
          {section === "users" && isAdmin(me) ? <Users /> : null}
          {section === "system" && isAdmin(me) ? <System /> : null}
          {section === "shares" ? <ShareList /> : null}
          {section === "trash" ? <Trash /> : null}
        </div>
      </div>
    </>
  );
}

function Card({ title, children, action }: { title: string; children: React.ReactNode; action?: React.ReactNode }) {
  return (
    <div className="card pad" style={{ marginBottom: 16 }}>
      <div className="section-h">
        <h2>{title}</h2>
        {action}
      </div>
      {children}
    </div>
  );
}

// ---------- Appearance ----------
function Appearance() {
  const [pref, setPref] = useState<ThemePref>(getThemePref());
  return (
    <Card title="外观">
      <div className="setrow">
        <div className="grow">
          <b>深浅色</b>
          <small>跟随系统时，系统切换深色会自动跟着变</small>
        </div>
        <Segmented<ThemePref>
          value={pref}
          options={[["system", "跟随系统"], ["light", "浅色"], ["dark", "深色"]]}
          onChange={(v) => {
            setPref(v);
            setThemePref(v);
          }}
        />
      </div>
      <div className="setrow">
        <div className="grow">
          <b>阅读设置</b>
          <small>字体、主题、翻页方式在阅读时点屏幕中间 → 设置里调整，会同步到所有设备</small>
        </div>
      </div>
    </Card>
  );
}

// ---------- Account ----------
function Account() {
  const me = useMe();
  const tokens = useLoad(() => api.tokens(), []);
  const kosync = useLoad(() => api.kosyncAccount(), []);
  const [pw, setPw] = useState({ old: "", next: "", again: "" });
  const [ko, setKo] = useState({ username: "", password: "" });
  const [newToken, setNewToken] = useState<{ name: string; token?: string } | null>(null);
  const changePw = async () => {
    if (!pw.old || !pw.next) throw new Error("请填写旧密码和新密码");
    if (pw.next !== pw.again) throw new Error("两次输入的新密码不一样");
    await api.changePassword(pw.old, pw.next);
    setPw({ old: "", next: "", again: "" });
    toast("已修改密码");
  };
  const revoke = async (t: ApiToken) => {
    if (!(await confirm({ title: `撤销「${t.name}」？`, body: t.current ? "这是你现在用的登录，撤销后需要重新登录。" : "使用这个令牌的设备需要重新登录。", ok: "撤销" }))) return;
    await api.deleteToken(t.id);
    toast("已撤销");
    if (t.current) location.assign("/login");
    else tokens.reload();
  };
  return (
    <>
      <Card title={`账户：${me.name}`}>
        <div className="grid2">
          <Field label="旧密码">
            <input className="input" type="password" autoComplete="current-password" value={pw.old} onChange={(e) => setPw({ ...pw, old: e.target.value })} />
          </Field>
          <span />
          <Field label="新密码">
            <input className="input" type="password" autoComplete="new-password" value={pw.next} onChange={(e) => setPw({ ...pw, next: e.target.value })} />
          </Field>
          <Field label="再输入一次新密码">
            <input className="input" type="password" autoComplete="new-password" value={pw.again} onChange={(e) => setPw({ ...pw, again: e.target.value })} />
          </Field>
        </div>
        <Button kind="primary" onClick={changePw} errorTitle="未能修改密码">
          修改密码
        </Button>
      </Card>
      <Card title="登录设备和令牌" action={<Button size="sm" icon="plus" onClick={() => setNewToken({ name: "" })}>新建令牌</Button>}>
        <p className="small muted" style={{ marginTop: -4 }}>令牌可以给 OPDS 阅读器（KOReader、Panels 等）当密码用。</p>
        {tokens.error ? <ErrorState error={tokens.error} retry={tokens.reload} /> : null}
        {tokens.data?.map((t) => (
          <div key={t.id} className="setrow">
            <Icon name={t.kind === "api" ? "key" : "user"} />
            <div className="grow">
              <b>
                {t.name}
                {t.current ? <span className="chip ok" style={{ marginLeft: 8 }}>当前</span> : null}
              </b>
              <small>
                {t.kind === "api" ? "令牌" : "登录"} · 创建于 {date(t.createdAt)}
                {t.lastUsedAt ? ` · ${ago(t.lastUsedAt)}使用` : ""}
              </small>
            </div>
            <Button size="sm" kind="danger" onClick={() => revoke(t)} errorTitle="未能撤销">
              撤销
            </Button>
          </div>
        ))}
      </Card>
      <Card title="KOReader 进度同步">
        <p className="small muted" style={{ marginTop: -4 }}>
          在 KOReader 的「进度同步」里填服务器地址 <span className="mono">{location.origin}/kosync</span> 和下面的账号。
          {kosync.data?.username ? `当前账号：${kosync.data.username}` : "还没有设置。"}
        </p>
        <div className="grid2">
          <Field label="用户名">
            <input className="input" value={ko.username} onChange={(e) => setKo({ ...ko, username: e.target.value })} />
          </Field>
          <Field label="密码">
            <input className="input" type="password" autoComplete="new-password" value={ko.password} onChange={(e) => setKo({ ...ko, password: e.target.value })} />
          </Field>
        </div>
        <Button
          onClick={async () => {
            if (!ko.username || !ko.password) throw new Error("请填写用户名和密码");
            await api.setKosyncAccount(ko.username, ko.password);
            setKo({ username: "", password: "" });
            kosync.reload();
            toast("已保存 KOReader 账号");
          }}
          errorTitle="未能保存"
        >
          保存
        </Button>
      </Card>
      {newToken ? (
        <Modal
          title={newToken.token ? "令牌已创建" : "新建令牌"}
          onClose={() => {
            setNewToken(null);
            tokens.reload();
          }}
          footer={
            newToken.token ? (
              <Button kind="primary" onClick={() => navigator.clipboard.writeText(newToken.token!).then(() => toast("已复制"))}>
                复制令牌
              </Button>
            ) : (
              <Button
                kind="primary"
                onClick={async () => {
                  if (!newToken.name.trim()) throw new Error("请给令牌起个名字");
                  const r = await api.createToken(newToken.name.trim());
                  setNewToken({ name: r.info.name, token: r.token });
                }}
                errorTitle="未能创建令牌"
              >
                创建
              </Button>
            )
          }
        >
          {newToken.token ? (
            <>
              <p className="small muted">这个令牌只显示这一次，请现在复制保存。</p>
              <div className="card pad mono" style={{ wordBreak: "break-all" }}>
                {newToken.token}
              </div>
            </>
          ) : (
            <Field label="名称" help="例如 KOReader、Panels">
              <input className="input" autoFocus value={newToken.name} onChange={(e) => setNewToken({ name: e.target.value })} />
            </Field>
          )}
        </Modal>
      ) : null}
    </>
  );
}

// ---------- Libraries ----------
function Libraries() {
  const libs = useLoad(() => api.libraries(), []);
  useReloadOn(libs.reload, (ev) => ev.type === "library.changed" || ev.type === "library.scan");
  const [edit, setEdit] = useState<Library | "new" | null>(null);
  const remove = async (l: Library) => {
    if (!(await confirm({ title: `移除书库「${l.name}」？`, body: l.storage === "openlist" ? "只从书库里移除记录，网盘里的文件不会被删除。" : "只从书库里移除记录，磁盘上的文件不会被删除。", ok: "移除" }))) return;
    await api.deleteLibrary(l.id);
    toast("已移除书库");
    libs.reload();
  };
  return (
    <Card title="书库" action={<Button size="sm" kind="primary" icon="plus" onClick={() => setEdit("new")}>添加书库</Button>}>
      {libs.error ? <ErrorState error={libs.error} retry={libs.reload} /> : null}
      {!libs.data ? (libs.error ? null : <SetRowsSkeleton n={2} control="buttons" />) : !libs.data.length ? <Empty icon="library" title="还没有书库" body="添加一个放电子书或漫画的文件夹。" /> : null}
      {libs.data?.map((l) => (
        <div key={l.id} className="setrow">
          <Icon name={l.kind === "comic" ? "comic" : "books"} />
          <div className="grow">
            <b>
              {l.name}
              {l.state !== "idle" ? <span className={`chip ${l.state === "scanning" ? "warn" : "err"}`} style={{ marginLeft: 8 }}>{l.state === "scanning" ? "正在扫描" : l.state === "missing_root" ? "文件夹不存在" : "监听出错"}</span> : null}
            </b>
            <small className="mono">{l.storage === "openlist" ? "网盘 · " : ""}{l.rootPath}</small>
            <small>
              {l.bookCount} 本 · {l.storage === "openlist" ? "每 6 小时扫描" : l.watch ? "自动监听文件夹" : "不监听"} · {l.autoImport ? "自动入库" : "需要确认入库"}
              {l.scannedAt ? ` · ${ago(l.scannedAt)}扫描` : ""}
              {l.stateMessage ? ` · ${l.stateMessage}` : ""}
            </small>
          </div>
          <Button size="sm" icon="scan" onClick={async () => { await api.scanLibrary(l.id); toast("已开始扫描"); }} errorTitle="未能扫描">
            扫描
          </Button>
          <Button size="sm" icon="edit" onClick={() => setEdit(l)}>
            修改
          </Button>
          <Button size="sm" kind="danger" onClick={() => remove(l)} errorTitle="未能移除">
            移除
          </Button>
        </div>
      ))}
      {edit ? <LibraryEdit l={edit === "new" ? null : edit} onClose={() => setEdit(null)} onSaved={libs.reload} /> : null}
    </Card>
  );
}

function LibraryEdit({ l, onClose, onSaved }: { l: Library | null; onClose: () => void; onSaved: () => void }) {
  const [f, setF] = useState({ name: l?.name ?? "", kind: l?.kind ?? "ebook", storage: (l?.storage ?? "local") as LibraryStorage, rootPath: l?.rootPath ?? "", watch: l?.watch ?? true, autoImport: l?.autoImport ?? true, namingPattern: l?.namingPattern ?? "" });
  const [browse, setBrowse] = useState(false);
  const save = async () => {
    if (!f.name.trim()) throw new Error("请填写书库名称");
    const watch = f.storage === "openlist" ? false : f.watch;
    if (l) await api.updateLibrary(l.id, { name: f.name.trim(), watch, autoImport: f.autoImport, namingPattern: f.namingPattern || undefined });
    else {
      if (!f.rootPath) throw new Error("请选择文件夹");
      await api.createLibrary({ name: f.name.trim(), kind: f.kind as Library["kind"], storage: f.storage, rootPath: f.rootPath, watch, autoImport: f.autoImport, namingPattern: f.namingPattern || undefined });
    }
    toast(l ? "已保存" : "已添加书库", l ? undefined : "正在扫描文件夹");
    onSaved();
    onClose();
  };
  return (
    <Modal title={l ? "修改书库" : "添加书库"} onClose={onClose} footer={<><button className="btn" onClick={onClose}>取消</button><Button kind="primary" onClick={save} errorTitle="未能保存">{l ? "保存" : "添加并扫描"}</Button></>}>
      <Field label="名称">
        <input className="input" value={f.name} onChange={(e) => setF({ ...f, name: e.target.value })} placeholder="例如 小说、漫画" autoFocus />
      </Field>
      {!l ? (
        <>
          <div className="field">
            <span>类型</span>
            <Segmented value={f.kind} options={[["ebook", "电子书"], ["comic", "漫画"]]} onChange={(v) => setF({ ...f, kind: v })} />
          </div>
          <div className="field">
            <span>存放位置</span>
            <Segmented
              value={f.storage}
              options={[["local", "服务器文件夹"], ["openlist", "网盘（OpenList）"]]}
              onChange={(v) => setF({ ...f, storage: v as LibraryStorage, rootPath: "" })}
            />
          </div>
          <Field label="文件夹">
            <div className="row">
              <input className="input mono" value={f.rootPath} onChange={(e) => setF({ ...f, rootPath: e.target.value })} placeholder={f.storage === "openlist" ? "/115/书库/书籍" : "/srv/books"} />
              <button className="btn" onClick={() => setBrowse(true)}>
                <Icon name="folder" size="sm" />
                选择
              </button>
            </div>
          </Field>
        </>
      ) : (
        <Field label="文件夹">
          <input className="input mono" value={f.rootPath} disabled />
        </Field>
      )}
      <Field label="入库命名规则" help="下载入库时的文件路径，例如 {author}/{title}.{ext}；留空用默认规则">
        <input className="input mono" value={f.namingPattern} onChange={(e) => setF({ ...f, namingPattern: e.target.value })} />
      </Field>
      {f.storage === "openlist" ? (
        <p className="small muted">网盘书库不监听文件夹：每 6 小时自动扫描一次，也可以手动扫描。书的文件只存在网盘里，服务器只保存资料、封面和有限的缓存。</p>
      ) : (
        <div className="setrow">
          <div className="grow">
            <b>监听文件夹</b>
            <small>文件夹里有新文件、改名或删除时自动更新</small>
          </div>
          <Toggle on={f.watch} onChange={(v) => setF({ ...f, watch: v })} label="监听文件夹" />
        </div>
      )}
      <div className="setrow">
        <div className="grow">
          <b>自动入库</b>
          <small>关闭后，下载的文件先放进「待入库」等你确认</small>
        </div>
        <Toggle on={f.autoImport} onChange={(v) => setF({ ...f, autoImport: v })} label="自动入库" />
      </div>
      {browse ? <FolderPicker storage={f.storage} start={f.rootPath || undefined} onPick={(p) => setF({ ...f, rootPath: p, name: f.name || p.split("/").filter(Boolean).pop() || "" })} onClose={() => setBrowse(false)} /> : null}
    </Modal>
  );
}

function FolderPicker({ storage, start, onPick, onClose }: { storage: LibraryStorage; start?: string; onPick: (p: string) => void; onClose: () => void }) {
  const [path, setPath] = useState<string | undefined>(start);
  const dir = useLoad(() => api.dirs(path, storage), [path, storage]);
  return (
    <Modal
      title="选择文件夹"
      onClose={onClose}
      footer={
        <>
          <button className="btn" onClick={onClose}>
            取消
          </button>
          <button
            className="btn primary"
            disabled={!dir.data}
            onClick={() => {
              onPick(dir.data!.path);
              onClose();
            }}
          >
            选这个文件夹
          </button>
        </>
      }
    >
      <div className="mono small" style={{ marginBottom: 10 }}>{dir.data?.path ?? path ?? "/"}</div>
      {dir.error ? <ErrorState error={dir.error} retry={dir.reload} /> : null}
      <div className="list" style={{ maxHeight: 360, overflowY: "auto" }}>
        {dir.data?.parent ? (
          <button className="lrow" style={{ border: 0, background: "none", width: "100%" }} onClick={() => setPath(dir.data!.parent!)}>
            <Icon name="back" />
            <div className="grow t">上一级</div>
          </button>
        ) : null}
        {dir.data?.dirs.map((d) => (
          <button key={d} className="lrow" style={{ border: 0, background: "none", width: "100%" }} onClick={() => setPath(`${dir.data!.path.replace(/\/$/, "")}/${d}`)}>
            <Icon name="folder" />
            <div className="grow t" style={{ textAlign: "left" }}>{d}</div>
            <Icon name="chevron" size="sm" />
          </button>
        ))}
        {dir.data && !dir.data.dirs.length ? <div className="small muted" style={{ padding: 12 }}>没有子文件夹</div> : null}
      </div>
    </Modal>
  );
}

// ---------- Sources ----------
function Sources() {
  const me = useMe();
  const [params] = useSearchParams();
  const sources = useLoad(() => api.sources(), []);
  const [open, setOpen] = useState<string | null>(params.get("source"));
  const [script, setScript] = useState("");
  useServerEvent((ev) => {
    if (ev.type === "source.status") sources.set((l) => l?.map((s) => (s.id === ev.sourceId ? { ...s, status: ev.status } : s)));
  });
  return (
    <>
      <Card title="来源">
        <p className="small muted" style={{ marginTop: -4 }}>在线找书和下载用的来源。每个来源单独显示状态和需要你处理的事。</p>
        {sources.error ? <ErrorState error={sources.error} retry={sources.reload} /> : null}
        {!sources.data && !sources.error ? <SetRowsSkeleton n={4} control="toggle" /> : null}
        {sources.data?.map((s) => (
          <SourceRow key={s.id} s={s} open={open === s.id} toggle={() => setOpen(open === s.id ? null : s.id)} onChanged={sources.reload} admin={isAdmin(me)} />
        ))}
      </Card>
      {isAdmin(me) ? (
        <Card title="安装漫画来源脚本">
          <p className="small muted" style={{ marginTop: -4 }}>填写 Venera 来源脚本的地址（.js）。脚本在沙箱里运行，安装后出现在上面的列表里。</p>
          <div className="row">
            <input className="input mono" value={script} onChange={(e) => setScript(e.target.value)} placeholder="https://…/source.js" />
            <Button
              kind="primary"
              onClick={async () => {
                if (!/^https?:\/\//.test(script.trim())) throw new Error("请填写 http(s) 地址");
                const s = await api.installScript(script.trim());
                setScript("");
                toast(`已安装「${s.name}」`);
                sources.reload();
              }}
              errorTitle="未能安装脚本"
            >
              安装
            </Button>
          </div>
        </Card>
      ) : null}
    </>
  );
}

function SourceRow({ s, open, toggle, onChanged, admin }: { s: SourceInfo; open: boolean; toggle: () => void; onChanged: () => void; admin: boolean }) {
  return (
    <div style={{ borderBottom: "1px solid var(--border)" }}>
      <div className="setrow" style={{ borderBottom: 0, cursor: "pointer" }} onClick={toggle}>
        <Icon name={s.kind === "comic" ? "comic" : "books"} />
        <div className="grow">
          <b>
            {s.name} <SourceChip s={s} />
          </b>
          <small>
            {s.kind === "comic" ? "漫画" : "电子书"} · {s.id} · v{s.version}
            {s.status.message ? ` · ${s.status.message}` : ""}
          </small>
        </div>
        {admin ? (
          <span onClick={(e) => e.stopPropagation()}>
            <Toggle
              on={s.enabled}
              label="启用"
              onChange={async (v) => {
                try {
                  await api.setSourceEnabled(s.id, v);
                  toast(v ? `已启用「${s.name}」` : `已停用「${s.name}」`);
                  onChanged();
                } catch (e) {
                  toastError("未能修改", e);
                }
              }}
            />
          </span>
        ) : null}
        <span style={{ transform: open ? "rotate(90deg)" : "none", transition: "transform 200ms var(--ease)", display: "inline-flex" }}>
          <Icon name="chevron" size="sm" />
        </span>
      </div>
      {open ? <SourceDetailPanel id={s.id} admin={admin} onChanged={onChanged} /> : null}
    </div>
  );
}

function SourceDetailPanel({ id, admin, onChanged }: { id: string; admin: boolean; onChanged: () => void }) {
  const d = useLoad(() => api.source(id), [id]);
  const [values, setValues] = useState<Record<string, string | null>>({});
  const nav = useNavigate();
  useEffect(() => setValues({}), [d.data]);
  useServerEvent((ev) => {
    if (ev.type === "source.status" && ev.sourceId === id) d.set((x) => (x ? { ...x, status: ev.status } : x));
  });
  if (d.error) return <div style={{ padding: "0 0 14px" }}><ErrorState error={d.error} retry={d.reload} /></div>;
  if (!d.data) return <div style={{ padding: "0 0 14px 34px" }}><SetRowsSkeleton n={2} icon={false} /></div>;
  const s: SourceInfoWithSettings = d.data;
  const run = async (actionId: string, label: string) => {
    const st = await api.sourceAction(id, actionId);
    toast(`已${label}`, `${STATE_LABEL[st.state]}${st.message ? `：${st.message}` : ""}`);
    d.reload();
    onChanged();
  };
  const save = async () => {
    await api.saveSourceSettings(id, values);
    toast("已保存设置");
    d.reload();
    onChanged();
  };
  const changed = Object.keys(values).length > 0;
  return (
    <div style={{ padding: "0 0 16px 34px", animation: "page-in 220ms var(--ease)" }}>
      {s.status.actions.length && admin ? (
        <div className="row" style={{ flexWrap: "wrap", marginBottom: 12 }}>
          {s.status.actions.map((a) => (
            <Button key={a.id} size="sm" kind={a.destructive ? "danger" : undefined} onClick={() => run(a.id, a.label)} errorTitle={`未能${a.label}`}>
              {a.label}
            </Button>
          ))}
          <Button size="sm" kind="ghost" onClick={() => nav(`/discover?source=${encodeURIComponent(id)}${s.kind === "comic" ? "&kind=comic" : ""}`)}>
            去找书
          </Button>
        </div>
      ) : null}
      {s.status.details.length || s.hosts.length ? (
        <dl className="kv" style={{ marginBottom: 12 }}>
          {s.status.details.map((x) => (
            <Fragment2 key={x.label} k={x.label} v={x.value} />
          ))}
          {s.hosts.length ? <Fragment2 k="网站" v={s.hosts.join("、")} /> : null}
          {s.status.checkedAt ? <Fragment2 k="检查时间" v={ago(s.status.checkedAt)} /> : null}
        </dl>
      ) : null}
      {s.settings.length ? (
        <>
          {s.settings.map((f) => (
            <SettingField key={f.key} f={f} value={values[f.key]} disabled={!admin} onChange={(v) => setValues({ ...values, [f.key]: v })} />
          ))}
          {admin ? (
            <div className="row">
              <Button kind="primary" size="sm" onClick={save} disabled={!changed} errorTitle="未能保存设置">
                保存设置
              </Button>
              {id.startsWith("venera:") ? (
                <Button
                  size="sm"
                  kind="danger"
                  onClick={async () => {
                    if (!(await confirm({ title: `删除来源「${s.name}」？`, body: "已下载的漫画不受影响。", ok: "删除" }))) return;
                    await api.removeSource(id);
                    toast("已删除来源");
                    onChanged();
                  }}
                  errorTitle="未能删除"
                >
                  删除来源
                </Button>
              ) : null}
            </div>
          ) : null}
        </>
      ) : null}
    </div>
  );
}

function Fragment2({ k, v }: { k: string; v: string }) {
  return (
    <>
      <dt>{k}</dt>
      <dd>{v}</dd>
    </>
  );
}

function SettingField({ f, value, onChange, disabled }: { f: SourceSetting; value: string | null | undefined; onChange: (v: string | null) => void; disabled: boolean }) {
  const cur = value !== undefined ? value : f.value;
  if (f.type === "bool")
    return (
      <div className="setrow">
        <div className="grow">
          <b>{f.label}</b>
          {f.help ? <small>{f.help}</small> : null}
        </div>
        <Toggle on={cur === "true"} disabled={disabled} label={f.label} onChange={(v) => onChange(v ? "true" : "false")} />
      </div>
    );
  return (
    <Field label={f.label} help={f.help}>
      {f.type === "select" ? (
        <select className="select" disabled={disabled} value={cur ?? ""} onChange={(e) => onChange(e.target.value || null)}>
          <option value="">（默认）</option>
          {f.options?.map((o) => (
            <option key={o.value} value={o.value}>
              {o.label}
            </option>
          ))}
        </select>
      ) : (
        <input
          className="input"
          disabled={disabled}
          type={f.type === "password" ? "password" : f.type === "number" ? "number" : "text"}
          autoComplete="off"
          value={cur ?? ""}
          placeholder={f.type === "password" && f.set ? "已设置，留空不修改" : undefined}
          onChange={(e) => onChange(e.target.value === "" ? null : e.target.value)}
        />
      )}
    </Field>
  );
}

// ---------- Users ----------
function Users() {
  const me = useMe();
  const users = useLoad(() => api.adminUsers(), []);
  const [f, setF] = useState({ name: "", password: "", role: "user" as "user" | "admin" });
  const add = async () => {
    if (!f.name.trim() || !f.password) throw new Error("请填写用户名和密码");
    await api.adminCreateUser({ name: f.name.trim(), password: f.password, role: f.role });
    setF({ name: "", password: "", role: "user" });
    toast("已添加用户");
    users.reload();
  };
  return (
    <>
      <Card title="用户">
        {users.error ? <ErrorState error={users.error} retry={users.reload} /> : null}
        {users.data?.map((u) => (
          <div key={u.id} className="setrow">
            <Icon name="user" />
            <div className="grow">
              <b>
                {u.name}
                {u.role === "admin" ? <span className="chip" style={{ marginLeft: 8 }}>管理员</span> : null}
              </b>
              <small>创建于 {date(u.createdAt)}</small>
            </div>
            {u.id !== me.id ? (
              <Button
                size="sm"
                kind="danger"
                onClick={async () => {
                  if (!(await confirm({ title: `删除用户「${u.name}」？`, body: "这个用户的阅读进度、笔记和书单会一起删除。", ok: "删除" }))) return;
                  await api.adminDeleteUser(u.id);
                  toast("已删除用户");
                  users.reload();
                }}
                errorTitle="未能删除"
              >
                删除
              </Button>
            ) : null}
          </div>
        ))}
      </Card>
      <Card title="添加用户">
        <div className="grid2">
          <Field label="用户名">
            <input className="input" value={f.name} onChange={(e) => setF({ ...f, name: e.target.value })} />
          </Field>
          <Field label="密码">
            <input className="input" type="password" autoComplete="new-password" value={f.password} onChange={(e) => setF({ ...f, password: e.target.value })} />
          </Field>
        </div>
        <div className="row">
          <Segmented<"user" | "admin"> value={f.role} options={[["user", "普通用户"], ["admin", "管理员"]]} onChange={(r) => setF({ ...f, role: r })} />
          <Button kind="primary" onClick={add} errorTitle="未能添加用户">
            添加
          </Button>
        </div>
      </Card>
    </>
  );
}

// ---------- System ----------
function System() {
  const sys = useLoad(() => api.system(), []);
  const d = sys.data;
  return (
    <Card
      title="系统"
      action={
        <Button
          size="sm"
          icon="trash"
          onClick={async () => {
            const r = await api.clearCache();
            toast("已清理缓存", `释放了 ${bytes(r.freed)}`);
            sys.reload();
          }}
          errorTitle="未能清理缓存"
        >
          清理缓存
        </Button>
      }
    >
      {sys.error ? <ErrorState error={sys.error} retry={sys.reload} /> : null}
      {!d ? (sys.error ? null : <KvSkeleton n={9} />) : (
        <dl className="kv">
          <dt>版本</dt>
          <dd>{d.version}</dd>
          <dt>启动时间</dt>
          <dd>{date(d.startedAt)}</dd>
          <dt>数据目录</dt>
          <dd className="mono">{d.dataDir}</dd>
          <dt>数据库</dt>
          <dd>{bytes(d.dbSize)}</dd>
          <dt>封面</dt>
          <dd>{bytes(d.coversSize)}</dd>
          <dt>缓存</dt>
          <dd>{bytes(d.cacheSize)}</dd>
          <dt>剩余空间</dt>
          <dd>{bytes(d.freeDisk)}</dd>
          <dt>FlareSolverr</dt>
          <dd>{d.flaresolverr.configured ? <span className="chip ok">已配置</span> : <span className="chip warn">未配置</span>}</dd>
          <dt>代理</dt>
          <dd>{d.proxy ? <span className="chip ok">已使用</span> : <span className="chip">直连</span>}</dd>
        </dl>
      )}
    </Card>
  );
}

// ---------- Trash ----------
function Trash() {
  const me = useMe();
  const trash = useLoad(() => api.trash({ limit: 200 }), []);
  const items = trash.data?.items ?? [];
  return (
    <Card
      title="回收站"
      action={
        isAdmin(me) && items.length ? (
          <Button
            size="sm"
            kind="danger"
            onClick={async () => {
              if (!(await confirm({ title: "清空回收站？", body: "书会从书库里彻底删除，用户删除的书的文件也会从磁盘删除。", ok: "清空" }))) return;
              await api.purgeTrash();
              toast("已清空回收站");
              trash.reload();
            }}
            errorTitle="未能清空"
          >
            清空
          </Button>
        ) : undefined
      }
    >
      {trash.error ? <ErrorState error={trash.error} retry={trash.reload} /> : null}
      {!trash.data ? (trash.error ? null : <SetRowsSkeleton n={3} control="buttons" />) : !items.length ? <Empty icon="trash" title="回收站是空的" /> : null}
      {items.map((b) => (
        <div key={b.id} className="setrow">
          <div style={{ width: 40 }}>
            <Cover cover={b.cover} title={b.title} w={160} />
          </div>
          <div className="grow">
            <b>{b.title}</b>
            <small>删除于 {ago(b.deletedAt)}</small>
          </div>
          <Button
            size="sm"
            icon="restore"
            onClick={async () => {
              await api.restore(b.id);
              toast("已恢复", b.title);
              trash.reload();
            }}
            errorTitle="未能恢复"
          >
            恢复
          </Button>
        </div>
      ))}
    </Card>
  );
}
