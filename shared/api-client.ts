// Typed client for docs/API.md, used by web and app (each passes its own base URL, token and fetch).
// One function per endpoint; paths and shapes must match API.md exactly. SSE is in each client
// (EventSource on web, streaming fetch in the app) and parses ServerEvent from api-types.ts.
import type * as T from "./api-types";

export interface ClientOptions {
  baseUrl: string; // "" on web (same origin), "https://books.example.com" in the app
  getToken?: () => string | null; // app: Bearer token; web: cookie (return null)
  fetch?: typeof fetch;
  onUnauthorized?: () => void;
}

export class ApiError extends Error {
  constructor(
    public status: number,
    public code: T.ErrorCode,
    message: string,
    public action?: T.ErrorAction,
  ) {
    super(message);
    this.name = "ApiError";
  }
}

type Query = Record<string, string | number | boolean | undefined | null | string[]>;

function qs(q?: Query): string {
  if (!q) return "";
  const p = new URLSearchParams();
  for (const [k, v] of Object.entries(q)) {
    if (v === undefined || v === null || v === "") continue;
    if (Array.isArray(v)) v.forEach((x) => p.append(k, x));
    else p.set(k, String(v));
  }
  const s = p.toString();
  return s ? `?${s}` : "";
}

const enc = encodeURIComponent;

