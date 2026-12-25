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
	if !strings.Contains(got, "⣿") {
		t.Fatal("Light() should contain Braille art")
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
	if !strings.Contains(out, "⣿") {
		t.Fatal("Print should contain art")
	}
	if !strings.Contains(out, "CRONAZ") || !strings.Contains(out, "WINDOWS TOOLCHAIN") {
		t.Fatal("Print should include the wordmark and descriptor")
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
	var buf bytes.Buffer
	renderBanner(&buf, -1, true, true)
	if !strings.HasPrefix(buf.String(), iconLightBG) {
		t.Fatal("light background (bg=7) should pick the light-background palette")
	}
}

func TestPrint_DarkBackground15(t *testing.T) {
	var buf bytes.Buffer
	renderBanner(&buf, -1, true, true)
	if !strings.HasPrefix(buf.String(), iconLightBG) {
		t.Fatal("bg=15 should pick the light-background palette")
	}
}

func TestPrint_DarkTerminal(t *testing.T) {
	var buf bytes.Buffer
	renderBanner(&buf, -1, true, false)
	if !strings.HasPrefix(buf.String(), iconDarkBG) {
		t.Fatal("dark terminal should pick the dark-background palette")
	}
}

func TestPrint_NoColorfgbBg(t *testing.T) {
	var buf bytes.Buffer
	renderBanner(&buf, -1, true, false)
	if !strings.HasPrefix(buf.String(), iconDarkBG) {
		t.Fatal("missing COLORFGBG should default to the dark-background palette")
	}
}

func TestPrint_BufferDoesNotAnimate(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	t.Setenv("TERM", "xterm")
	var buf bytes.Buffer
	Print(&buf)
	if strings.Contains(buf.String(), "\x1b[18A") {
		t.Fatal("non-terminal output must not contain cursor movement")
	}
}

func TestColorizeIconLine_SweepsHighlight(t *testing.T) {
	line := strings.Repeat("⣿", 12)
	first := colorizeIconLine(line, 0, false)
	last := colorizeIconLine(line, animationFrameCount()-1, false)
	if first == last {
		t.Fatal("animation frames should move the highlight across the emblem")
	}
	if !strings.Contains(first, highlightDarkBG) || !strings.Contains(last, highlightDarkBG) {
		t.Fatal("animation frames should retain the highlight color")
	}
}

func TestDrawingArt_RevealsEmblemLineByLine(t *testing.T) {
	static := strings.Split(art, "\n")
	for frame := 0; frame < animationFrameCount(); frame++ {
		lines := drawingArt(frame)
		for row, line := range lines {
			if row <= frame {
				if line != static[row] {
					t.Fatalf("frame %d should reveal row %d", frame, row)
				}
				continue
			}
			if line != strings.Repeat(" ", len([]rune(static[row]))) {
				t.Fatalf("frame %d should not reveal row %d yet", frame, row)
			}
		}
	}
	if strings.Join(drawingArt(-1), "\n") != art {
		t.Fatal("static art should remain unchanged")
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
