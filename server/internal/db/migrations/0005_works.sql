-- Works structure (docs/DESIGN.md §3 "Works, volumes and chapters"): a series is the work; its books are whole
-- books, volumes (tankobon) or chapters, and a chapter may belong to a volume. Series relate to each other
-- (sequel / prequel / side story / adaptation …). Shares can open a whole series.

ALTER TABLE book ADD COLUMN unit TEXT NOT NULL DEFAULT 'book' CHECK (unit IN ('book','volume','chapter'));
ALTER TABLE book ADD COLUMN volume REAL;  -- the volume a chapter belongs to (ComicInfo Volume); a volume's own number is series_index
CREATE INDEX book_series_volume ON book(series_id, volume, series_index);

-- Existing comic books in a series: chapters (the comic download path always made one CBZ per chapter).
UPDATE book SET unit = 'chapter' WHERE kind = 'comic' AND series_id IS NOT NULL;

-- Stored in both directions (sequel ↔ prequel, the rest symmetric) so a series lists its relations with one query.
CREATE TABLE series_relation (
  series_id  INTEGER NOT NULL REFERENCES series(id) ON DELETE CASCADE,
  related_id INTEGER NOT NULL REFERENCES series(id) ON DELETE CASCADE,
  kind       TEXT NOT NULL CHECK (kind IN ('sequel','prequel','spin_off','side_story','adaptation','other')),
  PRIMARY KEY (series_id, related_id)
);

-- share.kind gains 'series' (SQLite cannot alter a CHECK: rebuild the table).
CREATE TABLE share_new (
  id             INTEGER PRIMARY KEY,
  token          TEXT NOT NULL UNIQUE,
  kind           TEXT NOT NULL CHECK (kind IN ('book','collection','series')),
  target_id      INTEGER NOT NULL,
  user_id        INTEGER NOT NULL REFERENCES user(id) ON DELETE CASCADE,
  allow_download INTEGER NOT NULL DEFAULT 1,
  password_hash  TEXT,
  expires_at     INTEGER,
  views          INTEGER NOT NULL DEFAULT 0,
  last_viewed_at INTEGER,
  created_at     INTEGER NOT NULL
);
INSERT INTO share_new SELECT id, token, kind, target_id, user_id, allow_download, password_hash, expires_at, views, last_viewed_at, created_at FROM share;
DROP TABLE share;
ALTER TABLE share_new RENAME TO share;
CREATE INDEX share_target ON share(kind, target_id);
CREATE INDEX share_user ON share(user_id);
