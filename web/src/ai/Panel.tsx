// The assistant's side panel (docs/AI.md): chat with streaming answers, thinking and tool steps, cards; a model menu,
// the chat history and the memory pane. Right-hand panel on wide screens, full screen on narrow ones; it stays mounted
// while closed so a running answer keeps streaming.
import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { useLocation } from "react-router";
import { aiCostLine } from "@shared/api-client";
import type { AiChatSummary, AiMemory, AiMemoryKind, AiOptions, AiStatus } from "@shared/api-types";
import { api } from "@/api";
import { Icon } from "@/ui/icons";
import { confirm, Toggle } from "@/ui/kit";
import { Bars } from "@/ui/skeleton";
import { toast, toastError } from "@/ui/toast";
import { Markdown } from "./Markdown";
import { setPanelOpen, usePanelOpen } from "./panelOpen";
import { ask, getPrefs, newChat, onChatsChanged, openChat, retry, screenOf, setPrefs, stop, useAi, type Msg, type Part, type Prefs } from "./state";
import "./ai.css";

const KIND: Record<AiMemoryKind, string> = { profile: "口味画像", fact: "事实", reading: "阅读", event: "经历", plan: "计划" };
const secs = (ms: number) => (ms < 10_000 ? (ms / 1000).toFixed(1) : String(Math.round(ms / 1000)));

/** The top-bar button that opens the panel. */
export function AiButton() {
  const open = usePanelOpen();
  const { busy } = useAi();
  return (
    <button className={`ibtn ai-entry${open ? " on" : ""}`} title="书库助手" aria-label="书库助手" onClick={() => setPanelOpen(!open)}>
      <svg className="i" viewBox="0 0 24 24" aria-hidden="true">
        <path d="M12 3.5l1.9 4.6 4.6 1.9-4.6 1.9L12 16.5l-1.9-4.6L5.5 10l4.6-1.9z" />
        <path d="M18.5 15.5l.8 1.9 1.9.8-1.9.8-.8 1.9-.8-1.9-1.9-.8 1.9-.8z" />
      </svg>
      {busy ? <span className="ai-dot" /> : null}
    </button>
  );
}

// ---------- steps ----------
function ToolRow({ p }: { p: Extract<Part, { t: "tool" }> }) {
  const [open, setOpen] = useState(false);
  let input = p.input ?? "";
  try {
    const a = JSON.parse(input || "{}") as Record<string, unknown>;
    const kv = Object.entries(a);
    input = kv.length ? kv.map(([k, v]) => `${k}: ${typeof v === "string" ? v : JSON.stringify(v)}`).join("\n") : "（无参数）";
  } catch {
    // keep as sent
  }
  return (
    <div className="ai-step">
      <button className="ai-step-h" onClick={() => setOpen(!open)}>
        {p.ok == null ? <span className="spin" /> : p.ok ? <Icon name="check" size="sm" /> : <Icon name="alert" size="sm" />}
        <span className={`grow${p.ok === false ? " fail" : ""}`}>{p.label || p.name}</span>
        <Icon name={open ? "down" : "chevron"} size="sm" />
      </button>
      {open ? (
        <div className="ai-step-b">
          <small>请求</small>
          <pre>{input}</pre>
          {p.output != null ? (
            <>
              <small>{p.ok === false ? "错误" : "结果"}</small>
              <pre>{p.output || "（空）"}</pre>
            </>
          ) : null}
        </div>
      ) : null}
    </div>
  );
}

function Thought({ p, now }: { p: Extract<Part, { t: "think" }> & { live?: boolean; t0?: number }; now: number }) {
  const [open, setOpen] = useState(false);
  const ms = p.ms ?? (p.live && p.t0 ? now - p.t0 : 0);
  const text = p.v.trim();
  return (
    <div className="ai-step">
      <button className="ai-step-h" onClick={() => setOpen(!open)} disabled={!text}>
        {p.live ? <span className="spin" /> : <Icon name="info" size="sm" />}
        <span className="grow">{p.live ? `正在思考 ${secs(ms)} 秒` : `思考了 ${secs(ms)} 秒`}</span>
        {text ? <Icon name={open ? "down" : "chevron"} size="sm" /> : null}
      </button>
      {open || (p.live && text) ? <div className="ai-think">{p.live && !open ? "…" + text.slice(-240) : text}</div> : null}
    </div>
  );
}

