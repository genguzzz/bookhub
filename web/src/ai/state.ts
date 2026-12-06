// Assistant state for the web side panel: one store (useSyncExternalStore) so the chat keeps streaming while the
// panel is closed or the page changes. A turn is POST /api/ai/chat read as SSE (readAiStream); a running chat is
// re-attached with GET /api/ai/chats/{id}/stream, which replays the turn from its start.
import { useSyncExternalStore } from "react";
import { readAiStream } from "@shared/api-client";
import type { AiAsk, AiCard, AiEffort, AiEvent, AiMessage, AiStep, AiUsage } from "@shared/api-types";
import { api, ApiError } from "@/api";

/** A step as drawn: thinking knows whether it is still streaming. */
export type Part = AiStep & { live?: boolean; t0?: number };

export interface Msg {
  key: string;
  role: "user" | "assistant";
  content: string;
  parts: Part[];
  cards: Record<string, AiCard | null>;
  memories: string[];
  error?: string;
  latencyMs?: number;
  usage?: AiUsage;
  costUsd?: number;
  live?: boolean;
}

export interface State {
  chatId: number | null;
  title: string;
  msgs: Msg[];
  busy: boolean; // a turn of this chat is streaming
  interrupted: boolean;
  loading: boolean;
}

let state: State = { chatId: null, title: "", msgs: [], busy: false, interrupted: false, loading: false };
const subs = new Set<() => void>();
const set = (fn: (s: State) => State) => {
  state = fn(state);
  subs.forEach((f) => f());
};
export function useAi(): State {
  return useSyncExternalStore((f) => (subs.add(f), () => subs.delete(f)), () => state);
}

// ---------- preferences (model menu) ----------
export interface Prefs { model?: string; effort?: AiEffort | ""; webSearch?: boolean }
const PREFS = "bookhub.ai.prefs";
export function getPrefs(): Prefs {
  try {
    return JSON.parse(localStorage.getItem(PREFS) ?? "{}") as Prefs;
  } catch {
    return {};
  }
}
export function setPrefs(p: Prefs) {
  localStorage.setItem(PREFS, JSON.stringify(p));
}

// ---------- messages ----------
let seq = 0;
const key = () => `m${++seq}`;

function fromStored(m: AiMessage): Msg {
  return {
    key: `s${m.id}`, role: m.role, content: m.content, parts: m.steps.map((s) => ({ ...s })), cards: m.cards ?? {}, memories: [],
    error: m.error, latencyMs: m.latencyMs, usage: m.usage, costUsd: m.costUsd,
  };
}

const emptyAnswer = (): Msg => ({ key: key(), role: "assistant", content: "", parts: [], cards: {}, memories: [], live: true });

/** Apply one event to the live answer (a fresh copy, so React sees the change). */
function apply(m: Msg, ev: AiEvent): Msg {
  const parts = m.parts.slice();
  const last = parts[parts.length - 1];
  const lastOf = (t: Part["t"]) => {
    for (let i = parts.length - 1; i >= 0; i--) if (parts[i].t === t) return i;
    return -1;
  };
  switch (ev.type) {
    case "text_start":
      parts.push({ t: "text", v: "" });
      break;
    case "text":
      if (last?.t === "text") parts[parts.length - 1] = { ...last, v: last.v + ev.delta };
      else parts.push({ t: "text", v: ev.delta });
      return { ...m, parts, content: m.content + ev.delta };
    case "think_start":
      parts.push({ t: "think", v: "", live: true, t0: Date.now() });
      break;
    case "think": {
      const i = lastOf("think");
      if (i >= 0) parts[i] = { ...parts[i], v: (parts[i] as { v: string }).v + ev.delta } as Part;
      break;
    }
    case "think_end": {
      const i = lastOf("think");
      if (i >= 0) parts[i] = { ...parts[i], ms: ev.ms, live: false } as Part;
      break;
    }
    case "tool":
      parts.push({ t: "tool", id: ev.id, name: ev.name, label: ev.label });
      break;
    case "tool_input":
    case "tool_done": {
      const i = parts.findIndex((p) => p.t === "tool" && p.id === ev.id);
      if (i < 0) break;
      parts[i] = ev.type === "tool_input" ? { ...parts[i], input: ev.input, label: ev.label } as Part : { ...parts[i], ok: ev.ok, output: ev.output } as Part;
      break;
    }
    case "card":
      return { ...m, cards: { ...m.cards, [ev.ref]: ev.card } };
    case "memory":
      return { ...m, memories: [...m.memories, ev.text] };
    case "done":
      return { ...m, parts: endParts(parts, true), live: false, latencyMs: ev.latencyMs, usage: ev.usage, costUsd: ev.cost };
    case "error":
      return { ...m, parts: endParts(parts, false), live: false, error: ev.error };
    default:
      return m;
  }
  return { ...m, parts };
}

function endParts(parts: Part[], ok: boolean): Part[] {
  return parts.map((p) => (p.t === "think" && p.live ? { ...p, live: false } : p.t === "tool" && p.ok == null ? { ...p, ok } : p));
}

const updateLive = (fn: (m: Msg) => Msg) =>
  set((s) => {
    const i = s.msgs.length - 1;
    if (i < 0 || !s.msgs[i].live) return s;
    const msgs = s.msgs.slice();
    msgs[i] = fn(msgs[i]);
    return { ...s, msgs };
  });

// ---------- streaming ----------
let abort: AbortController | null = null;

async function errorOf(res: Response): Promise<string> {
  try {
    const b = await res.json();
    return b?.error?.message ?? `请求失败（${res.status}）`;
  } catch {
    return `请求失败（${res.status}）`;
  }
}

