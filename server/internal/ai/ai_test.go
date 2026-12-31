package ai

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"bookhub/internal/auth"
	"bookhub/internal/config"
	"bookhub/internal/db"
	"bookhub/internal/model"
)

// fakeAPI stands in for the server's router (chi, which also serves the MCP endpoint, as api.Server.Router does):
// the routes the tools under test call, answering as the user in the context.
func fakeAPI(t *testing.T, s *Service) http.Handler {
	mux := chi.NewRouter()
	mux.Handle("/internal/mcp/*", s.MCP)
	mux.Get("/api/search", func(w http.ResponseWriter, r *http.Request) {
		if auth.FromContext(r.Context()) == nil {
			w.WriteHeader(401)
			return
		}
		if r.URL.Query().Get("q") != "三体" {
			t.Errorf("search q = %q", r.URL.Query().Get("q"))
		}
		io.WriteString(w, `{"books":[{"id":1,"kind":"ebook","title":"三体","authors":[{"id":7,"name":"刘慈欣","role":"author"}],"series":null,"unit":"book",
			"cover":{"url":"/api/covers/3?v=abcd1234","width":400,"height":600,"color":null},"progress":{"percentage":0.42,"finished":false,"updatedAt":"2026-12-01T08:00:00Z"},"addedAt":"2026-11-01T08:00:00Z"}],
			"series":[],"persons":[{"id":7,"name":"刘慈欣","bookCount":3}]}`)
	})
	mux.Get("/api/books/{id}", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"id":%s,"kind":"ebook","title":"球状闪电","authors":[{"id":7,"name":"刘慈欣"}],"cover":null}`, chi.URLParam(r, "id"))
	})
	return mux
}

type fakeAgentd struct {
	mu       sync.Mutex
	requests []map[string]any
	toolOut  string
	block    bool // stream an init, then wait until the request is closed (stop test)
}

func (f *fakeAgentd) serve(t *testing.T) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tenant-token" {
			w.WriteHeader(401)
			return
		}
		if r.URL.Path == "/v1/health" {
			io.WriteString(w, `{"ok":true,"credential":{"set":true,"kind":"oauth","length":100,"last4":"abcd"},"proxy":"http://127.0.0.1:1","queue":{"running":0,"waiting":0,"max":3}}`)
			return
		}
		var req map[string]any
		json.NewDecoder(r.Body).Decode(&req)
		f.mu.Lock()
		f.requests = append(f.requests, req)
		f.mu.Unlock()
		fl := w.(http.Flusher)
		line := func(s string) {
			fmt.Fprintln(w, s)
			fl.Flush()
		}
		line(`{"type":"agentd_turn","id":"T1"}`)
		line(`{"type":"system","subtype":"init","session_id":"sess-1"}`)
		line(`{"type":"system","subtype":"status","status":"requesting"}`) // what the real CLI sends (compat.go)
		if f.block {
			<-r.Context().Done()
			return
		}
		// what the CLI does: call our tool over the turn's MCP URL
		mcpURL := req["mcpServers"].(map[string]any)["bookhub"].(map[string]any)["url"].(string)
		rpc := func(body string) map[string]any {
			resp, err := http.Post(mcpURL, "application/json", strings.NewReader(body))
			if err != nil {
				t.Errorf("mcp: %v", err)
				return nil
			}
			defer resp.Body.Close()
			var out map[string]any
			json.NewDecoder(resp.Body).Decode(&out)
			return out
		}
		rpc(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`)
		list := rpc(`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
		if n := len(list["result"].(map[string]any)["tools"].([]any)); n != len(tools) {
			t.Errorf("tools/list: %d tools", n)
		}
		res := rpc(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"library_search","arguments":{"query":"三体"}}}`)
		f.toolOut = res["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
		toolResult, _ := json.Marshal(f.toolOut)
		for _, l := range []string{
			`{"type":"stream_event","event":{"type":"message_start"},"parent_tool_use_id":null}`,
			`{"type":"stream_event","event":{"type":"content_block_start","index":0,"content_block":{"type":"thinking"}},"parent_tool_use_id":null}`,
			`{"type":"stream_event","event":{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"先查书库"}},"parent_tool_use_id":null}`,
			`{"type":"stream_event","event":{"type":"content_block_stop","index":0},"parent_tool_use_id":null}`,
			`{"type":"stream_event","event":{"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"tu1","name":"mcp__bookhub__library_search"}},"parent_tool_use_id":null}`,
			`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"tu1","name":"mcp__bookhub__library_search","input":{"query":"三体"}}]},"parent_tool_use_id":null}`,
			`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"tu1","content":[{"type":"text","text":` + string(toolResult) + `}]}]},"parent_tool_use_id":null}`,
			`{"type":"stream_event","event":{"type":"message_start"},"parent_tool_use_id":null}`,
			`{"type":"stream_event","event":{"type":"content_block_start","index":0,"content_block":{"type":"text"}},"parent_tool_use_id":null}`,
			`{"type":"stream_event","event":{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"书库里有《三体》，读到 42%。\n"}},"parent_tool_use_id":null}`,
			`{"type":"stream_event","event":{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"` + "```cards\\nbook:1 | 在读\\nbook:5\\n```" + `"}},"parent_tool_use_id":null}`,
			`{"type":"result","subtype":"success","is_error":false,"usage":{"input_tokens":1200,"output_tokens":80,"cache_read_input_tokens":9000},"total_cost_usd":0.0123}`,
			`{"type":"agentd_end"}`,
		} {
			line(l)
		}
	}))
}

