-- bookhub schema v1. Overview in docs/DESIGN.md §3. Times are unix seconds.

CREATE TABLE user (
  id            INTEGER PRIMARY KEY,
  name          TEXT NOT NULL UNIQUE COLLATE NOCASE,
  password_hash TEXT NOT NULL,
  role          TEXT NOT NULL CHECK (role IN ('admin','user')),
  created_at    INTEGER NOT NULL
);

CREATE TABLE token (
  id           INTEGER PRIMARY KEY,
  user_id      INTEGER NOT NULL REFERENCES user(id) ON DELETE CASCADE,
  name         TEXT NOT NULL,
  hash         TEXT NOT NULL UNIQUE,            -- hex SHA-256 of the token
  kind         TEXT NOT NULL CHECK (kind IN ('session','api')),
  created_at   INTEGER NOT NULL,
  last_used_at INTEGER
);

CREATE TABLE kosync_user (
  user_id  INTEGER PRIMARY KEY REFERENCES user(id) ON DELETE CASCADE,
  username TEXT NOT NULL UNIQUE,
  key_hash TEXT NOT NULL                        -- bcrypt of the MD5 key KOReader sends
);

CREATE TABLE library (
  id             INTEGER PRIMARY KEY,
  name           TEXT NOT NULL,
  kind           TEXT NOT NULL CHECK (kind IN ('ebook','comic')),
  root_path      TEXT NOT NULL UNIQUE,
  watch          INTEGER NOT NULL DEFAULT 1,
  auto_import    INTEGER NOT NULL DEFAULT 1,
  naming_pattern TEXT NOT NULL DEFAULT '',
  created_at     INTEGER NOT NULL,
  scanned_at     INTEGER
);