/** Consecutive thinking and tool calls: open while live, folded to one line once the answer moves on. */
function Steps({ parts, live }: { parts: Part[]; live: boolean }) {
  const [open, setOpen] = useState<boolean | null>(null);
  const [now, setNow] = useState(Date.now());
  useEffect(() => {
    if (!live) return;
    const t = setInterval(() => setNow(Date.now()), 250);
    return () => clearInterval(t);
  }, [live]);
  const tools = parts.filter((p) => p.t === "tool").length;
  const thinks = parts.length - tools;
  const failed = parts.some((p) => p.t === "tool" && p.ok === false);
  const shown = open ?? live;
  const summary = [thinks ? `思考 ${thinks} 次` : "", tools ? `${tools} 步` : ""].filter(Boolean).join(" · ");
  return (
    <div className={`ai-steps${shown ? " open" : ""}`}>
      <button className="ai-steps-h" onClick={() => setOpen(!shown)}>
        {live ? <span className="spin" /> : failed ? <Icon name="alert" size="sm" /> : <Icon name="check" size="sm" />}
        <span className="grow">{live ? `正在处理 · ${summary}` : summary}</span>
        <Icon name={shown ? "down" : "chevron"} size="sm" />
      </button>
      {shown ? (
        <div className="ai-steps-b">
          {parts.map((p, i) => (p.t === "tool" ? <ToolRow key={p.id} p={p} /> : p.t === "think" ? <Thought key={i} p={p} now={now} /> : null))}
        </div>
      ) : null}
    </div>
  );
}

function Answer({ m, last, busy }: { m: Msg; last: boolean; busy: boolean }) {
  // text parts in order; runs of thinking / tool parts between them become one Steps box
  const out: React.ReactNode[] = [];
  let run: Part[] = [];
  const flush = (i: number, liveRun: boolean) => {
    if (run.length) out.push(<Steps key={`s${i}`} parts={run} live={liveRun} />);
    run = [];
  };
  m.parts.forEach((p, i) => {
    if (p.t === "text") {
      flush(i, false);
      if (p.v) out.push(<Markdown key={i} text={p.v} cards={m.cards} live={m.live} />);
    } else run.push(p);
  });
  flush(m.parts.length, !!m.live);
  const empty = m.live && !m.parts.length;
  return (
    <div className="ai-answer">
      {empty ? <div className="ai-wait"><span className="spin" />正在想…</div> : null}
      {out}
      {m.memories.map((t, i) => <div key={i} className="ai-memo"><Icon name="bookmark" size="sm" />已记住：{t}</div>)}
      {m.error ? (
        <div className="ai-err">
          <Icon name="alert" size="sm" />
          <span className="grow">{m.error === "已停止" ? "已停止" : `未能回答：${m.error}`}</span>
          {last && !busy ? <button className="btn sm" onClick={retry}>重试</button> : null}
        </div>
      ) : null}
      {!m.live && !m.error ? <div className="ai-cost">{aiCostLine(m)}</div> : null}
    </div>
  );
}

