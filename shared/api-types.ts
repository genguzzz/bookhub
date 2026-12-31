// Types of every shape in docs/API.md. This file and API.md change together, in one commit.
// Plain TypeScript, no imports from packages: web, reader and app all import it.
import type { Locator, ReaderSettings } from "./reader-protocol";

export type { Locator, ReaderSettings };

export type Id = number;
export type Time = string; // RFC 3339 UTC
export type Kind = "ebook" | "comic";

export interface Paged<T> {
  items: T[];
  total: number;
  offset: number;
  limit: number;
}

// ---- errors ----
export type ErrorActionKind = "retry" | "verify" | "login" | "settings" | "reauth" | "open_task";
export interface ErrorAction {
  kind: ErrorActionKind;
  label: string;
  taskId?: Id;
}
export type ErrorCode =
  | "bad_request" | "unauthorized" | "forbidden" | "not_found" | "conflict" | "too_large"
  | "unsupported_format" | "source_error" | "source_needs_verification" | "source_needs_login"
  | "source_limit" | "rate_limited" | "internal" | "not_implemented" | "unavailable"
  | "share_expired" | "share_password"
  | "quota_exceeded" | "email_taken" | "invite_invalid" | "account_disabled";
export interface ApiErrorBody {
  error: { code: ErrorCode; message: string; action?: ErrorAction };
}

// ---- auth ----
export interface User {
  id: Id;
  name: string;
  email: string | null;
  role: "admin" | "user";
  createdAt: Time;
}
/** GET /api/auth/state: registration always needs an invite code (docs/MULTIUSER.md). */
export interface AuthState {
  setupRequired: boolean;
  registration: "invite";
}
/** A book quota in works (a series counts once); limit null = unlimited (admins). */
export interface Quota {
  limit: number | null;
  used: number;
}
/** GET /api/me */
export interface Me extends User {
  quota: Quota;
}
/** POST /api/me/library → added; DELETE /api/me/library/books|series/{id} → removed. */
export interface LibraryChange {
  added?: number;
  removed?: number;
  quota: Quota;
}

// ---- admin console (docs/MULTIUSER.md §3 Admin) ----
export interface AdminUser extends User {
  disabled: boolean;
  quota: Quota;
  lastSeenAt: Time | null;
  invite: { code: string; note: string | null } | null;
  stats: { works: number; books: number; reading: number; finished: number; annotations: number; downloads: number };
}
export interface AdminUserInput {
  name: string;
  email?: string;
  password: string;
  role: "admin" | "user";
  quota?: number;
}
/** PATCH /api/admin/users/{id}: quota null = unlimited. */
export interface AdminUserPatch {
  quota?: number | null;
  role?: "admin" | "user";
  disabled?: boolean;
  password?: string;
}
export interface AdminStats {
  users: number;
  activeUsers7d: number;
  registrations7d: number;
  storeBooks: number;
  storeWorks: number;
  storeBytes: number;
  personalBooks: number;
  downloads7d: number;
  /** last 30 days (UTC), oldest first; date = "YYYY-MM-DD" */
  daily: { date: string; registrations: number; activeUsers: number; downloads: number }[];
  /** books in the most personal libraries */
  topBooks: { bookId: Id; title: string; users: number }[];
}
export interface Invite {
  id: Id;
  /** "XXXXX-XXXXX"; compared case-insensitively without the dash */
  code: string;
  note: string | null;
  maxUses: number;
  uses: number;
  /** quota of the users it registers; null = the server default */
  quota: number | null;
  expiresAt: Time | null;
  disabled: boolean;
  createdAt: Time;
  status: "active" | "used" | "expired" | "disabled";
  users: { id: Id; name: string; email: string | null; at: Time }[];
}
export interface InviteInput {
  /** 1–100 */
  count: number;
  maxUses?: number;
  expiresInDays?: number;
  quota?: number;
  note?: string;
}
export interface LoginResult {
  token: string;
  user: User;
}
export interface ApiToken {
  id: Id;
  name: string;
  kind: "session" | "api";
  createdAt: Time;
  lastUsedAt: Time | null;
  current: boolean;
}
export interface Health {
  ok: boolean;
  version: string;
  time: Time;
}

