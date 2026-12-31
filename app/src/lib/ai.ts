// The assistant chat (docs/AI.md, API.md §13). One global conversation state for the assistant sheet (app/ai.tsx).
// A turn streams as Server-Sent Events over a POST (expo/fetch: a real streaming body on iOS); the turn goes on on
// the server when the stream drops, and openChat()/resume() re-attach to it (/stream replays it from its start).
// AppState "active" and the network coming back play the role of the web's visibilitychange/online events.
import { useSyncExternalStore } from "react";
import { AppState, Platform } from "react-native";
import * as SecureStore from "expo-secure-store";
import { readAiStream } from "@shared/api-client";
import type { AiCard, AiChatSummary, AiEvent, AiMemory, AiMemoryKind, AiMessage, AiUsage } from "@shared/api-types";
import { api } from "./api";
import { streamFetch } from "./sse";
import { getSettings } from "./settings";
import { logger } from "./log";

const log = logger("ai");

export type ToolPart = { t: "tool"; id: string; name: string; label: string; input: string; ok: boolean | null; output?: string };
/** The model's summarized reasoning; t0 = when it started streaming here, ms = its length once ended. */
export type ThinkPart = { t: "think"; v: string; ms?: number; t0?: number; live?: boolean };
export type Part = { t: "text"; v: string } | ThinkPart | ToolPart;
/** ref → card; null = not drawable, missing = still coming */
export type CardMap = Record<string, AiCard | null>;
export interface Msg { id?: number; ts?: number; role: "user" | "assistant"; parts: Part[]; error?: string; costUsd?: number; usage?: AiUsage; latencyMs?: number; live?: boolean; cards?: CardMap }

export const ai = {
  /** the sheet is on screen */
  open: false,
  chatId: 0,
  title: "",
  msgs: [] as Msg[],
  running: false,
  chats: [] as AiChatSummary[],
  error: "",
  /** an answer finished while the sheet was closed (orb dot) */
  unread: false,
  /** when the last text token arrived (typing caret) */
  lastDelta: 0,
  /** the stream dropped and we are following the server again */
  reconnecting: false,
  /** the chat's last question has no answer and nothing runs (server restarted): offer Retry */
  interrupted: false,
  /** the page the sheet was opened from ("book (book 12)"), sent with each question */
  screen: "",
  /** this phone's picks; null = not sent, the server's default applies */
  model: null as string | null,
  effort: null as string | null,
  webSearch: null as boolean | null,
  notes: [] as AiMemory[],
  /** spoken while another answer was running: waits in the composer */
  draft: "",
  /** the memory the assistant saved last in this answer ("Remembered: ...") */
  saved: "",
};

// ---------- store plumbing ----------

let version = 0;
const listeners = new Set<() => void>();
const subscribe = (l: () => void) => {
  listeners.add(l);
  return () => listeners.delete(l);
};
let soon: ReturnType<typeof setTimeout> | null = null;
function emit() {
  if (soon) {
    clearTimeout(soon);
    soon = null;
  }
  version++;
  listeners.forEach((l) => l());
}
/** text deltas arrive many times a second: repaint at most every 60 ms */
function emitSoon() {
  if (!soon) soon = setTimeout(emit, 60);
}
export function useAi() {
  useSyncExternalStore(subscribe, () => version);
  return ai;
}
/** One derived primitive: re-renders only when it changes, not on every token. */
export const useAiSelect = <T,>(pick: (a: typeof ai) => T): T => useSyncExternalStore(subscribe, () => pick(ai));

// ---------- device storage ----------

const kv =
  Platform.OS === "web"
    ? { get: async (k: string) => globalThis.localStorage?.getItem(k) ?? null, set: async (k: string, v: string) => (v ? globalThis.localStorage?.setItem(k, v) : globalThis.localStorage?.removeItem(k)) }
    : { get: (k: string) => SecureStore.getItemAsync(k), set: (k: string, v: string) => (v ? SecureStore.setItemAsync(k, v) : SecureStore.deleteItemAsync(k)) };