// ---------- model menu ----------
function ModelMenu({ opts, onClose }: { opts: AiOptions; onClose: () => void }) {
  const [p, setP] = useState<Prefs>(getPrefs());
  const save = (n: Prefs) => {
    setP(n);
    setPrefs(n);
  };
  const model = p.model || opts.defaults.model;
  const web = p.webSearch ?? opts.webSearch.default;
  useEffect(() => {
    const close = (e: Event) => !(e.target as Element).closest?.(".ai-menu, .ai-model") && onClose();
    setTimeout(() => document.addEventListener("pointerdown", close), 0);
    return () => document.removeEventListener("pointerdown", close);
  }, [onClose]);
  return (
    <div className="ai-menu" role="menu">
      <small>模型</small>
      {opts.models.map((m) => (
        <button key={m.value} className={m.value === model ? "on" : ""} onClick={() => save({ ...p, model: m.value })}>
          <span className="grow"><b>{m.label}</b><em>{m.hint}</em></span>
          {m.value === model ? <Icon name="check" size="sm" /> : null}
        </button>
      ))}
      <small>思考</small>
      <div className="chips" style={{ padding: "2px 8px 6px" }}>
        {opts.efforts.map((e) => (
          <button key={e.value} title={e.hint} className={`chip${(p.effort ?? "") === e.value ? " on" : ""}`} onClick={() => save({ ...p, effort: e.value as Prefs["effort"] })}>
            {e.label}
          </button>
        ))}
      </div>
      <div className="ai-menu-row">
        <span className="grow"><b>联网搜索</b><em>{opts.webSearch.hint}</em></span>
        <Toggle on={web} label="联网搜索" onChange={(v) => save({ ...p, webSearch: v })} />
      </div>
    </div>
  );
}

// ---------- history and memory ----------
function History({ onOpen }: { onOpen: () => void }) {
  const [list, setList] = useState<AiChatSummary[] | null>(null);
  const { chatId } = useAi();
  const load = () => api.aiChats().then(setList, (e) => toastError("未能读取对话列表", e));
  useEffect(() => {
    void load();
    return onChatsChanged(() => void load());
  }, []);
  if (!list) return <div className="ai-pane"><Bars n={5} h={52} /></div>;
  if (!list.length) return <div className="ai-pane ai-hint">还没有对话。</div>;
  return (
    <div className="ai-pane">
      {list.map((c) => (
        <div key={c.id} className={`ai-hist${c.id === chatId ? " on" : ""}`}>
          <button className="grow" onClick={() => { openChat(c.id).catch((e) => toastError("未能打开对话", e)); onOpen(); }}>
            <div className="t">{c.running ? <span className="ai-dot inline" /> : null}{c.title || "新对话"}</div>
            <div className="s">{new Date(c.updatedAt).toLocaleString("zh-CN", { hour12: false, month: "numeric", day: "numeric", hour: "2-digit", minute: "2-digit" })}{c.costUsd ? ` · $${c.costUsd.toFixed(3)}` : ""}</div>
          </button>
          <button
            className="ibtn"
            aria-label="删除对话"
            title="删除对话"
            onClick={async () => {
              if (!(await confirm({ title: "删除这个对话？", body: c.title, ok: "删除" }))) return;
              try {
                await api.aiDeleteChat(c.id);
                if (c.id === chatId) newChat();
                setList((l) => l?.filter((x) => x.id !== c.id) ?? null);
                toast("已删除对话");
              } catch (e) {
                toastError("未能删除对话", e);
              }
            }}
          >
            <Icon name="trash" size="sm" />
          </button>
        </div>
      ))}
    </div>
  );
}

