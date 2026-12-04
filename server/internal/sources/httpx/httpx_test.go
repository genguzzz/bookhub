package httpx

import (
	"testing"
)

func TestProfileFor(t *testing.T) {
	for ua, want := range map[string]string{
		"Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/149.0.0.0 Safari/537.36": "chrome_146",
		"Mozilla/5.0 (Windows NT 10.0) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/146.0.0.0 Safari/537.36":   "chrome_146",
		"Mozilla/5.0 Chrome/125.0.0.0": "chrome_124",
	} {
		if _, got, err := ProfileFor(ua); err != nil || got != want {
			t.Errorf("%s → %s %v, want %s", ua, got, err, want)
		}
	}
	if _, _, err := ProfileFor("Mozilla/5.0 Firefox/130.0"); err == nil {
		t.Error("firefox accepted")
	}
	if _, _, err := ProfileFor("Mozilla/5.0 Chrome/100.0.0.0"); err == nil {
		t.Error("too old chrome accepted")
	}
}

func TestSnippet(t *testing.T) {
	if s := Snippet([]byte("<html><title> DiamWall </title>")); s != "title=DiamWall" {
		t.Errorf("snippet %q", s)
	}
}