export function createApi(opts: ClientOptions) {
  const f = opts.fetch ?? fetch;

  function url(path: string, q?: Query) {
    return opts.baseUrl + path + qs(q);
  }

  function headers(extra?: Record<string, string>): Record<string, string> {
    const h: Record<string, string> = { ...extra };
    const tok = opts.getToken?.();
    if (tok) h.authorization = `Bearer ${tok}`;
    return h;
  }

  async function req<R>(method: string, path: string, body?: unknown, q?: Query, extra?: Record<string, string>): Promise<R> {
    const isForm = typeof FormData !== "undefined" && body instanceof FormData;
    const res = await f(url(path, q), {
      method,
      headers: headers({ ...(body !== undefined && !isForm ? { "content-type": "application/json" } : {}), ...extra }),
      body: body === undefined ? undefined : isForm ? (body as FormData) : JSON.stringify(body),
      credentials: "include",
    });
    if (res.status === 204) return undefined as R;
    const text = await res.text();
    const data = text ? JSON.parse(text) : undefined;
    if (!res.ok) {
      const e = (data as T.ApiErrorBody | undefined)?.error;
      if (res.status === 401) opts.onUnauthorized?.();
      throw new ApiError(res.status, e?.code ?? "internal", e?.message ?? `请求失败（${res.status}）`, e?.action);
    }
    return data as R;
  }

  const get = <R>(p: string, q?: Query) => req<R>("GET", p, undefined, q);
  const post = <R>(p: string, b?: unknown, q?: Query) => req<R>("POST", p, b ?? {}, q);
  const put = <R>(p: string, b?: unknown, q?: Query) => req<R>("PUT", p, b ?? {}, q);
  const patch = <R>(p: string, b?: unknown) => req<R>("PATCH", p, b ?? {});
  const del = <R = void>(p: string, b?: unknown, q?: Query) => req<R>("DELETE", p, b, q);

  return {
    /** Absolute URL for <img>, file links, the reader (adds nothing for auth: cookie on web, header in app). */
    url,
    authHeaders: () => headers(),

    // 1. health and auth
    health: () => get<T.Health>("/api/health"),
    authState: () => get<T.AuthState>("/api/auth/state"),
    setup: (username: string, password: string, device?: string) => post<T.LoginResult>("/api/auth/setup", { username, password, device }),
    /** username = the user name or the email */
    login: (username: string, password: string, device?: string) => post<T.LoginResult>("/api/auth/login", { username, password, device }),
    register: (b: { email: string; password: string; inviteCode: string; device?: string }) => post<T.LoginResult>("/api/auth/register", b),
    logout: () => post<void>("/api/auth/logout"),
    me: () => get<T.Me>("/api/me"),
    /** personal library (docs/MULTIUSER.md): add store books or a whole series; 409 quota_exceeded */
    addToLibrary: (b: { bookIds?: T.Id[]; seriesId?: T.Id }) => post<T.LibraryChange>("/api/me/library", b),
    removeFromLibrary: (bookId: T.Id) => del<T.LibraryChange>(`/api/me/library/books/${bookId}`),
    removeSeriesFromLibrary: (seriesId: T.Id) => del<T.LibraryChange>(`/api/me/library/series/${seriesId}`),
    changePassword: (old: string, next: string) => put<void>("/api/me/password", { old, new: next }),
    tokens: () => get<T.ApiToken[]>("/api/me/tokens"),
    createToken: (name: string) => post<{ token: string; info: T.ApiToken }>("/api/me/tokens", { name }),
    feedbackList: () => get<T.Feedback[]>("/api/feedback"),
    createFeedback: (b: { kinds: string[]; text: string; logId?: string; bookId?: number; title?: string }) => post<T.Feedback>("/api/feedback", b),
    deleteToken: (id: T.Id) => del(`/api/me/tokens/${id}`),
    kosyncAccount: () => get<{ username: string | null }>("/api/me/kosync"),
    setKosyncAccount: (username: string, password: string) => put<void>("/api/me/kosync", { username, password }),
    // admin console
    adminUsers: () => get<T.AdminUser[]>("/api/admin/users"),
    adminCreateUser: (b: T.AdminUserInput) => post<T.AdminUser>("/api/admin/users", b),
    adminUpdateUser: (id: T.Id, b: T.AdminUserPatch) => patch<T.AdminUser>(`/api/admin/users/${id}`, b),
    adminDeleteUser: (id: T.Id) => del(`/api/admin/users/${id}`),
    adminStats: () => get<T.AdminStats>("/api/admin/stats"),
    adminInvites: () => get<T.Invite[]>("/api/admin/invites"),
    adminCreateInvites: (b: T.InviteInput) => post<T.Invite[]>("/api/admin/invites", b),
    adminUpdateInvite: (id: T.Id, b: { disabled: boolean }) => patch<T.Invite>(`/api/admin/invites/${id}`, b),
    adminDeleteInvite: (id: T.Id) => del(`/api/admin/invites/${id}`),

    // 2. libraries
    libraries: () => get<T.Library[]>("/api/libraries"),
    formats: () => get<T.FormatInfo[]>("/api/formats"),
    library: (id: T.Id) => get<T.Library>(`/api/libraries/${id}`),
    createLibrary: (b: { name: string; kind: T.Kind; rootPath: string; storage?: T.LibraryStorage; watch?: boolean; autoImport?: boolean; namingPattern?: string }) =>
      post<T.Library>("/api/libraries", b),
    updateLibrary: (id: T.Id, b: Partial<Pick<T.Library, "name" | "watch" | "autoImport" | "namingPattern">>) => patch<T.Library>(`/api/libraries/${id}`, b),
    deleteLibrary: (id: T.Id) => del(`/api/libraries/${id}`),
    scanLibrary: (id: T.Id, full = false) => post<T.Task>(`/api/libraries/${id}/scan`, { full }),
    dirs: (path?: string, storage?: T.LibraryStorage) => get<T.DirListing>("/api/fs/dirs", { path, storage }),

    // 3. books, series, people, tags, home, search
    home: () => get<T.Home>("/api/home"),
    search: (q: string, o: { library?: T.Id; kind?: T.Kind; limit?: number } = {}) => get<T.SearchResult>("/api/search", { q, ...o }),
    books: (q: T.BookQuery = {}) => get<T.Paged<T.BookSummary>>("/api/books", q as Query),
    book: (id: T.Id) => get<T.Book>(`/api/books/${id}`),
    updateBook: (id: T.Id, b: T.BookPatch) => patch<T.Book>(`/api/books/${id}`, b),
    deleteBook: (id: T.Id, files = false) => del(`/api/books/${id}`, undefined, { files }),
    uploadCover: (id: T.Id, file: Blob | FormData, source: "upload" | "client" = "upload") => {
      const fd = file instanceof FormData ? file : (() => { const d = new FormData(); d.append("file", file); return d; })();
      return req<T.CoverRef>("PUT", `/api/books/${id}/cover`, fd, { source });
    },
    setCoverUrl: (id: T.Id, coverUrl: string) => put<T.CoverRef>(`/api/books/${id}/cover`, { url: coverUrl }),
    resetCover: (id: T.Id) => del(`/api/books/${id}/cover`),
    coverUrl: (c: T.CoverRef, w?: 160 | 320 | 640) => opts.baseUrl + c.url + (w ? `&w=${w}` : ""),
    metadataSearch: (id: T.Id, b: { query?: string; providers?: string[] } = {}) => post<T.MetadataSearch>(`/api/books/${id}/metadata/search`, b),
    metadataApply: (id: T.Id, b: { provider: string; candidateId: string; fields: T.MetadataField[] }) => post<T.Book>(`/api/books/${id}/metadata/apply`, b),
    refreshBook: (id: T.Id) => post<T.Task>(`/api/books/${id}/refresh`),
    metadataProviders: () => get<T.MetadataProviderInfo[]>("/api/metadata/providers"),
    seriesList: (q: { library?: T.Id; kind?: T.Kind; person?: T.Id; tag?: string; genre?: string; sort?: "name" | "added" | "updated"; order?: "asc" | "desc"; offset?: number; limit?: number } = {}) =>
      get<T.Paged<T.SeriesSummary>>("/api/series", q),
    /** A shelf by work: a book without series, or a series once (a comic never as its chapters). */
    works: (q: { library?: T.Id; kind?: T.Kind; person?: T.Id; tag?: string; genre?: string; collection?: T.Id; status?: "unread" | "reading" | "finished"; format?: string; sort?: "added" | "updated" | "title" | "recent"; order?: "asc" | "desc"; offset?: number; limit?: number } = {}) =>
      get<T.Paged<T.ShelfItem>>("/api/works", q),
    series: (id: T.Id) => get<T.Series>(`/api/series/${id}`),
    updateSeries: (id: T.Id, b: Partial<Pick<T.Series, "name" | "sortName" | "originalName" | "description" | "status" | "totalCount" | "tags" | "lockedFields">>) =>
      patch<T.Series>(`/api/series/${id}`, b),
    checkSeriesUpdates: (id: T.Id) => post<T.Task>(`/api/series/${id}/check-updates`),
    setSeriesRelation: (id: T.Id, relatedId: T.Id, kind: T.SeriesRelationKind) => put<T.Series>(`/api/series/${id}/relations`, { relatedId, kind }),
    deleteSeriesRelation: (id: T.Id, relatedId: T.Id) => del<T.Series>(`/api/series/${id}/relations/${relatedId}`),
    persons: (q: { role?: T.PersonRole; q?: string; offset?: number; limit?: number } = {}) => get<T.Paged<T.PersonSummary>>("/api/persons", q),
    person: (id: T.Id) => get<T.PersonProfile>(`/api/persons/${id}`),
    personPhotoUrl: (id: T.Id) => url(`/api/persons/${id}/photo`),
    tags: () => get<T.TagCount[]>("/api/tags"),
    genres: (kind?: T.Kind) => get<T.GenreCount[]>("/api/genres", { kind }),

    // shares (API.md "Share links"): management, and the public side a link opens (no account; password in a header)
    shares: (q: { kind?: T.ShareKind; targetId?: T.Id } = {}) => get<T.Share[]>("/api/shares", q),
    createShare: (b: T.ShareInput) => post<T.Share>("/api/shares", b),
    updateShare: (id: T.Id, b: { expiresIn?: number; allowDownload?: boolean; password?: string }) => patch<T.Share>(`/api/shares/${id}`, b),
    deleteShare: (id: T.Id) => del(`/api/shares/${id}`),
    publicShare: (token: string, password?: string) =>
      req<T.PublicShare>("GET", `/api/public/shares/${enc(token)}`, undefined, undefined, password ? { "x-share-password": password } : undefined),
    publicShareBook: (token: string, bookId: T.Id, key?: string) => get<T.PublicBook>(`/api/public/shares/${enc(token)}/books/${bookId}`, { k: key }),

    // 4. collections
    collections: () => get<T.Collection[]>("/api/collections"),
    createCollection: (b: { name: string; kind: T.Collection["kind"]; shared?: boolean; rule?: T.SmartRule }) => post<T.Collection>("/api/collections", b),
    updateCollection: (id: T.Id, b: { name?: string; shared?: boolean; rule?: T.SmartRule }) => patch<T.Collection>(`/api/collections/${id}`, b),
    deleteCollection: (id: T.Id) => del(`/api/collections/${id}`),
    addToCollection: (id: T.Id, bookIds: T.Id[]) => post<void>(`/api/collections/${id}/items`, { bookIds }),
    removeFromCollection: (id: T.Id, bookIds: T.Id[]) => del(`/api/collections/${id}/items`, { bookIds }),
    orderCollection: (id: T.Id, bookIds: T.Id[]) => put<void>(`/api/collections/${id}/order`, { bookIds }),

    // 5. trash
    trash: (q: { offset?: number; limit?: number } = {}) => get<T.Paged<T.BookSummary & { deletedAt: T.Time }>>("/api/trash", q),
    restore: (bookId: T.Id) => post<T.BookSummary>(`/api/trash/${bookId}/restore`),
    purgeTrash: (bookIds?: T.Id[]) => del("/api/trash", { bookIds }),

    // 6. reading
    fileContentUrl: (fileId: T.Id) => url(`/api/files/${fileId}/content`),
    fileDownloadUrl: (fileId: T.Id) => url(`/api/files/${fileId}/download`),
    fileLink: (fileId: T.Id) => get<T.FileLink>(`/api/files/${fileId}/link`),
    filePages: (fileId: T.Id) => get<T.FilePages>(`/api/files/${fileId}/pages`),
    pageUrlTemplate: (fileId: T.Id) => url(`/api/files/${fileId}/pages/{index}`),
    /** Everything the reader needs in one round trip (used when opening a book). */
    reading: (bookId: T.Id, fileId?: T.Id | null) => get<T.Reading>(`/api/books/${bookId}/reading`, fileId ? { file: fileId } : undefined),
    progress: (bookId: T.Id) => get<T.Progress | null>(`/api/books/${bookId}/progress`),
    saveProgress: (bookId: T.Id, b: T.ProgressPut) => put<T.ProgressPutResult>(`/api/books/${bookId}/progress`, b),
    clearProgress: (bookId: T.Id) => del(`/api/books/${bookId}/progress`),
    setFinished: (bookId: T.Id, finished: boolean) => post<T.Progress>(`/api/books/${bookId}/finished`, { finished }),
    annotations: (bookId: T.Id) => get<T.Annotation[]>(`/api/books/${bookId}/annotations`),
    createAnnotation: (bookId: T.Id, a: T.AnnotationInput) => post<T.Annotation>(`/api/books/${bookId}/annotations`, a),
    updateAnnotation: (id: T.Id, p: T.AnnotationPatch) => patch<T.Annotation>(`/api/annotations/${id}`, p),
    deleteAnnotation: (id: T.Id) => del(`/api/annotations/${id}`),
    allAnnotations: (q: { offset?: number; limit?: number } = {}) => get<T.Paged<T.Annotation & { bookTitle: string }>>("/api/annotations", q),
    // global is null until the user saves settings once: use DEFAULT_READER_SETTINGS (shared/reader-protocol.ts)
    readerSettings: () => get<{ global: T.ReaderSettings | null; updatedAt: T.Time | null }>("/api/me/reader-settings"),
    saveReaderSettings: (s: T.ReaderSettings) => put<void>("/api/me/reader-settings", s),
    bookReaderSettings: (bookId: T.Id) => get<{ override: Partial<T.ReaderSettings> | null }>(`/api/books/${bookId}/reader-settings`),
    saveBookReaderSettings: (bookId: T.Id, s: Partial<T.ReaderSettings>) => put<void>(`/api/books/${bookId}/reader-settings`, s),
    clearBookReaderSettings: (bookId: T.Id) => del(`/api/books/${bookId}/reader-settings`),

    // 7. sources
    sources: () => get<T.SourceInfo[]>("/api/sources"),
    source: (id: string) => get<T.SourceInfoWithSettings>(`/api/sources/${enc(id)}`),
    saveSourceSettings: (id: string, values: Record<string, string | null>) => put<T.SourceInfo>(`/api/sources/${enc(id)}/settings`, { values }),
    setSourceEnabled: (id: string, enabled: boolean) => post<T.SourceInfo>(`/api/sources/${enc(id)}/enabled`, { enabled }),
    sourceAction: (id: string, actionId: string) => post<T.SourceStatus>(`/api/sources/${enc(id)}/actions/${enc(actionId)}`),
    sourceSearch: (id: string, q: string, page = 1, filters: Record<string, string | string[]> = {}) =>
      get<T.SourcePage>(`/api/sources/${enc(id)}/search`, { q, page, ...filters }),
    sourceSections: (id: string) => get<T.ExploreSections>(`/api/sources/${enc(id)}/explore`),
    sourceExplore: (id: string, sectionId: string, page = 1) => get<T.SourcePage>(`/api/sources/${enc(id)}/explore/${enc(sectionId)}`, { page }),
    sourceItem: (id: string, itemId: string) => get<T.SourceDetail>(`/api/sources/${enc(id)}/items/${enc(itemId)}`),
    /** Find sources: search the download sources for an (index) item; q overrides the default query. */
    sourceItemFind: (id: string, itemId: string, q?: string) =>
      get<T.FindResult>(`/api/sources/${enc(id)}/items/${enc(itemId)}/find`, q ? { q } : {}),
    chapterPages: (id: string, itemId: string, chapterId: string) =>
      get<T.ChapterPages>(`/api/sources/${enc(id)}/items/${enc(itemId)}/chapters/${enc(chapterId)}/pages`),
    installScript: (scriptUrl: string) => post<T.SourceInfo>("/api/sources/scripts", { url: scriptUrl }),
    removeSource: (id: string) => del(`/api/sources/${enc(id)}`),

    // 8. downloads, tasks, ingest
    download: (b: T.DownloadRequest) => post<T.Task>("/api/downloads", b),
    tasks: (q: { state?: "active" | "recent"; kind?: T.TaskKind; limit?: number } = {}) => get<T.Task[]>("/api/tasks", q),
    task: (id: T.Id) => get<T.Task>(`/api/tasks/${id}`),
    cancelTask: (id: T.Id) => post<T.Task>(`/api/tasks/${id}/cancel`),
    retryTask: (id: T.Id) => post<T.Task>(`/api/tasks/${id}/retry`),
    deleteTask: (id: T.Id) => del(`/api/tasks/${id}`),
    clearTasks: () => del("/api/tasks", undefined, { state: "finished" }),
    ingest: (status: T.IngestItem["status"] = "pending") => get<T.IngestItem[]>("/api/ingest", { status }),
    /** The pending-import list: items waiting for a decision and items that failed (unrecognised file, failed import),
     * which stay until the user removes them, newest first. */
    ingestQueue: async () => {
      const [pending, failed] = await Promise.all([get<T.IngestItem[]>("/api/ingest", { status: "pending" }), get<T.IngestItem[]>("/api/ingest", { status: "failed" })]);
      return [...pending, ...failed].sort((a, b) => b.id - a.id);
    },
    uploadIngest: (files: Blob[] | FormData, libraryId?: T.Id) => {
      const fd = files instanceof FormData ? files : (() => { const d = new FormData(); files.forEach((x) => d.append("file", x)); return d; })();
      if (libraryId) fd.append("libraryId", String(libraryId));
      return req<T.IngestItem[]>("POST", "/api/ingest/upload", fd);
    },
    updateIngest: (id: T.Id, b: T.IngestPatch) => patch<T.IngestItem>(`/api/ingest/${id}`, b),
    approveIngest: (id: T.Id, b: { libraryId?: T.Id; addAsFormatOf?: T.Id } = {}) => post<T.Task>(`/api/ingest/${id}/approve`, b),
    rejectIngest: (id: T.Id) => post<void>(`/api/ingest/${id}/reject`),

    // 9. events: see each client's SSE helper; URL here
    eventsUrl: (lastEventId?: string) => url("/api/events", { lastEventId }),

    // 10. system
    system: () => get<T.SystemInfo>("/api/system"),
    clearCache: () => post<{ freed: number }>("/api/system/cache/clear"),

    // 13. AI assistant. POST /api/ai/chat and /stream answer SSE: open them with a streaming fetch and readAiStream.
    aiChatUrl: () => url("/api/ai/chat"),
    aiStreamUrl: (chatId: T.Id) => url(`/api/ai/chats/${chatId}/stream`),
    aiChats: () => get<T.AiChatSummary[]>("/api/ai/chats"),
    aiChat: (id: T.Id) => get<T.AiChat>(`/api/ai/chats/${id}`),
    aiStop: (id: T.Id) => post<{ stopped: boolean }>(`/api/ai/chats/${id}/stop`),
    aiDeleteChat: (id: T.Id) => del(`/api/ai/chats/${id}`),
    aiNotes: () => get<T.AiMemory[]>("/api/ai/notes"),
    aiAddNote: (text: string, kind?: T.AiMemoryKind) => post<T.AiMemory>("/api/ai/notes", { text, kind }),
    aiDeleteNote: (id: T.Id) => del(`/api/ai/notes/${id}`),
    aiOptions: () => get<T.AiOptions>("/api/ai/options"),
    aiStatus: () => get<T.AiStatus>("/api/ai/status"),
  };
}

