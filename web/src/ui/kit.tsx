// Small building blocks: buttons (with busy state), toggles, segmented controls, modal, menu, confirm, states.
import { useEffect, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { createRoot } from "react-dom/client";
import { Icon, type IconName } from "./icons";
import { toastError } from "./toast";

type BtnProps = Omit<React.ButtonHTMLAttributes<HTMLButtonElement>, "onClick"> & {
  kind?: "primary" | "danger" | "ghost" | "solid-danger";
  size?: "sm" | "lg";
  icon?: IconName;
  /** Async handlers show a spinner while running; a thrown error becomes a toast with `errorTitle`. */
  onClick?: (e: React.MouseEvent<HTMLButtonElement>) => unknown;
  errorTitle?: string;
};

export function Button({ kind, size, icon, onClick, errorTitle, children, className, disabled, ...rest }: BtnProps) {
  const [busy, setBusy] = useState(false);
  const cls = ["btn", kind === "solid-danger" ? "danger solid" : kind, size, className].filter(Boolean).join(" ");
  return (
    <button
      {...rest}
      className={cls}
      disabled={disabled || busy}
      onClick={async (e) => {
        const r = onClick?.(e);
        if (r instanceof Promise) {
          setBusy(true);
          try {
            await r;
          } catch (err) {
            toastError(errorTitle ?? "操作未完成", err);
          } finally {
            setBusy(false);
          }
        }
      }}
    >
      {busy ? <span className="spin" /> : icon ? <Icon name={icon} size="sm" /> : null}
      {children}
    </button>
  );
}

export function IconButton({ name, label, onClick, on, disabled }: { name: IconName; label: string; onClick?: (e: React.MouseEvent) => void; on?: boolean; disabled?: boolean }) {
  return (
    <button className={`ibtn${on ? " on" : ""}`} title={label} aria-label={label} onClick={onClick} disabled={disabled}>
      <Icon name={name} />
    </button>
  );
}

export function Toggle({ on, onChange, label, disabled }: { on: boolean; onChange: (v: boolean) => void; label: string; disabled?: boolean }) {
  return <button className={`toggle${on ? " on" : ""}`} role="switch" aria-checked={on} aria-label={label} disabled={disabled} onClick={() => onChange(!on)} />;
}

/** Segmented control with a sliding thumb. */
export function Segmented<T extends string>({ value, options, onChange }: { value: T; options: [T, ReactNode][]; onChange: (v: T) => void }) {
  const ref = useRef<HTMLDivElement>(null);
  const [thumb, setThumb] = useState<{ left: number; width: number } | null>(null);
  useLayoutEffect(() => {
    const el = ref.current?.querySelector<HTMLButtonElement>("button.on");
    if (el) setThumb({ left: el.offsetLeft, width: el.offsetWidth });
  }, [value, options.length]);
  return (
    <div className="seg" ref={ref}>
      {thumb ? <span className="thumb" style={thumb} /> : null}
      {options.map(([v, label]) => (
        <button key={v} className={v === value ? "on" : ""} onClick={() => onChange(v)}>
          {label}
        </button>
      ))}
    </div>
  );
}

// ---------- modal ----------
export function Modal({ title, onClose, children, footer, wide }: { title: ReactNode; onClose: () => void; children: ReactNode; footer?: ReactNode; wide?: boolean }) {
  const [leaving, setLeaving] = useState(false);
  const close = () => {
    setLeaving(true);
    setTimeout(onClose, 180);
  };
  useEffect(() => {
    const k = (e: KeyboardEvent) => e.key === "Escape" && close();
    window.addEventListener("keydown", k);
    const prev = document.body.style.overflow;
    document.body.style.overflow = "hidden";
    return () => {
      window.removeEventListener("keydown", k);
      document.body.style.overflow = prev;
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);
  return createPortal(
    <>
      <div className={`backdrop${leaving ? " out" : ""}`} onClick={close} />
      <div className={`modal${wide ? " wide" : ""}${leaving ? " out" : ""}`} role="dialog" aria-modal="true">
        <div className="modal-h">
          <h3>{title}</h3>
          <IconButton name="close" label="关闭" onClick={close} />
        </div>
        <div className="modal-b">{children}</div>
        {footer ? <div className="modal-f">{footer}</div> : null}
      </div>
    </>,
    document.body,
  );
}

/** Promise-based confirm for destructive actions. */
export function confirm(o: { title: string; body?: string; ok?: string; danger?: boolean }): Promise<boolean> {
  return new Promise((resolve) => {
    const host = document.createElement("div");
    document.body.append(host);
    const root = createRoot(host);
    const done = (v: boolean) => {
      resolve(v);
      setTimeout(() => {
        root.unmount();
        host.remove();
      }, 0);
    };
    function C() {
      const [open, setOpen] = useState(true);
      const finish = (v: boolean) => {
        setOpen(false);
        done(v);
      };
      if (!open) return null;
      return (
        <Modal
          title={o.title}
          onClose={() => finish(false)}
          footer={
            <>
              <button className="btn" onClick={() => finish(false)}>
                取消
              </button>
              <button className={`btn ${o.danger === false ? "primary" : "danger solid"}`} autoFocus onClick={() => finish(true)}>
                {o.ok ?? "确定"}
              </button>
            </>
          }
        >
          {o.body ? <p className="muted" style={{ margin: "0 0 6px", lineHeight: 1.6 }}>{o.body}</p> : null}
        </Modal>
      );
    }
    root.render(<C />);
  });
}

// ---------- dropdown menu ----------
export interface MenuItem {
  label: string;
  icon?: IconName;
  danger?: boolean;
  onClick: () => unknown;
  hidden?: boolean;
}

export function MenuButton({ items, label = "更多", icon = "more", children }: { items: (MenuItem | "-")[]; label?: string; icon?: IconName; children?: ReactNode }) {
  const [pos, setPos] = useState<{ top: number; right: number } | null>(null);
  const ref = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    if (!pos) return;
    const close = (e: Event) => {
      if (!(e.target as Element).closest?.(".menu")) setPos(null);
    };
    const esc = (e: KeyboardEvent) => e.key === "Escape" && setPos(null);
    setTimeout(() => document.addEventListener("pointerdown", close), 0);
    window.addEventListener("keydown", esc);
    window.addEventListener("scroll", () => setPos(null), { once: true, capture: true });
    return () => {
      document.removeEventListener("pointerdown", close);
      window.removeEventListener("keydown", esc);
    };
  }, [pos]);
  const open = () => {
    const r = ref.current!.getBoundingClientRect();
    setPos({ top: r.bottom + 6, right: Math.max(8, window.innerWidth - r.right) });
  };
  const visible = items.filter((x) => x === "-" || !x.hidden);
  return (
    <>
      {children ? (
        <button ref={ref} className="btn" onClick={open}>
          {children}
          <Icon name="down" size="sm" />
        </button>
      ) : (
        <button ref={ref} className="ibtn" aria-label={label} title={label} onClick={open}>
          <Icon name={icon} />
        </button>
      )}
      {pos
        ? createPortal(
            <div className="menu" style={pos} role="menu">
              {visible.map((it, i) =>
                it === "-" ? (
                  <hr key={i} />
                ) : (
                  <button
                    key={i}
                    className={it.danger ? "danger" : ""}
                    onClick={async () => {
                      setPos(null);
                      try {
                        await it.onClick();
                      } catch (e) {
                        toastError(`未能${it.label}`, e);
                      }
                    }}
                  >
                    {it.icon ? <Icon name={it.icon} size="sm" /> : null}
                    {it.label}
                  </button>
                ),
              )}
            </div>,
            document.body,
          )
        : null}
    </>
  );
}

// ---------- states ----------
export function Empty({ icon = "books", title, body, action }: { icon?: IconName; title: string; body?: string; action?: ReactNode }) {
  return (
    <div className="empty">
      <Icon name={icon} />
      <h3>{title}</h3>
      {body ? <p>{body}</p> : null}
      {action}
    </div>
  );
}

export function ErrorState({ error, retry }: { error: unknown; retry?: () => void }) {
  const msg = error instanceof Error ? error.message : String(error);
  return (
    <div className="errbox" role="alert">
      <Icon name="alert" />
      <div className="grow">{msg}</div>
      {retry ? (
        <button className="btn sm" onClick={retry}>
          重试
        </button>
      ) : null}
    </div>
  );
}

export function GridSkeleton({ n = 12 }: { n?: number }) {
  return (
    <div className="bgrid">
      {Array.from({ length: n }, (_, i) => (
        <div key={i} className="bcard" style={{ animation: "none" }}>
          <div className="skeleton" style={{ aspectRatio: "2/3", borderRadius: 8 }} />
          <div className="skeleton" style={{ height: 14, width: "80%" }} />
          <div className="skeleton" style={{ height: 12, width: "50%" }} />
        </div>
      ))}
    </div>
  );
}

export function ListSkeleton({ n = 6, h = 64 }: { n?: number; h?: number }) {
  return (
    <div style={{ display: "flex", flexDirection: "column", gap: 10 }}>
      {Array.from({ length: n }, (_, i) => (
        <div key={i} className="skeleton" style={{ height: h, borderRadius: 14, opacity: 1 - i * 0.1 }} />
      ))}
    </div>
  );
}

export function Field({ label, help, children }: { label: string; help?: ReactNode; children: ReactNode }) {
  return (
    <label className="field">
      <span>{label}</span>
      {children}
      {help ? <small className="help">{help}</small> : null}
    </label>
  );
}
