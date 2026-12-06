// Pieces shared by Search, "Find books" and source detail: one source's results with its own error and action, status chips,
// and live task progress for a download started from here.
import { useEffect, useState } from "react";
import { Link, useNavigate } from "react-router";
import type { SourceInfo, SourceItem, SourcePage, SourceState, Task } from "@shared/api-types";
import { api, ApiError } from "@/api";
import { isAdmin, useMe } from "@/lib/auth";
import { bytes } from "@/lib/format";
import { useSentinel, useServerEvent } from "@/lib/hooks";
import { latestTask } from "@/api/events";
import { newerTask } from "@shared/api-client";
import { Cover } from "@/ui/covers";
import { Icon } from "@/ui/icons";
import { Button, Empty } from "@/ui/kit";
import { SourceGridSkeleton } from "@/ui/skeleton";
import { toast } from "@/ui/toast";
import { AddToLibraryButton, useMembership } from "./library";

export const STATE_LABEL: Record<SourceState, string> = {
  ok: "正常", needs_setup: "需要设置", needs_verification: "需要验证", needs_login: "需要登录", error: "出错", disabled: "已停用",
};
export const stateClass = (s: SourceState) => (s === "ok" ? "ok" : s === "error" ? "err" : s === "disabled" ? "" : "warn");

export function SourceChip({ s }: { s: SourceInfo }) {
  return (
    <span className={`chip ${stateClass(s.status.state)}`} title={s.status.message ?? undefined}>
      {STATE_LABEL[s.status.state]}
    </span>
  );
}

/** Where a source item's cover comes from: the server proxy path or an https URL. */
export function SourceCover({ item, w = 160 }: { item: SourceItem; w?: 160 | 320 }) {
  const [failed, setFailed] = useState(false);
  if (!item.coverUrl || failed) return <Cover cover={null} title={item.title} w={w} />;
  return (
    <div className="cover">
      <img src={item.coverUrl.startsWith("/") ? api.url(item.coverUrl) : item.coverUrl} alt="" loading="lazy" referrerPolicy="no-referrer" className="ready" onError={() => setFailed(true)} />
    </div>
  );
}

export function SourceItemCard({ item, i }: { item: SourceItem; i: number }) {
  const m = useMembership(item.sourceId, item.id, item.inLibrary, item.inStore);
  return (
    <Link to={`/discover/${encodeURIComponent(item.sourceId)}/${encodeURIComponent(item.id)}`} className="card sitem" style={{ "--i": Math.min(i, 20) } as React.CSSProperties}>
      <div className="sitem-cover">
        <SourceCover item={item} />
        {item.rank ? <span className={`rank${item.rank <= 3 ? " top" : ""}`}>{item.rank}</span> : null}
      </div>
      <div className="grow">
        <div className="t">{item.title}</div>
        <div className="s">{[item.authors.join("、"), item.year, item.publisher].filter(Boolean).join(" · ")}</div>
        {item.rating ? <div className="rating">{item.rating.text}{item.rating.count ? <span> · {item.rating.count} 人评价</span> : null}</div> : null}
        <div className="chips">
          {m.inLibrary ? <span className="chip ok">已在书库</span> : m.inStore ? <span className="chip store">服务器已有</span> : null}
          {item.formats.slice(0, 3).map((f) => (
            <span key={f} className="chip">
              {f.toUpperCase()}
            </span>
          ))}
          {item.size ? <span className="chip">{bytes(item.size)}</span> : null}
          {item.language ? <span className="chip">{item.language}</span> : null}
          {item.latestChapter ? <span className="chip">{item.latestChapter}</span> : null}
          {item.torrent ? <span className={`chip${item.torrent.seeders > 0 ? " ok" : ""}`}>做种 {item.torrent.seeders}</span> : null}
          {item.torrent ? <span className="chip">{item.torrent.indexer}</span> : null}
        </div>
        {m.inStore ? (
          <div style={{ marginTop: 10 }}>
            <AddToLibraryButton sourceId={item.sourceId} itemId={item.id} inStore={m.inStore} title={item.title} size="sm" />
          </div>
        ) : null}
      </div>
    </Link>
  );
}

/** A source error with the action the server suggests (re-verify / sign in / open settings / retry). */
export function SourceError({ error, sourceId, retry }: { error: unknown; sourceId: string; retry: () => void }) {
  const me = useMe();
  const nav = useNavigate();
  const e = error instanceof ApiError ? error : null;
  const kind = e?.action?.kind;
  const run = async (actionId: string) => {
    const st = await api.sourceAction(sourceId, actionId);
    toast(st.state === "ok" ? "已完成" : "已更新状态", st.message ?? undefined);
    retry();
  };
  return (
    <div className="errbox" role="alert">
      <Icon name="alert" />
      <div className="grow">{error instanceof Error ? error.message : String(error)}</div>
      {kind === "verify" && isAdmin(me) ? <Button size="sm" onClick={() => run("verify")} errorTitle="未能验证">{e?.action?.label || "重新验证"}</Button> : null}
      {kind === "login" && isAdmin(me) ? <Button size="sm" onClick={() => run("login")} errorTitle="未能登录">{e?.action?.label || "去登录"}</Button> : null}
      {kind === "settings" ? <button className="btn sm" onClick={() => nav(`/settings/sources?source=${encodeURIComponent(sourceId)}`)}>{e?.action?.label || "打开设置"}</button> : null}
      {!kind || kind === "retry" ? <button className="btn sm" onClick={retry}>重试</button> : null}
    </div>
  );
}

