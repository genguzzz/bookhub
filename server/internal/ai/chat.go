package ai

// A turn runs detached from the HTTP request (10-minute cap, at most two at a time) as one agentd query: the
// conversation is the Agent SDK session (resumed by id every turn), so a stopped or failed turn keeps its context.
// Events are buffered per run and fanned out as SSE; /stream replays the running turn from its start; stop cancels
// the turn (agentd stops it when the request closes). Stream events map to the clients' events; tool inputs come
// from assistant messages, results from user messages, usage and cost from the result.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	agentd "github.com/genguzzz/agentd/clients/go"

	"bookhub/internal/auth"
	"bookhub/internal/model"
)

const (
	maxRuns     = 2
	turnTimeout = 10 * time.Minute
	toolPrefix  = "mcp__bookhub__"
)

// ---------- runs and their event buffers ----------

// Run is one turn's event log; any number of SSE clients follow it from the start.
type Run struct {
	ChatID int64
	userID int64
	cancel context.CancelFunc
	mu     sync.Mutex
	events []json.RawMessage
	done   bool
	wake   map[chan struct{}]struct{}
}

func (r *Run) emit(ev map[string]any) {
	b, _ := json.Marshal(ev)
	r.mu.Lock()
	r.events = append(r.events, b)
	r.notify()
	r.mu.Unlock()
}

