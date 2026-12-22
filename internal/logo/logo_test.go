package logo

import (
	"bytes"
	"strings"
	"testing"
)

func TestLight_HasANSIAndArt(t *testing.T) {
	got := Light()
	if !strings.HasPrefix(got, "\x1b[38;2;255;255;255m") {
		t.Fatalf("Light() should start with white ANSI color, got %q", got[:20])
	}
	if !strings.HasSuffix(got, "\x1b[0m") {
		t.Fatal("Light() should end with reset code")
	}
	if !strings.Contains(got, "█") {
		t.Fatal("Light() should contain block characters")
	}
}

func TestDark_HasANSIAndArt(t *testing.T) {
	got := Dark()
	if !strings.HasPrefix(got, "\x1b[38;2;0;0;0m") {
		t.Fatalf("Dark() should start with black ANSI color, got %q", got[:20])
	}
	if !strings.HasSuffix(got, "\x1b[0m") {
		t.Fatal("Dark() should end with reset code")
	}
}

func TestPlain_NoANSI(t *testing.T) {
	got := Plain()
	if strings.Contains(got, "\x1b[") {
		t.Fatal("Plain() must not contain ANSI escape sequences")
	}
	if got != art {
		t.Fatal("Plain() should return raw art")
	}
}

func TestArt_MultilineAndTrimmed(t *testing.T) {
	lines := strings.Split(art, "\n")
	if len(lines) < 10 {
		t.Fatalf("art should have many lines, got %d", len(lines))
	}
	if strings.TrimSpace(lines[0]) == "" {
		t.Fatal("first art line should not be empty (empty rows are trimmed by logo-gen)")
	}
	if strings.TrimSpace(lines[len(lines)-1]) == "" {
		t.Fatal("last art line should not be empty")
	}
	for i, l := range lines {
		if strings.TrimRight(l, " ") != l {
			t.Fatalf("line %d has trailing spaces", i)
		}
	}
}

func TestPrint_NO_COLOR(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	t.Setenv("TERM", "")
	t.Setenv("COLORFGBG", "0;7") // would normally pick dark — must be ignored
	var buf bytes.Buffer
	Print(&buf)
	out := buf.String()
	if strings.Contains(out, "\x1b[") {
		t.Fatal("NO_COLOR must disable ANSI output")
	}
	if !strings.HasSuffix(out, "\n") {
		t.Fatal("Print should end with newline")
	}
	if !strings.Contains(out, "█") {
		t.Fatal("Print should contain art")
	}
}

func TestPrint_TERM_DUMB(t *testing.T) {
	t.Setenv("TERM", "dumb")
	t.Setenv("NO_COLOR", "")
	t.Setenv("COLORFGBG", "")
	var buf bytes.Buffer
	Print(&buf)
	if strings.Contains(buf.String(), "\x1b[") {
		t.Fatal("TERM=dumb must disable ANSI output")
	}
}

func TestPrint_DarkBackground(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	t.Setenv("TERM", "xterm-256color")
	t.Setenv("COLORFGBG", "0;7")
	var buf bytes.Buffer
	Print(&buf)
	if !strings.HasPrefix(buf.String(), "\x1b[38;2;0;0;0m") {
		t.Fatal("light background (bg=7) should pick dark logo variant")
	}
}

func TestPrint_DarkBackground15(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	t.Setenv("TERM", "xterm")
	t.Setenv("COLORFGBG", "15;15")
	var buf bytes.Buffer
	Print(&buf)
	if !strings.HasPrefix(buf.String(), "\x1b[38;2;0;0;0m") {
		t.Fatal("bg=15 should pick dark logo variant")
	}
}

func TestPrint_DarkTerminal(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	t.Setenv("TERM", "xterm")
	t.Setenv("COLORFGBG", "7;0")
	var buf bytes.Buffer
	Print(&buf)
	if !strings.HasPrefix(buf.String(), "\x1b[38;2;255;255;255m") {
		t.Fatal("dark terminal should pick light logo variant")
	}
}

func TestPrint_NoColorfgbg(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	t.Setenv("TERM", "xterm")
	t.Setenv("COLORFGBG", "")
	var buf bytes.Buffer
	Print(&buf)
	if !strings.HasPrefix(buf.String(), "\x1b[38;2;255;255;255m") {
		t.Fatal("missing COLORFGBG should default to light logo")
	}
}

func TestColorfgbBg(t *testing.T) {
	cases := map[string]string{
		"0;7":     "7",
		"15;0":    "0",
		"":        "",
		"7":       "",
		"1;2;3":   "3",
		";":       "",
		"0; 15":   " 15",
		"255;255": "255",
	}
	for in, want := range cases {
		t.Setenv("COLORFGBG", in)
		if got := colorfgbBg(); got != want {
			t.Errorf("colorfgbBg(%q) = %q, want %q", in, got, want)
		}
	}
}