CREATE TABLE cover (
  id     INTEGER PRIMARY KEY,
  hash   TEXT NOT NULL UNIQUE,                  -- hex SHA-256 of the original image; file data/covers/<hash[0:2]>/<hash>.<ext>
  ext    TEXT NOT NULL,
  source TEXT NOT NULL CHECK (source IN ('embedded','file','provider','upload','client')),
  width  INTEGER NOT NULL,
  height INTEGER NOT NULL,
  color  TEXT,
  locked INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE series (
  id             INTEGER PRIMARY KEY,
  library_id     INTEGER NOT NULL REFERENCES library(id) ON DELETE CASCADE,
  kind           TEXT NOT NULL CHECK (kind IN ('ebook','comic')),
  name           TEXT NOT NULL,
  sort_name      TEXT NOT NULL,
  original_name  TEXT,
  description    TEXT,
  status         TEXT NOT NULL DEFAULT 'unknown' CHECK (status IN ('ongoing','completed','unknown')),
  total_count    INTEGER,
  cover_id       INTEGER REFERENCES cover(id) ON DELETE SET NULL,
  locked_fields  TEXT NOT NULL DEFAULT '[]',
  created_at     INTEGER NOT NULL,
  updated_at     INTEGER NOT NULL,
  UNIQUE (library_id, name)
);

CREATE TABLE book (
  id                INTEGER PRIMARY KEY,
  library_id        INTEGER NOT NULL REFERENCES library(id) ON DELETE CASCADE,
  kind              TEXT NOT NULL CHECK (kind IN ('ebook','comic')),
  title             TEXT NOT NULL,
  sort_title        TEXT NOT NULL,
  subtitle          TEXT,
  description       TEXT,
  language          TEXT,
  publisher         TEXT,
  published_date    TEXT,
  isbn              TEXT,
  series_id         INTEGER REFERENCES series(id) ON DELETE SET NULL,
  series_index      REAL,
  cover_id          INTEGER REFERENCES cover(id) ON DELETE SET NULL,
  page_count        INTEGER,
  reading_direction TEXT NOT NULL DEFAULT 'ltr' CHECK (reading_direction IN ('ltr','rtl')),
  status            TEXT NOT NULL DEFAULT 'ok' CHECK (status IN ('ok','missing','error')),
  error_message     TEXT,
  locked_fields     TEXT NOT NULL DEFAULT '[]',
  added_at          INTEGER NOT NULL,
  updated_at        INTEGER NOT NULL,
  deleted_at        INTEGER
);
CREATE INDEX book_library ON book(library_id, deleted_at);
CREATE INDEX book_series ON book(series_id, series_index);
CREATE INDEX book_added ON book(added_at);
CREATE INDEX book_isbn ON book(isbn);

CREATE TABLE book_file (
  id            INTEGER PRIMARY KEY,
  book_id       INTEGER NOT NULL REFERENCES book(id) ON DELETE CASCADE,
  library_id    INTEGER NOT NULL REFERENCES library(id) ON DELETE CASCADE,
  path          TEXT NOT NULL UNIQUE,           -- absolute path
  format        TEXT NOT NULL,
  size          INTEGER NOT NULL,
  mtime         INTEGER NOT NULL,
  partial_md5   TEXT NOT NULL,                  -- KOReader partial MD5 (also the move detector, with size)
  md5           TEXT,                           -- full MD5, computed for downloads/imports (matches Anna's/LibGen)
  page_count    INTEGER,
  analysed_at   INTEGER,
  status        TEXT NOT NULL DEFAULT 'ok' CHECK (status IN ('ok','missing','error')),
  error_message TEXT
);
CREATE INDEX book_file_book ON book_file(book_id);
CREATE INDEX book_file_pmd5 ON book_file(partial_md5, size);
CREATE INDEX book_file_md5 ON book_file(md5);

CREATE TABLE person (
  id            INTEGER PRIMARY KEY,
  name          TEXT NOT NULL UNIQUE,
  sort_name     TEXT NOT NULL,
  original_name TEXT
);

CREATE TABLE book_person (
  book_id   INTEGER NOT NULL REFERENCES book(id) ON DELETE CASCADE,
  person_id INTEGER NOT NULL REFERENCES person(id) ON DELETE CASCADE,
  role      TEXT NOT NULL CHECK (role IN ('author','translator','illustrator','editor')),
  position  INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (book_id, person_id, role)
);
CREATE INDEX book_person_person ON book_person(person_id);

CREATE TABLE tag (
  id   INTEGER PRIMARY KEY,
  name TEXT NOT NULL UNIQUE
);
CREATE TABLE book_tag (
  book_id INTEGER NOT NULL REFERENCES book(id) ON DELETE CASCADE,
  tag_id  INTEGER NOT NULL REFERENCES tag(id) ON DELETE CASCADE,
  PRIMARY KEY (book_id, tag_id)
);
CREATE TABLE series_tag (
  series_id INTEGER NOT NULL REFERENCES series(id) ON DELETE CASCADE,
  tag_id    INTEGER NOT NULL REFERENCES tag(id) ON DELETE CASCADE,
  PRIMARY KEY (series_id, tag_id)
);

CREATE TABLE collection (
  id         INTEGER PRIMARY KEY,
  user_id    INTEGER REFERENCES user(id) ON DELETE CASCADE,   -- owner
  shared     INTEGER NOT NULL DEFAULT 0,
  name       TEXT NOT NULL,
  kind       TEXT NOT NULL CHECK (kind IN ('manual','smart')),
  rule       TEXT,                                              -- SmartRule JSON
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL
);
CREATE TABLE collection_item (
  collection_id INTEGER NOT NULL REFERENCES collection(id) ON DELETE CASCADE,
  book_id       INTEGER NOT NULL REFERENCES book(id) ON DELETE CASCADE,
  position      INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (collection_id, book_id)
);

CREATE TABLE external_id (
  entity    TEXT NOT NULL CHECK (entity IN ('book','series','person')),
  entity_id INTEGER NOT NULL,
  provider  TEXT NOT NULL,
  value     TEXT NOT NULL,
  PRIMARY KEY (entity, entity_id, provider)
);
CREATE INDEX external_id_value ON external_id(provider, value);

CREATE TABLE source_link (
  entity     TEXT NOT NULL CHECK (entity IN ('book','series')),
  entity_id  INTEGER NOT NULL,
  source_id  TEXT NOT NULL,
  item_id    TEXT NOT NULL,
  chapter_id TEXT NOT NULL DEFAULT '',
  url        TEXT,
  checked_at INTEGER,
  PRIMARY KEY (entity, entity_id, source_id)
);
CREATE INDEX source_link_item ON source_link(source_id, item_id, chapter_id);

CREATE TABLE read_progress (
  user_id      INTEGER NOT NULL REFERENCES user(id) ON DELETE CASCADE,
  book_id      INTEGER NOT NULL REFERENCES book(id) ON DELETE CASCADE,
  book_file_id INTEGER NOT NULL REFERENCES book_file(id) ON DELETE CASCADE,
  locator      TEXT NOT NULL,                   -- Locator JSON (shared/reader-protocol.ts)
  percentage   REAL NOT NULL,
  finished     INTEGER NOT NULL DEFAULT 0,
  device       TEXT NOT NULL DEFAULT '',
  updated_at   INTEGER NOT NULL,                -- client's updatedAt in unix MILLISECONDS (last-writer-wins needs sub-second)
  PRIMARY KEY (user_id, book_id)
);
CREATE INDEX read_progress_recent ON read_progress(user_id, updated_at);

CREATE TABLE annotation (
  id           INTEGER PRIMARY KEY,
  user_id      INTEGER NOT NULL REFERENCES user(id) ON DELETE CASCADE,
  book_id      INTEGER NOT NULL REFERENCES book(id) ON DELETE CASCADE,
  book_file_id INTEGER NOT NULL REFERENCES book_file(id) ON DELETE CASCADE,
  kind         TEXT NOT NULL CHECK (kind IN ('bookmark','highlight','note')),
  locator      TEXT NOT NULL,
  text         TEXT,
  note         TEXT,
  color        TEXT,
  style        TEXT,
  chapter      TEXT,
  created_at   INTEGER NOT NULL,
  updated_at   INTEGER NOT NULL
);
CREATE INDEX annotation_book ON annotation(user_id, book_id);

CREATE TABLE reader_settings (
  user_id    INTEGER NOT NULL REFERENCES user(id) ON DELETE CASCADE,
  book_id    INTEGER NOT NULL DEFAULT 0,        -- 0 = global
  settings   TEXT NOT NULL,                     -- ReaderSettings or Partial<ReaderSettings> JSON
  updated_at INTEGER NOT NULL,
  PRIMARY KEY (user_id, book_id)
);

CREATE TABLE kosync_progress (
  user_id    INTEGER NOT NULL REFERENCES user(id) ON DELETE CASCADE,
  document   TEXT NOT NULL,
  progress   TEXT NOT NULL,
  percentage REAL NOT NULL,
  device     TEXT NOT NULL,
  device_id  TEXT NOT NULL,
  updated_at INTEGER NOT NULL,
  PRIMARY KEY (user_id, document)
);

CREATE TABLE task (
  id          INTEGER PRIMARY KEY,
  kind        TEXT NOT NULL,
  status      TEXT NOT NULL,
  title       TEXT NOT NULL,
  user_id     INTEGER REFERENCES user(id) ON DELETE SET NULL,
  progress    TEXT,                             -- JSON
  steps       TEXT NOT NULL DEFAULT '[]',
  message     TEXT,
  error       TEXT,                             -- JSON {code,message,action}
  payload     TEXT NOT NULL DEFAULT '{}',       -- JSON, e.g. DownloadRequest
  result      TEXT,
  created_at  INTEGER NOT NULL,                 -- task times are unix milliseconds (GET and SSE agree exactly)
  updated_at  INTEGER NOT NULL,
  finished_at INTEGER
);
CREATE INDEX task_status ON task(status, updated_at);

CREATE TABLE ingest_item (
  id           INTEGER PRIMARY KEY,
  task_id      INTEGER REFERENCES task(id) ON DELETE SET NULL,
  origin       TEXT NOT NULL CHECK (origin IN ('download','inbox','upload')),
  staging_path TEXT NOT NULL,
  filename     TEXT NOT NULL,
  format       TEXT NOT NULL,
  size         INTEGER NOT NULL,
  md5          TEXT,
  detected     TEXT NOT NULL DEFAULT '{}',
  source       TEXT,                            -- JSON SourceRef
  metadata     TEXT,                            -- JSON Candidate
  library_id   INTEGER REFERENCES library(id) ON DELETE SET NULL,
  target_path  TEXT,
  status       TEXT NOT NULL CHECK (status IN ('pending','approved','rejected','imported','failed')),
  message      TEXT,
  created_at   INTEGER NOT NULL
);
CREATE INDEX ingest_status ON ingest_item(status);

CREATE TABLE metadata_cache (
  provider   TEXT NOT NULL,
  key        TEXT NOT NULL,
  value      TEXT NOT NULL,
  fetched_at INTEGER NOT NULL,
  PRIMARY KEY (provider, key)
);

CREATE TABLE source_state (
  source_id  TEXT NOT NULL,
  key        TEXT NOT NULL,
  value      TEXT NOT NULL,
  updated_at INTEGER NOT NULL,
  PRIMARY KEY (source_id, key)
);

-- Full-text index, maintained by the indexer (library package), one row per book, rowid = book.id.
-- trigram: substring match for CJK (a 2-character title inside a longer title that contains it); query terms < 3 chars use LIKE instead.
-- pinyin holds full pinyin and initials of title, series and people ("santi st liucixin lcx").
CREATE VIRTUAL TABLE book_fts USING fts5(
  title, subtitle, series, people, tags, publisher, isbn, description, pinyin,
  tokenize = 'trigram'
);