// ---- libraries ----
/** One entry of the server's format registry (GET /api/formats). */
export interface FormatInfo {
  id: string; // "epub", "cbz", … (lower case, as in BookFile.format)
  label: string; // "EPUB"
  kind: Kind;
  extensions: string[];
}

export type LibraryStorage = "local" | "openlist";
/** GET /api/files/{id}/link: where a client downloads a book file's bytes */
export interface FileLink {
  url: string;
  /** true: signed OpenList link (302 to the storage CDN), fetch without Authorization; false: server URL, send the Bearer token */
  direct: boolean;
  size: number;
  /** format of the bytes at url (TXT is served converted: "epub") */
  format: string;
  /** stable content id; same value as the ETag of /content */
  etag: string;
  expiresAt: Time | null;
}
export interface Library {
  id: Id;
  name: string;
  kind: Kind;
  rootPath: string;
  watch: boolean;
  autoImport: boolean;
  namingPattern: string;
  /** where the book files live: a folder on the server host, or an OpenList folder (no watch; scanned every 6 h) */
  storage: LibraryStorage;
  bookCount: number;
  seriesCount: number;
  scannedAt: Time | null;
  state: "idle" | "scanning" | "watch_error" | "missing_root";
  stateMessage: string | null;
}
export interface DirListing {
  path: string;
  parent: string | null;
  dirs: string[];
}

// ---- books ----
export type PersonRole = "author" | "translator" | "illustrator" | "editor";
export interface PersonRef {
  id: Id;
  name: string;
  role: PersonRole;
}
export interface CoverRef {
  url: string; // "/api/covers/{id}?v=hash"; add "&w=160|320|640" for thumbnails
  width: number;
  height: number;
  color: string | null;
}
export interface ProgressBrief {
  percentage: number; // 0..1
  finished: boolean;
  updatedAt: Time;
}
export interface BookSummary {
  id: Id;
  libraryId: Id;
  kind: Kind;
  title: string;
  subtitle: string | null;
  authors: PersonRef[];
  series: { id: Id; name: string; index: number | null } | null;
  unit: BookUnit;
  volume: number | null; // the volume (tankobon) a chapter belongs to
  cover: CoverRef | null;
  formats: string[];
  progress: ProgressBrief | null;
  status: "ok" | "missing" | "error";
  addedAt: Time;
  updatedAt: Time;
}
export type ReaderEngine = "foliate" | "comic" | "pdf";
export interface BookFile {
  id: Id;
  format: string;
  size: number;
  path: string;
  engine: ReaderEngine;
  pageCount: number | null;
  status: "ok" | "missing" | "error";
  errorMessage: string | null;
}
export interface SourceLink {
  sourceId: string;
  sourceName: string;
  itemId: string;
  chapterId: string | null;
  url: string | null;
}
export interface Book extends BookSummary {
  sortTitle: string;
  description: string | null;
  language: string | null;
  publisher: string | null;
  publishedDate: string | null;
  isbn: string | null;
  pageCount: number | null;
  readingDirection: "ltr" | "rtl";
  people: PersonRef[];
  tags: string[];
  /** Derived from the tags (server/internal/metadata/genres.go); filter with `genre=`. */
  genres: string[];
  /** 0..10 from `ratingSource` (the Douban rating). */
  rating: number | null;
  ratingSource: string | null;
  files: BookFile[];
  externalIds: { provider: string; value: string; url: string | null }[];
  sourceLinks: SourceLink[];
  lockedFields: string[];
  collections: { id: Id; name: string }[];
  errorMessage: string | null;
  deletedAt: Time | null;
}
export interface BookPatch {
  title?: string;
  subtitle?: string | null;
  sortTitle?: string;
  description?: string | null;
  language?: string | null;
  publisher?: string | null;
  publishedDate?: string | null;
  isbn?: string | null;
  readingDirection?: "ltr" | "rtl";
  seriesId?: Id | null;
  seriesName?: string | null;
  seriesIndex?: number | null;
  authors?: string[];
  people?: { name: string; role: PersonRole }[];
  tags?: string[];
  lockedFields?: string[];
}
export interface BookQuery {
  library?: Id;
  kind?: Kind;
  series?: Id;
  person?: Id;
  tag?: string;
  genre?: string;
  collection?: Id;
  status?: "unread" | "reading" | "finished";
  format?: string;
  sort?: "added" | "title" | "updated" | "recent" | "series";
  order?: "asc" | "desc";
  offset?: number;
  limit?: number;
}

