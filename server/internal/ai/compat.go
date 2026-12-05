package ai

// agentd's Go client v0.1.0 reads every NDJSON line's "status" as a number (meant for agentd_error), so the SDK's
// {"type":"system","subtype":"status","status":"requesting"} line — sent with includePartialMessages — fails the
// whole turn ("cannot unmarshal string into … status"). We do not use those lines: this transport drops them before
// the client reads the body. Remove it once the client decodes status only for agentd_error (fixed upstream).

import (
	"bufio"
	"bytes"
	"io"
	"net/http"
)

type dropStatusLines struct{ base http.RoundTripper }

func (t dropStatusLines) RoundTrip(r *http.Request) (*http.Response, error) {
	resp, err := t.base.RoundTrip(r)
	if err != nil || r.URL.Path != "/v1/query" {
		return resp, err
	}
	pr, pw := io.Pipe()
	body := resp.Body
	go func() {
		defer body.Close()
		sc := bufio.NewScanner(body)
		sc.Buffer(make([]byte, 1<<20), 64<<20)
		for sc.Scan() {
			line := sc.Bytes()
			if bytes.Contains(line, []byte(`"subtype":"status"`)) && bytes.HasPrefix(bytes.TrimSpace(line), []byte(`{"type":"system"`)) {
				continue
			}
			if _, err := pw.Write(append(line, '\n')); err != nil {
				return
			}
		}
		pw.CloseWithError(sc.Err())
	}()
	resp.Body = struct {
		io.Reader
		io.Closer
	}{pr, closerFunc(func() error { pr.Close(); return body.Close() })}
	return resp, nil
}

type closerFunc func() error

func (f closerFunc) Close() error { return f() }

// agentdHTTP is the client agentd is reached with: loopback, never through a proxy.
func agentdHTTP() *http.Client {
	return &http.Client{Transport: dropStatusLines{&http.Transport{Proxy: nil}}}
}