const CHAT_KEY = "bookhub.aiChat"; // the chat on screen, reopened after an app restart
const PENDING_KEY = "bookhub.aiPending"; // a chat whose answer we have not seen finish
const MODEL_KEY = "bookhub.aiModel";
const EFFORT_KEY = "bookhub.aiEffort";
const WEB_KEY = "bookhub.aiWebSearch";
const savedVals: Record<string, string> = {};
const saved = (k: string) => Number(savedVals[k] || 0);
function put(k: string, v: string) {
  savedVals[k] = v;
  void Promise.resolve(kv.set(k, v)).catch((e) => log.warn("save failed", { k, err: e }));
}
function setChat(id: number) {
  ai.chatId = id;
  put(CHAT_KEY, id ? String(id) : "");
}
const setPending = (id: number) => put(PENDING_KEY, id ? String(id) : "");
export function setModel(m: string | null) {
  ai.model = m || null;
  put(MODEL_KEY, m ?? "");
  emit();
}
export function setEffort(e: string | null) {
  ai.effort = e || null;
  put(EFFORT_KEY, e ?? "");
  emit();
}
export function setWebSearch(on: boolean) {
  ai.webSearch = on;
  put(WEB_KEY, on ? "1" : "0");
  emit();
}

// ---------- HTTP ----------

function decodeUtf8(bytes: Uint8Array): string {
  if (typeof TextDecoder !== "undefined") return new TextDecoder().decode(bytes);
  let s = "";
  for (let i = 0; i < bytes.length; i++) s += String.fromCharCode(bytes[i]);
  try {
    return decodeURIComponent(escape(s));
  } catch {
    return s;
  }
}

async function errorOf(r: Response) {
  const out = (await r.json().catch(() => ({}))) as { error?: { message?: string } };
  return new Error(out?.error?.message || `请求失败（${r.status}）`);
}

function headers(extra: Record<string, string> = {}) {
  const t = getSettings().token;
  return { ...(t ? { authorization: `Bearer ${t}` } : {}), accept: "text/event-stream", ...extra };
}

// ---------- applying stream events ----------

function last(): Msg {
  let m = ai.msgs[ai.msgs.length - 1];
  if (!m || m.role !== "assistant" || !m.live) {
    m = { ts: Date.now(), role: "assistant", parts: [], live: true };
    ai.msgs.push(m);
  }
  return m;
}

function apply(ev: AiEvent) {
  switch (ev.type) {
    case "chat":
      ai.chatId = ev.chatId;
      return emit();
    case "text": {
      ai.lastDelta = Date.now();
      const m = last();
      const p = m.parts[m.parts.length - 1];
      if (p && p.t === "text") p.v += ev.delta;
      else m.parts.push({ t: "text", v: ev.delta });
      return emitSoon();
    }
    case "text_start":
      last().parts.push({ t: "text", v: "" });
      return emit();
    case "think_start":
      last().parts.push({ t: "think", v: "", t0: Date.now(), live: true });
      return emit();
    case "think": {
      const m = last();
      const p = m.parts[m.parts.length - 1];
      if (p && p.t === "think") p.v += ev.delta;
      else m.parts.push({ t: "think", v: ev.delta, t0: Date.now(), live: true });
      return emitSoon();
    }
    case "think_end": {
      const m = last();
      for (let i = m.parts.length - 1; i >= 0; i--) {
        const p = m.parts[i];
        if (p.t === "think" && p.live) {
          p.live = false;
          p.ms = ev.ms;
          break;
        }
      }
      return emit();
    }
    case "tool": {
      const m = last();
      if (!m.parts.some((p) => p.t === "tool" && p.id === ev.id)) m.parts.push({ t: "tool", id: ev.id, name: ev.name, label: ev.label, input: "", ok: null });
      return emit();
    }
    case "tool_input":
    case "tool_done": {
      const p = last().parts.find((x) => x.t === "tool" && x.id === ev.id) as ToolPart | undefined;
      if (!p) return;
      if (ev.type === "tool_input") {
        p.input = ev.input;
        if (ev.label) p.label = ev.label;
      } else {
        p.ok = ev.ok;
        p.output = ev.output;
      }
      return emit();
    }
    case "card": {
      const m = last();
      m.cards = { ...m.cards, [ev.ref]: ev.card ?? null };
      return emit();
    }
    case "memory":
      ai.saved = ev.text;
      return emit();
    case "done": {
      const m = last();
      m.live = false;
      m.costUsd = ev.cost;
      m.usage = ev.usage;
      m.latencyMs = ev.latencyMs;
      m.parts.forEach((p) => {
        if (p.t === "tool" && p.ok == null) p.ok = true;
        if (p.t === "think") p.live = false;
      });
      return emit();
    }
    case "error": {
      const m = last();
      m.live = false;
      m.error = ev.error;
      m.parts.forEach((p) => {
        if (p.t === "think") p.live = false;
        if (p.t === "tool" && p.ok == null) p.ok = false;
      });
      return emit();
    }
  }
}

