// Task store: loaded once per connection with GET /api/tasks (active + recent), then kept current by SSE
// task.updated / task.removed (lib/events.ts). Screens never poll task progress.
import { useMemo, useSyncExternalStore } from "react";
import { newerTask } from "@shared/api-client";
import { api, type Task } from "./api";
import { logger } from "./log";

const log = logger("tasks");

let tasks = new Map<number, Task>();
let list: Task[] = [];
let loaded = false;
let loadError: string | null = null;
let ingestPending = 0;
const listeners = new Set<() => void>();

function emit() {
  list = [...tasks.values()].sort((a, b) => b.createdAt.localeCompare(a.createdAt) || b.id - a.id);
  listeners.forEach((l) => l());
}

export async function reloadTasks() {
  try {
    const [active, recent, ingest] = await Promise.all([api.tasks({ state: "active" }), api.tasks({ state: "recent" }), api.ingest("pending").catch((e) => { log.warn("ingest list failed", e); return null; })]);
    const m = new Map<number, Task>();
    for (const t of [...recent, ...active]) m.set(t.id, t);
    tasks = m;
    if (ingest) ingestPending = ingest.length;
    loaded = true;
    loadError = null;
  } catch (e) {
    loadError = e instanceof Error ? e.message : String(e);
    log.warn("reload failed", e);
  }
  emit();
}

export function upsertTask(t: Task) {
  // keep the newest copy: an event can arrive before the POST/GET response that created or read the task
  tasks.set(t.id, newerTask(tasks.get(t.id), t));
  emit();
}

export function removeTask(id: number) {
  tasks.delete(id);
  emit();
}

export function setIngestPending(n: number) {
  ingestPending = n;
  emit();
}

export function clearTasks() {
  tasks = new Map();
  loaded = false;
  ingestPending = 0;
  emit();
}

const subscribe = (l: () => void) => {
  listeners.add(l);
  return () => listeners.delete(l);
};

export const isActive = (t: Task) => t.status === "queued" || t.status === "running";

export function useTasks() {
  const all = useSyncExternalStore(subscribe, () => list);
  const state = useSyncExternalStore(subscribe, () => (loaded ? "ok" : loadError ? "error" : "loading"));
  return { tasks: all, state, error: loadError };
}

export function useActiveCount() {
  return useSyncExternalStore(subscribe, () => list.filter(isActive).length);
}

export function useIngestPending() {
  return useSyncExternalStore(subscribe, () => ingestPending);
}

/** Newest task for a source item (live progress on the item page). */
export function useSourceTasks(sourceId: string, itemId: string) {
  const all = useSyncExternalStore(subscribe, () => list);
  return useMemo(() => all.filter((t) => t.source?.sourceId === sourceId && t.source.itemId === itemId), [all, sourceId, itemId]);
}
