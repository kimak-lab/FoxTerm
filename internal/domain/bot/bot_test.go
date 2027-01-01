package bot

import (
	"strings"
	"testing"

	"foxterm/internal/domain/session"
)

func TestTidy(t *testing.T) {
	good := Profile{Name: "reviewer", Color: "green", Role: " Find bugs.\r\nBe brief. ", Kind: session.Claude, Mode: Strict}
	p, err := good.Tidy()
	if err != nil || p.Role != "Find bugs.\nBe brief." || p.Color != "green" {
		t.Errorf("%+v, %v", p, err)
	}
	for name, change := range map[string]func(*Profile){
		"no name":      func(p *Profile) { p.Name = " " },
		"name":         func(p *Profile) { p.Name = "Reviewer Kode" },
		"long role":    func(p *Profile) { p.Role = strings.Repeat("é", MaxRole+1) },
		"shell":        func(p *Profile) { p.Kind = session.Shell },
		"kind":         func(p *Profile) { p.Kind = "" },
		"model":        func(p *Profile) { p.Model = "--dangerously-skip-permissions" },
		"auto":         func(p *Profile) { p.Mode = session.AutoMode },
		"default mode": func(p *Profile) { p.Mode = session.DefaultMode },
		"plan":         func(p *Profile) { p.Mode = "plan" },
		"no mode":      func(p *Profile) { p.Mode = "" },
	} {
		p := good
		if change(&p); true {
			if _, err := p.Tidy(); err == nil {
				t.Errorf("%s: no error", name)
			}
		}
	}
	p = good
	p.Color, p.Role = "url(x)", "Hi\u200b\u202e there"
	if p, err := p.Tidy(); err != nil || p.Color != Colors[0] || p.Role != "Hi there" {
		t.Errorf("%+v, %v", p, err)
	}
}

func TestInstructions(t *testing.T) {
	p := Profile{Name: "reviewer", Role: "--help"}
	// It is an argument of a program, so it must never look like an option.
	if text := p.Instructions(); strings.HasPrefix(text, "-") || !strings.Contains(text, "reviewer") || !strings.HasSuffix(text, "\n\n--help") {
		t.Errorf("%q", text)
	}
	p.Role = ""
	if text := p.Instructions(); strings.Contains(text, "role") {
		t.Errorf("%q", text)
	}
}

func TestCheckMessage(t *testing.T) {
	for in, want := range map[string]string{
		" Hi\r\nthere\x1b[2J\t! ": "Hi\nthere[2J\t!",
		"a\u200bb":                "ab",
		"👩\u200d💻":                "👩\u200d💻",
	} {
		if got, err := CheckMessage(in); err != nil || got != want {
			t.Errorf("%q: %q, %v", in, got, err)
		}
	}
	for _, in := range []string{"", " \n", "\u200b", strings.Repeat("x", MaxMessage+1)} {
		if _, err := CheckMessage(in); err == nil {
			t.Errorf("%.10q: no error", in)
		}
	}
}

func TestPreview(t *testing.T) {
	for in, want := range map[string]string{
		"\n\n## Two  problems\n- one": "Two problems",
		"```go\nx := 1\n```":          "go",
		"---\n":                       "",
		strings.Repeat("é", 200):      strings.Repeat("é", maxPreview-1) + "…",
	} {
		if got := Preview(in); got != want {
			t.Errorf("%.20q: %q", in, got)
		}
	}
}

func TestReveal(t *testing.T) {
	for in, want := range map[string]string{
		"npm test\n\tx":          "npm test\n\tx",
		"rm x\r\ny":              "rm x\ny",
		"echo ok\rrm -rf ~":      `echo ok\u{d}rm -rf ~`,
		"ls \x1b[8mrm\x1b[0m":    `ls \u{1b}[8mrm\u{1b}[0m`,
		"a\u202eb":               `a\u{202e}b`,
		"a\u200bb":               `a\u{200b}b`,
		"👩\u200d💻":               "👩\u200d💻",
		"a\u2028b":               `a\u{2028}b`,
		"bad \xff":               "bad \uFFFD",
		"می\u200cخواهم naïve ✔️": "می\u200cخواهم naïve ✔️",
	} {
		if got := Reveal(in); got != want {
			t.Errorf("%q: %q, not %q", in, got, want)
		}
	}
}

func TestSetOutput(t *testing.T) {
	var tool Tool
	tool.SetOutput("\x1b[32mok\x1b[0m\n\n")
	if tool.Output != "ok" || !tool.HasOutput || tool.Cut {
		t.Errorf("%+v", tool)
	}
	tool.SetOutput(strings.Repeat("é", MaxOutput+1))
	if len([]rune(tool.Output)) != MaxOutput || !tool.Cut {
		t.Error("not cut")
	}
	tool = Tool{}
	if tool.SetOutput("\n"); tool.HasOutput {
		t.Errorf("%+v", tool)
	}
}

func TestSettle(t *testing.T) {
	items := Settle([]Item{
		{Request: &Request{State: Open}}, {Request: &Request{State: Allowed}},
		{Tool: &Tool{State: Running}}, {Tool: &Tool{State: Done}}, {Text: "x"},
	})
	if items[0].Request.State != Expired || items[1].Request.State != Allowed || items[2].Tool.State != Stopped || items[3].Tool.State != Done {
		t.Errorf("%+v", items)
	}
}
