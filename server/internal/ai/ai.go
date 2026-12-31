// Package ai is bookhub's assistant (docs/AI.md): chats per user, run as turns in agentd — the host's shared Claude
// Agent SDK runtime — with our tools served to agentd's CLI by a per-turn MCP endpoint (/internal/mcp/<token>).
// The model, the credential and the residential proxy are agentd's; chats, memory, prompt and tools are ours.
package ai

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	agentd "github.com/genguzzz/agentd/clients/go"
	"github.com/genguzzz/agentd/clients/go/mcp"

	"bookhub/internal/config"
	"bookhub/internal/logx"
)

var log = logx.Logger("ai")

// Service holds the chats, memory and running turns.
type Service struct {
	cfg   *config.Config
	agent *agentd.Client
	// API is this server's router: tools call its /api routes in-process as the asking user (set by api.Server).
	API http.Handler
	// MCP answers agentd's CLI at /internal/mcp/<turn token> (mounted by api.Server; loopback only).
	MCP   *mcp.Server
	mem   memStore
	chats chatStore

	mu      sync.Mutex
	runs    map[int64]*Run // by chat id
	pending int            // turns being set up (count against maxRuns)
}

func New(cfg *config.Config, db *sql.DB) *Service {
	return &Service{
		cfg:   cfg,
		agent: &agentd.Client{URL: cfg.AgentdURL, Token: cfg.AgentdToken, HTTP: agentdHTTP()},
		MCP:   &mcp.Server{Name: "bookhub", Prefix: "/internal/mcp/"},
		mem:   memStore{db},
		chats: chatStore{db},
		runs:  map[int64]*Run{},
	}
}

// ---------- models, effort, prices ----------

type Choice struct {
	Value string `json:"value"`
	Label string `json:"label"`
	Hint  string `json:"hint"`
}

// Models are named by line: agentd runs the newest version of it (its GET /v1/models), so nothing here changes with a
// release.
const DefaultModel = "sonnet"

var Models = []Choice{
	{"sonnet", "Sonnet", "快，日常够用"},
	{"opus", "Opus", "最强，慢一些、更费 token"},
}

// Efforts: adaptive thinking's effort. The current models always think, so there is no "off" in the menu.
var Efforts = []Choice{
	{"low", "低", "想得少，最快最省，适合简单问答"},
	{"medium", "中", "平衡，大多数找书和推荐"},
	{"high", "高", "想得最久，复杂的推荐和整理"},
}

// normEffort maps "off", still sent by clients that saved it, to the lowest level.
func normEffort(e string) string {
	if e == "off" {
		return "low"
	}
	return e
}

// offered maps a client's pick to the menu: a line, or a full model id saved from an older menu ("claude-opus-5-5"
// → "opus"); "" when it is neither.
func offered(m string) string {
	for _, x := range Models {
		if m == x.Value || strings.HasPrefix(m, "claude-"+x.Value+"-") {
			return x.Value
		}
	}
	return ""
}

// menu is the model list with the versions agentd runs now ("Sonnet 5.6"); plain names when it can't say.
func (s *Service) menu(ctx context.Context) []Choice {
	out := slices.Clone(Models)
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(cmp.Or(s.agent.URL, "http://127.0.0.1:8795"), "/")+"/v1/models", nil)
	if err != nil {
		return out
	}
	req.Header.Set("Authorization", "Bearer "+s.agent.Token)
	res, err := agentdHTTP().Do(req)
	if err != nil {
		return out
	}
	defer res.Body.Close()
	var v struct {
		Models []struct{ Line, Name string }
	}
	if res.StatusCode != http.StatusOK || json.NewDecoder(res.Body).Decode(&v) != nil {
		return out
	}
	for i := range out {
		for _, m := range v.Models {
			if m.Line == out[i].Value && m.Name != "" {
				out[i].Label = m.Name
			}
		}
	}
	return out
}

func validEffort(e string) bool {
	for _, x := range Efforts {
		if x.Value == e {
			return true
		}
	}
	return false
}

