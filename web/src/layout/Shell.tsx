// App frame: sidebar (desktop) or tab bar (mobile), top bar with the global search, theme and account.
import { useEffect, useLayoutEffect, useState } from "react";
import { NavLink, Outlet, useLocation, useNavigate, useNavigationType, useSearchParams } from "react-router";
import type { Library } from "@shared/api-types";
import { api } from "@/api";
import { useMe } from "@/lib/auth";
import { useLoad, useReloadOn, useServerEvent } from "@/lib/hooks";
import { getThemePref, setThemePref, type ThemePref } from "@/theme/theme";
import { Icon } from "@/ui/icons";
import { MenuButton } from "@/ui/kit";
import { AiButton, AiPanel } from "@/ai/Panel";
import { toast, toastError } from "@/ui/toast";

/** Live counts for the badges: active tasks and the pending-import queue, kept current by SSE. */
function useCounts() {
  const [active, setActive] = useState<Set<number>>(new Set());
  const [pending, setPending] = useState(0);
  const load = () => {
    api.tasks({ state: "active" }).then((t) => setActive(new Set(t.map((x) => x.id))), (e) => console.warn("[web] tasks", e));
    api.ingest("pending").then((x) => setPending(x.length), (e) => console.warn("[web] ingest", e));
  };
  useEffect(load, []);
  useServerEvent((ev) => {
    if (ev.type === "resync") load();
    if (ev.type === "task.updated")
      setActive((s) => {
        const n = new Set(s);
        if (ev.task.status === "queued" || ev.task.status === "running") n.add(ev.task.id);
        else n.delete(ev.task.id);
        return n;
      });
    if (ev.type === "task.removed") setActive((s) => new Set([...s].filter((x) => x !== ev.taskId)));
    if (ev.type === "ingest.changed") setPending(ev.pending);
  });
  return { tasks: active.size, pending };
}

const THEME_NEXT: Record<ThemePref, ThemePref> = { system: "light", light: "dark", dark: "system" };
const THEME_LABEL: Record<ThemePref, string> = { system: "跟随系统", light: "浅色", dark: "深色" };
const THEME_ICON: Record<ThemePref, string> = { system: "auto", light: "sun", dark: "moon" };

/** Day / night / system, one tap each (also in the admin console's header). */
export function ThemeButton() {
  const [theme, setTheme] = useState(getThemePref());
  return (
    <button
      className="ibtn"
      title={`主题：${THEME_LABEL[theme]}`}
      aria-label={`主题：${THEME_LABEL[theme]}`}
      onClick={() => {
        const n = THEME_NEXT[theme];
        setThemePref(n);
        setTheme(n);
        toast(`已切换为${THEME_LABEL[n]}`);
      }}
    >
      <Icon name={THEME_ICON[theme]} />
    </button>
  );
}

/** Pages whose header is a cover (book, series, online item): the top bar is transparent over it until scrolled. */
const IMMERSIVE = /^\/(books|series)\/\d+$|^\/discover\/[^/]+\/[^/]+$/;

