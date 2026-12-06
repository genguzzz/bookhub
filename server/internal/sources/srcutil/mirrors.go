package srcutil

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"bookhub/internal/model"
)

// Mirrors is an ordered list of base URLs for one site. Requests start at the current mirror (the "mirror"
// setting, default the first); Mirrors itself never switches, though a source may fall back per call (zlib
// does on a 429). The "check" action probes every mirror, shows each result in the status, and selects the
// first working one when the current mirror fails. The user can also pick a mirror in the settings.
type Mirrors struct {
	list     []string
	settings *Settings

	mu      sync.Mutex
	results map[string]string // base → "OK 0.8 s" / "Failed: …" (in Chinese)
	checked time.Time
}

func NewMirrors(fromConfig, builtin []string, settings *Settings) *Mirrors {
	list := fromConfig
	if len(list) == 0 {
		list = builtin
	}
	clean := make([]string, 0, len(list))
	for _, m := range list {
		m = strings.TrimRight(strings.TrimSpace(m), "/")
		if m != "" && !strings.Contains(m, "://") {
			m = "https://" + m
		}
		if m != "" {
			clean = append(clean, m)
		}
	}
	return &Mirrors{list: clean, settings: settings, results: map[string]string{}}
}

// Current returns the mirror in use.
func (m *Mirrors) Current() string {
	if v := m.settings.Get("mirror"); v != "" {
		for _, x := range m.list {
			if x == v {
				return v
			}
		}
	}
	if len(m.list) == 0 {
		return ""
	}
	return m.list[0]
}

func (m *Mirrors) List() []string { return append([]string(nil), m.list...) }

// Setting is the select shown in the source settings form.
func (m *Mirrors) Setting() model.SourceSetting {
	opts := make([]model.Option, 0, len(m.list))
	for _, x := range m.list {
		opts = append(opts, model.Option{Value: x, Label: strings.TrimPrefix(x, "https://")})
	}
	cur := m.Current()
	return model.SourceSetting{Key: "mirror", Label: "镜像", Type: "select", Value: &cur, Options: opts,
		Help: "请求只发往当前镜像；“检测连接”会逐个测试并在当前镜像不可用时换到第一个可用的镜像"}
}

// Check probes every mirror with probe (in order), stores the results, and switches to the first
// working mirror if the current one failed. It returns an error only when no mirror works.
func (m *Mirrors) Check(ctx context.Context, probe func(ctx context.Context, base string) error) error {
	results := map[string]string{}
	firstOK := ""
	var curErr error
	cur := m.Current()
	for _, base := range m.list {
		start := time.Now()
		pctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		err := probe(pctx, base)
		cancel()
		if err != nil {
			results[base] = "失败：" + shortErr(err)
			if base == cur {
				curErr = err
			}
			continue
		}
		results[base] = fmt.Sprintf("正常 %.1f s", time.Since(start).Seconds())
		if firstOK == "" {
			firstOK = base
		}
	}
	m.mu.Lock()
	m.results = results
	m.checked = time.Now()
	m.mu.Unlock()
	if firstOK == "" {
		return fmt.Errorf("no mirror reachable: %v", curErr)
	}
	if curErr != nil {
		v := firstOK
		return m.settings.Apply(ctx, map[string]*string{"mirror": &v})
	}
	return nil
}

// Details returns "Current mirror" plus the last check results as status rows.
func (m *Mirrors) Details() []model.LabelValue {
	out := []model.LabelValue{{Label: "当前镜像", Value: strings.TrimPrefix(m.Current(), "https://")}}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.checked.IsZero() {
		return out
	}
	for _, base := range m.list {
		if r, ok := m.results[base]; ok {
			out = append(out, model.LabelValue{Label: strings.TrimPrefix(base, "https://"), Value: r})
		}
	}
	return out
}

func (m *Mirrors) CheckedAt() *time.Time {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.checked.IsZero() {
		return nil
	}
	t := m.checked.UTC()
	return &t
}

func shortErr(err error) string {
	s := err.Error()
	if len(s) > 80 {
		s = s[:80] + "…"
	}
	return s
}

// Settings returns the source settings the mirror choice is stored in.
func (m *Mirrors) Settings() *Settings { return m.settings }
