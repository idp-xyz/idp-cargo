package pdf

import (
	"strings"
	"testing"
)

// Moved from DOC's PDF tests with the writer (V2.149).

func TestWrapKeepsLinesWithinWidth(t *testing.T) {
	for _, s := range []string{"Cartons of electronics and accessories for retail stores in the United States", "上海示例国际货运代理有限公司上海浦东新区机场物流园区一号仓库"} {
		lines := wrap(s, 120, 8.5)
		if len(lines) < 2 || strings.Join(lines, "") == "" {
			t.Fatalf("%q: %v", s, lines)
		}
		for _, l := range lines {
			if Width(l, 8.5) > 120 && !strings.Contains(strings.TrimSpace(l), " ") && len([]rune(l)) > 1 {
				t.Errorf("%q is %.1f wide", l, Width(l, 8.5))
			}
		}
	}
	if got := runs("Tel 电话 +86"); len(got) != 3 || got[0] != "Tel " || got[1] != "电话" || got[2] != " +86" {
		t.Fatalf("runs %q", got)
	}
}

// Accented Latin letters and typographic punctuation are Helvetica's (WinAnsi), measured with its widths; only the
// rest goes to the CJK font, a full em each; control characters go.
func TestLatinBeyondASCIIIsHelvetica(t *testing.T) {
	p := &Page{}
	p.Text(10, 10, 10, "Société Ölmühle São Paulo – Müller’s €5\ttab\x07 上海")
	ops := p.ops.String()
	for _, want := range []string{`(Soci\351t\351 \326lm\374hle S\343o Paulo \226 M\374ller\222s \2005 tab )`, "<4E0A6D77>"} {
		if !strings.Contains(ops, want) {
			t.Errorf("missing %s in %s", want, ops)
		}
	}
	if strings.Count(ops, "BT ") != 2 || strings.Contains(ops, "<00E9>") || strings.Contains(ops, "\x07") {
		t.Fatalf("one Helvetica run and one CJK run: %s", ops)
	}
	// é is as wide as e in Helvetica; a CJK character a full em
	if Width("é", 10) != Width("e", 10) || Width("上", 10) != 10 || Width("’", 10) != 2.22 {
		t.Fatalf("widths %v %v %v", Width("é", 10), Width("上", 10), Width("’", 10))
	}
	if got := Width("a\U0001F600", 10); got != Width("a?", 10) {
		t.Fatalf("a character beyond the BMP is a '?': %v", got)
	}
	lines := wrap("contact: someone.with.a.very.long.address@example-shipper-domain.cn", 60, 8.5)
	for _, l := range lines {
		if Width(l, 8.5) > 60 {
			t.Errorf("%q is %.1f wide", l, Width(l, 8.5))
		}
	}
	if strings.Join(lines, "") != "contact:someone.with.a.very.long.address@example-shipper-domain.cn" {
		t.Fatalf("a long word is broken, not lost: %q", lines)
	}
}