// ---------- connection: a turn runs on the server; the app watches it and can always pick it up again ----------

const STALE_MS = 40_000; // the server pings every 15 s: this much silence means the stream is dead
type End = "ended" | "dropped" | "replaced";
let abort: AbortController | null = null;
let lastData = 0;
let syncSeq = 0; // bumps whenever another chat load starts: older loads give way

const inFront = () => AppState.currentState === "active" || AppState.currentState == null;

/** Stream one response. ended = the turn finished (done/error/idle); dropped = the connection broke first;
 *  replaced = a newer stream or chat load took over. */
async function stream(open: (signal: AbortSignal) => Promise<Response>): Promise<End> {
  abort?.abort();
  const ac = new AbortController();
  abort = ac;
  ai.running = true;
  ai.error = "";
  emit();
  lastData = Date.now();
  let ended = false;
  const dog = setInterval(() => {
    if (Date.now() - lastData > STALE_MS) ac.abort();
  }, 5000);
  try {
    const r = await open(ac.signal);
    if (!r.ok) throw await errorOf(r);
    await readAiStream(
      r.body!,
      (ev) => {
        if (ev.type === "chat") setChat(ev.chatId);
        if (ev.type === "done" || ev.type === "error" || ev.type === "idle") ended = true;
        if ((ev.type === "done" || ev.type === "error") && (!ai.open || !inFront())) ai.unread = true;
        apply(ev);
      },
      decodeUtf8,
      () => {
        lastData = Date.now();
        if (ai.reconnecting) {
          ai.reconnecting = false;
          emit();
        }
      },
    );
  } catch (e) {
    if (abort !== ac) return "replaced";
    if (!ended) {
      ai.error = ac.signal.aborted ? "连接超时" : (e as Error)?.message || String(e);
      log.warn("stream failed", ai.error);
    }
  } finally {
    clearInterval(dog);
    if (abort === ac) {
      abort = null;
      ai.running = false;
    }
    emit();
  }
  if (abort !== null && abort !== ac) return "replaced";
  return ended ? "ended" : "dropped";
}

function stopStream() {
  abort?.abort();
  abort = null;
  ai.running = false;
}

/** voice: the text came from speech recognition (the server tells the model it may hold misheard words). */
export async function send(text: string, retrying = false, voice = false) {
  text = text.trim();
  if ((!text && !retrying) || ai.running) return;
  if (retrying) {
    const m = ai.msgs[ai.msgs.length - 1];
    if (m?.role === "assistant") ai.msgs.pop(); // the failed answer is replaced
  } else {
    ai.msgs.push({ ts: Date.now(), role: "user", parts: [{ t: "text", v: text }] });
    if (!ai.chatId) ai.title = text.slice(0, 40);
  }
  ai.interrupted = false;
  ai.reconnecting = false;
  ai.saved = "";
  syncSeq++;
  const body = JSON.stringify({
    ...(ai.chatId ? { chatId: ai.chatId } : {}), message: text, retry: retrying || undefined, voice: voice || undefined, screen: ai.screen || undefined,
    model: ai.model ?? undefined, effort: ai.effort ?? undefined, webSearch: ai.webSearch ?? undefined,
  });
  const f = await streamFetch();
  const end = await stream((signal) => f(api.aiChatUrl(), { method: "POST", body, headers: headers({ "content-type": "application/json" }), signal }));
  if (end === "replaced") return;
  if (end === "ended") {
    setPending(0);
    return;
  }
  if (ai.chatId) {
    // the server has the question: the answer goes on there, follow it again
    setPending(ai.chatId);
    return reconnect(ai.chatId);
  }
  // never reached the server (no chat id yet): keep the question, offer to send it again
  const m = ai.msgs[ai.msgs.length - 1];
  if (m?.role === "assistant" && m.live) ai.msgs.pop();
  ai.msgs.push({ role: "assistant", parts: [], error: "未能发出：" + (ai.error || "网络错误") });
  emit();
}

