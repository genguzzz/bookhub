// Routes. The reader route hosts /reader/reader.html in an iframe (docs/READER.md §2) outside the shell.
import { createBrowserRouter, Link, Outlet, RouterProvider, useNavigate } from "react-router";
import { useEffect } from "react";
import { AuthGate } from "./lib/auth";
import { ShareBookPage, SharePage, ShareReaderPage } from "./pages/Share";
import { Shell } from "./layout/Shell";
import { ToastHost, setErrorActionHandler } from "./ui/toast";
import { Login } from "./pages/Login";
import { Home } from "./pages/Home";
import { Libraries, LibraryPage } from "./pages/Library";
import { BookPage } from "./pages/Book";
import { SeriesPage } from "./pages/Series";
import { PersonPage } from "./pages/Person";
import { CollectionPage, Collections } from "./pages/Collections";
import { SearchPage } from "./pages/Search";
import { Discover, SourceItemPage } from "./pages/Discover";
import { IngestPage, TasksPage } from "./pages/Tasks";
import { SettingsPage } from "./pages/Settings";
import { AdminPage } from "./pages/Admin";
import { OnlineReaderPage, ReaderPage } from "./pages/Reader";
import { Empty } from "./ui/kit";

function Gate({ children }: { children: React.ReactNode }) {
  return (
    <AuthGate fallback={<div className="page" />}>
      <ErrorActions />
      {children}
    </AuthGate>
  );
}

/** Server error actions (docs/API.md): turn them into toast buttons that go somewhere useful. */
function ErrorActions() {
  const nav = useNavigate();
  useEffect(() => {
    setErrorActionHandler((e) => {
      const a = e.action;
      if (!a) return undefined;
      switch (a.kind) {
        case "open_task":
          return { label: a.label || "查看任务", onClick: () => nav("/tasks") };
        case "settings":
        case "verify":
        case "login":
          return { label: a.label || "打开设置", onClick: () => nav("/settings/sources") };
        case "reauth":
          return { label: a.label || "重新登录", onClick: () => nav("/login") };
        default:
          return undefined;
      }
    });
  }, [nav]);
  return null;
}

// One sign-in gate around every page, mounted once: moving between the shell and the full-screen reader never
// unmounts it, so opening a book or coming back does not start over with a blank check and a reloaded shell.
const router = createBrowserRouter([
  { path: "/login", element: <Login /> },
  // Share links open without an account (pages/Share.tsx).
  { path: "/s/:token", element: <SharePage /> },
  { path: "/s/:token/b/:bookId", element: <ShareBookPage /> },
  { path: "/s/:token/read/:bookId/:fileId", element: <ShareReaderPage /> },
  {
    element: <Gate><Outlet /></Gate>,
    children: [
  { path: "/admin", element: <AdminPage /> },
  { path: "/admin/:tab", element: <AdminPage /> },
  { path: "/read/:bookId", element: <ReaderPage /> },
  { path: "/read-online/:sourceId/:itemId/:chapterId", element: <OnlineReaderPage /> },
  {
    path: "/",
    element: <Shell />,
    children: [
      { index: true, element: <Home /> },
      { path: "libraries", element: <Libraries /> },
      { path: "library/:id", element: <LibraryPage /> },
      { path: "books/:id", element: <BookPage /> },
      { path: "series/:id", element: <SeriesPage /> },
      { path: "persons/:id", element: <PersonPage /> },
      { path: "collections", element: <Collections /> },
      { path: "collections/:id", element: <CollectionPage /> },
      { path: "search", element: <SearchPage /> },
      { path: "discover", element: <Discover /> },
      { path: "discover/:sourceId/:itemId", element: <SourceItemPage /> },
      { path: "tasks", element: <TasksPage /> },
      { path: "ingest", element: <IngestPage /> },
      { path: "settings", element: <SettingsPage /> },
      { path: "settings/:section", element: <SettingsPage /> },
      { path: "*", element: <Empty icon="info" title="没有这个页面" body="链接可能已经失效。" action={<Link className="btn primary" to="/">回到首页</Link>} /> },
    ],
  },
    ],
  },
]);

export function App() {
  return (
    <>
      <RouterProvider router={router} />
      <ToastHost />
    </>
  );
}
