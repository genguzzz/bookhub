-- Multiple users (docs/MULTIUSER.md): personal libraries over one shared store, invite codes, quotas.
-- The store (book, series, files, …) is unchanged; user_book is each user's personal library.

CREATE TABLE invite (
  id          INTEGER PRIMARY KEY,
  code        TEXT NOT NULL UNIQUE,         -- 10 characters, upper case, without the display dash
  note        TEXT,
  max_uses    INTEGER NOT NULL DEFAULT 1,
  uses        INTEGER NOT NULL DEFAULT 0,
  quota       INTEGER,                      -- book quota (works) of the users it registers; NULL = the default
  expires_at  INTEGER,                      -- unix seconds
  disabled    INTEGER NOT NULL DEFAULT 0,
  created_by  INTEGER REFERENCES user(id) ON DELETE SET NULL,
  created_at  INTEGER NOT NULL
);

ALTER TABLE user ADD COLUMN email TEXT;              -- login by email or name
ALTER TABLE user ADD COLUMN book_quota INTEGER;      -- works; NULL = unlimited
ALTER TABLE user ADD COLUMN disabled INTEGER NOT NULL DEFAULT 0;
ALTER TABLE user ADD COLUMN last_seen_at INTEGER;    -- unix ms, written at most every 5 min per user
ALTER TABLE user ADD COLUMN invite_id INTEGER REFERENCES invite(id) ON DELETE SET NULL;
CREATE UNIQUE INDEX user_email ON user(email COLLATE NOCASE) WHERE email IS NOT NULL;

CREATE TABLE user_book (
  user_id  INTEGER NOT NULL REFERENCES user(id) ON DELETE CASCADE,
  book_id  INTEGER NOT NULL REFERENCES book(id) ON DELETE CASCADE,
  added_at INTEGER NOT NULL,                -- unix seconds
  PRIMARY KEY (user_id, book_id)
);
CREATE INDEX user_book_book ON user_book(book_id);

-- days a user was active (written with last_seen_at): the admin console's daily active users
CREATE TABLE user_activity (
  user_id INTEGER NOT NULL REFERENCES user(id) ON DELETE CASCADE,
  day     TEXT NOT NULL,                    -- YYYY-MM-DD, UTC
  PRIMARY KEY (user_id, day)
) WITHOUT ROWID;
CREATE INDEX user_activity_day ON user_activity(day);

-- who uploaded or downloaded a pending file (NULL = the inbox / a scan: admins only)
ALTER TABLE ingest_item ADD COLUMN user_id INTEGER REFERENCES user(id) ON DELETE SET NULL;

CREATE INDEX book_cover ON book(cover_id);
CREATE INDEX task_user ON task(user_id, kind);

-- existing users keep what they saw: every non-deleted book; non-admins get the built-in default quota
INSERT INTO user_book (user_id, book_id, added_at)
  SELECT u.id, b.id, b.added_at FROM user u CROSS JOIN book b WHERE b.deleted_at IS NULL;
UPDATE user SET book_quota = 200 WHERE role != 'admin';