func setup(t *testing.T, agentURL string) (*Service, *auth.Principal) {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	if err := db.Migrate(context.Background(), d); err != nil {
		t.Fatal(err)
	}
	u, err := auth.New(d, 200).CreateUser(context.Background(), auth.NewUser{Name: "reader", Password: "secret123", Role: "user"})
	if err != nil {
		t.Fatal(err)
	}
	s := New(&config.Config{AgentdURL: agentURL, AgentdToken: "tenant-token", AIWebSearch: true}, d)
	s.API = fakeAPI(t, s)
	mcpSrv := httptest.NewServer(s.API) // the CLI reaches it on 127.0.0.1, through the same router
	t.Cleanup(mcpSrv.Close)
	s.cfg.AIMCPBase = mcpSrv.URL + "/internal/mcp/"
	return s, &auth.Principal{User: *u}
}

// events reads a finished (or running) run's SSE stream as a list of events.
func events(t *testing.T, r *Run) []map[string]any {
	t.Helper()
	w := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/x", nil)
	Serve(w, req, r)
	var out []map[string]any
	sc := bufio.NewScanner(bytes.NewReader(w.Body.Bytes()))
	for sc.Scan() {
		if l, ok := strings.CutPrefix(sc.Text(), "data: "); ok {
			var ev map[string]any
			json.Unmarshal([]byte(l), &ev)
			out = append(out, ev)
		}
	}
	return out
}

func waitDone(t *testing.T, r *Run) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		r.mu.Lock()
		done := r.done
		r.mu.Unlock()
		if done {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("turn did not finish")
}

