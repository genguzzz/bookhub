package srcutil

import "testing"

func TestPlainText(t *testing.T) {
	in := "内容简介 · · · · · ·<br><p>教育部《语文课程标准》推荐篇目&amp;经典<br></p><p>第二段</p>"
	want := "教育部《语文课程标准》推荐篇目&经典\n\n第二段"
	if got := PlainText(in); got != want {
		t.Fatalf("PlainText = %q, want %q", got, want)
	}
	if got := PlainText("  plain text  "); got != "plain text" {
		t.Fatalf("plain = %q", got)
	}
}