// ---- metadata ----
export interface Candidate {
  provider: string;
  id: string;
  title: string;
  subtitle: string | null;
  authors: string[];
  publisher: string | null;
  publishedDate: string | null;
  isbn: string | null;
  description: string | null;
  coverUrl: string | null;
  language: string | null;
  series: { name: string; index: number | null } | null;
  tags: string[];
  url: string | null;
  score: number;
}
export interface ProviderResult {
  provider: string;
  providerName: string;
  ok: boolean;
  error: string | null;
  candidates: Candidate[];
}
export interface MetadataSearch {
  results: ProviderResult[];
}
export type MetadataField =
  | "title" | "subtitle" | "authors" | "description" | "publisher" | "publishedDate"
  | "isbn" | "series" | "tags" | "cover" | "language";
export interface MetadataProviderInfo {
  id: string;
  name: string;
  kinds: Kind[];
  languages: string[];
  needsKey: boolean;
  configured: boolean;
}

// ---- series, people, tags ----
export interface SeriesSummary {
  id: Id;
  libraryId: Id;
  kind: Kind;
  name: string;
  cover: CoverRef | null;
  bookCount: number;
  unit: BookUnit; // what most of its books are: count as "12 chapters" / "3 volumes" / "5 books"
  unreadCount: number;
  status: "ongoing" | "completed" | "unknown";
  authors: PersonRef[];
  updatedAt: Time;
}
export interface Series extends SeriesSummary {
  sortName: string;
  originalName: string | null;
  description: string | null;
  totalCount: number | null;
  tags: string[];
  sourceLinks: SourceLink[];
  lockedFields: string[];
  books: BookSummary[];
  relations: SeriesRelation[];
}
export type SeriesRelationKind = "sequel" | "prequel" | "spin_off" | "side_story" | "adaptation" | "other";
export interface SeriesRelation {
  kind: SeriesRelationKind; // what the related series is to this one
  series: SeriesSummary;
}
export interface PersonSummary {
  id: Id;
  name: string;
  bookCount: number;
  photo: boolean; // GET /api/persons/{id}/photo
  description: string | null; // from the profile, once looked up
}
export interface Person extends PersonSummary {
  sortName: string;
  originalName: string | null;
  roles: PersonRole[];
}
/** A person's page: the library's view plus the Wikidata / Wikipedia profile (looked up on the first visit). */
export interface PersonProfile extends Person {
  description: string | null;
  bio: string | null;
  born: string | null; // YYYY[-MM[-DD]]
  died: string | null;
  photo: boolean; // GET /api/persons/{id}/photo
  wikidata: string | null;
  works: { title: string; year?: number; alt?: string }[]; // oldest first; alt = English title when title is not
  lookedUp: boolean;
}
export interface GenreCount {
  name: string;
  bookCount: number;
}
export interface TagCount {
  name: string;
  bookCount: number;
}
/** What one book of a work is: a whole book, a volume (tankobon) or a chapter. */
export type BookUnit = "book" | "volume" | "chapter";
/** One entry of a shelf mixing works: a book, or a series standing for its books that arrived together. */
export interface ShelfItem {
  book?: BookSummary;
  series?: SeriesSummary;
  newCount?: number; // series: books of this batch
  newUnit?: BookUnit;
  addedAt: Time;
}
export interface Home {
  continueReading: BookSummary[];
  recent: ShelfItem[]; // "Recently added" by work (a comic with its chapters is one entry)
  recentlyAdded: BookSummary[]; // books outside comic series
  recentSeries: SeriesSummary[];
  libraries: Library[];
}
export interface SearchResult {
  books: BookSummary[];
  series: SeriesSummary[];
  persons: PersonSummary[];
}