func TestTurnWithToolCall(t *testing.T) {
	f := &fakeAgentd{}
	ag := f.serve(t)
	defer ag.Close()
	s, p := setup(t, ag.URL)
	ctx := context.Background()

	run, err := s.Start(ctx, p, Ask{Message: "我在读三体吗", Screen: "首页"})
	if err != nil {
		t.Fatal(err)
	}
	waitDone(t, run)
	evs := events(t, run)
	var types []string
	for _, e := range evs {
		types = append(types, e["type"].(string))
	}
	want := "chat think_start think think_end tool tool_input tool_done text_start text text card card done"
	if strings.Join(types, " ") != want {
		t.Fatalf("events:\n got %s\nwant %s", strings.Join(types, " "), want)
	}
	if evs[4]["label"] != "在书库找" || evs[5]["label"] != "在书库找「三体」" {
		t.Errorf("labels %v / %v", evs[4]["label"], evs[5]["label"])
	}
	// the tool ran through the MCP endpoint against the API as the user, and stamped card refs
	if !strings.Contains(f.toolOut, `"card":"book:1"`) || !strings.Contains(f.toolOut, `"reading":"42%"`) || !strings.Contains(f.toolOut, `"card":"person:7"`) {
		t.Errorf("tool output %s", f.toolOut)
	}
	// book:1 came from the tool's registry, book:5 was looked up once
	c1, _ := evs[10]["card"].(map[string]any)
	c2, _ := evs[11]["card"].(map[string]any)
	if c1["title"] != "三体" || c1["image"] != "/api/covers/3?v=abcd1234&w=320" || c2["title"] != "球状闪电" {
		t.Errorf("cards %v %v", c1, c2)
	}
	done := evs[len(evs)-1]
	if done["cost"] != 0.0123 || done["usage"].(map[string]any)["cacheRead"] != float64(9000) {
		t.Errorf("done %v", done)
	}

	// the request agentd got: our tools only, web tools, the stable system prompt, turn context before the question
	req := f.requests[0]
	if req["model"] != DefaultModel || req["effort"] != "medium" || req["label"] != "bookhub" {
		t.Errorf("request %v", req)
	}
	if prompt := req["prompt"].(string); !strings.HasPrefix(prompt, "<turn_context>\nNow: ") || !strings.Contains(prompt, "opened you from: 首页") || !strings.HasSuffix(prompt, "我在读三体吗") {
		t.Errorf("prompt %q", prompt)
	}
	if fmt.Sprint(req["allowedTools"]) != "[mcp__bookhub__* WebSearch WebFetch]" {
		t.Errorf("allowedTools %v", req["allowedTools"])
	}

	// stored: question + answer with steps, cards, usage; session id for resume
	chat, err := s.Chat(ctx, p.User.ID, run.ChatID)
	if err != nil || len(chat.Messages) != 2 || chat.Interrupted || chat.Running {
		t.Fatalf("chat %+v %v", chat, err)
	}
	ans := chat.Messages[1]
	if ans.Cards["book:1"] == nil || ans.Cards["book:5"] == nil || *ans.CostUSD != 0.0123 || len(ans.Steps) != 3 || *ans.Steps[1].OK != true {
		t.Errorf("answer %+v", ans)
	}

	// second turn resumes the session; a closed turn's MCP token is gone
	run2, err := s.Start(ctx, p, Ask{ChatID: run.ChatID, Message: "再推荐一本", Model: "claude-sonnet-5", Effort: "off", WebSearch: new(bool), Voice: true})
	if err != nil {
		t.Fatal(err)
	}
	waitDone(t, run2)
	req2 := f.requests[1]
	if !strings.HasSuffix(req2["prompt"].(string), "[语音输入，可能有同音/近音错字] 再推荐一本") {
		t.Errorf("voice prompt %v", req2["prompt"])
	}
	if req2["resume"] != "sess-1" || req2["model"] != DefaultModel || req2["thinking"].(map[string]any)["type"] != "adaptive" || req2["effort"] != "low" || len(req2["tools"].([]any)) != 0 {
		t.Errorf("second request %v", req2)
	}
	// list_chats sees both questions; another user sees nothing
	if got, _ := s.chats.search(ctx, p.User.ID, "推荐", 10, 0); !strings.Contains(fmt.Sprint(got), "再推荐一本") {
		t.Errorf("search %v", got)
	}
	if _, err := s.Chat(ctx, p.User.ID+1, run.ChatID); err == nil {
		t.Error("another user read the chat")
	}
}