func (r *Run) notify() {
	for ch := range r.wake {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

func (r *Run) finish() {
	r.mu.Lock()
	r.done = true
	r.notify()
	r.mu.Unlock()
}

// Serve writes the run's events as SSE (`data: <json>`, `: ping` every 15 s) until it ends or the client leaves.
// A nil run answers one `idle` event.
func Serve(w http.ResponseWriter, req *http.Request, r *Run) {
	h := w.Header()
	h.Set("Content-Type", "text/event-stream; charset=utf-8")
	h.Set("Cache-Control", "no-cache")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	flusher, _ := w.(http.Flusher)
	flush := func() {
		if flusher != nil {
			flusher.Flush()
		}
	}
	if r == nil {
		io.WriteString(w, "data: {\"type\":\"idle\"}\n\n")
		flush()
		return
	}
	ch := make(chan struct{}, 1)
	r.mu.Lock()
	if r.wake == nil {
		r.wake = map[chan struct{}]struct{}{}
	}
	r.wake[ch] = struct{}{}
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		delete(r.wake, ch)
		r.mu.Unlock()
	}()
	ping := time.NewTicker(15 * time.Second)
	defer ping.Stop()
	next := 0
	for {
		r.mu.Lock()
		batch := r.events[next:]
		next = len(r.events)
		done := r.done
		r.mu.Unlock()
		for _, ev := range batch {
			if _, err := fmt.Fprintf(w, "data: %s\n\n", ev); err != nil {
				return
			}
		}
		if len(batch) > 0 {
			flush()
		}
		if done {
			return
		}
		select {
		case <-ch:
		case <-ping.C:
			if _, err := io.WriteString(w, ": ping\n\n"); err != nil {
				return
			}
			flush()
		case <-req.Context().Done():
			return
		}
	}
}

// Running returns the chat's running turn, if any (for /stream).
func (s *Service) Running(userID, chatID int64) *Run {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r := s.runs[chatID]; r != nil && r.userID == userID {
		return r
	}
	return nil
}

// Stop ends a chat's running turn; false when none runs.
func (s *Service) Stop(userID, chatID int64) bool {
	if r := s.Running(userID, chatID); r != nil {
		r.cancel()
		return true
	}
	return false
}

// ---------- chats API ----------

func (s *Service) Chats(ctx context.Context, userID int64) ([]ChatSummary, error) {
	list, err := s.chats.list(ctx, userID)
	if err != nil {
		return nil, err
	}
	for i := range list {
		list[i].Running = s.Running(userID, list[i].ID) != nil
	}
	return list, nil
}

func (s *Service) Chat(ctx context.Context, userID, id int64) (*Chat, error) {
	r, err := s.chats.row(ctx, userID, id)
	if err != nil {
		return nil, err
	}
	msgs, err := s.chats.messages(ctx, id)
	if err != nil {
		return nil, err
	}
	c := &Chat{ID: r.id, Title: r.title, Running: s.Running(userID, id) != nil, Messages: msgs}
	c.Interrupted = !c.Running && len(msgs) > 0 && msgs[len(msgs)-1].Role == "user"
	return c, nil
}

func (s *Service) DeleteChat(ctx context.Context, userID, id int64) error {
	s.Stop(userID, id)
	return s.chats.delete(ctx, userID, id)
}

func (s *Service) Memories(ctx context.Context, userID int64) ([]*Memory, error) {
	return s.mem.List(ctx, userID)
}

// AddNote is the user's own entry from the Memory pane (kind profile unless given).
func (s *Service) AddNote(ctx context.Context, userID int64, text, kind string) (*Memory, error) {
	if kind == "" {
		kind = "profile"
	}
	m, _, err := s.mem.Save(ctx, userID, text, kind, nil, 0, "owner")
	return m, err
}

func (s *Service) Forget(ctx context.Context, userID, id int64) error {
	ok, err := s.mem.Forget(ctx, userID, id)
	if err == nil && !ok {
		err = model.Errorf(model.CodeNotFound, "没有这条记忆")
	}
	return err
}

// Ask is POST /api/ai/chat.
type Ask struct {
	ChatID    int64  `json:"chatId"`
	Message   string `json:"message"`
	Retry     bool   `json:"retry"`
	Model     string `json:"model"`
	Effort    string `json:"effort"`
	WebSearch *bool  `json:"webSearch"`
	Screen    string `json:"screen"`
	Voice     bool   `json:"voice"` // the message came from speech recognition
}

// Start begins a turn and returns its run at once; the answer streams to Serve.
func (s *Service) Start(ctx context.Context, p *auth.Principal, a Ask) (*Run, error) {
	if s.cfg.AgentdToken == "" {
		return nil, model.Errorf(model.CodeUnavailable, "服务端没有配置 AGENTD_TOKEN：AI 由 agentd 统一提供").WithAction(model.ActionSettings, "打开设置")
	}
	a.Effort = normEffort(a.Effort)
	if a.Effort != "" && !validEffort(a.Effort) {
		return nil, model.Errorf(model.CodeBadRequest, "effort 只能是 low / medium / high")
	}
	if len([]rune(a.Message)) > 4000 || len(a.Screen) > 300 || len(a.Model) > 80 {
		return nil, model.Errorf(model.CodeBadRequest, "问题太长")
	}
	question := strings.TrimSpace(a.Message)
	if !a.Retry && question == "" {
		return nil, model.Errorf(model.CodeBadRequest, "问题是空的")
	}
	uid := p.User.ID
	s.mu.Lock()
	if len(s.runs)+s.pending >= maxRuns {
		s.mu.Unlock()
		return nil, model.Errorf(model.CodeConflict, "已经有两个问题在回答，稍等")
	}
	if a.ChatID > 0 && s.runs[a.ChatID] != nil {
		s.mu.Unlock()
		return nil, model.Errorf(model.CodeConflict, "这个对话还在回答")
	}
	s.pending++ // hold the slot while the chat row is prepared
	s.mu.Unlock()
	unhold := func(register bool, chatID int64, r *Run) {
		s.mu.Lock()
		s.pending--
		if register {
			s.runs[chatID] = r
		}
		s.mu.Unlock()
	}

	chatID := a.ChatID
	var row *chatRow
	var err error
	if chatID > 0 {
		row, err = s.chats.row(ctx, uid, chatID)
	} else {
		title := []rune(question)
		if len(title) > 40 {
			title = title[:40]
		}
		if chatID, err = s.chats.create(ctx, uid, string(title)); err == nil {
			row, err = s.chats.row(ctx, uid, chatID)
		}
	}
	if err == nil && a.Retry {
		question, err = s.chats.dropTrailingAnswers(ctx, chatID)
	} else if err == nil {
		err = s.chats.addMessage(ctx, chatID, &Message{Role: "user", Content: question, Steps: []Step{}})
	}
	if err != nil {
		unhold(false, 0, nil)
		return nil, err
	}
	tctx, cancel := context.WithTimeout(context.Background(), turnTimeout)
	run := &Run{ChatID: chatID, userID: uid, cancel: cancel}
	unhold(true, chatID, run)
	release := func() {
		s.mu.Lock()
		delete(s.runs, chatID)
		s.mu.Unlock()
		cancel()
	}
	run.emit(map[string]any{"type": "chat", "chatId": chatID})
	if a.Voice { // for the model only: the chat shows what was said
		question = "[语音输入，可能有同音/近音错字] " + question
	}
	go func() {
		defer func() {
			if v := recover(); v != nil {
				log.Error("ai turn panicked", "chat", chatID, "panic", v)
				run.emit(map[string]any{"type": "error", "error": "内部错误"})
			}
			release()
			run.finish()
		}()
		s.turn(tctx, p, row, question, a, run)
	}()
	return run, nil
}

// ---------- one turn ----------

type sdkBlock struct {
	Type      string          `json:"type"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Input     json.RawMessage `json:"input"`
	ToolUseID string          `json:"tool_use_id"`
	Content   json.RawMessage `json:"content"`
	IsError   bool            `json:"is_error"`
}

type sdkMessage struct {
	Type      string  `json:"type"`
	Subtype   string  `json:"subtype"`
	SessionID string  `json:"session_id"`
	Model     string  `json:"model"` // init: the version agentd picked
	Parent    *string `json:"parent_tool_use_id"`
	Event     *struct {
		Type         string    `json:"type"`
		Index        int       `json:"index"`
		ContentBlock *sdkBlock `json:"content_block"`
		Delta        *struct {
			Type     string `json:"type"`
			Text     string `json:"text"`
			Thinking string `json:"thinking"`
		} `json:"delta"`
	} `json:"event"`
	Message *struct {
		Content json.RawMessage `json:"content"`
	} `json:"message"`
	IsError bool `json:"is_error"`
	Usage   *struct {
		Input      int `json:"input_tokens"`
		Output     int `json:"output_tokens"`
		CacheWrite int `json:"cache_creation_input_tokens"`
		CacheRead  int `json:"cache_read_input_tokens"`
		Server     *struct {
			WebSearch int `json:"web_search_requests"`
		} `json:"server_tool_use"`
	} `json:"usage"`
	TotalCost *float64 `json:"total_cost_usd"`
	Errors    []string `json:"errors"`
	Result    string   `json:"result"`
}

func resultText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	json.Unmarshal(raw, &blocks)
	var b strings.Builder
	for _, x := range blocks {
		if x.Type == "text" {
			b.WriteString(x.Text)
		}
	}
	return b.String()
}

func webLabel(name string, input json.RawMessage) string {
	var a struct {
		Query string `json:"query"`
		URL   string `json:"url"`
	}
	json.Unmarshal(input, &a)
	if name == "WebFetch" {
		host := a.URL
		if i := strings.Index(host, "://"); i >= 0 {
			host = host[i+3:]
		}
		host = strings.TrimPrefix(strings.SplitN(host, "/", 2)[0], "www.")
		if host == "" {
			return "读取网页"
		}
		return "读取网页 " + host
	}
	if a.Query == "" {
		return "联网搜索"
	}
	return "联网搜索「" + cut(a.Query, 24) + "」"
}

func (t *turnTools) stepLabel(name string, input json.RawMessage) string {
	if name == "WebSearch" || name == "WebFetch" {
		return webLabel(name, input)
	}
	// steps on an online result are named by its title, never by the ref the model uses
	var a struct {
		Ref string `json:"ref"`
	}
	if json.Unmarshal(input, &a) == nil && a.Ref != "" {
		if r, err := t.ref(a.Ref); err == nil {
			switch name {
			case "download":
				return "下载《" + cut(r.Title, 24) + "》"
			case "source_item":
				return "看《" + cut(r.Title, 24) + "》的版本"
			}
		}
	}
	return labelOf(name, input)
}

func (s *Service) turn(ctx context.Context, p *auth.Principal, c *chatRow, question string, a Ask, run *Run) {
	t0 := time.Now()
	id := c.id
	ev := run.emit
	var steps []*Step
	var text strings.Builder
	model, effort, web := s.defaults()
	if m := offered(a.Model); m != "" {
		model = m
	}
	if a.Effort != "" {
		effort = a.Effort
	}
	if a.WebSearch != nil {
		web = *a.WebSearch
	}
	tt := &turnTools{svc: s, p: p, chatID: id, state: c.state,
		saved: func(text string, replaces int64) {
			e := map[string]any{"type": "memory", "text": text}
			if replaces > 0 {
				e["replaces"] = replaces
			}
			ev(e)
		}}

	// cards the answer lists: from this chat's tool results, else looked up once; sent while the block streams
	var shownMu sync.Mutex
	shown := map[string]*Card{}
	var lookups sync.WaitGroup
	showCards := func() {
		if !strings.Contains(text.String(), "```cards") {
			return
		}
		for _, ref := range refsIn(text.String()) {
			shownMu.Lock()
			_, seen := shown[ref]
			if !seen {
				shown[ref] = nil
			}
			shownMu.Unlock()
			if seen {
				continue
			}
			c.state.mu.Lock()
			have, ok := c.state.Cards.Cards[ref]
			c.state.mu.Unlock()
			if ok {
				card := have
				shownMu.Lock()
				shown[ref] = &card
				shownMu.Unlock()
				ev(map[string]any{"type": "card", "ref": ref, "card": card})
				continue
			}
			lookups.Add(1)
			go func(ref string) {
				defer lookups.Done()
				lc, cancel := context.WithTimeout(context.Background(), 8*time.Second)
				defer cancel()
				card := tt.lookupCard(lc, ref)
				shownMu.Lock()
				shown[ref] = card
				shownMu.Unlock()
				ev(map[string]any{"type": "card", "ref": ref, "card": card})
			}(ref)
		}
	}
	var usage Usage
	var sdkCost *float64
	findTool := func(tid string) *Step {
		for _, st := range steps {
			if st.T == "tool" && st.ID == tid {
				return st
			}
		}
		return nil
	}
	token := s.MCP.Open(tt.mcpTools())
	defer s.MCP.Close(token)

	fail := func(err error) {
		msg := err.Error()
		stopped := errors.Is(ctx.Err(), context.Canceled)
		if stopped {
			msg = "已停止"
		} else if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			msg = "超过 10 分钟，已停止"
		}
		if !stopped {
			log.Warn("ai turn failed", "chat", id, "err", msg)
		}
		no := false
		for _, st := range steps {
			if st.T == "tool" && st.OK == nil {
				st.OK = &no
			}
		}
		s.finishTurn(c, run, text.String(), steps, shown, &shownMu, msg, model, usage, sdkCost, t0)
	}

	recalled, err := s.mem.Recall(ctx, p.User.ID, c.title+" "+question, 6)
	if err != nil {
		fail(err)
		return
	}
	profile, _ := s.mem.Profile(ctx, p.User.ID)
	tctx := turnContext(time.Now(), p.User.Name, p.User.Role == "admin", profile, recalled, s.chats.recent(ctx, p.User.ID, id, 6), a.Screen)
	prompt := "<turn_context>\n" + tctx + "\n</turn_context>\n\n" + question

	webTools := []string{}
	if web {
		webTools = []string{"WebSearch", "WebFetch"}
	}
	req := agentd.Request{
		Prompt: prompt, Label: "bookhub", Model: model,
		SystemPrompt: map[string]any{"type": "custom", "prompt": systemPrompt, "snapshot": false},
		Tools:        webTools,
		AllowedTools: append([]string{toolPrefix + "*"}, webTools...),
		MCPServers:   map[string]agentd.MCPServer{"bookhub": {Type: "http", URL: s.cfg.AIMCPBase + token}},
		MaxTurns:     30, IncludePartialMessages: true, Resume: c.sessionID,
	}
	req.Thinking = map[string]any{"type": "adaptive", "display": "summarized"}
	req.Effort = effort
	stream, err := s.agent.Query(ctx, req)
	if err != nil {
		var ae *agentd.Error
		if errors.As(err, &ae) && strings.HasPrefix(ae.Message, "agentd unreachable") && ctx.Err() == nil {
			err = fmt.Errorf("连不上 agentd（%s）", strings.TrimPrefix(ae.Message, "agentd unreachable: "))
		}
		fail(err)
		return
	}
	defer stream.Close()

	blockStep := map[int]*Step{}
	thinkStart := map[int]time.Time{}
	for {
		m, err := stream.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			fail(err)
			return
		}
		var sm sdkMessage
		if json.Unmarshal(m.Raw, &sm) != nil {
			continue
		}
		if sm.Type == "system" && sm.Model != "" {
			model = sm.Model
		}
		if sm.SessionID != "" && sm.SessionID != c.sessionID {
			c.sessionID = sm.SessionID
			s.chats.setSession(context.Background(), id, sm.SessionID)
		}
		if sm.Parent != nil && *sm.Parent != "" {
			continue
		}
		switch sm.Type {
		case "stream_event":
			e := sm.Event
			if e == nil {
				continue
			}
			switch e.Type {
			case "message_start":
				blockStep = map[int]*Step{}
				thinkStart = map[int]time.Time{}
			case "content_block_start":
				b := e.ContentBlock
				if b == nil {
					continue
				}
				switch b.Type {
				case "thinking":
					st := &Step{T: "think"}
					steps = append(steps, st)
					blockStep[e.Index] = st
					thinkStart[e.Index] = time.Now()
					ev(map[string]any{"type": "think_start"})
				case "text":
					// a text block right after another continues it (web search answers split at each citation)
					if n := len(steps); n > 0 && steps[n-1].T == "text" {
						blockStep[e.Index] = steps[n-1]
					} else {
						st := &Step{T: "text"}
						steps = append(steps, st)
						blockStep[e.Index] = st
						ev(map[string]any{"type": "text_start"})
					}
				case "tool_use", "server_tool_use":
					name := strings.TrimPrefix(b.Name, toolPrefix)
					st := &Step{T: "tool", ID: b.ID, Name: name, Label: tt.stepLabel(name, nil)}
					steps = append(steps, st)
					blockStep[e.Index] = st
					ev(map[string]any{"type": "tool", "id": b.ID, "name": name, "label": st.Label})
				}
			case "content_block_delta":
				st := blockStep[e.Index]
				if e.Delta == nil || st == nil {
					continue
				}
				if e.Delta.Type == "thinking_delta" && st.T == "think" {
					st.V += e.Delta.Thinking
					ev(map[string]any{"type": "think", "delta": e.Delta.Thinking})
				} else if e.Delta.Type == "text_delta" && st.T == "text" {
					st.V += e.Delta.Text
					text.WriteString(e.Delta.Text)
					ev(map[string]any{"type": "text", "delta": e.Delta.Text})
					if strings.ContainsAny(e.Delta.Text, "\n`") {
						showCards()
					}
				}
			case "content_block_stop":
				if st := blockStep[e.Index]; st != nil && st.T == "think" {
					st.MS = time.Since(thinkStart[e.Index]).Milliseconds()
					ev(map[string]any{"type": "think_end", "ms": st.MS})
				}
			}
		case "assistant":
			if sm.Message == nil {
				continue
			}
			var blocks []sdkBlock
			json.Unmarshal(sm.Message.Content, &blocks)
			for _, b := range blocks {
				if b.Type != "tool_use" {
					continue
				}
				name := strings.TrimPrefix(b.Name, toolPrefix)
				label := tt.stepLabel(name, b.Input)
				st := findTool(b.ID)
				if st == nil {
					st = &Step{T: "tool", ID: b.ID, Name: name}
					steps = append(steps, st)
				}
				st.Label, st.Input = label, string(b.Input)
				ev(map[string]any{"type": "tool_input", "id": b.ID, "input": st.Input, "label": label})
			}
		case "user":
			if sm.Message == nil {
				continue
			}
			var blocks []sdkBlock
			if json.Unmarshal(sm.Message.Content, &blocks) != nil {
				continue
			}
			for _, b := range blocks {
				if b.Type != "tool_result" {
					continue
				}
				ok := !b.IsError
				out := resultText(b.Content)
				if r := []rune(out); len(r) > 3000 {
					out = string(r[:3000]) + "…"
				}
				if st := findTool(b.ToolUseID); st != nil {
					st.OK, st.Output = &ok, out
				}
				ev(map[string]any{"type": "tool_done", "id": b.ToolUseID, "ok": ok, "output": out})
			}
		case "result":
			if u := sm.Usage; u != nil {
				usage = Usage{Input: u.Input, Output: u.Output, CacheWrite: u.CacheWrite, CacheRead: u.CacheRead}
				if u.Server != nil {
					usage.Searches = u.Server.WebSearch
				}
			}
			sdkCost = sm.TotalCost
			if sm.Subtype != "success" || sm.IsError {
				detail := strings.Join(sm.Errors, "; ")
				if detail == "" {
					detail = sm.Result
				}
				switch {
				case sm.Subtype == "error_max_turns":
					detail = "步骤太多，没做完"
				case detail == "":
					detail = "模型调用失败（" + sm.Subtype + "）"
				}
				fail(errors.New(detail))
				return
			}
		}
	}
	if ctx.Err() != nil {
		fail(ctx.Err())
		return
	}
	yes := true
	for _, st := range steps {
		if st.T == "tool" && st.OK == nil {
			st.OK = &yes
		}
	}
	showCards()
	waited := make(chan struct{})
	go func() { lookups.Wait(); close(waited) }()
	select {
	case <-waited:
	case <-time.After(8 * time.Second):
	}
	s.finishTurn(c, run, text.String(), steps, shown, &shownMu, "", model, usage, sdkCost, t0)
}