func (s *Service) defaults() (model, effort string, web bool) {
	model, effort = s.cfg.AIModel, normEffort(s.cfg.AIEffort)
	if model == "" {
		model = DefaultModel
	}
	if !validEffort(effort) {
		effort = "medium"
	}
	return model, effort, s.cfg.AIWebSearch
}

// Options is the chat's model menu (GET /api/ai/options); the first effort, "Default" (""), sends nothing.
type Options struct {
	Models    []Choice `json:"models"`
	Efforts   []Choice `json:"efforts"`
	WebSearch struct {
		Default bool   `json:"default"`
		Hint    string `json:"hint"`
	} `json:"webSearch"`
	Defaults struct {
		Model  string `json:"model"`
		Effort string `json:"effort"`
	} `json:"defaults"`
}

func (s *Service) Options(ctx context.Context) Options {
	model, effort, web := s.defaults()
	var o Options
	o.Models = s.menu(ctx)
	now := effort
	for _, e := range Efforts {
		if e.Value == effort {
			now = e.Label
		}
	}
	o.Efforts = append([]Choice{{"", "默认", "不指定，用服务器的设置（现在是" + now + "）"}}, Efforts...)
	o.WebSearch.Default = web
	o.WebSearch.Hint = "查书的背景、新书和书评时搜网页；关掉更省"
	o.Defaults.Model = cmp.Or(offered(model), model)
	return o
}

// Usage is one turn's tokens (API: AiUsage).
type Usage struct {
	Input      int `json:"input"`
	Output     int `json:"output"`
	CacheWrite int `json:"cacheWrite"`
	CacheRead  int `json:"cacheRead"`
	Searches   int `json:"searches"`
}

// USD per million tokens (Anthropic's price list, 2026-12; cacheWrite = 5-minute writes); web search $0.01 each.
// Only used when agentd's result carries no total_cost_usd.
var prices = map[string][4]float64{
	"sonnet": {2, 10, 2.5, 0.1},
	"opus":   {4, 20, 5, 0.2},
}

func costOf(model string, u Usage) (float64, bool) {
	p, ok := prices[offered(model)]
	if !ok {
		return 0, false
	}
	return (float64(u.Input)*p[0]+float64(u.Output)*p[1]+float64(u.CacheWrite)*p[2]+float64(u.CacheRead)*p[3])/1e6 + float64(u.Searches)*0.01, true
}

// Status is GET /api/ai/status: what agentd reports, never the credential itself.
type Status struct {
	Configured bool   `json:"configured"` // AGENTD_TOKEN set
	Reachable  bool   `json:"reachable"`
	Credential string `json:"credential"` // "Subscription …abcd" / "API key …abcd" / "" (labels shown in Chinese)
	Queue      *struct {
		Running int `json:"running"`
		Waiting int `json:"waiting"`
		Max     int `json:"max"`
	} `json:"queue"`
	Model     string `json:"model"`
	Effort    string `json:"effort"`
	WebSearch bool   `json:"webSearch"`
	Running   int    `json:"running"` // this server's turns now
	Message   string `json:"message,omitempty"`
}

func (s *Service) Status(ctx context.Context) Status {
	model, effort, web := s.defaults()
	st := Status{Configured: s.cfg.AgentdToken != "", Model: model, Effort: effort, WebSearch: web}
	s.mu.Lock()
	st.Running = len(s.runs)
	s.mu.Unlock()
	if !st.Configured {
		st.Message = "服务端没有配置 AGENTD_TOKEN：AI 由 agentd 统一提供"
		return st
	}
	h, err := s.agent.Health(ctx)
	if err != nil {
		log.Warn("agentd health failed", "err", err)
		st.Message = "连不上 agentd：" + err.Error()
		return st
	}
	st.Reachable = h.OK
	st.Credential = h.CredentialLabel()
	st.Queue = &struct {
		Running int `json:"running"`
		Waiting int `json:"waiting"`
		Max     int `json:"max"`
	}{h.Queue.Running, h.Queue.Waiting, h.Queue.Max}
	if !h.Credential.Set {
		st.Message = "agentd 还没有凭据"
	} else if h.Credential.Error != "" {
		st.Message = h.Credential.Error
	}
	return st
}