function Memory() {
  const [list, setList] = useState<AiMemory[] | null>(null);
  const [text, setText] = useState("");
  const [saving, setSaving] = useState(false);
  useEffect(() => {
    api.aiNotes().then(setList, (e) => toastError("未能读取记忆", e));
  }, []);
  const add = async () => {
    const t = text.trim();
    if (!t) return;
    setSaving(true);
    try {
      const m = await api.aiAddNote(t);
      setList((l) => [m, ...(l ?? []).filter((x) => x.id !== m.id)]);
      setText("");
      toast("已记住");
    } catch (e) {
      toastError("未能保存", e);
    } finally {
      setSaving(false);
    }
  };
  return (
    <div className="ai-pane">
      <p className="ai-hint">助手会记住你的口味和约定，口味画像每次都带上，其余的按问题回忆。</p>
      <form className="ai-addnote" onSubmit={(e) => { e.preventDefault(); void add(); }}>
        <input className="input" value={text} onChange={(e) => setText(e.target.value)} placeholder="写一条口味或规则，如：不看恐怖小说" maxLength={300} />
        <button className="btn primary" disabled={saving || !text.trim()}>{saving ? <span className="spin" /> : null}添加</button>
      </form>
      {!list ? <Bars n={4} h={44} /> : !list.length ? <div className="ai-hint">还没有记忆。</div> : null}
      {list?.map((m) => (
        <div key={m.id} className="ai-note">
          <span className={`ai-kind ${m.kind}`}>{KIND[m.kind] ?? m.kind}</span>
          <span className="grow">{m.text}</span>
          <button
            className="ibtn"
            aria-label="删除记忆"
            title="删除记忆"
            onClick={async () => {
              if (!(await confirm({ title: "删除这条记忆？", body: m.text, ok: "删除" }))) return;
              try {
                await api.aiDeleteNote(m.id);
                setList((l) => l?.filter((x) => x.id !== m.id) ?? null);
                toast("已删除记忆");
              } catch (e) {
                toastError("未能删除记忆", e);
              }
            }}
          >
            <Icon name="trash" size="sm" />
          </button>
        </div>
      ))}
    </div>
  );
}

// ---------- the panel ----------
const SUGGESTIONS = ["书库里有哪些科幻小说，推荐一本我没读过的", "我最近在读什么，读到哪了", "帮我总结一下最近的读书笔记"];

