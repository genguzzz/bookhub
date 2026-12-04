-- Where a library's book files live: 'local' (a folder on the server host) or 'openlist' (a folder in
-- OpenList; root_path and book_file.path are OpenList paths). docs/DESIGN.md §5 "Storage".
ALTER TABLE library ADD COLUMN storage TEXT NOT NULL DEFAULT 'local' CHECK (storage IN ('local','openlist'));
