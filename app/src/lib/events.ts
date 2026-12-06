// The one SSE connection (GET /api/events) while logged in. Events update the task store and invalidate the
// cached queries they name; screens never poll. The stream reconnects with Last-Event-ID after a drop (the
// server replays what was missed or sends `resync`), and every drop is logged with its reason; the Tasks
// tab shows the connection state so a dead stream is visible.
import { useSyncExternalStore } from "react";
import { AppState } from "react-native";
import { openEvents, pump } from "./sse";
import { getSettings } from "./settings";
import { invalidate, markStale } from "./query";
import { deviceName, type ServerEvent } from "./api";
import { clearTasks, reloadTasks, removeTask, setIngestPending, upsertTask } from "./tasks";
import { logger } from "./log";
import { cacheImported } from "./bookCache";

const log = logger("events");

export type StreamState = "off" | "connecting" | "open" | "down";
let state: StreamState = "off";
let lastId: string | undefined;
let ctrl: AbortController | null = null;
let retryTimer: ReturnType<typeof setTimeout> | null = null;
let attempt = 0;
let running = false;
const stateListeners = new Set<() => void>();
const eventListeners = new Set<(ev: ServerEvent) => void>();

function setState(s: StreamState) {
  state = s;
  stateListeners.forEach((l) => l());
}

export function onServerEvent(fn: (ev: ServerEvent) => void) {
  eventListeners.add(fn);
  return () => {
    eventListeners.delete(fn);
  };
}

function dispatch(ev: ServerEvent) {
  switch (ev.type) {
    case "hello":
      break;
    case "resync":
      invalidate("");
      void reloadTasks();
      break;
    case "task.updated":
      upsertTask(ev.task);
      if (ev.task.status === "done") {
        if (ev.task.result?.bookIds.length) {
          invalidate("home");
          if (ev.task.kind === "download") cacheImported(ev.task.result.bookIds);
        }
        // the source item now shows "Already in library" / downloaded chapters
        if (ev.task.source) invalidate(`srcitem:${ev.task.source.sourceId}:${ev.task.source.itemId}`);
      }
      break;
    case "task.removed":
      removeTask(ev.taskId);
      break;
    case "library.changed":
      invalidate("home");
      invalidate("books");
      invalidate("libraries");
      invalidate("library:");
      invalidate("search");
      for (const id of ev.bookIds) invalidate(`book:${id}`);
      for (const id of ev.seriesIds) invalidate(`series:${id}`);
      invalidate("seriesList");
      invalidate("works");
      invalidate("me"); // the quota counts my library
      break;
    case "library.scan":
      invalidate("libraries");
      invalidate("library:");
      if (ev.state === "idle") invalidate("home");
      break;
    case "ingest.changed":
      setIngestPending(ev.pending);
      invalidate("ingest");
      break;
    case "progress.updated":
      // our own saves while reading: lists reload when shown again, not on every page turn
      if (ev.device === deviceName) {
        markStale("home");
        markStale(`book:${ev.bookId}`);
      } else {
        invalidate("home");
        invalidate(`book:${ev.bookId}`);
      }
      break;
    case "source.status":
      invalidate("sources");
      invalidate(`source:${ev.sourceId}`);
      break;
  }
  eventListeners.forEach((l) => l(ev));
}

async function connect() {
  if (!running || ctrl) return;
  const c = new AbortController();
  ctrl = c;
  setState("connecting");
  try {
    const r = await openEvents(lastId, c.signal);
    if (!r.ok || !r.body) throw new Error(`HTTP ${r.status}`);
    setState("open");
    // after a gap without replay (first connect or no id) the task list is loaded fresh
    if (!lastId) void reloadTasks();
    attempt = 0;
    await pump(
      r,
      (ev, id) => {
        if (id) lastId = id;
        dispatch(ev);
      },
      () => undefined,
    );
    log.info("stream ended by server");
  } catch (e) {
    if (c.signal.aborted) return;
    log.warn("stream failed", e);
  } finally {
    if (ctrl === c) ctrl = null;
  }
  if (!running || c.signal.aborted) return;
  setState("down");
  // Reconnect is how SSE works (Last-Event-ID replay); the delay grows so a dead server is not hammered.
  const delay = [1000, 3000, 10_000, 30_000][Math.min(attempt++, 3)];
  log.info(`reconnecting in ${delay / 1000}s`);
  retryTimer = setTimeout(() => void connect(), delay);
}

export function startEvents() {
  if (running || !getSettings().token) return;
  running = true;
  attempt = 0;
  void connect();
}

export function stopEvents(reset = false) {
  running = false;
  if (retryTimer) clearTimeout(retryTimer);
  retryTimer = null;
  ctrl?.abort();
  ctrl = null;
  if (reset) {
    lastId = undefined;
    clearTasks();
  }
  setState("off");
}

/** Reconnect now (user tapped Reconnect, or the app came back to the foreground). */
export function reconnectEvents() {
  stopEvents();
  startEvents();
}

AppState.addEventListener("change", (s) => {
  if (!getSettings().token) return;
  if (s === "active") reconnectEvents();
  else if (s === "background") stopEvents();
});

export const useStreamState = () =>
  useSyncExternalStore(
    (l) => {
      stateListeners.add(l);
      return () => stateListeners.delete(l);
    },
    () => state,
  );
