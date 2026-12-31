# 书库 API contract

The single contract between the server and every client (web, app, reader host). TypeScript shapes are
`shared/api-types.ts`, the typed client (one function per endpoint) is `shared/api-client.ts`; those files and
this document change together, in one commit, and the Go structs in `server/internal/model` follow them.
Anything not written here does not exist.

## Conventions

- Base path `/api`. JSON bodies, `Content-Type: application/json; charset=utf-8`. Field names camelCase.
- Auth: `Authorization: Bearer <token>` or the `bookhub_token` cookie. All endpoints need auth except
  `GET /api/health`, `GET /api/auth/state`, `POST /api/auth/setup`, `POST /api/auth/login`, `POST /api/auth/register`.
  🔒 = admin only.
- Personal libraries (MULTIUSER.md): every list, search and detail route answers from the caller's own library
  (`user_book`), admins included; book, series, person, file, page and cover routes answer 404 `not_found` for what is
  outside it, as do progress, annotation and reader-settings routes of such a book. 🔒 routes see the whole store.
- CORS: any origin may call with a bearer token (`Access-Control-Allow-Origin: *`, no credentials; preflights
  answered; `Content-Range`, `Content-Length`, `Accept-Ranges`, `ETag` exposed). The app's reader page is a `file://`
  page and reads book files from `/api/files/{id}/content` in byte ranges. Cookies never go cross-origin.
- Ids: entity ids are integers (`number`). Source item / variant / chapter ids are opaque URL-safe strings.
- Times: RFC 3339 UTC strings (`"2026-12-04T08:00:00Z"`). Sizes in bytes.
- `DELETE` requests may carry a JSON body where noted (`/collections/{id}/items`, `/trash`).
- Lists: `?offset=0&limit=50` (limit ≤ 200) → `Paged<T> = { items: T[], total: number, offset: number, limit: number }`.
- Errors: non-2xx with