/** Read an assistant SSE body (POST /api/ai/chat, GET /api/ai/chats/{id}/stream) until it ends: `data: <json>` blocks
 * become AiEvent objects, `: ping` lines are skipped. `decode` turns bytes into text (TextDecoder where it exists).
 * Bytes are decoded up to the last newline only, so a multi-byte character split across chunks is never cut. */
export async function readAiStream(
  body: ReadableStream<Uint8Array>,
  onEvent: (ev: T.AiEvent) => void,
  decode: (b: Uint8Array) => string = (b) => new TextDecoder().decode(b),
  onData?: () => void,
): Promise<void> {
  const reader = body.getReader();
  let buf = "";
  let pending = new Uint8Array(0);
  for (;;) {
    const { value, done } = await reader.read();
    if (done) break;
    onData?.();
    if (!value?.length) continue;
    const all = new Uint8Array(pending.length + value.length);
    all.set(pending);
    all.set(value, pending.length);
    const nl = all.lastIndexOf(10);
    if (nl < 0) {
      pending = all;
      continue;
    }
    buf += decode(all.subarray(0, nl + 1));
    pending = all.slice(nl + 1);
    let i: number;
    while ((i = buf.indexOf("\n\n")) >= 0) {
      const block = buf.slice(0, i);
      buf = buf.slice(i + 2);
      for (const line of block.split("\n")) {
        if (!line.startsWith("data: ")) continue;
        try {
          onEvent(JSON.parse(line.slice(6)) as T.AiEvent);
        } catch {
          // a malformed line: skip it
        }
      }
    }
  }
}

