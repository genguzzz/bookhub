package library

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"

	"bookhub/internal/config"
	"bookhub/internal/openlist"
)

// MigrateToOpenList moves every file of a local library to an OpenList folder and switches the
// library to storage "openlist" (CLI `bookhub migrate-library`). Book ids, progress and edits are
// kept: only book_file.path and the library's root and storage change. Order: upload every file
// (a file already there with the same size is not uploaded again, so a rerun resumes), verify each
// size, switch the DB in one transaction, then delete the local files. Any failure before the
// switch leaves the library as it was. Run it with the server stopped (its watcher would see the
// local files disappear).
func MigrateToOpenList(ctx context.Context, cfg *config.Config, db *sql.DB, libraryID int64, toRoot string, logf func(string, ...any)) error {
	ol := openlist.New(openlist.Options{URL: cfg.OpenListURL, PublicURL: cfg.OpenListPublicURL, Token: cfg.OpenListToken,
		TokenFile: cfg.OpenListTokenFile, Proxy: cfg.ProxyFunc("openlist")})
	if ol == nil {
		return fmt.Errorf("OPENLIST_URL is not set")
	}
	toRoot = path.Clean(strings.TrimSpace(toRoot))
	if !path.IsAbs(toRoot) || toRoot == "/" {
		return fmt.Errorf("--to-openlist needs an absolute folder, e.g. /115/书库/书籍")
	}
	var name, root, storage string
	if err := db.QueryRowContext(ctx, `SELECT name, root_path, storage FROM library WHERE id = ?`, libraryID).Scan(&name, &root, &storage); err != nil {
		return fmt.Errorf("library %d: %w", libraryID, err)
	}
	if storage != StorageLocal {
		return fmt.Errorf("library %d (%s) is already in %s storage", libraryID, name, storage)
	}
	var clash int
	db.QueryRowContext(ctx, `SELECT COUNT(*) FROM library WHERE id != ? AND (root_path = ? OR substr(root_path, 1, length(?)) = ? OR substr(?, 1, length(root_path) + 1) = root_path || '/')`,
		libraryID, toRoot, toRoot+"/", toRoot+"/", toRoot).Scan(&clash)
	if clash > 0 {
		return fmt.Errorf("%s overlaps another library", toRoot)
	}

	type file struct {
		id               int64
		path, dest, kind string
		size             int64
	}
	rows, err := db.QueryContext(ctx, `SELECT id, path, format, size FROM book_file WHERE library_id = ? AND status != 'missing' ORDER BY id`, libraryID)
	if err != nil {
		return err
	}
	var files []file
	for rows.Next() {
		var f file
		if err := rows.Scan(&f.id, &f.path, &f.kind, &f.size); err != nil {
			rows.Close()
			return err
		}
		if f.kind == "folder" {
			rows.Close()
			return fmt.Errorf("%s is an image folder; remote libraries need CBZ (pack it first)", f.path)
		}
		rel, err := filepath.Rel(root, f.path)
		if err != nil || strings.HasPrefix(rel, "..") {
			rows.Close()
			return fmt.Errorf("%s is outside the library root %s", f.path, root)
		}
		f.dest = path.Join(toRoot, filepath.ToSlash(rel))
		files = append(files, f)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	logf("library %d (%s): %d files, %s -> openlist:%s", libraryID, name, len(files), root, toRoot)
	if err := ol.Mkdir(ctx, toRoot); err != nil {
		return err
	}

	made := map[string]bool{toRoot: true}
	mtimes := map[int64]int64{}
	for i, f := range files {
		st, err := os.Stat(f.path)
		if err != nil {
			return fmt.Errorf("%s: %w", f.path, err)
		}
		if e, err := ol.Get(ctx, f.dest); err == nil && e.Size == st.Size() {
			logf("[%d/%d] already there: %s", i+1, len(files), f.dest)
			mtimes[f.id] = e.Modified.Unix()
			continue
		}
		dir := path.Dir(f.dest)
		if !made[dir] {
			if err := ol.Mkdir(ctx, dir); err != nil {
				return err
			}
			made[dir] = true
		}
		if err := ol.Put(ctx, f.path, f.dest); err != nil {
			return err
		}
		e, err := ol.Get(ctx, f.dest)
		if err != nil {
			return fmt.Errorf("verify %s: %w", f.dest, err)
		}
		if e.Size != st.Size() {
			return fmt.Errorf("verify %s: size %d, local %d", f.dest, e.Size, st.Size())
		}
		mtimes[f.id] = e.Modified.Unix()
		logf("[%d/%d] uploaded %d bytes: %s", i+1, len(files), e.Size, f.dest)
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, f := range files {
		if _, err := tx.ExecContext(ctx, `UPDATE book_file SET path = ?, mtime = ? WHERE id = ?`, f.dest, mtimes[f.id], f.id); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE library SET root_path = ?, storage = ?, watch = 0 WHERE id = ?`, toRoot, StorageOpenList, libraryID); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	logf("library %d switched to openlist:%s", libraryID, toRoot)

	removed := 0
	for _, f := range files {
		if err := os.Remove(f.path); err != nil {
			logf("could not remove local %s: %v", f.path, err)
			continue
		}
		removed++
	}
	removeEmptyDirs(root)
	logf("removed %d local files", removed)
	return nil
}

// removeEmptyDirs removes empty folders below root (deepest first); root itself stays.
func removeEmptyDirs(root string) {
	var dirs []string
	filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err == nil && d.IsDir() && p != root {
			dirs = append(dirs, p)
		}
		return nil
	})
	for i := len(dirs) - 1; i >= 0; i-- {
		os.Remove(dirs[i]) // fails (and stays) when not empty
	}
}