/** Ask the last question again: in place on the server, or from scratch when it never got there. */
export async function retry() {
  if (ai.chatId) return send("", true);
  const i = ai.msgs.map((m) => m.role).lastIndexOf("user");
  if (i < 0) return;
  const q = textOf(ai.msgs[i]);
  ai.msgs.splice(i);
  return send(q);
}

export async function stop() {
  if (!ai.chatId) return;
  await api.aiStop(ai.chatId);
}

function fromStored(m: AiMessage): Msg {
  const parts: Part[] = m.steps.length
    ? m.steps.map((s): Part => (s.t === "text" ? { t: "text", v: s.v } : s.t === "think" ? { t: "think", v: s.v, ms: s.ms } : { t: "tool", id: s.id, name: s.name, label: s.label, input: s.input ?? "", ok: s.ok ?? null, output: s.output }))
    : m.content ? [{ t: "text", v: m.content }] : [];
  return { id: m.id, ts: Date.parse(m.createdAt) || undefined, role: m.role, parts, error: m.error, costUsd: m.costUsd, usage: m.usage, latencyMs: m.latencyMs, cards: m.cards };
}

/** Load a chat and, while it is answering, follow it to the end. Throws on HTTP errors. */
async function sync(id: number): Promise<End> {
  const my = ++syncSeq;
  let c;
  try {
    c = await api.aiChat(id);
  } catch (e) {
    if (my === syncSeq && (e as { status?: number }).status === 404 && id === ai.chatId) newChat();
    throw e;
  }
  if (my !== syncSeq) return "replaced";
  setChat(c.id);
  ai.title = c.title;
  ai.msgs = c.messages.map(fromStored);
  ai.interrupted = c.interrupted;
  ai.error = "";
  if (!c.running) {
    stopStream();
    if (saved(PENDING_KEY) === c.id) {
      setPending(0);
      if (!ai.open) ai.unread = true;
    }
    emit();
    return "ended";
  }
  setPending(c.id);
  ai.msgs.push({ role: "assistant", parts: [], live: true }); // the stream replays this turn from its start
  emit();
  const f = await streamFetch();
  const end = await stream((signal) => f(api.aiStreamUrl(c.id), { headers: headers(), signal }));
  if (end === "ended" && my === syncSeq) return sync(id); // the stored answer: complete, every step's result
  return end;
}

/** Show a chat (history, app start); a dropped stream turns into reconnecting. */
export async function openChat(id: number) {
  if (id !== ai.chatId) ai.saved = "";
  ai.reconnecting = false;
  if ((await sync(id)) === "dropped") await reconnect(id);
}

let loop: Promise<void> | null = null;
let loopId = 0;
/** The stream dropped (background, network, server restart): retry with backoff until the turn is over. */
function reconnect(id: number): Promise<void> {
  if (loop && loopId === id) return loop;
  loopId = id;
  loop = (async () => {
    for (let i = 0; i < 10; i++) {
      ai.reconnecting = true;
      emit();
      await new Promise((r) => setTimeout(r, Math.min(15_000, 1000 * 2 ** i)));
      if (ai.chatId !== id || !inFront()) return; // resume() picks it up on return
      try {
        const end = await sync(id);
        if (end !== "dropped") return;
        i = -1; // was connected again for a while: start the backoff over
      } catch (e) {
        log.info("reconnect attempt failed", { id, err: e });
      }
    }
  })().finally(() => {
    if (loopId === id) {
      loop = null;
      ai.reconnecting = false;
      emit();
    }
  });
  return loop;
}