/** In-app path of a card target, as the web routes name it (/books/12, /series/3, /persons/7,
 * /discover/<source>/<item>, /tasks). Markdown links in answers use the same paths; the app maps them to its screens. */
export function aiTargetPath(t: T.AiCardTarget): string {
  switch (t.kind) {
    case "book": return `/books/${t.id}`;
    case "series": return `/series/${t.id}`;
    case "person": return `/persons/${t.id}`;
    case "task": return "/tasks";
    case "item": return `/discover/${enc(t.sourceId)}/${enc(t.itemId)}`;
  }
}

/** The refs of a ```cards block's body, in order (one per line, "ref | note"). */
export function aiCardRefs(block: string): { ref: string; note: string }[] {
  const out: { ref: string; note: string }[] = [];
  for (const l of block.split("\n")) {
    const m = /^\s*[-*]?\s*([a-z]+:[^\s|｜]+)\s*(?:[|｜]\s*(.*))?$/.exec(l);
    if (m && !out.some((x) => x.ref === m[1])) out.push({ ref: m[1], note: (m[2] ?? "").trim() });
  }
  return out;
}

/** "7s · 18.2k tokens · $0.012" under an answer. */
export function aiCostLine(m: { latencyMs?: number; usage?: T.AiUsage; costUsd?: number }): string {
  const parts: string[] = [];
  if (m.latencyMs) parts.push(`${Math.round(m.latencyMs / 1000)}s`);
  const u = m.usage;
  if (u) {
    const n = u.input + u.output + u.cacheRead + u.cacheWrite;
    if (n) parts.push(n >= 1000 ? `${(n / 1000).toFixed(1)}k tokens` : `${n} tokens`);
  }
  if (m.costUsd) parts.push(`$${m.costUsd.toFixed(3)}`);
  return parts.join(" · ");
}

