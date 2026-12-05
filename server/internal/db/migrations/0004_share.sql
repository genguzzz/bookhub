-- Share links (docs/API.md "Share links", docs/DESIGN.md §15 "Share links"): a book or a collection opened without an
-- account at /s/{token}. Password (bcrypt) and expiry are optional; views are counted.
CREATE TABLE share (
  id             INTEGER PRIMARY KEY,
  token          TEXT NOT NULL UNIQUE,
  kind           TEXT NOT NULL CHECK (kind IN ('book','collection')),
  target_id      INTEGER NOT NULL,
  user_id        INTEGER NOT NULL REFERENCES user(id) ON DELETE CASCADE,
  allow_download INTEGER NOT NULL DEFAULT 1,
  password_hash  TEXT,
  expires_at     INTEGER,
  views          INTEGER NOT NULL DEFAULT 0,
  last_viewed_at INTEGER,
  created_at     INTEGER NOT NULL
);
CREATE INDEX share_target ON share(kind, target_id);
CREATE INDEX share_user ON share(user_id);
