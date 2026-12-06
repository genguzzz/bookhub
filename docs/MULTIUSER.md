# Multiple users: personal libraries over one shared store

Status: server implemented (2026-12-06); web and app clients being built. Owner's requirements: every user has a private personal library;
files, metadata and the index are stored once on the server and shared; registration by email + password + a
mandatory invite code; an admin console for users, usage statistics and invite codes; a per-user book quota
(default 200, admins unlimited).

## 1. Model

- **Store**: what the server holds — every `book` row and its files, covers, metadata, series, people (unchanged).
  Folder libraries (`library` rows) stay admin-managed storage locations.
- **Personal library**: the books a user has added, `user_book(user_id, book_id, added_at)`. A user sees, searches,
  browses and gets recommendations from their own books only. Progress, annotations, reader settings, collections,
  shares and AI chats are already per user and stay so.
- A book enters a personal library by: downloading it (task), uploading / ingest approval by that user, "加入书库"
  on a book that is already in the store, or (admins) a folder scan or import.
- Removing a book from a personal library ("从书库移除") deletes only the membership; progress and annotations stay,
  so adding it back restores them. Deleting files / trash stays admin-only and affects everyone.
- Privacy: a user cannot list, open or search books outside their library. `GET /api/books/{id}` (and series,
  files, covers by book) answers 404 `not_found` for a book that is not in the caller's library, unless it is
  reached through an "already on the server" match (§4) — then only the fields needed for the add button
  (`id`, `title`, `kind`, `cover`, `series`) are returned through the match itself, never through book routes.
  SSE events naming books are delivered only to users who have them (admins: all).
- **Quota**: counted in works (a series counts once, like `/api/works`), `user.book_quota` (NULL = unlimited).
  Default for new users: config `BOOKHUB_DEFAULT_QUOTA` (200). Admins: NULL. Adding past the quota fails with
  409 `quota_exceeded` ("书库已满：最多 200 部作品，可以先移除一些，或联系管理员"), checked before any download starts.

## 2. Schema (migration `0007_multiuser.sql`)

```sql
ALTER TABLE user ADD COLUMN email TEXT;            -- unique (index below), login by email or name
ALTER TABLE user ADD COLUMN book_quota INTEGER;    -- works; NULL = unlimited
ALTER TABLE user ADD COLUMN disabled INTEGER NOT NULL DEFAULT 0;
ALTER TABLE user ADD COLUMN last_seen_at INTEGER;  -- unix ms, updated at most every 5 min per user
ALTER TABLE user ADD COLUMN invite_id INTEGER REFERENCES invite(id) ON DELETE SET NULL;
CREATE UNIQUE INDEX user_email ON user(email COLLATE NOCASE) WHERE email IS NOT NULL;

CREATE TABLE user_book (user_id INTEGER NOT NULL REFERENCES user(id) ON DELETE CASCADE,
  book_id INTEGER NOT NULL REFERENCES book(id) ON DELETE CASCADE, added_at INTEGER NOT NULL,
  PRIMARY KEY (user_id, book_id));
CREATE INDEX user_book_book ON user_book(book_id);

CREATE TABLE invite (id INTEGER PRIMARY KEY, code TEXT NOT NULL UNIQUE, note TEXT,
  max_uses INTEGER NOT NULL DEFAULT 1, uses INTEGER NOT NULL DEFAULT 0, quota INTEGER,  -- quota for its users
  expires_at INTEGER, disabled INTEGER NOT NULL DEFAULT 0, created_by INTEGER REFERENCES user(id),
  created_at INTEGER NOT NULL);
```
Migration data: every existing user gets every existing non-deleted book (keeps what they saw); admins keep
`book_quota` NULL, existing non-admins get the default. Invite codes: 10 characters from an unambiguous alphabet
(no 0/O/1/I/L), shown grouped `XXXXX-XXXXX`, compared case-insensitively without the dash.

## 3. API (contract; `shared/api-types.ts`, `shared/api-client.ts`, docs/API.md)

Auth and account
- `GET /api/auth/state` adds `registration: "invite"`.
- `POST /api/auth/register` `{ email, password, inviteCode }` → `LoginResult` (signed in). Name = the part of the
  email before `@` (made unique with a number). Errors: 400 `bad_request` (email format, password < 8 characters),
  409 `email_taken`, 400 `invite_invalid` (unknown / disabled / expired / used up — message says which).
- `POST /api/auth/login` accepts `username` = name or email. Disabled users: 403 `account_disabled`.
- `GET /api/me` adds `email`, `quota: { limit: number | null, used: number }`.

Personal library
- `POST /api/me/library` `{ bookIds?: number[], seriesId?: number }` → `{ added: number, quota }` (series: all its
  books in the store). 409 `quota_exceeded`.
- `DELETE /api/me/library/books/{id}`, `DELETE /api/me/library/series/{id}` → `{ removed, quota }`.
- Every existing list/search/detail route filters by the caller's library: books, works, series, persons, home,
  search, genres, tags, collections (items outside the library are hidden), OPDS, KOReader sync lookups, AI tools
  (they call these routes as the user), share creation (only own books).

"Already on the server" (source items, find results, item pages)
- `SourceItem.inLibrary` keeps its meaning: in **my** library (`{ bookId?, seriesId? }`).
- New `SourceItem.inStore: { bookId?, seriesId?, title?: string } | null`: on the server but not in my library
  (same matcher as today: source link, MD5, ISBN; then title/author for index items). Set only when `inLibrary` is
  null.
