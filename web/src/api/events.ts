// SSE: one EventSource for the whole app (cookie auth); listeners subscribe by event type.
// Components refetch what an event names — no polling (docs/DESIGN.md). The browser reconnects by itself and
// sends Last-Event-ID; the server replays or sends `resync`.
import type { ServerEvent, Task } from "@shared/api-types";
import { newerTask } from "@shared/api-client";
import { api } from "./index";

type Listener = (ev: ServerEvent) => void;
const listeners = new Set<Listener>();
const stateSubs = new Set<() => void>();
let source: EventSource | null = null;
let state: "connecting" | "open" | "lost" = "connecting";
// Latest copy of each task seen on the stream, so a view that learns a task id late (a fast task can finish
// before the POST that created it returns) still gets its newest state without polling.
const tasks = new Map<number, Task>();

export function latestTask(id: number): Task | undefined {
  return tasks.get(id);
}

function setState(s: typeof state) {
  state = s;
  stateSubs.forEach((f) => f());
}

export function connectEvents() {
  if (source) return;
  source = new EventSource(api.eventsUrl(), { withCredentials: true });
  source.onopen = () => setState("open");
  source.onmessage = (m) => {
    let ev: ServerEvent;
    try {
      ev = JSON.parse(m.data);
    } catch {
      console.warn("[web] bad event", m.data);
      return;
    }
    if (ev.type === "task.updated") tasks.set(ev.task.id, newerTask(tasks.get(ev.task.id), ev.task));
    if (ev.type === "task.removed") tasks.delete(ev.taskId);
    listeners.forEach((l) => l(ev));
  };
  source.onerror = () => {
    console.warn("[web] events: connection lost, the browser reconnects with Last-Event-ID");
    setState("lost");
  };
}

export function disconnectEvents() {
  source?.close();
  source = null;
}

export function onEvent(l: Listener) {
  listeners.add(l);
  return () => {
    listeners.delete(l);
  };
}

export function eventsState() {
  return state;
}

export function onEventsState(f: () => void) {
  stateSubs.add(f);
  return () => {
    stateSubs.delete(f);
  };
}