/** App back in front / network back / sheet shown: catch up with the chat on screen or the one left running. */
export async function resume() {
  if (!getSettings().token) return;
  const id = ai.chatId || saved(CHAT_KEY);
  if (!id) return;
  if (ai.running && abort && Date.now() - lastData < 20_000) return; // a live stream is still flowing
  if (!ai.chatId && saved(PENDING_KEY) !== id && !ai.open) return; // nothing in flight: load when the sheet opens
  await openChat(id).catch((e) => log.warn("resume failed", { id, err: e }));
}

export function newChat() {
  stopStream();
  syncSeq++;
  loopId = 0;
  setChat(0);
  setPending(0);
  ai.title = "";
  ai.msgs = [];
  ai.error = "";
  ai.saved = "";
  ai.interrupted = false;
  ai.reconnecting = false;
  emit();
}

/** A question spoken into the floating orb, while the sheet opens. The sheet loads the chat left on screen last time:
 *  wait for it, so the question continues that chat; while an answer is running it waits in the composer instead. */
export async function sendSpoken(text: string) {
  for (let i = 0; i < 60 && !ai.chatId && saved(CHAT_KEY); i++) await new Promise((r) => setTimeout(r, 100));
  if (ai.running) {
    ai.draft = text;
    emit();
    return;
  }
  await send(text, false, true);
}

/** The sheet came into view / left. */
export function setOpen(open: boolean) {
  ai.open = open;
  if (open) ai.unread = false;
  emit();
  if (open) void resume();
}

/** The orb opened the sheet from a page: that page becomes the context of the next questions. */
export function setContext(screen: string) {
  if (ai.screen === screen) return;
  ai.screen = screen;
  emit();
}
export function clearContext() {
  ai.screen = "";
  emit();
}

let started = false;
/** App start (root layout): restore this phone's picks, pick up a question left running, follow foreground and
 *  network changes. */
export async function initAi() {
  if (started) return;
  started = true;
  try {
    const [c, p, m, e, w] = await Promise.all([kv.get(CHAT_KEY), kv.get(PENDING_KEY), kv.get(MODEL_KEY), kv.get(EFFORT_KEY), kv.get(WEB_KEY)]);
    savedVals[CHAT_KEY] = c ?? "";
    savedVals[PENDING_KEY] = p ?? "";
    // picks saved before models were named by line and "off" left the menu
    if (m) ai.model = /^claude-(sonnet|opus)-/.exec(m)?.[1] ?? m;
    if (e) ai.effort = e === "off" ? "low" : e;
    if (w === "1" || w === "0") ai.webSearch = w === "1";
  } catch (e) {
    log.warn("load failed", e);
  }
  emit();
  AppState.addEventListener("change", (s) => {
    if (s !== "active") return;
    if (ai.open && ai.unread) {
      ai.unread = false;
      emit();
    }
    void resume();
  });
  if (Platform.OS === "web") {
    if (typeof window !== "undefined") window.addEventListener("online", () => void resume());
  } else {
    void import("expo-network").then((N) => {
      let was = true;
      N.addNetworkStateListener((st) => {
        const on = st.isConnected !== false && st.isInternetReachable !== false;
        if (on && !was) void resume();
        was = on;
      });
    }).catch((e) => log.warn("network listener failed", e));
  }
  void resume();
}

// ---------- history, memory ----------

export async function loadChats() {
  ai.chats = await api.aiChats();
  emit();
}

export async function deleteChat(id: number) {
  await api.aiDeleteChat(id);
  ai.chats = ai.chats.filter((c) => c.id !== id);
  if (ai.chatId === id) newChat();
  emit();
}

export async function loadNotes() {
  ai.notes = await api.aiNotes();
  emit();
}
export async function addNote(text: string, kind?: AiMemoryKind) {
  await api.aiAddNote(text, kind);
  await loadNotes();
}
export async function deleteNote(id: number) {
  await api.aiDeleteNote(id);
  ai.notes = ai.notes.filter((n) => n.id !== id);
  emit();
}

export const MEMORY_KIND_LABEL: Record<AiMemoryKind, string> = { profile: "口味画像", fact: "事实", reading: "阅读", event: "经历", plan: "计划" };

/** Plain text of a message (copy). */
export const textOf = (m: Msg) =>
  m.parts
    .filter((p) => p.t === "text")
    .map((p) => (p as { v: string }).v)
    .join("\n\n");
