// Toasts for results (in progress… / done… / failed…), with an optional action. Errors show the server's message and,
// when the server gives one, its action (retry / re-verify / sign in / open settings / view tasks).
import { useSyncExternalStore } from "react";
import { ApiError } from "@/api";

export interface ToastMsg {
  id: number;
  title: string;
  body?: string;
  error?: boolean;
  action?: { label: string; onClick: () => void };
  leaving?: boolean;
}

let items: ToastMsg[] = [];
const subs = new Set<() => void>();
let seq = 0;
const emit = () => subs.forEach((s) => s());

function remove(id: number) {
  items = items.map((t) => (t.id === id ? { ...t, leaving: true } : t));
  emit();
  setTimeout(() => {
    items = items.filter((t) => t.id !== id);
    emit();
  }, 200);
}

export function toast(title: string, body?: string, action?: ToastMsg["action"], error = false) {
  const id = ++seq;
  items = [...items.slice(-2), { id, title, body, action, error }];
  emit();
  setTimeout(() => remove(id), action || error ? 6500 : 3000);
}

/** Error action handler, installed by the app (it knows how to navigate). */
let actionHandler: (e: ApiError) => ToastMsg["action"] | undefined = () => undefined;
export function setErrorActionHandler(fn: typeof actionHandler) {
  actionHandler = fn;
}

export function toastError(title: string, e: unknown, action?: ToastMsg["action"]) {
  const msg = e instanceof ApiError || e instanceof Error ? e.message : String(e);
  console.warn(`[web] ${title}:`, e);
  toast(title, msg, action ?? (e instanceof ApiError ? actionHandler(e) : undefined), true);
}

export function ToastHost() {
  const list = useSyncExternalStore(
    (l) => {
      subs.add(l);
      return () => subs.delete(l);
    },
    () => items,
  );
  return (
    <div className="toasts" role="status" aria-live="polite">
      {list.map((t) => (
        <div key={t.id} className={`toast${t.error ? " err" : ""}${t.leaving ? " out" : ""}`}>
          <div className="grow">
            <b>{t.title}</b>
            {t.body ? <small>{t.body}</small> : null}
          </div>
          {t.action ? (
            <button
              onClick={() => {
                t.action!.onClick();
                remove(t.id);
              }}
            >
              {t.action.label}
            </button>
          ) : null}
        </div>
      ))}
    </div>
  );
}