/** One source's search results; further pages load as the list scrolls to its end (AutoMore). */
export function useSourceSearch(sourceId: string, q: string, filters: Record<string, string> = {}, enabled = true) {
  const [pages, setPages] = useState<SourcePage[]>([]);
  const [error, setError] = useState<unknown>(null);
  const [moreFailed, setMoreFailed] = useState(false); // a later page failed: the results stay, AutoMore offers a retry
  const [busy, setBusy] = useState(false);
  const key = `${sourceId}|${q}|${JSON.stringify(filters)}`;
  const load = async (page: number, replace: boolean) => {
    setBusy(true);
    try {
      const r = await api.sourceSearch(sourceId, q, page, filters);
      setPages((p) => (replace ? [r] : [...p, r]));
      setError(null);
      setMoreFailed(false);
    } catch (e) {
      console.warn("[web] source search failed", sourceId, page, e);
      if (page > 1) setMoreFailed(true);
      else setError(e);
    } finally {
      setBusy(false);
    }
  };
  useEffect(() => {
    setPages([]);
    setError(null);
    setMoreFailed(false);
    if (enabled && q.trim()) load(1, true);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [key, enabled]);
  const items = pages.flatMap((p) => p.items);
  const last = pages[pages.length - 1];
  return {
    items,
    total: last?.total ?? null,
    error,
    busy,
    done: pages.length > 0 || !!error,
    hasMore: !!last?.hasMore,
    moreFailed,
    more: () => {
      if (last && !busy) load(last.page + 1, false);
    },
    retry: () => load(1, true),
  };
}

export function SourceResults({ sourceId, s }: { sourceId: string; s: ReturnType<typeof useSourceSearch> }) {
  // results animate in when they arrive after the skeleton, not when this tab is opened again with them loaded
  const [enter, setEnter] = useState(!s.done);
  if (!s.done && !enter) setEnter(true);
  if (s.error) return <SourceError error={s.error} sourceId={sourceId} retry={s.retry} />;
  if (!s.done) return <SourceGridSkeleton />;
  if (!s.items.length) return <Empty icon="search" title="这个来源没有找到结果" body="换个关键词，或者试试别的来源。" />;
  return (
    <>
      <div className={`sgrid${enter ? " enter" : ""}`}>
        {s.items.map((it, i) => (
          <SourceItemCard key={it.id} item={it} i={i} />
        ))}
      </div>
      <AutoMore hasMore={s.hasMore} busy={s.busy} failed={s.moreFailed} load={s.more} />
    </>
  );
}

/** The end of a paged list: loads the next page by itself when it scrolls into view (no "Load more" button); shows
 * a loading indicator while it does, and a retry after a failure (no automatic retry loop). */
export function AutoMore({ hasMore, busy, failed, load }: { hasMore: boolean; busy: boolean; failed: boolean; load: () => void }) {
  const ref = useSentinel(() => {
    if (hasMore && !busy && !failed) load();
  });
  if (!hasMore) return null;
  return (
    <div ref={ref} style={{ textAlign: "center", marginTop: 18, minHeight: 36 }}>
      {failed ? <Button onClick={load}>未能加载更多，重试</Button> : <span className="small muted">{busy ? "正在加载…" : ""}</span>}
    </div>
  );
}

/** Live state of one task, from SSE `task.updated` (no polling). */
export function useTask(initial: Task | null) {
  const [task, setTask] = useState<Task | null>(initial);
  useEffect(() => {
    if (!initial) return setTask(null);
    // events may have arrived before we knew the id: take the newest of the POST result, the stream and one read
    setTask(newerTask(latestTask(initial.id), initial));
    api.task(initial.id).then(
      (t) => setTask((cur) => (cur && cur.id === t.id ? newerTask(cur, t) : t)),
      (e) => console.warn("[web] task", e),
    );
  }, [initial]);
  useServerEvent((ev) => {
    if (ev.type === "task.updated" && initial && ev.task.id === initial.id) setTask((cur) => newerTask(cur, ev.task));
  });
  return task;
}

export function TaskProgress({ task, compact }: { task: Task; compact?: boolean }) {
  const p = task.progress;
  const frac = p && p.total ? p.done / p.total : null;
  const running = task.status === "running" || task.status === "queued";
  return (
    <div>
      {!compact ? (
        <div className="steps">
          {(task.steps ?? []).map((s) => (
            <span key={s.key} className={`step ${s.state}`}>
              <i />
              {s.label}
            </span>
          ))}
        </div>
      ) : null}
      {running ? (
        <div className={`bar${frac === null ? " indet" : ""}`}>
          <i style={{ width: frac === null ? undefined : `${Math.max(2, frac * 100)}%` }} />
        </div>
      ) : null}
      <div className="small muted" style={{ marginTop: 6 }}>
        {task.status === "failed" ? <span style={{ color: "var(--danger)" }}>{task.error?.message ?? "失败"}</span> : task.message ?? STATUS_TEXT[task.status]}
        {task.speed && running ? ` · ${bytes(task.speed)}/s` : ""}
      </div>
    </div>
  );
}

export const STATUS_TEXT: Record<Task["status"], string> = { queued: "排队中", running: "进行中", done: "已完成", failed: "失败", canceled: "已取消" };