// finishTurn stores the answer (or the error with what was said so far) and sends done / error.
func (s *Service) finishTurn(c *chatRow, run *Run, text string, steps []*Step, shown map[string]*Card, mu *sync.Mutex, errMsg, model string, u Usage, sdkCost *float64, t0 time.Time) {
	ctx := context.Background()
	m := &Message{Role: "assistant", Content: text, Error: errMsg, Model: model, LatencyMS: time.Since(t0).Milliseconds(), Steps: []Step{}}
	for _, st := range steps {
		if st.T != "text" || st.V != "" {
			m.Steps = append(m.Steps, *st)
		}
	}
	mu.Lock()
	if len(shown) > 0 {
		m.Cards = map[string]*Card{}
		for k, v := range shown {
			m.Cards[k] = v
		}
	}
	mu.Unlock()
	if u != (Usage{}) {
		m.Usage = &u
	}
	if sdkCost != nil {
		v := float64(int64(*sdkCost*10000+0.5)) / 10000
		m.CostUSD = &v
	} else if c, ok := costOf(model, u); ok && u != (Usage{}) {
		v := float64(int64(c*10000+0.5)) / 10000
		m.CostUSD = &v
	}
	s.chats.addMessage(ctx, c.id, m)
	s.chats.saveState(ctx, c.id, c.state)
	if errMsg != "" {
		run.emit(map[string]any{"type": "error", "error": errMsg})
		return
	}
	cost := 0.0
	if m.CostUSD != nil {
		cost = *m.CostUSD
	}
	run.emit(map[string]any{"type": "done", "text": text, "latencyMs": m.LatencyMS, "usage": u, "cost": cost})
	log.Info("ai turn done", "chat", c.id, "ms", m.LatencyMS, "steps", len(m.Steps), "model", model, "in", u.Input, "out", u.Output, "cacheRead", u.CacheRead, "cost", cost)
}
