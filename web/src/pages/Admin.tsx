// Admin console (docs/MULTIUSER.md §4): its own frame outside the reading app's shell — overview (stats, a 30-day
// chart, the most added books), users (quota, disable, reset password, delete, create) and invite codes (batch create,
// status, who registered). Admins only; anyone else is sent to the home page.
import { useState } from "react";
import { Link, Navigate, NavLink, useParams } from "react-router";
import type { AdminStats, AdminUser, Invite, Quota } from "@shared/api-types";
import { api } from "@/api";
import { isAdmin, useMe } from "@/lib/auth";
import { ago, bytes, date } from "@/lib/format";
import { useLoad } from "@/lib/hooks";
import { ThemeButton } from "@/layout/Shell";
import { Icon } from "@/ui/icons";
import { Button, confirm, Empty, ErrorState, Field, MenuButton, Modal, Segmented } from "@/ui/kit";
import { Block, Text } from "@/ui/skeleton";
import { toast } from "@/ui/toast";

const TABS = [
  { id: "", label: "概览", icon: "home" },
  { id: "users", label: "用户", icon: "person" },
  { id: "invites", label: "邀请码", icon: "key" },
];

export function AdminPage() {
  const me = useMe();
  const { tab = "" } = useParams();
  if (!isAdmin(me)) return <Navigate to="/" replace />;
  return (
    <div className="admin">
      <header className="admin-top">
        <div className="brand">
          <img className="logo" src="/icon-192.png" alt="" />
          书库<span className="admin-tag">管理后台</span>
        </div>
        <nav className="tabs admin-tabs">
          {TABS.map((t) => (
            <NavLink key={t.id} to={`/admin${t.id ? `/${t.id}` : ""}`} end className={({ isActive }) => (isActive ? "on" : "")}>
              <Icon name={t.icon} size="sm" />
              {t.label}
            </NavLink>
          ))}
        </nav>
        <span className="spacer" />
        <ThemeButton />
        <Link className="btn sm" to="/">
          <Icon name="back" size="sm" />
          返回书库
        </Link>
      </header>
      <main className="admin-main" key={tab}>
        {tab === "" ? <Overview /> : tab === "users" ? <Users /> : tab === "invites" ? <Invites /> : <Navigate to="/admin" replace />}
      </main>
    </div>
  );
}

// ---------- overview ----------
function Overview() {
  const st = useLoad(() => api.adminStats(), []);
  const d = st.data;
  if (st.error) return <ErrorState error={st.error} retry={st.reload} />;
  if (!d)
    return (
      <>
        <div className="stat-grid">{Array.from({ length: 6 }, (_, i) => <Block key={i} h={92} r={12} />)}</div>
        <Block h={260} r={12} style={{ marginTop: 16 }} />
      </>
    );
  const cards: [string, string, string?][] = [
    ["用户", String(d.users), `近 7 天新增 ${d.registrations7d}`],
    ["近 7 天活跃", String(d.activeUsers7d), "打开过书库的用户"],
    ["服务器藏书", `${d.storeWorks} 部`, `${d.storeBooks} 本或话`],
    ["占用空间", bytes(d.storeBytes)],
    ["个人书库合计", `${d.personalBooks} 本`, "各用户书库里的书相加"],
    ["近 7 天下载", String(d.downloads7d)],
  ];
  return (
    <div className={st.fresh ? "enter-fade" : undefined}>
      <div className="stat-grid">
        {cards.map(([label, value, sub]) => (
          <div key={label} className="card stat">
            <span>{label}</span>
            <b>{value}</b>
            {sub ? <small>{sub}</small> : null}
          </div>
        ))}
      </div>
      <DailyChart daily={d.daily} />
      <div className="card pad" style={{ marginTop: 16 }}>
        <div className="section-h">
          <h2>最多人加入书库的书</h2>
        </div>
        {!d.topBooks.length ? <div className="small faint">还没有用户加入书。</div> : null}
        {d.topBooks.map((b, i) => (
          <div key={b.bookId} className="top-book">
            <span className="rank">{i + 1}</span>
            <span className="grow">{b.title}</span>
            <span className="meter">
              <i style={{ width: `${(b.users / Math.max(1, d.topBooks[0].users)) * 100}%` }} />
            </span>
            <span className="small muted nowrap">{b.users} 人</span>
          </div>
        ))}
      </div>
    </div>
  );
}

