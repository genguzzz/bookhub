package sources

import (
	"context"
	"time"
)

// Warm fetches the first page of every section of the enabled recommendation indexes (Douban, WeChat Read,
// Open Library, Bangumi, AniList) into the sources' own caches, a few at a time. The first reader after a
// restart or a deploy then gets the lists at once instead of waiting seconds for the sites; after that the
// caches refresh themselves in the background as they expire (srcutil.Memo).
//
// It runs once per start, never on a timer: the lists are only kept fresh for people who actually open them.
func (r *Registry) Warm(ctx context.Context) {
	type job struct{ id, section string }
	var jobs []job
	for _, inf := range r.List(ctx) {
		if !inf.Enabled || !inf.Caps.Index || !inf.Caps.Explore {
			continue
		}
		secs, err := r.Sections(ctx, inf.ID)
		if err != nil {
			continue
		}
		for _, s := range secs {
			jobs = append(jobs, job{inf.ID, s.ID})
		}
	}
	if len(jobs) == 0 {
		return
	}
	sem := make(chan struct{}, 3) // gentle on the sites: a few at a time, not 25 at once
	done := make(chan struct{})
	for _, j := range jobs {
		sem <- struct{}{}
		go func(j job) {
			defer func() { <-sem; done <- struct{}{} }()
			c, cancel := context.WithTimeout(ctx, 30*time.Second)
			defer cancel()
			if _, err := r.Explore(c, j.id, j.section, 1); err != nil {
				log.Debug("warm failed", "source", j.id, "section", j.section, "err", err)
			}
		}(j)
	}
	for range jobs {
		<-done
	}
	log.Info("推荐榜单已预热", "sections", len(jobs))
}