// ---- collections ----
export interface RuleTerm {
  field: "tag" | "person" | "series" | "library" | "format" | "language" | "status" | "addedWithinDays";
  op: "is" | "not";
  value: string | number;
}
export interface SmartRule {
  all: RuleTerm[];
}
export interface Collection {
  id: Id;
  name: string;
  kind: "manual" | "smart";
  shared: boolean;
  rule: SmartRule | null;
  bookCount: number;
  covers: CoverRef[];
  updatedAt: Time;
}

// ---- reading ----
export interface PageInfo {
  index: number;
  width: number;
  height: number;
  name: string;
}
export interface FilePages {
  count: number;
  pages: PageInfo[];
}
export interface Progress {
  bookId: Id;
  fileId: Id;
  locator: Locator;
  percentage: number;
  finished: boolean;
  device: string;
  updatedAt: Time;
}
export interface ProgressPut {
  fileId: Id;
  locator: Locator;
  percentage: number;
  finished?: boolean;
  device: string;
  updatedAt: Time;
}
export interface ProgressPutResult {
  accepted: boolean;
  progress: Progress;
}
export type HighlightColor = "yellow" | "red" | "green" | "blue" | "purple";
export interface Annotation {
  id: Id;
  bookId: Id;
  fileId: Id;
  kind: "bookmark" | "highlight" | "note";
  locator: Locator;
  text: string | null;
  note: string | null;
  color: HighlightColor | null;
  style: "highlight" | "underline" | "squiggly" | null;
  chapter: string | null;
  createdAt: Time;
  updatedAt: Time;
}
export type AnnotationInput = Omit<Annotation, "id" | "bookId" | "createdAt" | "updatedAt">;
export type AnnotationPatch = Partial<Pick<Annotation, "note" | "color" | "style">>;

// ---- sources ----
export type SourceState = "ok" | "needs_setup" | "needs_verification" | "needs_login" | "error" | "disabled";
export interface SourceAction {
  id: string; // verify | login | logout | check
  label: string;
  destructive?: boolean;
}
export interface SourceStatus {
  state: SourceState;
  message: string | null;
  details: { label: string; value: string }[];
  actions: SourceAction[];
  checkedAt: Time | null;
}
export interface SourceFilter {
  key: string;
  label: string;
  type: "select" | "multi" | "text" | "number";
  options?: { value: string; label: string }[];
}
export interface SourceInfo {
  id: string;
  name: string;
  kind: Kind;
  version: string;
  hosts: string[];
  /** index: a recommendation index (Douban Books, WeChat Read, Open Library, Bangumi, AniList) — lists, rankings and details,
   * no download; its items are found on the download sources with `sourceItemFind` (Find sources). */
  caps: { search: boolean; explore: boolean; login: boolean; download: boolean; pages: boolean; index: boolean };
  filters: SourceFilter[];
  enabled: boolean;
  status: SourceStatus;
}
export interface SourceSetting {
  key: string;
  label: string;
  type: "text" | "password" | "select" | "bool" | "number";
  value: string | null;
  set?: boolean;
  options?: { value: string; label: string }[];
  help?: string;
}
export interface SourceInfoWithSettings extends SourceInfo {
  settings: SourceSetting[];
}
export interface SourceItem {
  sourceId: string;
  id: string;
  kind: Kind;
  title: string;
  authors: string[];
  coverUrl: string | null;
  description: string | null;
  year: number | null;
  language: string | null;
  publisher: string | null;
  formats: string[];
  size: number | null;
  latestChapter: string | null;
  tags: string[];
  url: string | null;
  /** in my personal library */
  inLibrary: { bookId: Id | null; seriesId: Id | null } | null;
  /** on the server but not in my library (set only when inLibrary is null): the "already on the server" / "add to library" action */
  inStore: InStore | null;
  /** BitTorrent sources (prowlarr): swarm and indexer of the result. */
  torrent?: TorrentInfo;
  /** Index sources: the site's rating (shown as `text`, e.g. a Douban star rating or a recommendation percentage) and the place in a ranking. */
  rating: SourceRating | null;
  rank: number | null;
}
export interface TorrentInfo {
  seeders: number;
  leechers: number;
  indexer: string;
  files: number | null;
  publishedAt: Time | null;
}
export interface SourceRating {
  value: number;
  max: number;
  count: number | null;
  text: string;
}
export interface SourcePage {
  items: SourceItem[];
  page: number;
  hasMore: boolean;
  total: number | null;
}
export interface Variant {
  id: string;
  format: string;
  size: number | null;
  language: string | null;
  label: string;
  note: string | null;
}
export interface Chapter {
  id: string;
  title: string;
  number: number | null;
  volume: number | null;
  group: string | null;
  date: Time | null;
  pages: number | null;
  downloaded: { bookId: Id } | null;
}
export interface SourceDetail extends SourceItem {
  variants: Variant[];
  chapters: Chapter[];
  extra: { label: string; value: string }[];
  /** Other names of the work (original, romanized, English); Find sources offers them as queries. */
  altTitles: string[];
}
/** A source item already on the server (matched by source link, MD5, ISBN; index items also by title and author),
 * but not in my library. Downloading it adds it to my library at once (quota applies). */