export function Shell() {
  const me = useMe();
  const nav = useNavigate();
  const loc = useLocation();
  const [params] = useSearchParams();
  const libs = useLoad(() => api.libraries(), []);
  useReloadOn(libs.reload, (ev) => ev.type === "library.changed" || ev.type === "library.scan");
  const counts = useCounts();
  const [q, setQ] = useState(loc.pathname === "/search" ? params.get("q") ?? "" : "");
  const [scrolled, setScrolled] = useState(false);

  useEffect(() => {
    const f = () => setScrolled(window.scrollY > 4);
    window.addEventListener("scroll", f, { passive: true });
    return () => window.removeEventListener("scroll", f);
  }, []);
  // A new page starts at the top; going back returns to where that page was left (its data is kept, lib/hooks.ts).
  const navType = useNavigationType();
  useEffect(() => {
    const save = () => sessionStorage.setItem(`scroll:${loc.key}`, String(window.scrollY));
    window.addEventListener("scroll", save, { passive: true });
    return () => window.removeEventListener("scroll", save);
  }, [loc.key]);
  // Layout effect: the position is set in the same update that renders the page, so a view transition captures
  // the page where it will stay (a scroll two frames later made the new page jump after the cover morph). A page
  // still shorter than its saved position (data loading) gets one more try on the next frame.
  useLayoutEffect(() => {
    if (loc.pathname !== "/search") setQ("");
    if (navType !== "POP") {
      window.scrollTo({ top: 0 });
      return;
    }
    const y = Number(sessionStorage.getItem(`scroll:${loc.key}`) ?? 0);
    window.scrollTo({ top: y });
    if (Math.abs(window.scrollY - y) > 1) requestAnimationFrame(() => window.scrollTo({ top: y }));
  }, [loc.pathname, loc.key, navType]);

  const submit = (e: React.FormEvent) => {
    e.preventDefault();
    const v = q.trim();
    if (v) nav(`/search?q=${encodeURIComponent(v)}`);
  };

  const logout = async () => {
    try {
      await api.logout();
      location.assign("/login");
    } catch (e) {
      toastError("未能退出登录", e);
    }
  };

  // Navigation links switch at once, without a view transition: during one the page is a snapshot that takes no
  // clicks, so a second click soon after the first was lost. Cards keep theirs (cover morph into the detail page).
  const item = (to: string, icon: string, label: string, badge?: number, end?: boolean) => (
    <NavLink key={to} to={to} end={end} className={({ isActive }) => `nav-item${isActive ? " active" : ""}`}>
      <Icon name={icon} />
      <span>{label}</span>
      {badge ? <span className="badge">{badge}</span> : null}
    </NavLink>
  );

  return (
    <div className="shell">
      <aside className="sidebar">
        <div className="brand">
          <img className="logo" src="/icon-192.png" alt="" />书库
        </div>
        {item("/", "home", "首页", 0, true)}
        {item("/collections", "collection", "书单")}
        {item("/discover", "discover", "找书")}
        {item("/tasks", "tasks", "任务", counts.tasks)}
        {item("/ingest", "inbox", "待入库", counts.pending)}
        <div className="nav-label">书库</div>
        {(libs.data ?? []).map((l: Library) => item(`/library/${l.id}`, l.kind === "comic" ? "comic" : "books", l.name))}
        {libs.data && !libs.data.length && me.role === "admin" ? item("/settings/libraries", "plus", "添加书库") : null}
        <div style={{ flex: 1 }} />
        {item("/settings", "settings", "设置")}
      </aside>
      {/* detail pages draw their cover colour from the very top of the window, behind the status bar and the
          transparent top bar, until the page scrolls */}
      <div className={`main${IMMERSIVE.test(loc.pathname) ? " immersive" : ""}`}>
        <header className={`topbar${scrolled ? " scrolled" : ""}`}>
          <form className="gsearch" onSubmit={submit} role="search">
            <Icon name="search" size="sm" />
            <input value={q} onChange={(e) => setQ(e.target.value)} placeholder="搜索书名、作者、系列、拼音" enterKeyHint="search" aria-label="搜索" />
          </form>
          <AiButton />
          <ThemeButton />
          <MenuButton
            icon="user"
            label={me.name}
            items={[
              { label: `${me.name}${me.role === "admin" ? "（管理员）" : ""}`, icon: "user", onClick: () => nav("/settings/account") },
              { label: "设置", icon: "settings", onClick: () => nav("/settings") },
              { label: "管理后台", icon: "server", onClick: () => nav("/admin"), hidden: me.role !== "admin" },
              "-",
              { label: "退出登录", icon: "logout", danger: true, onClick: logout },
            ]}
          />
        </header>
        {/* one page per path (state starts fresh); the settings sections share one page so its section list stays put */}
        <main className="page" key={loc.pathname.startsWith("/settings") ? "/settings" : loc.pathname}>
          <Outlet />
        </main>
      </div>
      <nav className="tabbar">
        <NavLink to="/" end>
          <Icon name="home" />
          首页
        </NavLink>
        <NavLink to="/libraries" className={({ isActive }) => (isActive || loc.pathname.startsWith("/library/") ? "active" : "")}>
          <Icon name="library" />
          书库
        </NavLink>
        <NavLink to="/discover">
          <Icon name="discover" />
          找书
        </NavLink>
        <NavLink to="/tasks">
          <Icon name="tasks" />
          任务
          {counts.tasks + counts.pending ? <span className="badge">{counts.tasks + counts.pending}</span> : null}
        </NavLink>
        <NavLink to="/settings">
          <Icon name="settings" />
          设置
        </NavLink>
      </nav>
      <AiPanel />
    </div>
  );
}