export function AiPanel() {
  const open = usePanelOpen();
  const st = useAi();
  const loc = useLocation();
  const [view, setView] = useState<"chat" | "history" | "memory">("chat");
  const [text, setText] = useState("");
  const [menu, setMenu] = useState(false);
  const [opts, setOpts] = useState<AiOptions | null>(null);
  const [status, setStatus] = useState<AiStatus | null>(null);
  const [prefsTick, setPrefsTick] = useState(0);
  const scroller = useRef<HTMLDivElement>(null);
  const stick = useRef(true);
  const input = useRef<HTMLTextAreaElement>(null);

  useEffect(() => {
    if (!open) return;
    if (!status) api.aiStatus().then(setStatus, (e) => console.warn("[web] ai status", e));
    if (!opts) api.aiOptions().then(setOpts, (e) => console.warn("[web] ai options", e));
    setTimeout(() => input.current?.focus(), 200);
    const esc = (e: KeyboardEvent) => e.key === "Escape" && !document.querySelector(".modal") && setPanelOpen(false);
    window.addEventListener("keydown", esc);
    return () => window.removeEventListener("keydown", esc);
  }, [open, status, opts]);

  // keep the newest text in view while it streams, unless the reader scrolled up
  useLayoutEffect(() => {
    const el = scroller.current;
    if (el && stick.current) el.scrollTop = el.scrollHeight;
  }, [st.msgs, view]);

  const send = () => {
    if (!text.trim() || st.busy) return;
    stick.current = true;
    ask(text, screenOf(loc.pathname));
    setText("");
  };

  const prefs = getPrefs();
  void prefsTick;
  const modelLabel = opts ? (opts.models.find((m) => m.value === (prefs.model || opts.defaults.model))?.label ?? prefs.model) : "";
  const effortLabel = opts && prefs.effort ? opts.efforts.find((e) => e.value === prefs.effort)?.label : "";
  const disabled = status && !status.configured;
  const lastAssistant = st.msgs.length - 1;

  return (
    <>
      {open ? <div className="ai-backdrop" onClick={() => setPanelOpen(false)} /> : null}
      <aside className={`ai-panel${open ? " open" : ""}`} aria-hidden={!open} aria-label="书库助手">
        <header className="ai-head">
          {view === "chat" ? (
            <>
              <div className="ai-title grow">{st.title || "书库助手"}</div>
              {opts ? (
                <button className="chip ai-model" onClick={() => setMenu(!menu)} title="模型、思考和联网">
                  {modelLabel}{effortLabel ? ` · ${effortLabel}` : ""}
                  <Icon name="down" size="sm" />
                </button>
              ) : null}
              <button className="ibtn" title="新对话" aria-label="新对话" onClick={() => { newChat(); setView("chat"); input.current?.focus(); }} disabled={!st.msgs.length && !st.chatId}>
                <Icon name="plus" />
              </button>
              <button className="ibtn" title="对话记录" aria-label="对话记录" onClick={() => setView("history")}><Icon name="list" /></button>
              <button className="ibtn" title="记忆" aria-label="记忆" onClick={() => setView("memory")}><Icon name="bookmark" /></button>
            </>
          ) : (
            <>
              <button className="back" onClick={() => setView("chat")}><Icon name="back" size="sm" />返回</button>
              <div className="ai-title grow">{view === "history" ? "对话记录" : "偏好与记忆"}</div>
            </>
          )}
          <button className="ibtn" title="关闭" aria-label="关闭" onClick={() => setPanelOpen(false)}><Icon name="close" /></button>
          {menu && opts ? <ModelMenu opts={opts} onClose={() => { setMenu(false); setPrefsTick((x) => x + 1); }} /> : null}
        </header>

        {view === "history" ? <History onOpen={() => setView("chat")} /> : null}
        {view === "memory" ? <Memory /> : null}

        <div
          className="ai-body"
          ref={scroller}
          hidden={view !== "chat"}
          onScroll={(e) => {
            const el = e.currentTarget;
            stick.current = el.scrollHeight - el.scrollTop - el.clientHeight < 60;
          }}
        >
          {st.loading ? <Bars n={3} h={70} gap={10} /> : null}
          {!st.loading && !st.msgs.length ? (
            <div className="ai-empty">
              <h3>想读点什么</h3>
              <p>我能查书库、看你的阅读记录和笔记、推荐书，也能在线找书并下载入库。</p>
              {!disabled ? (
                <div className="ai-sugg">
                  {SUGGESTIONS.map((s) => <button key={s} className="chip" onClick={() => { stick.current = true; ask(s, screenOf(loc.pathname)); }}>{s}</button>)}
                </div>
              ) : null}
            </div>
          ) : null}
          {st.msgs.map((m, i) =>
            m.role === "user" ? (
              <div key={m.key} className="ai-q">{m.content}</div>
            ) : (
              <Answer key={m.key} m={m} last={i === lastAssistant} busy={st.busy} />
            ),
          )}
          {st.interrupted && !st.busy ? (
            <div className="ai-err">
              <Icon name="alert" size="sm" />
              <span className="grow">这个问题没有答完（服务重启过）</span>
              <button className="btn sm" onClick={retry}>重试</button>
            </div>
          ) : null}
        </div>

        {view === "chat" ? (
          disabled ? (
            <div className="ai-foot ai-hint">{status?.message || "AI 助手还没有配置"}</div>
          ) : (
            <form className="ai-foot" onSubmit={(e) => { e.preventDefault(); send(); }}>
              <textarea
                ref={input}
                className="textarea"
                rows={1}
                value={text}
                placeholder="问点什么"
                title="Enter 发送，Shift+Enter 换行"
                onChange={(e) => setText(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === "Enter" && !e.shiftKey && !e.nativeEvent.isComposing) {
                    e.preventDefault();
                    send();
                  }
                }}
              />
              {st.busy ? (
                <button type="button" className="ibtn ai-send stop" title="停止" aria-label="停止" onClick={() => stop().catch((e) => toastError("未能停止", e))}>
                  <Icon name="stop" />
                </button>
              ) : (
                <button className="ibtn ai-send" title="发送" aria-label="发送" disabled={!text.trim()}>
                  <svg className="i" viewBox="0 0 24 24" aria-hidden="true"><path d="M12 19V5M6 11l6-6 6 6" /></svg>
                </button>
              )}
            </form>
          )
        ) : null}
      </aside>
    </>
  );
}
