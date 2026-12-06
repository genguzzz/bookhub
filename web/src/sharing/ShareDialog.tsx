// Share links on the web (docs/DESIGN.md §15 "Share links"): make one for a book, a series or a list — expiry, allow downloads,
// optional password — and copy it; the target's existing links below, each with copy and revoke. The same list,
// for all of a user's shares, is Settings → Manage shares (ShareList).
import { useState } from "react";
import type { Share, ShareKind } from "@shared/api-types";
import { SHARE_KIND_WORD } from "@shared/api-client";
import { api } from "@/api";
import { date } from "@/lib/format";
import { useLoad } from "@/lib/hooks";
import { Icon } from "@/ui/icons";
import { Button, confirm, Empty, Field, Modal, Segmented, Toggle } from "@/ui/kit";
import { Bars } from "@/ui/skeleton";
import { toast, toastError } from "@/ui/toast";


const EXPIRY: [string, string][] = [["86400", "1 天"], ["604800", "7 天"], ["2592000", "30 天"], ["0", "永久"]];

export async function copyLink(url: string) {
  try {
    await navigator.clipboard.writeText(url);
    toast("已复制链接", url);
  } catch {
    window.prompt("复制这个链接", url); // no clipboard permission (http, old browser): show it to copy by hand
  }
}

export function shareState(s: Share): string {
  if (s.expired) return "已过期";
  const parts = [s.expiresAt ? `${date(s.expiresAt).split(" ")[0]} 到期` : "永久有效", s.allowDownload ? "可下载" : "仅在线阅读"];
  if (s.hasPassword) parts.push("有密码");
  parts.push(`${s.views} 次打开`);
  return parts.join(" · ");
}

export function ShareRow({ s, onChanged, showTitle }: { s: Share; onChanged: () => void; showTitle?: boolean }) {
  const revoke = async () => {
    if (!(await confirm({ title: "撤销这个分享？", body: "链接会立即失效，已经打开的人也无法继续访问。", ok: "撤销", danger: true }))) return;
    try {
      await api.deleteShare(s.id);
      toast("已撤销分享");
      onChanged();
    } catch (e) {
      toastError("未能撤销", e);
    }
  };
  return (
    <div className="lrow">
      <span className="ibtn" style={{ background: "var(--primary-soft)", color: "var(--primary)" }}>
        <Icon name={s.kind === "collection" ? "collection" : s.kind === "series" ? "library" : "books"} />
      </span>
      <div className="grow" style={{ minWidth: 0 }}>
        <div className="t">{showTitle ? `${SHARE_KIND_WORD[s.kind] ? `${SHARE_KIND_WORD[s.kind]} · ` : ""}${s.title}` : <span className="mono small">{s.url}</span>}</div>
        <div className="s" style={s.expired ? { color: "var(--danger)" } : undefined}>{shareState(s)}</div>
      </div>
      {!s.expired ? <button className="btn" onClick={() => copyLink(s.url)}><Icon name="copy" size="sm" />复制</button> : null}
      <button className="btn ghost" onClick={revoke}>撤销</button>
    </div>
  );
}

export function ShareDialog({ kind, targetId, title, onClose }: { kind: ShareKind; targetId: number; title: string; onClose: () => void }) {
  const [expiry, setExpiry] = useState("604800");
  const [allow, setAllow] = useState(true);
  const [pw, setPw] = useState("");
  const [made, setMade] = useState<Share | null>(null);
  const list = useLoad(() => api.shares({ kind, targetId }), [kind, targetId]);
  const create = async () => {
    const s = await api.createShare({ kind, targetId, expiresIn: Number(expiry), allowDownload: allow, password: pw.trim() || undefined });
    setMade(s);
    list.reload();
    await copyLink(s.url);
  };
  return (
    <Modal title={`分享${SHARE_KIND_WORD[kind]}「${title}」`} onClose={onClose}
      footer={<Button kind="primary" icon="share" onClick={create} errorTitle="未能生成链接">{made ? "再生成一个" : "生成链接并复制"}</Button>}>
      {made ? (
        <div className="card" style={{ padding: 12, marginBottom: 14, display: "flex", gap: 10, alignItems: "center" }}>
          <input className="input mono" readOnly value={made.url} onFocus={(e) => e.currentTarget.select()} style={{ flex: 1 }} />
          <button className="btn" onClick={() => copyLink(made.url)}><Icon name="copy" size="sm" />复制</button>
        </div>
      ) : null}
      <Field label="有效期">
        <Segmented value={expiry} options={EXPIRY} onChange={setExpiry} />
      </Field>
      <Field label="允许下载文件" help="关闭后打开链接的人只能在线阅读">
        <Toggle on={allow} onChange={setAllow} label="允许下载文件" />
      </Field>
      <Field label="访问密码" help="可选，留空则知道链接的人都能打开">
        <input className="input" value={pw} onChange={(e) => setPw(e.target.value)} placeholder="不设密码" autoComplete="new-password" />
      </Field>
      <div className="small muted" style={{ margin: "16px 0 6px" }}>已有的链接</div>
      {!list.data && !list.error ? <Bars n={1} h={48} /> : null}
      {list.data && !list.data.length ? <div className="small faint">还没有分享过</div> : null}
      {list.data?.length ? <div className="list">{list.data.map((s) => <ShareRow key={s.id} s={s} onChanged={list.reload} />)}</div> : null}
    </Modal>
  );
}

/** Settings → Manage shares: every share of the user (an admin: everyone's). */
export function ShareList() {
  const list = useLoad(() => api.shares(), []);
  return (
    <div className="card pad" style={{ marginBottom: 16 }}>
      <div className="section-h"><h2>分享管理</h2></div>
      <p className="small muted" style={{ marginBottom: 12 }}>分享链接不需要登录就能打开，撤销后立即失效。在图书或书单页点「分享」生成新的链接。</p>
      {!list.data && !list.error ? <Bars n={3} h={56} /> : null}
      {list.data && !list.data.length ? <Empty icon="share" title="还没有分享" body="在图书详情页或书单页点「分享」。" /> : null}
      {list.data?.length ? <div className="list">{list.data.map((s) => <ShareRow key={s.id} s={s} showTitle onChanged={list.reload} />)}</div> : null}
    </div>
  );
}