export type Api = ReturnType<typeof createApi>;

/** Of two copies of the same task, the one to keep: the newest `updatedAt` (ms precision, docs/API.md §8).
 * An SSE event can arrive after a GET or POST response that already reflects a later state, and vice versa. */
/** Sources a search goes to: enabled, able to search, and set up. A source in needs_setup (no address, no
 * account) is not queried; clients show it with its action instead. */
export function searchableSources<S extends { enabled: boolean; caps: { search: boolean }; status: { state: string } }>(list: S[]): S[] {
  return list.filter((s) => s.enabled && s.caps.search && s.status.state !== "needs_setup" && s.status.state !== "disabled");
}

/** Discover / "Find books" order: recommendation indexes (rankings) first, then the download sources, each in registry order. */
export function discoverOrder<S extends { caps: { index: boolean } }>(list: S[]): S[] {
  return [...list.filter((s) => s.caps.index), ...list.filter((s) => !s.caps.index)];
}

/** Words for book units and series relations, shared by web and app so both say the same thing. */
export const UNIT_WORD: Record<T.BookUnit, string> = { book: "本", volume: "卷", chapter: "话" };
export const RELATION_LABEL: Record<T.SeriesRelationKind, string> = {
  sequel: "续作", prequel: "前作", spin_off: "衍生", side_story: "外传", adaptation: "改编", other: "相关",
};
/** The word for what a share opens, in titles ("Shared series X") and list rows ("List · X"); a book has none. */
export const SHARE_KIND_WORD: Record<T.ShareKind, string> = { book: "", series: "系列", collection: "书单" };
/** "12 new chapters" for a shelf entry standing for a series batch. */
export function newBooksLabel(it: { newCount?: number; newUnit?: T.BookUnit }): string | null {
  if (!it.newCount) return null;
  return `新增 ${it.newCount} ${UNIT_WORD[it.newUnit ?? "book"]}`;
}
/** A series' books grouped by volume for its page: chapters under "Volume N", volumes and loose chapters by themselves. */
export function groupByVolume<B extends { unit: T.BookUnit; volume: number | null }>(books: B[]): { volume: number | null; books: B[] }[] {
  const out: { volume: number | null; books: B[] }[] = [];
  for (const b of books) {
    const v = b.unit === "chapter" ? b.volume : null;
    const last = out[out.length - 1];
    if (last && last.volume === v) last.books.push(b);
    else out.push({ volume: v, books: [b] });
  }
  return out;
}

/** How a book is named in lists and cards: a comic chapter or volume ("Chapter 3") carries its series name, since
 * chapters of different series share names. Detail pages show the plain title under the series link. */
export function displayTitle(b: { kind: string; title: string; series: { name: string } | null }): string {
  if (b.kind !== "comic" || !b.series || b.title.includes(b.series.name)) return b.title;
  return `${b.series.name} ${b.title}`;
}

export function newerTask<T extends { updatedAt: string }>(cur: T | null | undefined, next: T): T {
  if (!cur) return next;
  return Date.parse(next.updatedAt) >= Date.parse(cur.updatedAt) ? next : cur;
}
