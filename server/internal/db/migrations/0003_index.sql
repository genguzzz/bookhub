-- Book index (docs/DESIGN.md §8 "Index"): author profiles from Wikipedia / Wikidata, a book's rating from its
-- metadata provider, and genres (the fixed list in internal/metadata/genres.go) derived from the book's tags.
ALTER TABLE person ADD COLUMN description TEXT;   -- one line, e.g. "Chinese science fiction writer"
ALTER TABLE person ADD COLUMN bio TEXT;
ALTER TABLE person ADD COLUMN born TEXT;          -- YYYY[-MM[-DD]]
ALTER TABLE person ADD COLUMN died TEXT;
ALTER TABLE person ADD COLUMN wikidata TEXT;      -- Q-id
ALTER TABLE person ADD COLUMN photo TEXT;         -- file name under data/covers/people
ALTER TABLE person ADD COLUMN works TEXT;         -- JSON [{title, year}] from Wikidata
ALTER TABLE person ADD COLUMN info_at INTEGER;    -- last lookup (unix), set also when nothing was found
ALTER TABLE book ADD COLUMN rating REAL;          -- 0..10
ALTER TABLE book ADD COLUMN rating_source TEXT;   -- provider id
ALTER TABLE book ADD COLUMN enriched_at INTEGER;  -- last automatic metadata match (unix), set also without a match
CREATE TABLE book_genre (
  book_id INTEGER NOT NULL REFERENCES book(id) ON DELETE CASCADE,
  genre   TEXT NOT NULL,
  PRIMARY KEY (book_id, genre)
);
CREATE INDEX book_genre_genre ON book_genre(genre);