type Metric = "registrations" | "activeUsers" | "downloads";
const METRIC: Record<Metric, [string, string]> = { registrations: ["注册", "人"], activeUsers: ["活跃用户", "人"], downloads: ["下载", "次"] };

/** One metric of the last 30 days as columns (plain SVG); the metric is picked above it. */
function DailyChart({ daily }: { daily: AdminStats["daily"] }) {
  const [m, setM] = useState<Metric>("activeUsers");
  const vals = daily.map((x) => x[m]);
  const max = Math.max(1, ...vals);
  const top = max <= 4 ? max : Math.ceil(max / 5) * 5; // a round value for the top grid line
  const total = vals.reduce((a, b) => a + b, 0);
  const W = 600;
  const H = 160;
  const slot = W / Math.max(1, daily.length);
  const day = (s: string) => `${Number(s.slice(5, 7))}月${Number(s.slice(8, 10))}日`;
  return (
    <div className="card pad" style={{ marginTop: 16 }}>
      <div className="section-h" style={{ flexWrap: "wrap" }}>
        <h2>近 30 天</h2>
        <Segmented<Metric> value={m} options={(Object.keys(METRIC) as Metric[]).map((k) => [k, METRIC[k][0]])} onChange={setM} />
      </div>
      <div className="small muted" style={{ marginBottom: 8 }}>
        {m === "activeUsers" ? `单日最多 ${Math.max(0, ...vals)} 人` : `合计 ${total} ${METRIC[m][1]}`}
      </div>
      <div className="chart">
        <span className="chart-y">{top}</span>
        <svg viewBox={`0 0 ${W} ${H}`} preserveAspectRatio="none" role="img" aria-label={`近 30 天${METRIC[m][0]}`}>
          <line x1="0" x2={W} y1="0.5" y2="0.5" className="grid" />
          <line x1="0" x2={W} y1={H / 2} y2={H / 2} className="grid" />
          <line x1="0" x2={W} y1={H - 0.5} y2={H - 0.5} className="base" />
          {daily.map((x, i) => {
            const h = (x[m] / top) * H;
            return (
              <g key={x.date}>
                <rect x={i * slot} y={0} width={slot} height={H} className="hit">
                  <title>{`${day(x.date)} · ${x[m]} ${METRIC[m][1]}`}</title>
                </rect>
                {x[m] ? <rect x={i * slot + slot * 0.18} y={H - h} width={slot * 0.64} height={h} rx={2} className="col" /> : null}
              </g>
            );
          })}
        </svg>
        <div className="chart-x">
          <span>{daily[0] ? day(daily[0].date) : ""}</span>
          <span>{daily[15] ? day(daily[15].date) : ""}</span>
          <span>{daily.length ? day(daily[daily.length - 1].date) : ""}</span>
        </div>
      </div>
    </div>
  );
}

// ---------- users ----------
export function QuotaBar({ q }: { q: Quota }) {
  const full = q.limit !== null && q.used >= q.limit;
  return (
    <span className="quota">
      <span className="nowrap">
        {q.used} / {q.limit ?? "不限"}
      </span>
      {q.limit !== null ? (
        <span className={`meter${full ? " full" : ""}`}>
          <i style={{ width: `${Math.min(100, (q.used / Math.max(1, q.limit)) * 100)}%` }} />
        </span>
      ) : null}
    </span>
  );
}