```json
{ "error": { "code": "not_found", "message": "未找到这本书", "action": { "kind": "retry", "label": "重试" } } }
```

  `action` is optional. `action.kind` ∈ `retry` | `verify` (重新验证, `POST /api/sources/{id}/actions/verify`) |
  `login` (go to source login) | `settings` (open source/system settings) | `reauth` (log in to 书库 again) |
  `open_task` (`taskId` field present). Codes:

  | HTTP | code | meaning |
  |---|---|---|
  | 400 | `bad_request` | invalid body or parameters (`message` says which) |
  | 401 | `unauthorized` | missing/invalid token (`action.kind=reauth`) |
  | 403 | `forbidden` | not admin |
  | 404 | `not_found` | |
  | 409 | `conflict` | duplicate name/path, setup already done, task not retryable |
  | 409 | `quota_exceeded` | adding would pass the user's book quota (「书库已满：最多 200 部作品，…」); checked before a download starts |
  | 409 | `email_taken` | registration with an email that has an account |
  | 400 | `invite_invalid` | unknown, disabled, expired or used-up invite code (the message says which) |
  | 403 | `account_disabled` | login of a disabled account |
  | 413 | `too_large` | upload too big |
  | 422 | `unsupported_format` | file is not a supported format (message names the detected type) |
  | 424 | `source_error` | the online source failed (message from the source, action from the source) |
  | 424 | `source_needs_verification` | challenge not solved / session invalid (`action.kind=verify`) |
  | 424 | `source_needs_login` | (`action.kind=login`) |
  | 424 | `source_limit` | daily download limit reached |
  | 429 | `rate_limited` | |
  | 500 | `internal` | |
  | 501 | `not_implemented` | stub not built yet |
  | 503 | `unavailable` | dependency not configured (e.g. a source's account or challenge solver), `action.kind=settings` |

## 1. Health and auth

`GET /api/health` → `{ "ok": true, "version": "0.1.0", "time": "…" }`

`GET /api/auth/state` → `{ "setupRequired": boolean, "registration": "invite" }` (registration always needs an invite code)

`POST /api/auth/setup` (only when no user exists, else 409)
`{ "username": "alice", "password": "…" }` → `LoginResult`

`POST /api/auth/login` `{ "username", "password", "device": "iPhone 书库" }` (`username` = the name or the email) → sets
cookie, returns

```ts
LoginResult = { token: string, user: User }
User = { id: number, name: string, email: string | null, role: "admin" | "user", createdAt: string }
```
A disabled account gets 403 `account_disabled`.

`POST /api/auth/register` `{ email, password, inviteCode, device? }` → `LoginResult` (signed in, cookie set). The name is the
part of the email before `@`, made unique with a number (`amy`, `amy2`). The quota is the invite's, else
`BOOKHUB_DEFAULT_QUOTA`. Errors: 400 `bad_request` (email format, password shorter than 8 characters), 409 `email_taken`,
400 `invite_invalid`. Invite codes are 10 characters without 0/O/1/I/L, shown `XXXXX-XXXXX`, compared case-insensitively
without the dash.

`POST /api/auth/logout` → 204 (revokes the calling token, clears cookie)

`GET /api/me` → `Me = User & { quota: Quota }`, `Quota = { limit: number | null /* null = unlimited (admins) */, used: number }`
— the quota counts works: a book without series is one, a series is one however many of its books the user has.
`PUT /api/me/password` `{ "old": "…", "new": "…" }` → 204
`GET /api/me/tokens` → `ApiToken[]`; `POST /api/me/tokens` `{ "name": "KOReader" }` → `{ token: string, info: ApiToken }`
(the token value is shown once); `DELETE /api/me/tokens/{id}` → 204

```ts
ApiToken = { id: number, name: string, kind: "session" | "api", createdAt: string, lastUsedAt: string | null, current: boolean }
```

`PUT /api/me/kosync` `{ "username": "…", "password": "…" }` → 204 (KOReader sync account; password stored as hash of its MD5)
`GET /api/me/kosync` → `{ "username": string | null }`

Personal library:
`POST /api/me/library` `{ bookIds?: number[], seriesId?: number }` (one of them; a series = all its books in the store)
→ `{ added: number, quota: Quota }`; 409 `quota_exceeded`, 404 when none of the books exists. Adding books of a series the
user already has adds no work and is allowed at the limit.
`DELETE /api/me/library/books/{id}`, `DELETE /api/me/library/series/{id}` → `{ removed: number, quota: Quota }` (404 when
not in the library). Only the membership goes: progress and annotations stay, adding the book back restores them.

Admin console:

```ts
AdminUser = User & { disabled: boolean, quota: Quota, lastSeenAt: string | null,  // last request, 5-minute resolution
  invite: { code: string, note: string | null } | null,
  stats: { works, books, reading, finished, annotations, downloads: number } }      // downloads = finished download tasks
Invite = { id, code /* XXXXX-XXXXX */, note: string | null, maxUses, uses, quota: number | null, expiresAt: string | null,
  disabled, createdAt, status: "active" | "used" | "expired" | "disabled", users: { id, name, email, at }[] }
AdminStats = { users, activeUsers7d, registrations7d, storeBooks, storeWorks, storeBytes, personalBooks, downloads7d,
  daily: { date /* YYYY-MM-DD, UTC */, registrations, activeUsers, downloads }[] /* 30 days, oldest first */,
  topBooks: { bookId, title, users }[] /* top 10 by personal libraries */ }
```
🔒 `GET /api/admin/users` → `AdminUser[]`
🔒 `POST /api/admin/users` `{ name, email?, password, role, quota? }` → `AdminUser` (quota absent: the default for users;
admins are unlimited)
🔒 `PATCH /api/admin/users/{id}` `{ quota?: number | null, role?, disabled?, password? }` → `AdminUser` (`quota: null` =
unlimited; making a user admin clears the quota, making an admin a user sets the default unless `quota` is sent; you cannot
disable or demote yourself, and one active admin always stays; disabling signs the user out everywhere)
🔒 `DELETE /api/admin/users/{id}` → 204 (not yourself, not the last admin; the store keeps the books)
🔒 `GET /api/admin/stats` → `AdminStats`
🔒 `POST /api/admin/invites` `{ count /* 1–100 */, maxUses = 1, expiresInDays?, quota?, note? }` → `Invite[]`
🔒 `GET /api/admin/invites` → `Invite[]` newest first · 🔒 `PATCH /api/admin/invites/{id}` `{ disabled }` → `Invite` ·
🔒 `DELETE /api/admin/invites/{id}` → 204 (unused only, else 409 `conflict`)

## 2. Libraries

```ts
Library = {
  id: number, name: string, kind: "ebook" | "comic", rootPath: string,
  watch: boolean, autoImport: boolean, namingPattern: string,
  storage: "local" | "openlist",        // where the files live (DESIGN.md §5 Storage); openlist: watch is always false
  bookCount: number, seriesCount: number,
  scannedAt: string | null,
  state: "idle" | "scanning" | "watch_error" | "missing_root",
  stateMessage: string | null           // e.g. "未能监听文件夹：inotify 数量不足"
}
```

`GET /api/formats` → `{ id, label, kind, extensions }[]`: the format registry (`server/internal/formats`), for
clients' format filters and pickers (`id` is lower case, as in `BookFile.format`; `label` is what the UI shows).
`GET /api/libraries` → `Library[]` (`bookCount` / `seriesCount` count the caller's books)
🔒 `POST /api/libraries` `{ name, kind, rootPath, storage?: "local" | "openlist", watch?: true, autoImport?: true, namingPattern?: string }` → `Library`
(local: root must exist and lie under `BOOKHUB_LIBRARY_ROOTS` if set; openlist: `rootPath` is an absolute OpenList path such
as `/115/书库/书籍`, created if missing, needs `OPENLIST_URL`, 400 `bad_request` with action `settings` otherwise; 409 if
another library uses it. `storage` is fixed after creation; `bookhub migrate-library` moves a local library to OpenList)
`GET /api/libraries/{id}` → `Library`
🔒 `PATCH /api/libraries/{id}` any of `{ name, watch, autoImport, namingPattern }` → `Library` (`watch: true` on an
openlist library → 400)
🔒 `DELETE /api/libraries/{id}` → 204 (removes the library from 书库; files on disk or in OpenList are never touched)
🔒 `POST /api/libraries/{id}/scan` `{ "full"?: boolean }` → `Task` (kind `scan`; for openlist libraries this scan also
refreshes OpenList's directory cache)
🔒 `GET /api/fs/dirs?path=/srv/books&storage=local|openlist` → `{ path: string, parent: string | null, dirs: string[] }`
(folder picker; local is limited to `BOOKHUB_LIBRARY_ROOTS` when set, `storage=openlist` lists OpenList folders)

## 3. Books, series, people, tags

```ts
BookSummary = {
  id: number, libraryId: number, kind: "ebook" | "comic",
  title: string, subtitle: string | null,
  authors: PersonRef[],                 // role "author" only, in order
  series: { id: number, name: string, index: number | null } | null,
  unit: "book" | "volume" | "chapter",  // a whole book, a 单行本 (卷), a 话
  volume: number | null,                // the volume a chapter belongs to
  cover: CoverRef | null,
  formats: string[],                    // ["epub","pdf"]
  progress: ProgressBrief | null,       // calling user's
  status: "ok" | "missing" | "error",
  addedAt: string, updatedAt: string
}
PersonRef = { id: number, name: string, role: "author" | "translator" | "illustrator" | "editor" }
CoverRef = { url: string, width: number, height: number, color: string | null }
  // url = "/api/covers/{coverId}?v={hash8}"; append "&w=160|320|640" for a thumbnail; color = dominant colour "#RRGGBB"
ProgressBrief = { percentage: number, finished: boolean, updatedAt: string }   // percentage 0..1

Book = BookSummary & {
  sortTitle: string, description: string | null, language: string | null,
  publisher: string | null, publishedDate: string | null,   // "2008", "2008-01" or "2008-01-15"
  isbn: string | null, pageCount: number | null,
  readingDirection: "ltr" | "rtl",
  people: PersonRef[],                  // all roles
  tags: string[],
  files: BookFile[],
  externalIds: { provider: string, value: string, url: string | null }[],
  sourceLinks: SourceLink[],
  lockedFields: string[],               // field names of Book that metadata refresh must not change
  collections: { id: number, name: string }[],
  errorMessage: string | null,
  deletedAt: string | null
}
BookFile = {
  id: number, format: string, size: number, path: string,     // path relative to the library root
  engine: "foliate" | "comic" | "pdf",                         // which reader opens it (from the format registry)
  pageCount: number | null, status: "ok" | "missing" | "error", errorMessage: string | null
}
SourceLink = { sourceId: string, sourceName: string, itemId: string, chapterId: string | null, url: string | null }
```

`GET /api/books` → `Paged<BookSummary>`. Query:
`library`, `kind`, `series`, `person`, `tag`, `collection` (ids/names), `status` = `unread|reading|finished`,
`format`, `sort` = `added|title|updated|recent|series` (recent = last read by me), `order` = `asc|desc`
(default `desc` for dates, `asc` for title/series), `offset`, `limit`.

`GET /api/books/{id}` → `Book`
🔒 `PATCH /api/books/{id}` partial `{ title, subtitle, sortTitle, description, language, publisher, publishedDate,
isbn, readingDirection, seriesId | seriesName, seriesIndex, authors: string[], people: {name, role}[], tags: string[],
lockedFields: string[] }` → `Book`. Every field set here is added to `lockedFields` unless `lockedFields` is sent.
🔒 `DELETE /api/books/{id}?files=true|false` → 204. `files=false` (default) moves the book to the trash only;
`files=true` also deletes its files from disk. Either way it leaves every user's library; a user removes a book from
their own library with `DELETE /api/me/library/books/{id}`.
`PUT /api/books/{id}/cover` multipart `file` (image) or JSON `{ "url": "https://…" }`, query `source=upload|client`
→ `CoverRef`. `upload` (🔒, also any JSON url) replaces the cover and locks it; `client` (the reader's rendered PDF page,
any member) only fills a missing cover and otherwise returns the current one. 🔒 `DELETE /api/books/{id}/cover` → 204
(back to the embedded cover).
`GET /api/covers/{coverId}?w=320` → image (immutable cache headers; `v` makes the URL change with the content)

Metadata:

```ts
MetadataSearch = { results: ProviderResult[] }
ProviderResult = { provider: string, providerName: string, ok: boolean, error: string | null, candidates: Candidate[] }
Candidate = {
  provider: string, id: string, title: string, subtitle: string | null,
  authors: string[], publisher: string | null, publishedDate: string | null, isbn: string | null,
  description: string | null, coverUrl: string | null, language: string | null,
  series: { name: string, index: number | null } | null, tags: string[], url: string | null,
  score: number                          // 0..1 match confidence
}
```

🔒 `POST /api/books/{id}/metadata/search` `{ query?: string, providers?: string[] }` → `MetadataSearch`
(all providers for the book's kind and language when `providers` is absent; each provider reports its own error)
🔒 `POST /api/books/{id}/metadata/apply` `{ provider, candidateId, fields: string[] }` (`fields` ⊂ title, subtitle,
authors, description, publisher, publishedDate, isbn, series, tags, cover, language) → `Book`
🔒 `POST /api/books/{id}/refresh` → `Task` (kind `metadata`, re-reads files and providers; locked fields kept)
`GET /api/metadata/providers` → `{ id, name, kinds: ("ebook"|"comic")[], languages: string[], needsKey: boolean, configured: boolean }[]`

Series:

```ts
SeriesSummary = { id: number, libraryId: number, kind: "ebook" | "comic", name: string, cover: CoverRef | null,
  bookCount: number, unit: "book" | "volume" | "chapter" /* most of its books */, unreadCount: number, status: "ongoing" | "completed" | "unknown", authors: PersonRef[], updatedAt: string }
Series = SeriesSummary & { sortName: string, originalName: string | null, description: string | null,
  totalCount: number | null, tags: string[], sourceLinks: SourceLink[], lockedFields: string[],
  books: BookSummary[],                // ordered by seriesIndex; group chapters by `volume`
  relations: { kind: "sequel" | "prequel" | "spin_off" | "side_story" | "adaptation" | "other", series: SeriesSummary }[] }
```

`GET /api/works` → `Paged<ShelfItem>`: a shelf **by work** — a book without series is one item, a series is one item
however many volumes or chapters it has (a comic never shows as its chapters). Filters as `/api/books` (`library`, `kind`,
`person`, `tag`, `genre`, `collection`, `format`, `status`) apply to the books; a series is listed when any of its
books matches; `status` is the work's state over all its books (unread: none started · reading · finished: all).
`sort=added|updated|title|recent` (recent = last read), `order`, `offset`, `limit`. Library search
(`/api/search`) likewise lists a matching chapter as its series, not as a book.

`GET /api/series` → `Paged<SeriesSummary>` (`library`, `kind`, `person`, `tag`, `sort=name|added|updated`, `order`, `offset`, `limit`)
`GET /api/series/{id}` → `Series`
🔒 `PATCH /api/series/{id}` `{ name, sortName, originalName, description, status, totalCount, tags, lockedFields }` → `Series`
`POST /api/series/{id}/check-updates` → `Task` (kind `update_check`; finds new chapters at the linked source)
🔒 `PUT /api/series/{id}/relations` `{ relatedId, kind }` → `Series` (kind = what the related series is to this one: 续作 `sequel`,
前作 `prequel`, 衍生 `spin_off`, 外传 `side_story`, 改编 `adaptation`, 相关 `other`; the inverse is stored on the other series)
🔒 `DELETE /api/series/{id}/relations/{relatedId}` → `Series`

People and tags:
`GET /api/persons?role=author&q=&offset&limit` → `Paged<PersonSummary>` (`{ id, name, bookCount, photo, description }`)
`GET /api/persons/{id}` → `PersonProfile`: `{ id, name, sortName, originalName, roles, bookCount, description, bio, born, died,
photo, wikidata, works: { title, year? }[], lookedUp }` — the first request looks the person up (Wikidata / Wikipedia, up to
~25 s; DESIGN.md §8 "Index"); books via `GET /api/books?person=`
`GET /api/persons/{id}/photo` → image (404 without one)
`GET /api/tags` → `{ name: string, bookCount: number }[]`
`GET /api/genres?kind=` → `{ name, bookCount }[]` (genres with books, in the genre list's order); filter books and series
with `genre=`. A `Book` carries `genres`, `rating` (0..10) and `ratingSource`.

Home and search:

`GET /api/home` →
```ts
{ continueReading: BookSummary[],      // my books in 在读 (progress > 0, not finished), last read first (max 20)
  recent: ShelfItem[],                 // 最近添加 by work, max 20 (below)
  recentlyAdded: BookSummary[],        // books outside comic series, max 20 (older clients)
  recentSeries: SeriesSummary[],       // series with new books, max 20
  libraries: Library[] }
ShelfItem = { book?: BookSummary, series?: SeriesSummary, newCount?: number, newUnit?: "book" | "volume" | "chapter", addedAt: string }
```
A series stands for its books when it is a comic, or when ≥ 2 of its books were added within 6 h of its newest one
(「新增 12 话」); otherwise the entry is the book.

`GET /api/search?q=三体&library=&kind=&limit=20` →
```ts
{ books: BookSummary[], series: SeriesSummary[], persons: { id: number, name: string, bookCount: number }[] }
```
Matches title, subtitle, series, people, tags, publisher, ISBN and pinyin (full and initials). `q` shorter than
one character → 400.

## 4. Collections

```ts
Collection = { id: number, name: string, kind: "manual" | "smart", shared: boolean, rule: SmartRule | null,
  bookCount: number, covers: CoverRef[] /* up to 4 */, updatedAt: string }
SmartRule = { all: RuleTerm[] }     // all terms must match
RuleTerm = { field: "tag" | "person" | "series" | "library" | "format" | "language" | "status" | "addedWithinDays",
  op: "is" | "not", value: string | number }
```

Values: `library` is a library id or name, `series` a series id or name, `format` a format id (any case),
`status` `unread | reading | finished`. The web client offers pickers for library, format and status.

`GET /api/collections` → `Collection[]` (mine + shared); `POST /api/collections` `{ name, kind, shared?, rule? }` → `Collection`
`PATCH /api/collections/{id}` `{ name, shared, rule }` → `Collection`; `DELETE /api/collections/{id}` → 204
`POST /api/collections/{id}/items` `{ bookIds: number[] }` → 204; `DELETE /api/collections/{id}/items` `{ bookIds }` → 204
`PUT /api/collections/{id}/order` `{ bookIds }` → 204 (manual only). Books: `GET /api/books?collection={id}`.

### Share links (DESIGN.md §15)

```ts
Share = { id, token, url /* absolute, BOOKHUB_BASE_URL + /s/{token} */, kind: "book" | "series" | "collection", targetId,
  title, cover: CoverRef | null, allowDownload, hasPassword, expiresAt: string | null, expired, views,
  lastViewedAt: string | null, createdAt, createdBy }
ShareInput = { kind, targetId, expiresIn?: number /* seconds, 0 = never */, allowDownload?: boolean, password?: string }
PublicShare = { token, kind, title, sharedBy, expiresAt, allowDownload, key /* share key for ?k= */,
  book?: PublicBook, collection?: { name, description, books: PublicBookCard[] },
  series?: { name, description, authors, status, coverUrl, books: PublicBookCard[] /* reading order */ } }
PublicBookCard = { id, kind, title, authors, coverUrl, unit, index, volume }
PublicBook = { id, kind, title, subtitle, authors, series, publisher, publishedDate, language, description, tags,
  genres, rating, ratingSource, readingDirection, coverUrl, files: PublicFile[] }
PublicFile = { id, format, size, engine, url, pages?: { count, url /* template with {index} */ } }
```

`GET /api/shares?kind=&targetId=` → `Share[]` (mine; admin: all) · `POST /api/shares` `ShareInput` → `Share`
`PATCH /api/shares/{id}` `{ expiresIn?, allowDownload?, password? /* "" removes */ }` → `Share` · `DELETE /api/shares/{id}` → 204

Public, no auth (header `X-Share-Password` for a password share, or `?k=` with the key the share returned):
`GET /api/public/shares/{token}` → `PublicShare` (counts a view) · `GET …/books/{bookId}` → `PublicBook`
`GET …/covers/{coverId}?w=` · `GET …/files/{fileId}` (Range; `download=1` = attachment, needs allowDownload)
`GET …/files/{fileId}/pages/{index}?w=` (comic pages). Errors `share_expired` (410), `share_password` (403).

## 5. Trash

🔒 `GET /api/trash` → `Paged<BookSummary & { deletedAt: string }>` (the whole store)
🔒 `POST /api/trash/{bookId}/restore` → `BookSummary` (the book joins every admin's library again; users who had it keep it)
🔒 `DELETE /api/trash` `{ bookIds?: number[] }` → 204 (purge from the DB; files of missing books are already gone,
files of books trashed by the user are deleted from disk)

## 6. Reading

File content (used by the reader):
`GET /api/files/{fileId}/content` → the file with `Content-Type` from the format registry, `Accept-Ranges: bytes`,
`ETag` (= `FileLink.etag`, stable: full MD5, else partial MD5 + size; `If-None-Match` → 304). TXT is served converted to
EPUB (`Content-Type: application/epub+zip`). Works for every file: files of openlist libraries come from the server's
file cache, filled from OpenList on a miss (the first request of an uncached file waits for that download).
`GET /api/files/{fileId}/link` → where a client downloads the bytes (the app caches by `etag`):

```ts
FileLink = {
  url: string,            // openlist: signed public OpenList link <OPENLIST_PUBLIC_URL>/d/<path>?sign=…, 302 to the storage CDN
                          // local (and TXT anywhere): absolute <BOOKHUB_BASE_URL>/api/files/{id}/content
  direct: boolean,        // true: fetch url without Authorization (follow the redirect with the same User-Agent:
                          //   115 CDN links are bound to the User-Agent that asked /d/); false: send the Bearer token
  size: number,           // bytes at url
  format: string,         // format of the bytes at url (TXT → "epub")
  etag: string,           // stable content id, same as the ETag of /content
  expiresAt: string | null // when a signed link stops working (null = OpenList signs without expiry)
}
```
Errors: 400 for image folders (read by page), 404 `not_found` for a missing file, 503 `unavailable` + action `retry` when
OpenList cannot be reached.
`GET /api/files/{fileId}/download` → same bytes with `Content-Disposition: attachment` (original filename).

Comic pages (CBZ, image folders; PDF pages are rendered by the client):
`GET /api/files/{fileId}/pages` (CBZ, CBR, image folders) → `{ count: number, pages: { index: number, width: number, height: number, name: string }[] }`
`GET /api/files/{fileId}/pages/{index}?w=` → image (0-based index; optional width resize; immutable cache)

Progress:

```ts
Locator =
  | { type: "cfi", cfi: string, href?: string, fraction: number }
  | { type: "page", page: number, pages: number, fraction: number }        // page is 0-based
Progress = { bookId: number, fileId: number, locator: Locator, percentage: number, finished: boolean,
  device: string, updatedAt: string }
```

`GET /api/books/{id}/reading?file={fileId}` → `Reading` — everything the reader needs to open a book in one
request: `{ book, fileId, progress, annotations, settings, override, next, pages }`. Without `file` the server
picks the best format it has (the same order as the clients). Use this when opening a book; the single-purpose
endpoints below stay for everything else.

`GET /api/books/{id}/progress` → `Progress | null`
`PUT /api/books/{id}/progress` `{ fileId, locator, percentage, finished?, device, updatedAt }` →
`{ accepted: boolean, progress: Progress }` — accepted=false when the stored `updatedAt` is newer; the client then
offers to jump to `progress`. Publishes `progress.updated`.
`DELETE /api/books/{id}/progress` → 204 (mark unread). `POST /api/books/{id}/finished` `{ finished: boolean }` → `Progress`

Annotations (bookmarks, highlights, notes):

```ts
Annotation = { id: number, bookId: number, fileId: number, kind: "bookmark" | "highlight" | "note",
  locator: Locator, text: string | null,      // selected text, or the page excerpt for bookmarks
  note: string | null, color: "yellow" | "red" | "green" | "blue" | "purple" | null,
  style: "highlight" | "underline" | "squiggly" | null,
  chapter: string | null, createdAt: string, updatedAt: string }
```
For highlights the locator is `{type:"cfi", cfi:<range CFI>, fraction}`.

`GET /api/books/{id}/annotations` → `Annotation[]`
`POST /api/books/{id}/annotations` `Omit<Annotation, "id"|"bookId"|"createdAt"|"updatedAt">` → `Annotation`
`PATCH /api/annotations/{id}` `{ note, color, style }` → `Annotation`; `DELETE /api/annotations/{id}` → 204
`GET /api/annotations?offset&limit` → `Paged<Annotation & { bookTitle: string }>` (all my notes, newest first)

Reader settings (shape `ReaderSettings` is defined in `shared/reader-protocol.ts`, see READER.md):
`GET /api/me/reader-settings` → `{ global: ReaderSettings | null, updatedAt: string | null }` — CHANGED by server-core:
`global` is `null` until the user saves once; clients then use `DEFAULT_READER_SETTINGS` (`shared/reader-protocol.ts`, the
only copy of the defaults). The server stores both shapes as sent and does not validate their fields.
`PUT /api/me/reader-settings` `ReaderSettings` → 204
`GET /api/books/{id}/reader-settings` → `{ override: Partial<ReaderSettings> | null }`
`PUT /api/books/{id}/reader-settings` `Partial<ReaderSettings>` → 204; `DELETE` → 204

## 7. Online sources

```ts
SourceInfo = {
  id: string,                    // "zlib", "annas", "libgen", "mangadex", "opds:1", "venera:copymanga", "sample"
  name: string, kind: "ebook" | "comic", version: string,
  hosts: string[],
  caps: { search: boolean, explore: boolean, login: boolean, download: boolean, pages: boolean,  // explore = the source has 浏览 sections (set by the registry)
          index: boolean },        // index = recommendation index (豆瓣读书, 微信读书, Open Library, Bangumi, AniList): lists, rankings, details, no download
  filters: SourceFilter[],       // extra search filters this source understands
  enabled: boolean,
  status: SourceStatus
}
SourceFilter = { key: string, label: string, type: "select" | "multi" | "text" | "number",
  options?: { value: string, label: string }[] }
SourceStatus = {
  state: "ok" | "needs_setup" | "needs_verification" | "needs_login" | "error" | "disabled",
  message: string | null,        // "未配置 Z-Library 账号（ZLIB_ENV_FILE）" / "验证已过期"
  details: { label: string, value: string }[],   // 验证有效至 / 登录状态 / 今日下载 3/10 / 当前镜像
  actions: SourceAction[],       // buttons the UI shows at the top of the source page
  checkedAt: string | null
}
SourceAction = { id: string, label: string, destructive?: boolean }   // ids: verify, login, logout, check
SourceSetting = { key: string, label: string, type: "text" | "password" | "select" | "bool" | "number",
  value: string | null,          // password values are never returned: null + "set": true
  set?: boolean, options?: { value: string, label: string }[], help?: string }

Query (search params) = q, page (1-based), plus filter keys from SourceInfo.filters
SourceItem = {
  sourceId: string, id: string, kind: "ebook" | "comic",
  title: string, authors: string[], coverUrl: string | null,   // coverUrl is a /api/sources/... proxy URL or an https URL
  description: string | null, year: number | null, language: string | null, publisher: string | null,
  formats: string[],              // ebook: ["epub","pdf"]
  size: number | null,            // largest/only variant
  latestChapter: string | null,   // comic
  tags: string[], url: string | null,
  inLibrary: { bookId: number | null, seriesId: number | null } | null,  // in MY library; matched by source link / md5 / isbn
  inStore: { bookId?: number, seriesId?: number, title?: string } | null, // on the server but not in my library (only when
                                  // inLibrary is null): the client offers 加入书库 (POST /api/me/library) instead of a download
  torrent?: TorrentInfo           // BitTorrent sources (prowlarr, prowlarr-comic) only
}
TorrentInfo = { seeders: number, leechers: number, indexer: string, files: number | null, publishedAt: string | null }
SourcePage = { items: SourceItem[], page: number, hasMore: boolean, total: number | null }
SourceDetail = SourceItem & {
  variants: Variant[],            // ebook sources
  chapters: Chapter[],            // comic sources, oldest first
  extra: { label: string, value: string }[]
}
Variant = { id: string, format: string, size: number | null, language: string | null, label: string,  // "EPUB · 2.1 MB · 中文"
  note: string | null }
// BitTorrent items: variant ids (ebook) and chapter ids (comic) name the torrent's files — "all" (every book file of
// the source's kind; the only choice while a magnet's file list is unknown) or "f<index>" (one file).
Chapter = { id: string, title: string, number: number | null, volume: number | null, group: string | null,
  date: string | null, pages: number | null, downloaded: { bookId: number } | null }
```

`GET /api/sources` → `SourceInfo[]` (registry order)
`GET /api/sources/{id}` → `SourceInfo & { settings: SourceSetting[] }`
🔒 `PUT /api/sources/{id}/settings` `{ values: Record<string, string | null> }` → `SourceInfo` (null = clear)
🔒 `POST /api/sources/{id}/enabled` `{ enabled: boolean }` → `SourceInfo`
🔒 `POST /api/sources/{id}/actions/{actionId}` `{}` → `SourceStatus` (verify / login / logout / check; may take ~30 s)
`GET /api/sources/{id}/search?q=&page=1&<filter>=…` → `SourcePage` (errors use the `source_*` codes)
`GET /api/sources/{id}/explore` → `{ sections: { id: string, title: string }[] }`;
`GET /api/sources/{id}/explore/{sectionId}?page=1` → `SourcePage`
`GET /api/sources/{id}/items/{itemId}` → `SourceDetail`
`GET /api/sources/{id}/items/{itemId}/chapters/{chapterId}/pages` → `{ pages: { index: number, url: string }[] }`
(url = `/api/sources/{id}/page?ref=…` — online reading before download, comic reader only)
`GET /api/sources/{id}/page?ref=…` → image (the server fetches it with the source's headers)
`GET /api/sources/{id}/cover?ref=…` → image (cover proxy for sources whose covers need headers)

Source search is per source: clients call each enabled source of the chosen kind in parallel and show each
source's own result or error. There is no aggregate endpoint.

Item details of an index source (豆瓣读书, Bangumi …) and the find result (`GET /api/sources/{id}/items/{itemId}/find` →
`FindResult`, `shared/api-types.ts`) also match by ISBN, then title + author, and carry `inLibrary` / `inStore` the same way.

Venera scripts (comic sources run in the goja sandbox):
🔒 `POST /api/sources/scripts` `{ url: string }` → `SourceInfo` (downloads, validates, registers as `venera:<key>`)
🔒 `DELETE /api/sources/{id}` → 204 (scripts only)

## 8. Downloads, tasks, ingest

```ts
Task = {
  id: number,
  kind: "download" | "scan" | "metadata" | "import" | "update_check",
  status: "queued" | "running" | "done" | "failed" | "canceled",
  title: string,                          // "下载《三体》EPUB" / "扫描 书库·小说"
  progress: { done: number, total: number | null, unit: "bytes" | "pages" | "files" | "chapters" } | null,
  speed: number | null,                   // bytes/s while downloading
  steps: { key: string, label: string, state: "pending" | "active" | "done" | "error" | "skipped" }[],
    // download: download 下载 → verify 校验 → import 入库 → metadata 元数据 → index 索引
    // magnet download (BitTorrent source): pick 选种 → queue 添加到下载器 → download 下载 → fetch 取回文件 → verify 校验
    //   → import 入库 → metadata 元数据 → index 索引 → cleanup 清理
  message: string | null,                 // current step in words: "正在下载 12.3/48.0 MB"
  error: { code: string, message: string, action?: ErrorAction } | null,
  source: { sourceId: string, itemId: string, title: string } | null,
  result: { bookIds: number[], seriesId: number | null, ingestItemIds: number[] } | null,
  createdAt: string, updatedAt: string, finishedAt: string | null
}
```
`updatedAt` has millisecond precision and is identical in `GET /api/tasks/{id}` and SSE `task.updated`; clients keep
the copy with the newest `updatedAt` (an event can arrive after a read that already saw a later state).

`POST /api/downloads` →
```ts
// request
{ sourceId: string, itemId: string,
  variantId?: string,            // ebook: required
  chapterIds?: string[],         // comic: one task per request, chapters packed one CBZ each
                                 // (BitTorrent sources: variantId / chapterIds "all" or "f<index>", see Variant)
  libraryId?: number,            // default: first library of the item's kind
  autoImport?: boolean,          // default true; false = wait in 待入库
  title?: string }               // display title (the client already knows it)
// response 202
Task
```
`POST /api/downloads` of an item already on the server (source link, or the MD5 / ISBN of the item's detail) adds it to the
caller's library instead: the task is `done` at once with the single step `{ key: "library", label: "已在服务器，已加入书库" }`
and `result.bookIds`. Comic chapters on the server join at once, only the others are downloaded. The quota is checked
before anything starts (409 `quota_exceeded`); downloaded books join the downloader's library only.
`GET /api/tasks?state=active|recent&kind=&limit=50` → `Task[]` (active = queued+running; recent = last 7 days). Users see and
act on their own tasks (`/tasks/{id}` of another user's task → 404); admins see all.
`GET /api/tasks/{id}` → `Task`
`POST /api/tasks/{id}/cancel` → `Task`; `POST /api/tasks/{id}/retry` → `Task` (failed/canceled only, resumes)
`DELETE /api/tasks/{id}` → 204 (finished tasks only; staging files of failed downloads are deleted, and the torrent of a
failed or canceled magnet download is removed from the downloader with its files)
`DELETE /api/tasks?state=finished` → 204 (clear history)

Ingest queue (待入库):

```ts
IngestItem = {
  id: number, taskId: number | null, filename: string, format: string, size: number,
  origin: "download" | "inbox" | "upload",
  detected: { title: string | null, authors: string[], series: string | null, seriesIndex: number | null,
    language: string | null, isbn: string | null, pageCount: number | null },
  source: { sourceId: string, itemId: string, title: string } | null,
  metadata: Candidate | null,              // best provider match, if looked up
  coverUrl: string | null,                 // /api/ingest/{id}/cover
  libraryId: number | null,                // proposed target
  targetPath: string | null,               // where import would put it (relative to the library root)
  duplicateOf: { bookId: number, title: string } | null,  // same md5 or isbn already in a library
  status: "pending" | "approved" | "rejected" | "imported" | "failed",
  message: string | null, createdAt: string
}
```
`GET /api/ingest?status=pending` → `IngestItem[]` (a user's own uploads and downloads; admins: all, including the inbox).
Items of other users answer 404. Approved items join the library of who uploaded or downloaded them (inbox items: every
admin's); `upload` and `approve` check the quota first.
`POST /api/ingest/upload` multipart `file` (repeatable), optional `libraryId` → `IngestItem[]` (CHANGED by server-core: a file
that is not a supported format is returned as an item with `status: "failed"`, `format: "unknown"` and the reason in
`message`, so one bad file does not fail the whole upload; reject it to delete it. Items whose target library has
`autoImport` and that are not duplicates start an import task at once.)
`PATCH /api/ingest/{id}` `{ libraryId?, title?, authors?, series?, seriesIndex? }` → `IngestItem` (edits the import proposal)
`POST /api/ingest/{id}/approve` `{ libraryId?: number, addAsFormatOf?: number }` → `Task` (kind `import`;
`addAsFormatOf` = attach as another file of that book)
`POST /api/ingest/{id}/reject` → 204 (staging file deleted)
`GET /api/ingest/{id}/cover` → image

## 9. Events (SSE)

`GET /api/events` → `text/event-stream`. Each event:

```
id: 1234
data: {"type":"task.updated","task":{…Task}}

```
`: ping` comments every 20 s. Reconnect with `Last-Event-ID` (header, or `?lastEventId=` for EventSource
fallbacks) to replay missed events (ring of 500); if the id is too old the server first sends `{"type":"resync"}`
and clients refetch what they show. Event union (`ServerEvent` in `shared/api-types.ts`):

| type | payload | sent when |
|---|---|---|
| `hello` | `{ serverTime: string, version: string }` | on connect |
| `resync` | `{}` | replay gap |
| `task.updated` | `{ task: Task }` | any task change (throttled to ≥ 250 ms per task while running) |
| `task.removed` | `{ taskId: number }` | task deleted |
| `library.changed` | `{ libraryId: number, bookIds: number[], seriesIds: number[], change: "added" \| "updated" \| "removed" }` | scan / import / edit |
| `library.scan` | `{ libraryId: number, state: Library["state"], message: string \| null }` | scan start/end, watch errors |
| `ingest.changed` | `{ pending: number, itemId: number \| null }` | queue changed |
| `progress.updated` | `{ bookId: number, percentage: number, device: string, updatedAt: string }` | progress saved (only to the same user) |

Audience (MULTIUSER.md privacy): `library.changed` goes to admins in full and to each other user with only the books (and
series) in their library — or not at all; adding / removing a book of my library sends me `library.changed` added /
removed. `task.*` go to the task's user and the admins; `ingest.changed` to the admins (whole queue) and the item's user
(their own pending count).
| `source.status` | `{ sourceId: string, status: SourceStatus }` | source state changed |

## 10. System (🔒)

`GET /api/system` → `{ version, dataDir, dbSize, coversSize, cacheSize, freeDisk, libraries: Library[],
  flaresolverr: { configured: boolean, url: string | null },  // optional challenge solver (FLARESOLVERR_URL)
  proxy: string | null, startedAt }`
`POST /api/system/cache/clear` → `{ freed: number }`

🔒 `POST /api/admin/updates` multipart `bundle` (.tar.gz of `expo export` + `expoConfig.json`), `runtimeVersion`,
`message`, `commit` → `{ id, createdAt, platforms }`; `GET /api/admin/updates?runtimeVersion=` → stored updates.
Public: `GET /updates/manifest` (Expo Updates protocol v1 headers; multipart manifest or 204) and
`GET /updates/assets/{runtime}/{id}/{path}` (docs/DEV.md "App OTA").

## 11. OPDS (Basic auth: username + password or API token)

`GET /opds` navigation feed · `/opds/recent` · `/opds/continue` · `/opds/libraries/{id}` · `/opds/series` ·
`/opds/series/{id}` · `/opds/authors` · `/opds/authors/{id}` · `/opds/search?q=` · `/opds/search.xml` (OpenSearch) ·
acquisition link `/opds/files/{fileId}` · cover `/opds/covers/{coverId}` · PSE `/opds/files/{fileId}/pages/{index}`.
Atom, `application/atom+xml;profile=opds-catalog`, 50 entries per page with `next` links.

## 12. KOSync (KOReader progress sync)

Base `/kosync`, headers `x-auth-user`, `x-auth-key` (MD5 of the KOReader password), `Accept: application/vnd.koreader.v1+json`.
`POST /kosync/users/create` → 402 `{"message":"请在书库设置里创建 KOReader 账号"}` · `GET /kosync/users/auth` → 200 `{"authorized":"OK"}` / 401 ·
`PUT /kosync/syncs/progress` `{ document, progress, percentage, device, device_id }` → `{ document, timestamp }` ·
`GET /kosync/syncs/progress/{document}` → `{ document, progress, percentage, device, device_id, timestamp }` or `{}`.

## 13. AI assistant (docs/AI.md)

Chats and memory belong to the calling user. The model runs in agentd; without `AGENTD_TOKEN` on the server,
`POST /api/ai/chat` answers 503 `unavailable` (action `settings`) and `GET /api/ai/status` says why.

```ts
AiAsk = { chatId?: number /* absent = new chat */, message: string, retry?: boolean /* re-ask the last question */,
  model?: string, effort?: "low" | "medium" | "high" /* "off" from older clients = low */, webSearch?: boolean, voice?: boolean /* from speech recognition */,
  screen?: string /* the page it was opened from: "书《三体》(book 12)" */ }
AiCard = { shape: "cover" | "avatar" | "row", title, sub?, image? /* "/api/…" or https */,
  target: { kind: "book" | "series" | "person" | "task", id } | { kind: "item", sourceId, itemId },
  badge?: { text, tone: "success" | "primary" | "warn" } }
AiStep = { t: "text", v } | { t: "think", v, ms? } | { t: "tool", id, name, label, input?, ok?, output? }
AiMessage = { id, role: "user" | "assistant", content, steps: AiStep[], cards?: Record<ref, AiCard | null>, error?,
  model?, latencyMs?, usage?: AiUsage, costUsd?, createdAt }
AiUsage = { input, output, cacheWrite, cacheRead, searches }     // tokens; searches = web searches
AiMemory = { id, kind: "profile" | "fact" | "reading" | "event" | "plan", text, tags: string[], by: "ai" | "owner",
  hits, createdAt, updatedAt }
```

`POST /api/ai/chat` `AiAsk` → `text/event-stream`, one `data: <AiEvent JSON>` per event, `: ping` every 15 s. The turn
runs detached from the request: closing the stream does not stop it. 409 `conflict` when this chat is still answering
or two turns already run on the server; 400 for an empty or over-long (4000 characters) question.
`GET /api/ai/chats/{id}/stream` → the running turn's events from its start, then live (re-attach); one `idle` event
when nothing runs (then fetch the chat).

| event | payload |
|---|---|
| `chat` | `{ chatId }` (first; a new chat's id) |
| `text_start` / `text` | `{ delta }` answer text (Markdown with ```` ```cards ```` blocks: one `ref \| note` per line) |
| `think_start` / `think` / `think_end` | `{ delta }` summarized thinking; `think_end { ms }` |
| `tool` | `{ id, name, label }` a tool call started (label in Chinese: 「在书库找「三体」」) |
| `tool_input` | `{ id, input, label }` its full input (JSON string), label updated |
| `tool_done` | `{ id, ok, output }` (output cut at 3000 characters) |
| `card` | `{ ref, card: AiCard \| null }` data for a ref of a cards block (null = do not draw) |
| `memory` | `{ text, replaces? }` the assistant saved a memory |
| `done` | `{ text, latencyMs, usage, cost }` (cost in USD) — last event |
| `error` | `{ error }` (`已停止` after stop) — last event; the answer so far is stored with `error` |
| `idle` | `{}` nothing runs (stream only) |

`GET /api/ai/chats` → `{ id, title, updatedAt, costUsd, running }[]` (newest first, max 200)
`GET /api/ai/chats/{id}` → `{ id, title, running, interrupted, messages: AiMessage[] }` (`interrupted`: the last question
has no answer, e.g. the server restarted mid-turn; offer 重试 = `AiAsk { chatId, retry: true }`)
`POST /api/ai/chats/{id}/stop` → `{ stopped: boolean }` · `DELETE /api/ai/chats/{id}` → 204
`GET /api/ai/notes` → `AiMemory[]` (profile first) · `POST /api/ai/notes` `{ text, kind? /* default profile */ }` →
`AiMemory` (a near-duplicate of the same kind is updated) · `DELETE /api/ai/notes/{id}` → 204
`GET /api/ai/options` → `{ models: Choice[], efforts: Choice[] /* first 默认 = "" */, webSearch: { default, hint },
defaults: { model, effort } }`, `Choice = { value, label, hint }` — the chat's model menu, drawn as given
`GET /api/ai/status` → `{ configured, reachable, credential /* "订阅 …abcd", never the value */, queue: { running, waiting,
max } | null, model, effort, webSearch, running, message? }`

`/internal/mcp/<token>` is not part of the API: agentd's CLI calls the assistant's tools there on 127.0.0.1 (requests
with proxy headers are refused; nginx returns 404 for `/internal/`).

## Logs and feedback

- `POST /api/logs` `{ log: string, meta: object }` → `{ id }` (8 hex). No login needed (a crash can happen before sign-in); a valid token adds the user name. Max 4 MiB (keeps the tail). Stored as `$DATA_DIR/logs/<id>.log` + `<id>.json`. The app uploads automatically on the launch after an abnormal exit (session marker in `documents/logs/session.json`, see `app/src/lib/feedback.ts`) and from 我的 → 反馈问题.
- 🔒 `GET /api/admin/logs` → newest 50 uploads (meta: at, user, reason, app, running, device, bytes). 🔒 `GET /api/admin/logs/{id}?grep=&tail=2000` → text/plain.
- `GET /api/feedback/kinds` → `string[]`. `POST /api/feedback` `{ kinds, text, logId?, bookId?, title? }` → `Feedback`; `GET /api/feedback` → the caller's reports (admins: all). Stored as `$DATA_DIR/feedback/<id>.json`; set `status`/`note` by editing the file.
