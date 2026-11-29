package md

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"hwpkit"
)

func renderBlocks(t *testing.T, bs ...hwpkit.Block) string {
	t.Helper()
	var b bytes.Buffer
	doc := &hwpkit.Document{Sections: []*hwpkit.Section{{Body: bs}}}
	if err := Render(&b, doc, Options{}); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func para(runs ...hwpkit.Run) *hwpkit.Paragraph { return &hwpkit.Paragraph{Runs: runs} }

func TestSafeURL(t *testing.T) {
	for in, want := range map[string]string{
		"https://example.com/a b": "https://example.com/a%20b",
		"http://x.kr/p(1)":        "http://x.kr/p%281%29",
		"mailto:a@b.kr":           "mailto:a@b.kr",
		"#section":                "#section",
		"javascript:alert(1)":     "",
		"JavaScript:alert(1)":     "",
		" javascript:alert(1)":    "",
		"data:text/html,<script>": "",
		"vbscript:msgbox":         "",
		"http://[::1":             "",
		"https://x.kr/<script>":   "https://x.kr/%3Cscript%3E",
		"https://x.kr/a|b":        "https://x.kr/a%7Cb",
		"https://x.kr/?a=1&b=2":   "https://x.kr/?a=1&amp;b=2",
		"javascript&colon;alert":  "javascript&amp;colon;alert",
	} {
		if got := mdDest(safeURL(in)); got != want {
			t.Errorf("safeURL(%q) = %q, want %q", in, got, want)
		}
	}
	got := renderBlocks(t, para(hwpkit.Run{Text: "클릭", Link: "javascript:alert(1)"}))
	if got != "클릭\n" {
		t.Errorf("unsafe link rendered as %q", got)
	}
}

func TestUnknownCommentCannotEscape(t *testing.T) {
	got := renderBlocks(t, &hwpkit.Unknown{CtrlID: "x--><script>alert(1)</script><!--"})
	if strings.Count(got, "-->") != 1 || strings.Contains(got, "<script>") {
		t.Errorf("comment escaped: %q", got)
	}
}

func TestEscaping(t *testing.T) {
	for in, want := range map[string]string{
		"# 제목 아님":           "\\# 제목 아님\n",
		"- 목록 아님":           "\\- 목록 아님\n",
		"2026. 8.":          "2026\\. 8.\n",
		"      들여쓰기":        "들여쓰기\n",
		"*별* _밑_ [괄호] <태그>": "\\*별\\* \\_밑\\_ \\[괄호\\] \\<태그\\>\n",
	} {
		if got := renderBlocks(t, para(hwpkit.Run{Text: in})); got != want {
			t.Errorf("render(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCodeSpan(t *testing.T) {
	for in, want := range map[string]string{
		"a over b":   "`a over b`",
		"a` over `b": "`` a` over `b ``",
		"x``y":       "``` x``y ```",
	} {
		if got := codeSpan(in); got != want {
			t.Errorf("codeSpan(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestListDepthClamped(t *testing.T) {
	item := func(d int, s string) *hwpkit.Paragraph {
		return &hwpkit.Paragraph{List: &hwpkit.ListInfo{Depth: d}, Runs: []hwpkit.Run{{Text: s}}}
	}
	// depth 3 right after body text would be an indented code block
	got := renderBlocks(t, para(hwpkit.Run{Text: "본문"}), item(3, "a"), item(4, "b"), item(1, "c"))
	want := "본문\n\n- a\n\n   - b\n\n   - c\n"
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestHugeSpansStayFast(t *testing.T) {
	// many cells each claiming most of a 1000x1000 grid
	var row []*hwpkit.Cell
	for i := 0; i < 2000; i++ {
		row = append(row, &hwpkit.Cell{RowSpan: 1000, ColSpan: 1000, Blocks: []hwpkit.Block{para(hwpkit.Run{Text: "x"})}})
	}
	start := time.Now()
	for _, mode := range []TableMode{TablesAuto, TablesGFM} {
		var b bytes.Buffer
		doc := &hwpkit.Document{Sections: []*hwpkit.Section{{Body: []hwpkit.Block{&hwpkit.Table{Rows: [][]*hwpkit.Cell{row}}}}}}
		if err := Render(&b, doc, Options{Tables: mode}); err != nil {
			t.Fatal(err)
		}
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("rendering took %v", d)
	}
}
