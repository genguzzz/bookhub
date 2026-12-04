package solver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// Shape of shield-bypass `export --format json` (values made up).
const exportJSON = `ok exported
{"url":"https://zh.z-library.sk/","title":"Z-Library","cookies":[
 {"name":"__Host-dw_session_v2","value":"x","domain":"zh.z-library.sk","path":"/","expires":4102444800.5,"httpOnly":true,"secure":true},
 {"name":"siteLanguage","value":"zh","domain":".z-library.sk","path":"/","expires":-1}],
 "headers":{"User-Agent":"Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/149.0.0.0 Safari/537.36",
  "Sec-CH-UA":"\"Chromium\";v=\"149\"","Accept-Encoding":"gzip","Cookie":"secret"}}`

func TestParseCommandOutput(t *testing.T) {
	s, err := parseCommandOutput([]byte(exportJSON), "")
	if err != nil {
		t.Fatal(err)
	}
	if s.UserAgent == "" || s.Headers["Sec-Ch-Ua"] == "" || s.Headers["Cookie"] != "" || s.Headers["Accept-Encoding"] != "" {
		t.Errorf("headers = %v", s.Headers)
	}
	if len(s.Cookies) != 2 || s.Cookies[0].Expires.UTC().Year() != 2100 || !s.Cookies[1].Expires.IsZero() {
		t.Errorf("cookies = %+v", s.Cookies)
	}
}

func TestCommandRuns(t *testing.T) {
	c := &Command{Cmd: "echo {\"userAgent\":\"UA\",\"url\":\"{url}\"}"}
	s, err := c.Solve(context.Background(), Request{URL: "https://example.com/", Timeout: 5 * time.Second})
	if err != nil || s.UserAgent != "UA" || s.URL != "https://example.com/" {
		t.Fatalf("%+v %v", s, err)
	}
}

func TestFlareSolverr(t *testing.T) {
	var cmds []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req fsRequest
		json.NewDecoder(r.Body).Decode(&req)
		cmds = append(cmds, req.Cmd)
		switch req.Cmd {
		case "sessions.list":
			w.Write([]byte(`{"status":"ok","sessions":[]}`))
		case "sessions.create":
			w.Write([]byte(`{"status":"ok","session":"bookhub-zlib"}`))
		case "request.get":
			w.Write([]byte(`{"status":"ok","solution":{"url":"` + req.URL + `","status":200,"response":"<html><title>Home</title></html>",
			"cookies":[{"name":"a","value":"b","domain":".example.com","path":"/","expires":-1}],"userAgent":"Mozilla/5.0 Chrome/146.0.0.0"}}`))
		}
	}))
	defer srv.Close()
	f := NewFlareSolverr(srv.URL)
	for i := 0; i < 2; i++ {
		s, err := f.Solve(context.Background(), Request{URL: "https://example.com/", Session: "bookhub-zlib"})
		if err != nil || s.Title != "Home" || s.Headers["User-Agent"] == "" || len(s.Cookies) != 1 {
			t.Fatalf("%+v %v", s, err)
		}
	}
	if len(cmds) != 4 || cmds[0] != "sessions.list" || cmds[1] != "sessions.create" || cmds[3] != "request.get" {
		t.Errorf("commands = %v (session must be created once)", cmds)
	}
}