func TestStop(t *testing.T) {
	f := &fakeAgentd{block: true}
	ag := f.serve(t)
	defer ag.Close()
	s, p := setup(t, ag.URL)
	ctx := context.Background()
	run, err := s.Start(ctx, p, Ask{Message: "慢慢想"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Start(ctx, p, Ask{ChatID: run.ChatID, Message: "再问"}); err == nil {
		t.Error("second turn in a running chat accepted")
	}
	time.Sleep(100 * time.Millisecond)
	if !s.Stop(p.User.ID, run.ChatID) {
		t.Fatal("nothing to stop")
	}
	waitDone(t, run)
	evs := events(t, run)
	if last := evs[len(evs)-1]; last["type"] != "error" || last["error"] != "已停止" {
		t.Fatalf("last event %v", last)
	}
	chat, _ := s.Chat(ctx, p.User.ID, run.ChatID)
	if len(chat.Messages) != 2 || chat.Messages[1].Error != "已停止" || chat.Running {
		t.Fatalf("chat %+v", chat)
	}
	// nothing runs: /stream answers idle
	if evs := events(t, s.Running(p.User.ID, run.ChatID)); len(evs) != 1 || evs[0]["type"] != "idle" {
		t.Fatalf("idle %v", evs)
	}
	// retry re-asks the last question
	f.block = false
	run2, err := s.Start(ctx, p, Ask{ChatID: run.ChatID, Retry: true})
	if err != nil {
		t.Fatal(err)
	}
	waitDone(t, run2)
	if q := f.requests[1]["prompt"].(string); !strings.HasSuffix(q, "慢慢想") {
		t.Errorf("retry prompt %q", q)
	}
	chat, _ = s.Chat(ctx, p.User.ID, run.ChatID)
	if len(chat.Messages) != 2 || chat.Messages[1].Error != "" {
		t.Fatalf("after retry %+v", chat.Messages)
	}
}

func TestNotConfigured(t *testing.T) {
	s, p := setup(t, "http://127.0.0.1:1")
	s.cfg.AgentdToken = ""
	_, err := s.Start(context.Background(), p, Ask{Message: "hi"})
	if model.AsUserError(err).Code != model.CodeUnavailable {
		t.Fatalf("err %v", err)
	}
	if st := s.Status(context.Background()); st.Configured || st.Message == "" {
		t.Fatalf("status %+v", st)
	}
}

func TestStatusNeverShowsCredential(t *testing.T) {
	ag := (&fakeAgentd{}).serve(t)
	defer ag.Close()
	s, _ := setup(t, ag.URL)
	st := s.Status(context.Background())
	b, _ := json.Marshal(st)
	if !st.Reachable || st.Credential != "订阅 …abcd" || strings.Contains(string(b), "tenant-token") {
		t.Fatalf("status %s", b)
	}
}

func TestMemory(t *testing.T) {
	s, p := setup(t, "http://127.0.0.1:1")
	ctx := context.Background()
	uid := p.User.ID
	m, act, err := s.mem.Save(ctx, uid, "喜欢刘慈欣的硬科幻，尤其是宇宙尺度的设定", "profile", []string{"科幻"}, 0, "ai")
	if err != nil || act != "added" {
		t.Fatal(err, act)
	}
	// a near-duplicate of the same kind updates instead of adding
	m2, act, _ := s.mem.Save(ctx, uid, "喜欢刘慈欣的硬科幻，尤其是宇宙尺度设定", "profile", nil, 0, "ai")
	if act != "updated" || m2.ID != m.ID || m2.Tags[0] != "科幻" {
		t.Fatalf("dup %s %+v", act, m2)
	}
	s.mem.Save(ctx, uid, "想读《球状闪电》，等有中文 EPUB 再下", "plan", []string{"球状闪电"}, 0, "ai")
	s.mem.Save(ctx, uid, "家里的猫叫团子", "fact", nil, 0, "owner")
	got, _ := s.mem.Recall(ctx, uid, "球状闪电有 EPUB 了吗", 6)
	if len(got) != 1 || got[0].Kind != "plan" {
		t.Fatalf("recall %+v", got)
	}
	if found, _ := s.mem.Search(ctx, uid, "猫", "", 10); len(found) != 1 {
		t.Fatalf("search %v", found)
	}
	// profile cap
	for i := 0; i < maxProfile; i++ {
		s.mem.Save(ctx, uid, fmt.Sprintf("规则 %d：%s", i, strings.Repeat(string([]rune("甲乙丙丁戊己庚辛壬癸子丑")[i]), 3)), "profile", nil, 0, "ai")
	}
	if _, _, err := s.mem.Save(ctx, uid, "又一条完全不同的画像内容", "profile", nil, 0, "ai"); err == nil {
		t.Error("profile over the cap accepted")
	}
	// per user
	if list, _ := s.mem.List(ctx, uid+1); len(list) != 0 {
		t.Error("another user sees memories")
	}
	if ok, _ := s.mem.Forget(ctx, uid+1, m.ID); ok {
		t.Error("another user forgot a memory")
	}
}

func TestRefsIn(t *testing.T) {
	text := "看看这些：\n```cards\nbook:1 | 在读\n- series:3\nitem:s2｜EPUB\n```\n然后\n```cards\nperson:9\nbook:1\nbook:4"
	if got := fmt.Sprint(refsIn(text)); got != "[book:1 series:3 item:s2 person:9]" {
		t.Fatal(got) // the open block's last line may still be streaming
	}
}

func TestLabelsNeverUndefined(t *testing.T) {
	for _, d := range tools {
		if l := labelOf(d.name, nil); l == "" || strings.Contains(l, "「」") || strings.Contains(l, "<nil>") {
			t.Errorf("%s: %q", d.name, l)
		}
	}
}