/** Read one SSE response into the live answer; returns whether the turn ended (done / error) in it. */
async function pump(res: Response, forChat: () => number | null): Promise<boolean> {
  let ended = false;
  await readAiStream(res.body!, (ev) => {
    if (ev.type === "chat") {
      const fresh = state.chatId == null;
      set((s) => ({ ...s, chatId: ev.chatId }));
      if (fresh) notifyChats();
      return;
    }
    if (ev.type === "idle") return;
    if (ev.type === "done" || ev.type === "error") ended = true;
    if (forChat() !== state.chatId && state.chatId != null) return; // the user moved to another chat
    updateLive((m) => apply(m, ev));
  });
  return ended;
}

async function run(open: (signal: AbortSignal) => Promise<Response>) {
  abort?.abort();
  const ctl = new AbortController();
  abort = ctl;
  const chatAtStart = () => state.chatId;
  set((s) => ({ ...s, busy: true, interrupted: false }));
  let ended = false;
  try {
    const res = await open(ctl.signal);
    if (!res.ok || !res.body) {
      const msg = await errorOf(res);
      updateLive((m) => ({ ...m, live: false, error: msg }));
      ended = true;
      return;
    }
    const id = chatAtStart();
    ended = await pump(res, () => id ?? state.chatId);
  } catch (e) {
    if (ctl.signal.aborted) return;
    console.warn("[web] ai stream", e);
  } finally {
    if (abort === ctl) {
      abort = null;
      set((s) => ({ ...s, busy: false }));
      notifyChats();
      // the connection dropped mid-turn: the turn keeps running on the server, so pick it up again
      if (!ended && !ctl.signal.aborted && state.chatId != null) void openChat(state.chatId);
    }
  }
}

export function screenOf(path: string): string | undefined {
  const m = /^\/(books|series|persons|library|collections|discover)\/([^/]+)(?:\/([^/]+))?/.exec(path);
  const names: Record<string, string> = { books: "书", series: "系列", persons: "作者", library: "书库", collections: "书单", discover: "在线来源" };
  if (m) return m[1] === "discover" ? `在线条目 ${decodeURIComponent(m[2])}/${decodeURIComponent(m[3] ?? "")}` : `${names[m[1]]} ${m[2]}`;
  const pages: Record<string, string> = { "/": "首页", "/discover": "找书", "/tasks": "任务", "/ingest": "待入库", "/collections": "书单", "/search": "搜索", "/libraries": "书库列表" };
  return pages[path] ?? (path.startsWith("/settings") ? "设置" : undefined);
}

export function ask(message: string, screen?: string) {
  const q = message.trim();
  if (!q || state.busy) return;
  const p = getPrefs();
  const body: AiAsk = {
    message: q, ...(state.chatId ? { chatId: state.chatId } : {}), ...(screen ? { screen } : {}),
    ...(p.model ? { model: p.model } : {}), ...(p.effort ? { effort: p.effort } : {}), ...(p.webSearch != null ? { webSearch: p.webSearch } : {}),
  };
  set((s) => ({ ...s, title: s.title || q.slice(0, 40), msgs: [...s.msgs, { key: key(), role: "user", content: q, parts: [], cards: {}, memories: [] }, emptyAnswer()] }));
  void run((signal) => fetch(api.aiChatUrl(), { method: "POST", credentials: "include", headers: { "content-type": "application/json" }, body: JSON.stringify(body), signal }));
}

/** Retry: drop the failed answer and re-ask the chat's last question. */
export function retry() {
  if (state.busy || state.chatId == null) return;
  const p = getPrefs();
  const body: AiAsk = { chatId: state.chatId, message: "", retry: true, ...(p.model ? { model: p.model } : {}), ...(p.effort ? { effort: p.effort } : {}), ...(p.webSearch != null ? { webSearch: p.webSearch } : {}) };
  set((s) => {
    const msgs = s.msgs.slice();
    while (msgs.length && msgs[msgs.length - 1].role === "assistant") msgs.pop();
    return { ...s, msgs: [...msgs, emptyAnswer()] };
  });
  void run((signal) => fetch(api.aiChatUrl(), { method: "POST", credentials: "include", headers: { "content-type": "application/json" }, body: JSON.stringify(body), signal }));
}

export async function stop() {
  if (state.chatId == null) return;
  try {
    await api.aiStop(state.chatId);
  } catch (e) {
    console.warn("[web] ai stop", e);
    throw e;
  }
}

export function newChat() {
  abort?.abort();
  abort = null;
  set(() => ({ chatId: null, title: "", msgs: [], busy: false, interrupted: false, loading: false }));
}

/** Open a stored chat; a running one is re-attached (its events replay from the turn's start). */
export async function openChat(id: number) {
  abort?.abort();
  abort = null;
  set((s) => ({ ...s, chatId: id, loading: true, busy: false }));
  try {
    const c = await api.aiChat(id);
    if (state.chatId !== id) return;
    const msgs = c.messages.map(fromStored);
    set((s) => ({ ...s, title: c.title, msgs: c.running ? [...msgs, emptyAnswer()] : msgs, interrupted: c.interrupted, loading: false }));
    if (c.running) void run((signal) => fetch(api.aiStreamUrl(id), { credentials: "include", signal }));
  } catch (e) {
    set((s) => ({ ...s, loading: false }));
    if (e instanceof ApiError && e.status === 404) newChat();
    throw e;
  }
}

// the history list refreshes when a chat starts or ends
const chatSubs = new Set<() => void>();
export function onChatsChanged(f: () => void) {
  chatSubs.add(f);
  return () => void chatSubs.delete(f);
}
function notifyChats() {
  chatSubs.forEach((f) => f());
}
