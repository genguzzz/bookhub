package library

// Watcher: one fsnotify watcher per library with watch=1, registered recursively (new directories
// are added as they appear). Events are debounced per folder: a folder is rescanned once nothing in
// it has changed for 5 s (copies in progress keep producing events, so a half-copied file is not
// analysed). No polling replacement when watching fails: the library shows state watch_error + the
// "Rescan" action.

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"
)

const debounce = 5 * time.Second

type watcher struct {
	fw     *fsnotify.Watcher
	root   string
	onDir  func(dir string) // called after the debounce, with the folder to rescan
	mu     sync.Mutex
	timers map[string]*time.Timer
	err    string
	done   chan struct{}
}

func newWatcher(root string, recursive bool, onDir func(string)) (*watcher, error) {
	fw, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, err
	}
	w := &watcher{fw: fw, root: root, onDir: onDir, timers: map[string]*time.Timer{}, done: make(chan struct{})}
	if recursive {
		err = w.addTree(root)
	} else {
		err = fw.Add(root)
	}
	if err != nil {
		fw.Close()
		return nil, err
	}
	go w.loop(recursive)
	return w, nil
}

func (w *watcher) addTree(root string) error {
	return filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if p == root {
				return err
			}
			return nil
		}
		if !d.IsDir() {
			return nil
		}
		if p != root && isHidden(d.Name()) {
			return filepath.SkipDir
		}
		return w.fw.Add(p)
	})
}

func (w *watcher) loop(recursive bool) {
	for {
		select {
		case ev, ok := <-w.fw.Events:
			if !ok {
				return
			}
			if isHidden(filepath.Base(ev.Name)) || strings.HasSuffix(ev.Name, ".part") || strings.HasSuffix(ev.Name, ".tmp") {
				continue
			}
			dir := filepath.Dir(ev.Name)
			if ev.Has(fsnotify.Create) && recursive {
				if st, err := os.Stat(ev.Name); err == nil && st.IsDir() {
					if err := w.addTree(ev.Name); err != nil {
						w.setErr("未能监听新文件夹：" + err.Error())
					}
					dir = ev.Name
				}
			}
			w.touch(dir)
		case err, ok := <-w.fw.Errors:
			if !ok {
				return
			}
			w.setErr("文件夹监听出错：" + err.Error())
		case <-w.done:
			return
		}
	}
}

func (w *watcher) touch(dir string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if t, ok := w.timers[dir]; ok {
		t.Reset(debounce)
		return
	}
	w.timers[dir] = time.AfterFunc(debounce, func() {
		w.mu.Lock()
		delete(w.timers, dir)
		w.mu.Unlock()
		w.onDir(dir)
	})
}

func (w *watcher) setErr(msg string) {
	w.mu.Lock()
	w.err = msg
	w.mu.Unlock()
	log.Warn("watch error", "root", w.root, "err", msg)
}

func (w *watcher) errMsg() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.err
}

func (w *watcher) close() {
	select {
	case <-w.done:
		return
	default:
	}
	close(w.done)
	w.fw.Close()
	w.mu.Lock()
	for _, t := range w.timers {
		t.Stop()
	}
	w.mu.Unlock()
}

func (m *Manager) startWatch(l *libRow) {
	m.stopWatch(l.ID)
	id := l.ID
	w, err := newWatcher(l.RootPath, true, func(dir string) {
		if err := m.ScanFolder(m.ctx, id, dir); err != nil {
			log.Error("folder rescan failed", "library", id, "dir", dir, "err", err)
		}
	})
	if err != nil {
		msg := "未能监听文件夹：" + err.Error()
		if strings.Contains(err.Error(), "no space left") || strings.Contains(err.Error(), "too many") {
			msg = "未能监听文件夹：inotify 数量不足（fs.inotify.max_user_watches）"
		}
		log.Warn("watch failed", "library", l.Name, "root", l.RootPath, "err", err)
		m.setState(id, "watch_error", msg)
		return
	}
	m.mu.Lock()
	m.watchers[id] = w
	m.mu.Unlock()
	if m.getState(id).State == "watch_error" {
		m.setState(id, "idle", "")
	}
}

func (m *Manager) stopWatch(id int64) {
	m.mu.Lock()
	w := m.watchers[id]
	delete(m.watchers, id)
	m.mu.Unlock()
	if w != nil {
		w.close()
	}
}