export interface InStore {
  bookId?: Id;
  seriesId?: Id;
  title?: string;
}
/** Find sources: GET /api/sources/{id}/items/{itemId}/find — every enabled download source of the item's kind, searched in
 * parallel; each group has its first page or its error. */
export interface FindResult {
  query: string;
  /** Suggested queries, the default first (ebooks: title + author). */
  queries: string[];
  kind: Kind;
  inLibrary: { bookId: Id | null; seriesId: Id | null } | null;
  inStore: InStore | null;
  authors: { name: string; personId: Id | null }[];
  groups: FindGroup[];
}
export interface FindGroup {
  sourceId: string;
  sourceName: string;
  items: SourceItem[];
  total: number | null;
  hasMore: boolean;
  error: ApiErrorBody["error"] | null;
}
export interface ExploreSections {
  sections: { id: string; title: string }[];
}
export interface ChapterPages {
  pages: { index: number; url: string }[];
}

// ---- tasks, downloads, ingest ----
export type TaskKind = "download" | "scan" | "metadata" | "import" | "update_check";
export type TaskStatus = "queued" | "running" | "done" | "failed" | "canceled";
export type StepState = "pending" | "active" | "done" | "error" | "skipped";
export interface TaskStep {
  key: string;
  label: string;
  state: StepState;
}
export interface Task {
  id: Id;
  kind: TaskKind;
  status: TaskStatus;
  title: string;
  progress: { done: number; total: number | null; unit: "bytes" | "pages" | "files" | "chapters" } | null;
  speed: number | null;
  steps: TaskStep[];
  message: string | null;
  error: { code: ErrorCode; message: string; action?: ErrorAction } | null;
  source: { sourceId: string; itemId: string; title: string } | null;
  result: { bookIds: Id[]; seriesId: Id | null; ingestItemIds: Id[] } | null;
  createdAt: Time;
  updatedAt: Time;
  finishedAt: Time | null;
}
export interface DownloadRequest {
  sourceId: string;
  itemId: string;
  variantId?: string;
  chapterIds?: string[];
  libraryId?: Id;
  autoImport?: boolean;
  title?: string;
}
export interface IngestItem {
  id: Id;
  taskId: Id | null;
  filename: string;
  format: string;
  size: number;
  origin: "download" | "inbox" | "upload";
  detected: {
    title: string | null;
    authors: string[];
    series: string | null;
    seriesIndex: number | null;
    language: string | null;
    isbn: string | null;
    pageCount: number | null;
  };
  source: { sourceId: string; itemId: string; title: string } | null;
  metadata: Candidate | null;
  coverUrl: string | null;
  libraryId: Id | null;
  targetPath: string | null;
  duplicateOf: { bookId: Id; title: string } | null;
  status: "pending" | "approved" | "rejected" | "imported" | "failed";
  message: string | null;
  createdAt: Time;
}
export interface IngestPatch {
  libraryId?: Id;
  title?: string;
  authors?: string[];
  series?: string | null;
  seriesIndex?: number | null;
}