function Users() {
  const me = useMe();
  const users = useLoad(() => api.adminUsers(), []);
  const [dlg, setDlg] = useState<{ kind: "quota" | "password"; u: AdminUser } | "create" | null>(null);
  const update = (u: AdminUser) => users.set((list) => list?.map((x) => (x.id === u.id ? u : x)));
  const toggle = async (u: AdminUser) => {
    if (!u.disabled && !(await confirm({ title: `停用「${u.name}」？`, body: "停用后这个用户会退出所有设备，不能再登录；书库和阅读记录都会保留。", ok: "停用" }))) return;
    update(await api.adminUpdateUser(u.id, { disabled: !u.disabled }));
    toast(u.disabled ? "已启用" : "已停用", u.name);
  };
  const remove = async (u: AdminUser) => {
    if (!(await confirm({ title: `删除用户「${u.name}」？`, body: "这个用户的书库、阅读进度、笔记和书单会一起删除，不能恢复。服务器上的书不受影响。", ok: "删除" }))) return;
    await api.adminDeleteUser(u.id);
    users.set((list) => list?.filter((x) => x.id !== u.id));
    toast("已删除用户", u.name);
  };
  return (
    <>
      <div className="ph">
        <h1>用户</h1>
        <div className="actions">
          <Button kind="primary" icon="plus" onClick={() => setDlg("create")}>
            添加用户
          </Button>
        </div>
      </div>
      {users.error ? <ErrorState error={users.error} retry={users.reload} /> : null}
      {!users.data && !users.error ? <TableSkeleton /> : null}
      {users.data ? (
        <div className={`card atable-wrap${users.fresh ? " enter-fade" : ""}`}>
          <table className="atable">
            <thead>
              <tr>
                <th>用户</th>
                <th>角色</th>
                <th>作品 / 额度</th>
                <th>最近活跃</th>
                <th>邀请码</th>
                <th>创建时间</th>
                <th aria-label="操作" />
              </tr>
            </thead>
            <tbody>
              {users.data.map((u) => (
                <tr key={u.id} className={u.disabled ? "off" : undefined}>
                  <td className="who">
                    <b>{u.name}{u.id === me.id ? <span className="faint">（我）</span> : null}</b>
                    {u.email ? <small>{u.email}</small> : null}
                  </td>
                  <td data-label="角色">
                    <span className="chips">
                      <span className={`chip${u.role === "admin" ? " on" : ""}`}>{u.role === "admin" ? "管理员" : "用户"}</span>
                      {u.disabled ? <span className="chip err">已停用</span> : null}
                    </span>
                  </td>
                  <td data-label="作品 / 额度" title={`在读 ${u.stats.reading} · 读完 ${u.stats.finished} · 笔记 ${u.stats.annotations} · 下载 ${u.stats.downloads}`}>
                    <QuotaBar q={u.quota} />
                  </td>
                  <td data-label="最近活跃" className="nowrap">{u.lastSeenAt ? ago(u.lastSeenAt) : <span className="faint">从未</span>}</td>
                  <td data-label="邀请码">{u.invite ? <span className="mono" title={u.invite.note ?? undefined}>{u.invite.code}</span> : <span className="faint">—</span>}</td>
                  <td data-label="创建时间" className="nowrap">{date(u.createdAt).split(" ")[0]}</td>
                  <td className="act">
                    <MenuButton
                      label={`${u.name} 的操作`}
                      items={[
                        { label: "设置额度", icon: "books", onClick: () => setDlg({ kind: "quota", u }) },
                        { label: "重置密码", icon: "key", onClick: () => setDlg({ kind: "password", u }) },
                        { label: u.disabled ? "启用" : "停用", icon: u.disabled ? "play" : "stop", onClick: () => toggle(u), hidden: u.id === me.id },
                        "-",
                        { label: "删除", icon: "trash", danger: true, onClick: () => remove(u), hidden: u.id === me.id },
                      ]}
                    />
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      ) : null}
      {dlg === "create" ? <CreateUser onClose={() => setDlg(null)} onCreated={(u) => users.set((l) => [...(l ?? []), u])} /> : null}
      {dlg && dlg !== "create" && dlg.kind === "quota" ? <QuotaDialog u={dlg.u} onClose={() => setDlg(null)} onSaved={update} /> : null}
      {dlg && dlg !== "create" && dlg.kind === "password" ? <PasswordDialog u={dlg.u} onClose={() => setDlg(null)} /> : null}
    </>
  );
}

function TableSkeleton() {
  return (
    <div className="card pad">
      {Array.from({ length: 5 }, (_, i) => (
        <div key={i} className="setrow">
          <div className="grow">
            <Text w="30%" />
          </div>
          <Text w={120} />
        </div>
      ))}
    </div>
  );
}

/** Quota input: a number of works, or unlimited. "" in `n` with limited = the server default (create only). */
function QuotaInput({ unlimited, setUnlimited, n, setN, help }: { unlimited: boolean; setUnlimited: (v: boolean) => void; n: string; setN: (v: string) => void; help?: string }) {
  return (
    <Field label="额度（部作品）" help={help}>
      <div className="row">
        <Segmented<"n" | "inf"> value={unlimited ? "inf" : "n"} options={[["n", "限额"], ["inf", "不限"]]} onChange={(v) => setUnlimited(v === "inf")} />
        {!unlimited ? <input className="input" style={{ maxWidth: 140 }} inputMode="numeric" value={n} onChange={(e) => setN(e.target.value.replace(/\D/g, ""))} placeholder="默认" /> : null}
      </div>
    </Field>
  );
}

function QuotaDialog({ u, onClose, onSaved }: { u: AdminUser; onClose: () => void; onSaved: (u: AdminUser) => void }) {
  const [unlimited, setUnlimited] = useState(u.quota.limit === null);
  const [n, setN] = useState(u.quota.limit !== null ? String(u.quota.limit) : "200");
  const save = async () => {
    if (!unlimited && !n) throw new Error("请填写额度");
    onSaved(await api.adminUpdateUser(u.id, { quota: unlimited ? null : Number(n) }));
    toast("已设置额度", `${u.name}：${unlimited ? "不限" : `${n} 部作品`}`);
    onClose();
  };
  return (
    <Modal title={`设置「${u.name}」的额度`} onClose={onClose} footer={<><button className="btn" onClick={onClose}>取消</button><Button kind="primary" onClick={save} errorTitle="未能设置额度">保存</Button></>}>
      <p className="small muted" style={{ marginTop: 0 }}>现在书库里有 {u.quota.used} 部作品。额度低于这个数时，已有的书会保留，只是不能再加入新书。</p>
      <QuotaInput unlimited={unlimited} setUnlimited={setUnlimited} n={n} setN={setN} />
    </Modal>
  );
}

function PasswordDialog({ u, onClose }: { u: AdminUser; onClose: () => void }) {
  const [pw, setPw] = useState("");
  const save = async () => {
    if (pw.length < 6) throw new Error("密码至少 6 位");
    await api.adminUpdateUser(u.id, { password: pw });
    toast("已重置密码", u.name);
    onClose();
  };
  return (
    <Modal title={`重置「${u.name}」的密码`} onClose={onClose} footer={<><button className="btn" onClick={onClose}>取消</button><Button kind="primary" onClick={save} errorTitle="未能重置密码">重置</Button></>}>
      <Field label="新密码" help="至少 6 位。把新密码告诉对方，对方登录后可以在 设置 → 账户 里修改。">
        <input className="input" type="text" autoComplete="off" autoFocus value={pw} onChange={(e) => setPw(e.target.value)} />
      </Field>
    </Modal>
  );
}

function CreateUser({ onClose, onCreated }: { onClose: () => void; onCreated: (u: AdminUser) => void }) {
  const [f, setF] = useState({ name: "", email: "", password: "", role: "user" as "user" | "admin" });
  const [unlimited, setUnlimited] = useState(false);
  const [n, setN] = useState("");
  const save = async () => {
    if (!f.name.trim() || !f.password) throw new Error("请填写用户名和密码");
    const u = await api.adminCreateUser({
      name: f.name.trim(), email: f.email.trim() || undefined, password: f.password, role: f.role,
      quota: f.role === "user" && !unlimited && n ? Number(n) : undefined,
    });
    // unlimited for a user: the create call has no "unlimited", so it is set right after
    onCreated(f.role === "user" && unlimited ? await api.adminUpdateUser(u.id, { quota: null }) : u);
    toast("已添加用户", u.name);
    onClose();
  };
  return (
    <Modal title="添加用户" onClose={onClose} footer={<><button className="btn" onClick={onClose}>取消</button><Button kind="primary" onClick={save} errorTitle="未能添加用户">添加</Button></>}>
      <div className="grid2">
        <Field label="用户名">
          <input className="input" autoFocus value={f.name} onChange={(e) => setF({ ...f, name: e.target.value })} />
        </Field>
        <Field label="邮箱（可选）">
          <input className="input" type="email" value={f.email} onChange={(e) => setF({ ...f, email: e.target.value })} />
        </Field>
      </div>
      <Field label="密码" help="至少 6 位">
        <input className="input" type="password" autoComplete="new-password" value={f.password} onChange={(e) => setF({ ...f, password: e.target.value })} />
      </Field>
      <Field label="角色">
        <div>
          <Segmented<"user" | "admin"> value={f.role} options={[["user", "用户"], ["admin", "管理员"]]} onChange={(r) => setF({ ...f, role: r })} />
        </div>
      </Field>
      {f.role === "user" ? <QuotaInput unlimited={unlimited} setUnlimited={setUnlimited} n={n} setN={setN} help="不填时用服务器的默认额度。管理员不限额度。" /> : null}
    </Modal>
  );
}

// ---------- invites ----------
const INVITE_STATUS: Record<Invite["status"], [string, string]> = { active: ["可用", "ok"], used: ["已用完", ""], expired: ["已过期", "warn"], disabled: ["已停用", "err"] };
const inviteLink = (code: string) => `${location.origin}/login?invite=${encodeURIComponent(code)}`;
const copy = (text: string, what: string) =>
  navigator.clipboard.writeText(text).then(
    () => toast(`已复制${what}`),
    () => {
      throw new Error("浏览器不允许复制，请手动选择文字复制");
    },
  );

function Invites() {
  const list = useLoad(() => api.adminInvites(), []);
  const [create, setCreate] = useState(false);
  const [made, setMade] = useState<Invite[] | null>(null);
  const update = (i: Invite) => list.set((l) => l?.map((x) => (x.id === i.id ? i : x)));
  return (
    <>
      <div className="ph">
        <h1>邀请码</h1>
        <div className="actions">
          <Button kind="primary" icon="plus" onClick={() => setCreate(true)}>
            批量生成
          </Button>
        </div>
        <div className="sub">注册必须填写邀请码。每个邀请码可以设置可用次数、有效期和注册用户的额度。</div>
      </div>
      {list.error ? <ErrorState error={list.error} retry={list.reload} /> : null}
      {!list.data && !list.error ? <TableSkeleton /> : null}
      {list.data && !list.data.length ? <Empty icon="key" title="还没有邀请码" body="生成邀请码后，把邀请链接发给要注册的人。" /> : null}
      {list.data?.length ? (
        <div className={`card atable-wrap${list.fresh ? " enter-fade" : ""}`}>
          <table className="atable">
            <thead>
              <tr>
                <th>邀请码</th>
                <th>状态</th>
                <th>已用</th>
                <th>额度</th>
                <th>有效期</th>
                <th>注册的用户</th>
                <th aria-label="操作" />
              </tr>
            </thead>
            <tbody>
              {list.data.map((i) => (
                <tr key={i.id} className={i.status !== "active" ? "off" : undefined}>
                  <td className="who">
                    <b className="mono">{i.code}</b>
                    <small>{i.note ? `${i.note} · ` : ""}创建于 {date(i.createdAt).split(" ")[0]}</small>
                  </td>
                  <td data-label="状态">
                    <span className={`chip ${INVITE_STATUS[i.status][1]}`}>{INVITE_STATUS[i.status][0]}</span>
                  </td>
                  <td data-label="已用" className="nowrap">{i.uses} / {i.maxUses}</td>
                  <td data-label="额度" className="nowrap">{i.quota !== null ? `${i.quota} 部` : <span className="faint">默认</span>}</td>
                  <td data-label="有效期" className="nowrap">{i.expiresAt ? `${date(i.expiresAt).split(" ")[0]} 前` : <span className="faint">长期</span>}</td>
                  <td data-label="注册的用户">
                    {i.users.length ? (
                      <div className="reg-users">
                        {i.users.map((u) => (
                          <span key={u.id}>
                            {u.email ?? u.name} <span className="faint">{ago(u.at)}</span>
                          </span>
                        ))}
                      </div>
                    ) : (
                      <span className="faint">—</span>
                    )}
                  </td>
                  <td className="act">
                    <MenuButton
                      label={`邀请码 ${i.code} 的操作`}
                      items={[
                        { label: "复制邀请链接", icon: "link", onClick: () => copy(inviteLink(i.code), "邀请链接"), hidden: i.status !== "active" },
                        { label: "复制邀请码", icon: "copy", onClick: () => copy(i.code, "邀请码") },
                        {
                          label: i.disabled ? "启用" : "停用", icon: i.disabled ? "play" : "stop",
                          onClick: async () => {
                            update(await api.adminUpdateInvite(i.id, { disabled: !i.disabled }));
                            toast(i.disabled ? "已启用邀请码" : "已停用邀请码", i.code);
                          },
                        },
                        "-",
                        {
                          label: "删除", icon: "trash", danger: true, hidden: i.uses > 0,
                          onClick: async () => {
                            if (!(await confirm({ title: `删除邀请码 ${i.code}？`, body: "还没有人用过它，删除后这个邀请码不能再注册。", ok: "删除" }))) return;
                            await api.adminDeleteInvite(i.id);
                            list.set((l) => l?.filter((x) => x.id !== i.id));
                            toast("已删除邀请码", i.code);
                          },
                        },
                      ]}
                    />
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      ) : null}
      {create ? (
        <CreateInvites
          onClose={() => setCreate(false)}
          onCreated={(l) => {
            list.set((cur) => [...l, ...(cur ?? [])]);
            setMade(l);
          }}
        />
      ) : null}
      {made ? <InviteResult list={made} onClose={() => setMade(null)} /> : null}
    </>
  );
}

function CreateInvites({ onClose, onCreated }: { onClose: () => void; onCreated: (l: Invite[]) => void }) {
  const [f, setF] = useState({ count: "1", maxUses: "1", days: "", note: "" });
  const [quota, setQuota] = useState("");
  const up = (k: keyof typeof f, digits = true) => (e: React.ChangeEvent<HTMLInputElement>) => setF({ ...f, [k]: digits ? e.target.value.replace(/\D/g, "") : e.target.value });
  const save = async () => {
    const count = Number(f.count);
    if (!(count >= 1 && count <= 100)) throw new Error("数量要在 1 到 100 之间");
    if (!(Number(f.maxUses) >= 1)) throw new Error("每个邀请码至少能用 1 次");
    const l = await api.adminCreateInvites({
      count, maxUses: Number(f.maxUses), expiresInDays: f.days ? Number(f.days) : undefined,
      quota: quota ? Number(quota) : undefined, note: f.note.trim() || undefined,
    });
    toast(`已生成 ${l.length} 个邀请码`);
    onCreated(l);
    onClose();
  };
  return (
    <Modal title="批量生成邀请码" onClose={onClose} footer={<><button className="btn" onClick={onClose}>取消</button><Button kind="primary" onClick={save} errorTitle="未能生成邀请码">生成</Button></>}>
      <div className="grid2">
        <Field label="数量" help="1 到 100 个">
          <input className="input" inputMode="numeric" autoFocus value={f.count} onChange={up("count")} />
        </Field>
        <Field label="每个可用次数">
          <input className="input" inputMode="numeric" value={f.maxUses} onChange={up("maxUses")} />
        </Field>
        <Field label="有效天数（可选）" help="不填则长期有效">
          <input className="input" inputMode="numeric" value={f.days} onChange={up("days")} placeholder="长期" />
        </Field>
        <Field label="额度（可选）" help="注册用户的作品数，不填用服务器默认">
          <input className="input" inputMode="numeric" value={quota} onChange={(e) => setQuota(e.target.value.replace(/\D/g, ""))} placeholder="默认" />
        </Field>
      </div>
      <Field label="备注（可选）" help="例如发给谁、在哪里发的">
        <input className="input" value={f.note} onChange={up("note", false)} />
      </Field>
    </Modal>
  );
}

function InviteResult({ list, onClose }: { list: Invite[]; onClose: () => void }) {
  return (
    <Modal
      title={`已生成 ${list.length} 个邀请码`}
      onClose={onClose}
      footer={
        <>
          <Button onClick={() => copy(list.map((i) => inviteLink(i.code)).join("\n"), "全部邀请链接")} errorTitle="未能复制">复制全部链接</Button>
          <Button kind="primary" icon="copy" onClick={() => copy(list.map((i) => i.code).join("\n"), "全部邀请码")} errorTitle="未能复制">复制全部</Button>
        </>
      }
    >
      <p className="small muted" style={{ marginTop: 0 }}>把邀请链接发给对方，打开后会自动填好邀请码。</p>
      <div className="list invite-codes">
        {list.map((i) => (
          <div key={i.id} className="lrow">
            <div className="grow">
              <div className="t mono">{i.code}</div>
              <div className="s mono">{inviteLink(i.code)}</div>
            </div>
            <Button size="sm" icon="link" onClick={() => copy(inviteLink(i.code), "邀请链接")} errorTitle="未能复制">复制链接</Button>
          </div>
        ))}
      </div>
    </Modal>
  );
}