- Downloading an item that matches the store adds the membership instead of downloading: the task finishes at once
  with step 「已在服务器，已加入书库」 (quota still applies).

Admin (`requireAdmin`; replaces `/api/users*`)
- `GET /api/admin/users` → `AdminUser[]`: `{ id, name, email, role, disabled, quota: { limit, used }, createdAt,
  lastSeenAt, invite: { code, note } | null, stats: { works, books, reading, finished, annotations, downloads } }`.
- `POST /api/admin/users` `{ name, email?, password, role, quota? }`; `PATCH /api/admin/users/{id}` `{ quota?: number
  | null, role?, disabled?, password? }`; `DELETE /api/admin/users/{id}` (not yourself, not the last admin).
- `GET /api/admin/stats` → `{ users, activeUsers7d, registrations7d, storeBooks, storeWorks, storeBytes,
  personalBooks, downloads7d, daily: { date, registrations, activeUsers, downloads }[] (30 days),
  topBooks: { bookId, title, users }[] }`.
- `POST /api/admin/invites` `{ count (1–100), maxUses = 1, expiresInDays?, quota?, note? }` → `Invite[]`;
  `GET /api/admin/invites` → `Invite[]` newest first: `{ id, code, note, maxUses, uses, quota, expiresAt,
  disabled, createdAt, status: "active" | "used" | "expired" | "disabled", users: { id, name, email, at }[] }`;
  `PATCH /api/admin/invites/{id}` `{ disabled }`; `DELETE /api/admin/invites/{id}` (unused only).

## 4. Clients

Web
- Login page: 「注册」 link → register form (邮箱, 密码, 邀请码; invite code from `?invite=` prefilled).
- Admin console at `/admin` — its own layout (not the reading app's shell), entry 「管理后台」 in the account menu
  for admins: 概览 (stats cards + 30-day chart + top books), 用户 (table: email/name, role, 作品数/额度, last active,
  invite; actions: set quota / unlimited, disable, reset password, delete), 邀请码 (batch create dialog: count,
  uses per code, expiry, quota, note → shows the codes with copy-all and an invite link per code; list with status,
  who registered and when; disable / delete unused).
- Source item results, item page and 「找资源」: `inStore` shows 「服务器已有」 and the primary action becomes
  「加入书库」 (no download, instant, toast 「已加入书库」, then the item shows 已在书库 / 打开). Downloading an edition that
  is in the store does the same.
- Book page / book menu: 「从书库移除」 for everyone (confirm); delete-to-trash stays admin-only.
- Settings → 账号: quota bar 「已用 37 / 200 部」 (unlimited: 「不限」).

App (Expo)
- 我的 → 账号与服务器: 注册 (same form). 我的: quota line. Admins: 「管理后台」 opens `/admin` in the in-app browser.
- Same 服务器已有 / 加入书库 interaction on source cards, item page and 找资源; 「从书库移除」 in the book menu.

## 5. Tests
- Go: membership filtering on every list route (two users, disjoint and shared books), 404 for non-member book
  routes, quota (works counting, series = 1, admin unlimited, 409 before download), invite lifecycle (create,
  register, used up, expired, disabled), register/login by email, disabled user, store match → instant membership
  task, migration of existing data, SSE privacy.
- `scripts/api-smoke.py`: register with an invite, empty library, add store book, quota error, admin endpoints.
- `scripts/e2e/web.py` / `app.py`: register → empty home → find a sample item already in the store → 加入书库 →
  it shows on home; admin console pages render and create invites.

## 6. Server implementation notes (where the code differs from or adds to the text above)

- Migration 0007 gives existing non-admins the built-in default 200 (SQL cannot read `BOOKHUB_DEFAULT_QUOTA`).
- Added beyond §2: `user_activity(user_id, day)` (daily active users for `daily[].activeUsers`, written with
  `last_seen_at`), `ingest_item.user_id` (whose pending file it is), indexes `book_cover`, `task_user`.
- Store routes are admin-only: `DELETE /api/books/{id}` (trash or files), `GET /api/trash`, `POST /api/trash/{id}/restore`
  (restore adds the book to every admin's library). Editing shared store data is admin-only too: book metadata
  (`PATCH`, metadata search / apply, refresh), covers (except the reader's `source=client` fill of a missing cover),
  series edits and series relations. Clients hide these actions from users.
- Tasks and ingest items belong to the user who started them (admins see all); events follow the same audience.
- `Library.bookCount` / `seriesCount` count the caller's books; the home shelf "recently added" is ordered by when a
  book joined the caller's library (`user_book.added_at`); `/api/books` and `/api/works` `sort=added` keep the store time.
- A download is matched against the store by source link when submitted (instant task); the MD5 / ISBN of the item's
  detail are checked when the task starts, before any byte is downloaded (the task then ends with the same single step).
  Comic chapters on the server join at once and only the rest is downloaded. Uploads and ingest approvals check the
  quota too.
- Index items (Douban, Bangumi …) get the title/author match on the item page and in find results, not in search lists.
- Passwords: 8 characters for registration (as specified); admin-created users and password resets keep the existing
  6-character minimum. Login and OPDS Basic auth accept the email as the user name.
- Admins see every cover (`/api/covers/{id}`), so the trash and admin pages can show them.
- KOReader sync stores progress per user by document hash and has no book lookups: nothing to filter there.