// ---- system ----
export interface SystemInfo {
  version: string;
  dataDir: string;
  dbSize: number;
  coversSize: number;
  cacheSize: number;
  freeDisk: number;
  libraries: Library[];
  flaresolverr: { configured: boolean; url: string | null };
  proxy: string | null;
  startedAt: Time;
}

// ---- events (SSE) ----
export type ServerEvent =
  | { type: "hello"; serverTime: Time; version: string }
  | { type: "resync" }
  | { type: "task.updated"; task: Task }
  | { type: "task.removed"; taskId: Id }
  | { type: "library.changed"; libraryId: Id; bookIds: Id[]; seriesIds: Id[]; change: "added" | "updated" | "removed" }
  | { type: "library.scan"; libraryId: Id; state: Library["state"]; message: string | null }
  | { type: "ingest.changed"; pending: number; itemId: Id | null }
  | { type: "progress.updated"; bookId: Id; percentage: number; device: string; updatedAt: Time }
  | { type: "source.status"; sourceId: string; status: SourceStatus };

/** POST /api/feedback, GET /api/feedback (docs/API.md §Logs and feedback). */
export interface Feedback {
  id: string; at: string; user: string; status: "open" | "done" | "wontfix";
  kinds: string[]; text: string; bookId?: number; title?: string; logId?: string; version?: string; note?: string;
}

// ---- shares (API.md "Shares") ----
export type ShareKind = "book" | "series" | "collection";
export interface Share {
  id: Id;
  token: string;
  url: string; // the public link
  kind: ShareKind;
  targetId: Id;
  title: string;
  cover: CoverRef | null;
  allowDownload: boolean;
  hasPassword: boolean;
  expiresAt: Time | null;
  expired: boolean;
  views: number;
  lastViewedAt: Time | null;
  createdAt: Time;
  createdBy: string;
}
export interface ShareInput {
  kind: ShareKind;
  targetId: Id;
  expiresIn?: number; // seconds; 0 / absent = never
  allowDownload?: boolean;
  password?: string;
}
export interface PublicFile {
  id: Id;
  format: string;
  size: number;
  engine: "foliate" | "comic" | "pdf";
  url: string; // relative; &download=1 (or ?download=1) for an attachment
  pages?: { count: number; url: string }; // comic files: page count + URL template with "{index}"
}
export interface PublicBook {
  id: Id;
  kind: Kind;
  title: string;
  subtitle: string | null;
  authors: string[];
  description: string | null;
  publisher: string | null;
  publishedDate: string | null;
  language: string | null;
  series: string | null;
  tags: string[];
  genres: string[];
  rating: number | null;
  ratingSource: string | null;
  coverUrl: string | null; // relative
  readingDirection: "ltr" | "rtl";
  files: PublicFile[];
}
export interface PublicBookCard {
  id: Id;
  kind: Kind;
  title: string;
  authors: string[];
  coverUrl: string | null;
  unit: BookUnit;
  index: number | null;
  volume: number | null;
}
export interface PublicSeries {
  name: string;
  description: string | null;
  authors: string[];
  status: "ongoing" | "completed" | "unknown";
  coverUrl: string | null;
  books: PublicBookCard[]; // reading order
}
export interface PublicShare {
  token: string;
  kind: ShareKind;
  title: string;
  sharedBy: string;
  expiresAt: Time | null;
  allowDownload: boolean;
  key?: string; // a password share: goes on cover / file URLs as ?k=
  book?: PublicBook;
  collection?: { name: string; description: string | null; books: PublicBookCard[] };
  series?: PublicSeries;
}

// ---- AI assistant (API.md §13, docs/AI.md) ----
export type AiEffort = "off" | "low" | "medium" | "high";
export interface AiChoice { value: string; label: string; hint: string }
export interface AiOptions {
  models: AiChoice[];
  efforts: AiChoice[]; // first: Default (value "") = send nothing, the server's setting
  webSearch: { default: boolean; hint: string };
  defaults: { model: string; effort: string };
}
export interface AiStatus {
  configured: boolean; // AGENTD_TOKEN set on the server
  reachable: boolean;
  credential: string; // masked label: the subscription marker + "…abcd" / "API key …abcd" / ""; never the credential itself
  queue: { running: number; waiting: number; max: number } | null;
  model: string;
  effort: AiEffort;
  webSearch: boolean;
  running: number; // this server's turns now
  message?: string;
}
export interface AiUsage { input: number; output: number; cacheWrite: number; cacheRead: number; searches: number }
/** Where a card opens; each client maps it to its own page. */
export type AiCardTarget =
  | { kind: "book" | "series" | "person" | "task"; id: Id }
  | { kind: "item"; sourceId: string; itemId: string };
export interface AiCard {
  shape: "cover" | "avatar" | "row";
  title: string;
  sub?: string;
  image?: string; // "/api/…" (add base URL; send auth) or an https URL
  target: AiCardTarget;
  badge?: { text: string; tone: "success" | "primary" | "warn" };
}
export type AiStep =
  | { t: "text"; v: string }
  | { t: "think"; v: string; ms?: number }
  | { t: "tool"; id: string; name: string; label: string; input?: string; ok?: boolean; output?: string };
export interface AiMessage {
  id: Id;
  role: "user" | "assistant";
  content: string;
  steps: AiStep[];
  cards?: Record<string, AiCard | null>; // refs the answer's ```cards blocks listed (null = not drawable)
  error?: string;
  model?: string;
  latencyMs?: number;
  usage?: AiUsage;
  costUsd?: number;
  createdAt: Time;
}
export interface AiChatSummary { id: Id; title: string; updatedAt: Time; costUsd: number; running: boolean }
export interface AiChat { id: Id; title: string; running: boolean; interrupted: boolean; messages: AiMessage[] }
export interface AiAsk {
  chatId?: Id; // absent = a new chat
  message: string;
  retry?: boolean; // re-ask the chat's last question (message ignored)
  model?: string;
  effort?: AiEffort;
  webSearch?: boolean;
  voice?: boolean; // the message came from speech recognition: the model is told it may hold misheard words
  screen?: string; // the page the assistant was opened from, e.g. the book page of The Three-Body Problem (book 12)
}
export type AiMemoryKind = "profile" | "fact" | "reading" | "event" | "plan";
export interface AiMemory { id: Id; kind: AiMemoryKind; text: string; tags: string[]; by: "ai" | "owner"; hits: number; createdAt: Time; updatedAt: Time }
/** One SSE event of POST /api/ai/chat and GET /api/ai/chats/{id}/stream. */
export type AiEvent =
  | { type: "chat"; chatId: Id }
  | { type: "text_start" }
  | { type: "text"; delta: string }
  | { type: "think_start" }
  | { type: "think"; delta: string }
  | { type: "think_end"; ms: number }
  | { type: "tool"; id: string; name: string; label: string }
  | { type: "tool_input"; id: string; input: string; label: string }
  | { type: "tool_done"; id: string; ok: boolean; output: string }
  | { type: "card"; ref: string; card: AiCard | null }
  | { type: "memory"; text: string; replaces?: Id }
  | { type: "done"; text: string; latencyMs: number; usage: AiUsage; cost: number }
  | { type: "error"; error: string }
  | { type: "idle" };

/** GET /api/books/{id}/reading: everything the reader needs to open a book, in one request. */
export interface Reading {
  book: Book;
  fileId: Id;
  progress: Progress | null;
  annotations: Annotation[];
  settings: ReaderSettings | null;
  override: Partial<ReaderSettings> | null;
  next: { bookId: Id; title: string } | null;
  pages: FilePages | null;
}
