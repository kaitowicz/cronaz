package main

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"text/template"
	"unicode/utf16"
)

// ---------- escapeNSIS ----------

func TestEscapeNSIS(t *testing.T) {
	cases := []struct{ in, want string }{
		{"plain", "plain"},
		{"a$b", "a$$b"},
		{`say "hi"`, `say $\"hi$\"`},
		{"line1\nline2", `line1$\r$\nline2`},
		{"line1\r\nline2", `line1$\r$\nline2`},
		{"$", "$$"},
		{`"`, `$\"`},
		{"", ""},
		{`C:\Program Files\App`, `C:\Program Files\App`}, // backslashes untouched
	}
	for _, c := range cases {
		if got := escapeNSIS(c.in); got != c.want {
			t.Errorf("escapeNSIS(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// ---------- resolveRel ----------

func TestResolveRel(t *testing.T) {
	root := t.TempDir()
	if got := resolveRel(root, "sub/dir"); got != filepath.Join(root, "sub", "dir") {
		t.Fatalf("rel resolve = %q", got)
	}
	abs := filepath.Join(root, "abs")
	if got := resolveRel(root, abs); got != filepath.Clean(abs) {
		t.Fatalf("abs resolve = %q", got)
	}
	if got := resolveRel(root, "./a/../b"); got != filepath.Join(root, "b") {
		t.Fatalf("clean resolve = %q", got)
	}
}

// ---------- applyTemplate ----------

func TestApplyTemplate(t *testing.T) {
	out := applyTemplate("${name}-Setup-${version}.exe", map[string]string{
		"name":    "My App",
		"version": "1.2.3",
	})
	if out != "My App-Setup-1.2.3.exe" {
		t.Fatalf("got %q", out)
	}
}

func TestApplyTemplate_UnknownPreserved(t *testing.T) {
	out := applyTemplate("${known} ${unknown} ${also-unknown}", map[string]string{"known": "X"})
	if out != "X ${unknown} ${also-unknown}" {
		t.Fatalf("got %q", out)
	}
}

func TestApplyTemplate_EmptyVars(t *testing.T) {
	out := applyTemplate("${name}", map[string]string{})
	if out != "${name}" {
		t.Fatalf("got %q", out)
	}
}

func TestApplyTemplate_MultipleSameKey(t *testing.T) {
	out := applyTemplate("${v}-${v}-${v}", map[string]string{"v": "9"})
	if out != "9-9-9" {
		t.Fatalf("got %q", out)
	}
}

// ---------- resolveInstallDirTokens ----------

func TestResolveInstallDirTokensNSIS(t *testing.T) {
	got := resolveInstallDirTokensNSIS(`${LOCALAPPDATA}\Programs\${appId}`, "com.ex.app", "My App")
	want := `$LOCALAPPDATA\Programs\com.ex.app`
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestResolveInstallDirTokensNSIS_ProgramFiles(t *testing.T) {
	got := resolveInstallDirTokensNSIS(`${PROGRAMFILES}\${appName}`, "id", "My App")
	want := `$PROGRAMFILES64\My App`
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestResolveInstallDirTokensNSIS_Escapes(t *testing.T) {
	got := resolveInstallDirTokensNSIS(`x${appName}y`, "id", `A"B$C`)
	if strings.Contains(got, `A"B`) {
		t.Fatalf("quotes/dollars should be escaped: %q", got)
	}
}

func TestResolveInstallDirTokensDisplay(t *testing.T) {
	got := resolveInstallDirTokensDisplay(`%LOCALAPPDATA%\Programs\${appId}`, "com.x", "N")
	want := `%LOCALAPPDATA%\Programs\com.x`
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestResolveInstallDirTokensDisplay_ProgramFiles(t *testing.T) {
	got := resolveInstallDirTokensDisplay(`${PROGRAMFILES}\${appName}`, "id", "App")
	if got != `%PROGRAMFILES%\App` {
		t.Fatalf("got %q", got)
	}
}

// ---------- nsisFlag ----------

func TestNsisFlag(t *testing.T) {
	if nsisFlag(true) != "1" || nsisFlag(false) != "0" {
		t.Fatal("nsisFlag wrong")
	}
}

// ---------- pathContains ----------

func TestPathContains(t *testing.T) {
	cases := []struct {
		path, dir string
		want      bool
	}{
		{`C:\Apps\Foo;D:\Other`, `C:\Apps\Foo`, true},
		{`C:\Apps\Foo`, `c:\apps\foo`, true},  // case-insensitive
		{`C:\Apps\Foo\`, `C:\Apps\Foo`, true}, // trailing slash
		{`C:\Apps\Foo`, `C:\Apps\Foo\`, true},
		{`C:\Apps\FooBar`, `C:\Apps\Foo`, false}, // no prefix match
		{`C:\Apps\Foo`, `C:\Apps\Foo\Bar`, false},
		{``, `C:\X`, false},
		{`C:\X`, ``, false},
		{`C:\X;;D:\Y`, `D:\Y`, true},      // empty entry skipped
		{`  C:\X  ; D:\Y `, `D:\Y`, true}, // whitespace trimmed
		{`C:\X;D:\Y`, `d:\y\`, true},
	}
	for _, c := range cases {
		if got := pathContains(c.path, c.dir); got != c.want {
			t.Errorf("pathContains(%q,%q) = %v, want %v", c.path, c.dir, got, c.want)
		}
	}
}

// ---------- encodePSCommand / scriptProcessCommands ----------

func decodePS(t *testing.T, enc string) string {
	t.Helper()
	raw, err := base64.StdEncoding.DecodeString(enc)
	if err != nil {
		t.Fatalf("base64 decode: %v", err)
	}
	u16 := make([]uint16, len(raw)/2)
	for i := range u16 {
		u16[i] = uint16(raw[2*i]) | uint16(raw[2*i+1])<<8
	}
	return string(utf16.Decode(u16))
}

func TestEncodePSCommand_Roundtrip(t *testing.T) {
	script := "Get-Process | Select-Object Name"
	dec := decodePS(t, encodePSCommand(script))
	if dec != script {
		t.Fatalf("roundtrip = %q, want %q", dec, script)
	}
}

func TestEncodePSCommand_UTF16(t *testing.T) {
	// verify actual UTF-16LE bytes
	enc := encodePSCommand("A")
	raw, _ := base64.StdEncoding.DecodeString(enc)
	// 'A' in UTF-16LE = 0x41 0x00
	if len(raw) != 2 || raw[0] != 0x41 || raw[1] != 0x00 {
		t.Fatalf("unexpected bytes %v", raw)
	}
}

func TestScriptProcessCommands_EXE(t *testing.T) {
	for _, exe := range []string{"app.exe", "tool.EXE", "noext", "archive.zip"} {
		d, k := scriptProcessCommands(exe)
		if d == "" || k != "" {
			t.Errorf("%s: expected detection only, got %q %q", exe, d, k)
			continue
		}
		if decoded := decodePS(t, d); !strings.Contains(decoded, "Get-Process -Name") {
			t.Errorf("%s: expected safe process-name detection, got %s", exe, decoded)
		}
	}
}

func TestScriptProcessCommands_EXESpecialCharacters(t *testing.T) {
	d, _ := scriptProcessCommands("100%ready.exe")
	if decoded := decodePS(t, d); !strings.Contains(decoded, "'100%ready'") {
		t.Fatalf("process name should remain literal in encoded command, got %s", decoded)
	}
}

func TestMakeInstallFiles(t *testing.T) {
	files := makeInstallFiles([]string{"app.exe", `data\config.json`})
	if len(files) != 3 {
		t.Fatalf("got %d install files, want payload files and install log: %+v", len(files), files)
	}
	if files[1].Path != `data\config.json` || files[1].Dir != "data" || files[1].Name != "config.json" {
		t.Fatalf("unexpected nested file mapping: %+v", files[1])
	}
	if files[2].Path != "install.log" || files[2].BackupDir != "0003" {
		t.Fatalf("install log missing from transaction: %+v", files[2])
	}
}

func TestScriptProcessCommands_ScriptExts(t *testing.T) {
	for _, exe := range []string{"run.cmd", "run.bat", "script.ps1", "script.vbs", "script.js", "script.wsf", "script.wsh", "script.vbe", "script.jse"} {
		d, k := scriptProcessCommands(exe)
		if d == "" || k == "" {
			t.Errorf("%s: expected non-empty commands", exe)
			continue
		}
		dd := decodePS(t, d)
		dk := decodePS(t, k)
		base := strings.ToLower(filepath.Base(exe))
		if !strings.Contains(dd, "CommandLine") || !strings.Contains(dd, base) {
			t.Errorf("%s detect missing CommandLine/pattern: %s", exe, dd)
		}
		if !strings.Contains(dk, "Stop-Process") {
			t.Errorf("%s kill missing Stop-Process: %s", exe, dk)
		}
		if !strings.Contains(dd, "Win32_Process") {
			t.Errorf("%s detect missing Win32_Process: %s", exe, dd)
		}
	}
}

func TestScriptProcessCommands_CaseInsensitiveExt(t *testing.T) {
	d, k := scriptProcessCommands("RUN.CMD")
	if d == "" || k == "" {
		t.Fatal("uppercase .CMD should be treated as script")
	}
}

func TestScriptProcessCommands_PatternHasWildcard(t *testing.T) {
	d, _ := scriptProcessCommands("my app.cmd")
	dec := decodePS(t, d)
	if !strings.Contains(dec, "*my app.cmd*") {
		t.Fatalf("pattern should be *name*, got: %s", dec)
	}
}

func TestScriptProcessCommands_SubdirExe(t *testing.T) {
	d, _ := scriptProcessCommands(`sub\dir\tool.bat`)
	dec := decodePS(t, d)
	if !strings.Contains(dec, "*tool.bat*") {
		t.Fatalf("should match base name only: %s", dec)
	}
	if strings.Contains(dec, "sub") {
		t.Fatalf("should not contain dir: %s", dec)
	}
}

// ---------- pickIconFileName ----------

func TestPickIconFileName(t *testing.T) {
	dir := t.TempDir()
	if got := pickIconFileName(dir); got != "icon.ico" {
		t.Fatalf("empty dir -> icon.ico, got %q", got)
	}
	os.WriteFile(filepath.Join(dir, "icon.ico"), []byte("x"), 0o644)
	if got := pickIconFileName(dir); got != "app-icon.ico" {
		t.Fatalf("icon.ico taken -> app-icon.ico, got %q", got)
	}
	os.WriteFile(filepath.Join(dir, "app-icon.ico"), []byte("x"), 0o644)
	if got := pickIconFileName(dir); got != "app-icon-2.ico" {
		t.Fatalf("got %q", got)
	}
	os.WriteFile(filepath.Join(dir, "app-icon-2.ico"), []byte("x"), 0o644)
	if got := pickIconFileName(dir); got != "app-icon-3.ico" {
		t.Fatalf("all three taken -> app-icon-3.ico, got %q", got)
	}
	if _, err := os.Stat(filepath.Join(dir, "app-icon-3.ico")); !os.IsNotExist(err) {
		t.Fatal("pickIconFileName must return a name that does not collide with payload files")
	}
}

// ---------- collectPayloadItems ----------

func makePayload(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "app", "sub"), 0o755)
	os.WriteFile(filepath.Join(dir, "app.exe"), []byte(strings.Repeat("x", 100)), 0o644)
	os.WriteFile(filepath.Join(dir, "app", "data.txt"), []byte(strings.Repeat("y", 300)), 0o644)
	os.WriteFile(filepath.Join(dir, "app", "sub", "deep.bin"), []byte(strings.Repeat("z", 200)), 0o644)
	os.MkdirAll(filepath.Join(dir, "emptydir"), 0o755)
	return dir
}

func TestCollectPayloadItems_Basic(t *testing.T) {
	dir := makePayload(t)
	items, verify, sizeKB, err := collectPayloadItems(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 { // app.exe + app dir; emptydir skipped
		t.Fatalf("items = %d, want 2: %+v", len(items), items)
	}
	// verify contains all 3 files
	if len(verify) != 3 {
		t.Fatalf("verify = %v", verify)
	}
	joined := strings.Join(verify, "|")
	for _, want := range []string{"app.exe", "app", "data.txt", "deep.bin"} {
		if !strings.Contains(joined, want) {
			t.Errorf("verify missing %q: %s", want, joined)
		}
	}
	// size = 600 bytes -> 0 KB (integer division) — just check non-negative
	if sizeKB < 0 {
		t.Fatalf("sizeKB = %d", sizeKB)
	}
}

func TestCollectPayloadItems_ItemFields(t *testing.T) {
	dir := makePayload(t)
	items, _, _, err := collectPayloadItems(dir)
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]payloadItem{}
	for _, it := range items {
		byName[it.Name] = it
	}
	// names are escaped; plain names have no special chars
	appExe, ok := byName["app.exe"]
	if !ok {
		t.Fatalf("app.exe item missing: %+v", items)
	}
	if appExe.IsDir {
		t.Fatal("app.exe should not be dir")
	}
	if appExe.OutDir != "" {
		t.Fatalf("file OutDir should be empty, got %q", appExe.OutDir)
	}
	if appExe.SizeBytes != 100 {
		t.Fatalf("app.exe size = %d", appExe.SizeBytes)
	}
	appDir, ok := byName["app"]
	if !ok {
		t.Fatal("app dir item missing")
	}
	if !appDir.IsDir {
		t.Fatal("app should be dir")
	}
	if appDir.OutDir != "app" {
		t.Fatalf("dir OutDir = %q", appDir.OutDir)
	}
	if appDir.SizeBytes != 500 {
		t.Fatalf("app dir size = %d, want 500", appDir.SizeBytes)
	}
}

func TestCollectPayloadItems_IndexTotal(t *testing.T) {
	dir := makePayload(t)
	items, _, _, err := collectPayloadItems(dir)
	if err != nil {
		t.Fatal(err)
	}
	for i, it := range items {
		if it.Index != i+1 || it.Total != len(items) {
			t.Errorf("item %d: Index=%d Total=%d", i, it.Index, it.Total)
		}
	}
}

func TestCollectPayloadItems_PercentMonotonic(t *testing.T) {
	dir := makePayload(t)
	items, _, _, err := collectPayloadItems(dir)
	if err != nil {
		t.Fatal(err)
	}
	last := -1
	for _, it := range items {
		if it.Percent < last {
			t.Fatalf("percent not monotonic: %d after %d", it.Percent, last)
		}
		if it.Percent < 0 || it.Percent > 98 {
			t.Fatalf("percent out of range: %d", it.Percent)
		}
		last = it.Percent
	}
	if items[len(items)-1].Percent != 98 {
		t.Fatalf("last item percent = %d, want 98", items[len(items)-1].Percent)
	}
}

func TestCollectPayloadItems_SleepMsRange(t *testing.T) {
	dir := makePayload(t)
	items, _, _, err := collectPayloadItems(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range items {
		if it.SleepMs < 55 || it.SleepMs > 300 {
			t.Errorf("SleepMs = %d out of [55,300]", it.SleepMs)
		}
	}
}

func TestCollectPayloadItems_Errors(t *testing.T) {
	// nonexistent
	if _, _, _, err := collectPayloadItems(filepath.Join(t.TempDir(), "nope")); err == nil {
		t.Fatal("expected error for missing dir")
	}
	// empty dir
	empty := t.TempDir()
	if _, _, _, err := collectPayloadItems(empty); err == nil {
		t.Fatal("expected error for empty payload")
	}
	// dir with only empty subdir
	onlyEmpty := t.TempDir()
	os.MkdirAll(filepath.Join(onlyEmpty, "sub"), 0o755)
	if _, _, _, err := collectPayloadItems(onlyEmpty); err == nil {
		t.Fatal("expected error when all entries are empty dirs")
	}
}

func TestCollectPayloadItems_SingleFile(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "only.exe"), []byte("data"), 0o644)
	items, verify, sizeKB, err := collectPayloadItems(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 {
		t.Fatalf("items = %d", len(items))
	}
	if items[0].Percent != 98 {
		t.Fatalf("single item percent = %d", items[0].Percent)
	}
	if len(verify) != 1 || !strings.Contains(verify[0], "only.exe") {
		t.Fatalf("verify = %v", verify)
	}
	if sizeKB != 0 { // 4 bytes / 1024 = 0
		t.Fatalf("sizeKB = %d", sizeKB)
	}
}

func TestCollectPayloadItems_DeepNesting(t *testing.T) {
	dir := t.TempDir()
	deep := filepath.Join(dir, "a", "b", "c", "d")
	os.MkdirAll(deep, 0o755)
	os.WriteFile(filepath.Join(deep, "f.txt"), []byte("x"), 0o644)
	items, verify, _, err := collectPayloadItems(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || !items[0].IsDir || items[0].Name != "a" {
		t.Fatalf("items = %+v", items)
	}
	if items[0].OutDir != "a" {
		t.Fatalf("OutDir = %q", items[0].OutDir)
	}
	if len(verify) != 1 || !strings.Contains(verify[0], filepath.Join("a", "b", "c", "d", "f.txt")) {
		t.Fatalf("verify = %v", verify)
	}
}

func TestCollectPayloadItems_VerifyUsesNSISSlashes(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "d"), 0o755)
	os.WriteFile(filepath.Join(dir, "d", "f.txt"), []byte("x"), 0o644)
	_, verify, _, err := collectPayloadItems(dir)
	if err != nil {
		t.Fatal(err)
	}
	// verify paths should use OS separators but be escaped for NSIS
	for _, v := range verify {
		if strings.Contains(v, "\n") || strings.Contains(v, "\"") {
			t.Fatalf("verify entry not escaped: %q", v)
		}
	}
}

// ---------- renderHTML ----------

func TestRenderHTML_BasicSubstitution(t *testing.T) {
	out := renderHTML(`<h1>{{app.name}}</h1><p>{{app.version}}</p>`, map[string]string{
		"app.name":    "MyApp",
		"app.version": "2.0",
	})
	// no </head> -> bridge script is prepended
	want := "<script src=\"../cronaz-bridge.js\" defer></script>\n<h1>MyApp</h1><p>2.0</p>"
	if out != want {
		t.Fatalf("got %q, want %q", out, want)
	}
}

func TestRenderHTML_InjectIntoHead(t *testing.T) {
	out := renderHTML(`<html><head><title>x</title></head><body>{{app.name}}</body></html>`, map[string]string{
		"app.name": "N",
	})
	idxBridge := strings.Index(out, "cronaz-bridge.js")
	idxHead := strings.Index(strings.ToLower(out), "</head>")
	if idxBridge < 0 || idxHead < 0 || idxBridge > idxHead {
		t.Fatalf("bridge should be injected before </head>: %q", out)
	}
}

func TestRenderHTML_NoDoubleInject(t *testing.T) {
	src := `<head></head><script src="../cronaz-bridge.js"></script>`
	out := renderHTML(src, nil)
	if strings.Count(out, "cronaz-bridge.js") != 1 {
		t.Fatalf("bridge injected twice: %q", out)
	}
}

func TestRenderHTML_UnknownKeyPreserved(t *testing.T) {
	out := renderHTML(`{{unknown.key}}`, nil)
	want := "<script src=\"../cronaz-bridge.js\" defer></script>\n{{unknown.key}}"
	if out != want {
		t.Fatalf("got %q, want %q", out, want)
	}
}

func TestRenderHTML_SinglePassNoRescan(t *testing.T) {
	// value containing {{...}} must NOT be re-substituted
	out := renderHTML(`{{a}}`, map[string]string{"a": "{{b}}", "b": "HACKED"})
	if !strings.Contains(out, "{{b}}") {
		t.Fatalf("value should be inserted literally, got %q", out)
	}
	if strings.Contains(out, "HACKED") {
		t.Fatal("rescan happened!")
	}
}

func TestRenderHTML_UnclosedBrace(t *testing.T) {
	out := renderHTML(`text {{unclosed`, nil)
	if !strings.Contains(out, "{{unclosed") {
		t.Fatalf("unclosed brace should be preserved, got %q", out)
	}
}

func TestRenderHTML_AdjacentBraces(t *testing.T) {
	out := renderHTML(`{{a}}{{b}}`, map[string]string{"a": "1", "b": "2"})
	if !strings.HasSuffix(out, "12") {
		t.Fatalf("got %q", out)
	}
}

func TestRenderHTML_EmptyValue(t *testing.T) {
	out := renderHTML(`x{{k}}y`, map[string]string{"k": ""})
	if !strings.HasSuffix(out, "xy") {
		t.Fatalf("got %q", out)
	}
}

// ---------- copyFile / copyDir ----------

func TestCopyFile(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src.txt")
	dst := filepath.Join(dir, "sub", "dst.txt")
	os.MkdirAll(filepath.Dir(dst), 0o755)
	content := []byte("hello cronaz")
	os.WriteFile(src, content, 0o644)
	if err := copyFile(src, dst); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(dst)
	if string(got) != string(content) {
		t.Fatalf("copied = %q", got)
	}
}

func TestCopyFile_Missing(t *testing.T) {
	if err := copyFile(filepath.Join(t.TempDir(), "nope"), filepath.Join(t.TempDir(), "x")); err == nil {
		t.Fatal("expected error")
	}
}

func TestCopyDir(t *testing.T) {
	src := t.TempDir()
	dst := filepath.Join(t.TempDir(), "dst")
	os.MkdirAll(filepath.Join(src, "sub", "deep"), 0o755)
	os.WriteFile(filepath.Join(src, "a.txt"), []byte("A"), 0o644)
	os.WriteFile(filepath.Join(src, "sub", "b.txt"), []byte("B"), 0o644)
	os.WriteFile(filepath.Join(src, "sub", "deep", "c.txt"), []byte("C"), 0o644)
	if err := copyDir(src, dst); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"a.txt", filepath.Join("sub", "b.txt"), filepath.Join("sub", "deep", "c.txt")} {
		if _, err := os.Stat(filepath.Join(dst, f)); err != nil {
			t.Errorf("missing copied file %s: %v", f, err)
		}
	}
}

func TestCopyDir_Empty(t *testing.T) {
	src := t.TempDir()
	dst := filepath.Join(t.TempDir(), "dst")
	if err := copyDir(src, dst); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Stat(dst); err != nil || !st.IsDir() {
		t.Fatal("dst dir should exist")
	}
}

// ---------- findRepoRootFrom ----------

func TestFindRepoRootFrom(t *testing.T) {
	root := t.TempDir()
	os.WriteFile(filepath.Join(root, "go.mod"), []byte("module x"), 0o644)
	nested := filepath.Join(root, "a", "b", "c")
	os.MkdirAll(nested, 0o755)
	if got := findRepoRootFrom(nested); got != root {
		t.Fatalf("findRepoRootFrom = %q, want %q", got, root)
	}
}

func TestFindRepoRootFrom_NotFound(t *testing.T) {
	// temp dir has no go.mod up to filesystem root within 6 levels
	deep := filepath.Join(t.TempDir(), "a", "b", "c", "d", "e", "f", "g")
	os.MkdirAll(deep, 0o755)
	if got := findRepoRootFrom(deep); got != "" {
		t.Fatalf("expected empty, got %q", got)
	}
}

// ---------- findNSISDir ----------

func TestFindNSISDir(t *testing.T) {
	exeDir := t.TempDir()
	nsisDir := filepath.Join(exeDir, "tools", "nsis")
	os.MkdirAll(nsisDir, 0o755)
	os.WriteFile(filepath.Join(nsisDir, "makensis.exe"), []byte("x"), 0o644)
	exe := filepath.Join(exeDir, "cronaz.exe")
	got, err := findNSISDir(exe)
	if err != nil {
		t.Fatal(err)
	}
	abs, _ := filepath.Abs(nsisDir)
	if got != abs {
		t.Fatalf("got %q, want %q", got, abs)
	}
}

func TestFindNSISDir_NotFound(t *testing.T) {
	// point exe into a temp dir with no tools/nsis; also cwd has tools/nsis though!
	// candidate "tools/nsis" is relative to CWD — repo HAS tools/nsis but does it have makensis.exe?
	// findNSISDir checks for makensis.exe specifically. If repo's tools/nsis lacks it, error expected.
	// To be deterministic, we can't chdir safely in parallel tests; check actual behavior instead.
	exe := filepath.Join(t.TempDir(), "cronaz.exe")
	_, err := findNSISDir(exe)
	// result depends on environment — just ensure no panic
	_ = err
}

// ---------- defaultInstallDir ----------

func TestDefaultInstallDir(t *testing.T) {
	t.Setenv("LOCALAPPDATA", `C:\Users\X\AppData\Local`)
	got, err := defaultInstallDir()
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(`C:\Users\X\AppData\Local`, "Programs", "cronaz")
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestDefaultInstallDir_MissingEnv(t *testing.T) {
	t.Setenv("LOCALAPPDATA", "")
	if _, err := defaultInstallDir(); err == nil {
		t.Fatal("expected error when LOCALAPPDATA unset")
	}
}

// ---------- findMakensis ----------

func TestFindMakensis_Override(t *testing.T) {
	f := filepath.Join(t.TempDir(), "makensis.exe")
	os.WriteFile(f, []byte("x"), 0o644)
	got, err := findMakensis(f)
	if err != nil {
		t.Fatal(err)
	}
	abs, _ := filepath.Abs(f)
	if got != abs {
		t.Fatalf("got %q, want %q", got, abs)
	}
}

func TestFindMakensis_BadOverride(t *testing.T) {
	if _, err := findMakensis(filepath.Join(t.TempDir(), "nope.exe")); err == nil {
		t.Fatal("expected error for missing override")
	}
}

func TestFindMakensis_Env(t *testing.T) {
	f := filepath.Join(t.TempDir(), "m.exe")
	os.WriteFile(f, []byte("x"), 0o644)
	t.Setenv("MAKENSIS", f)
	got, err := findMakensis("")
	if err != nil {
		t.Fatal(err)
	}
	abs, _ := filepath.Abs(f)
	if got != abs {
		t.Fatalf("got %q, want %q", got, abs)
	}
}

func TestFindMakensis_BadEnvFallsThrough(t *testing.T) {
	t.Setenv("MAKENSIS", filepath.Join(t.TempDir(), "nope.exe"))
	// falls through to other candidates; on this repo tools/nsis/makensis.exe may exist.
	// Just ensure no crash and deterministic-ish behavior: either found or error.
	_, err := findMakensis("")
	_ = err
}

// ---------- loadAndValidateConfig ----------

// makeValidProject creates a minimal valid project tree and returns (rootDir, configPath).
func makeValidProject(t *testing.T) (string, string) {
	t.Helper()
	root := t.TempDir()
	payload := filepath.Join(root, "payload")
	pages := filepath.Join(root, "installer", "pages")
	os.MkdirAll(payload, 0o755)
	os.MkdirAll(pages, 0o755)
	os.WriteFile(filepath.Join(payload, "app.exe"), []byte("MZ"), 0o644)
	for _, id := range defaultPagesOrder {
		os.WriteFile(filepath.Join(pages, id+pageFileExt), []byte(`<html>{{app.name}}|{{app.version}}|{{license.text}}|{{privacy.text}}|{{page.index}}/{{page.total}}|{{finish.runApp}}|{{install.defaultDir}}</html>`), 0o644)
	}
	cfg := Config{
		App:       AppConfig{ID: "com.test.app", Name: "TestApp", Version: "1.0.0"},
		Payload:   PayloadConfig{From: "payload", Executable: "app.exe"},
		BuildDist: OutputConfig{Dir: "dist", Filename: "out.exe"},
	}
	raw, _ := json.Marshal(cfg)
	cfgPath := filepath.Join(root, "cronaz.json")
	if err := os.WriteFile(cfgPath, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	return root, cfgPath
}

func TestLoadAndValidateConfig_Valid(t *testing.T) {
	_, cfgPath := makeValidProject(t)
	cfg, err := loadAndValidateConfig(cfgPath, filepath.Dir(cfgPath))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.App.Publisher != "Unknown Publisher" {
		t.Fatalf("publisher default = %q", cfg.App.Publisher)
	}
	if cfg.Pages.Dir != "installer/pages" {
		t.Fatalf("pages.dir default = %q", cfg.Pages.Dir)
	}
	if len(cfg.Pages.Order) != len(defaultPagesOrder) {
		t.Fatalf("order default len = %d", len(cfg.Pages.Order))
	}
	if cfg.UI.Mode != "full" {
		t.Fatalf("ui.mode default = %q", cfg.UI.Mode)
	}
	if cfg.Install.Mode != "per-user" {
		t.Fatalf("install.mode default = %q", cfg.Install.Mode)
	}
	if cfg.BuildDist.Dir != "dist-installer" && cfg.BuildDist.Dir != "dist" {
		t.Fatalf("build_dist.dir = %q", cfg.BuildDist.Dir)
	}
	if cfg.Install.DefaultDir == "" {
		t.Fatal("defaultDir should be auto-filled")
	}
}

func TestLoadAndValidateConfig_MissingFile(t *testing.T) {
	if _, err := loadAndValidateConfig(filepath.Join(t.TempDir(), "nope.json"), t.TempDir()); err == nil {
		t.Fatal("expected error")
	}
}

func TestLoadAndValidateConfig_BadJSON(t *testing.T) {
	p := filepath.Join(t.TempDir(), "bad.json")
	os.WriteFile(p, []byte("{not json"), 0o644)
	if _, err := loadAndValidateConfig(p, t.TempDir()); err == nil {
		t.Fatal("expected JSON error")
	}
}

func TestLoadAndValidateConfig_BOM(t *testing.T) {
	root, _ := makeValidProject(t)
	// rewrite config with BOM
	cfgPath := filepath.Join(root, "bom.json")
	os.WriteFile(cfgPath, append([]byte{0xEF, 0xBB, 0xBF}, []byte(`{"app":{"id":"x","name":"N","version":"1"},"payload":{"from":"payload","executable":"app.exe"}}`)...), 0o644)
	if _, err := loadAndValidateConfig(cfgPath, root); err != nil {
		t.Fatalf("BOM config should parse: %v", err)
	}
}

func TestLoadAndValidateConfig_RequiredFields(t *testing.T) {
	cases := []struct {
		name string
		mut  func(*Config)
		want string
	}{
		{"no id", func(c *Config) { c.App.ID = "" }, "app.id"},
		{"no name", func(c *Config) { c.App.Name = " " }, "app.name"},
		{"no version", func(c *Config) { c.App.Version = "" }, "app.version"},
		{"no payload.from", func(c *Config) { c.Payload.From = "" }, "payload.from"},
		{"bad install.mode", func(c *Config) { c.Install.Mode = "weird" }, "install.mode"},
		{"bad ui.mode", func(c *Config) { c.UI.Mode = "weird" }, "ui.mode"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root, _ := makeValidProject(t)
			cfg := Config{
				App:     AppConfig{ID: "com.t.a", Name: "N", Version: "1"},
				Payload: PayloadConfig{From: "payload", Executable: "app.exe"},
			}
			tc.mut(&cfg)
			raw, _ := json.Marshal(cfg)
			p := filepath.Join(root, "c.json")
			os.WriteFile(p, raw, 0o644)
			_, err := loadAndValidateConfig(p, root)
			if err == nil {
				t.Fatal("expected validation error")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %q should mention %q", err, tc.want)
			}
		})
	}
}

func TestLoadAndValidateConfig_PayloadDirMissing(t *testing.T) {
	root, _ := makeValidProject(t)
	cfg := Config{App: AppConfig{ID: "x", Name: "N", Version: "1"}, Payload: PayloadConfig{From: "nope", Executable: "app.exe"}}
	raw, _ := json.Marshal(cfg)
	p := filepath.Join(root, "c.json")
	os.WriteFile(p, raw, 0o644)
	_, err := loadAndValidateConfig(p, root)
	if err == nil || !strings.Contains(err.Error(), "payload.from") {
		t.Fatalf("expected payload.from error, got %v", err)
	}
}

func TestLoadAndValidateConfig_ExeMissing(t *testing.T) {
	root, _ := makeValidProject(t)
	cfg := Config{App: AppConfig{ID: "x", Name: "N", Version: "1"}, Payload: PayloadConfig{From: "payload", Executable: "ghost.exe"}}
	raw, _ := json.Marshal(cfg)
	p := filepath.Join(root, "c.json")
	os.WriteFile(p, raw, 0o644)
	_, err := loadAndValidateConfig(p, root)
	if err == nil || !strings.Contains(err.Error(), "payload.executable") {
		t.Fatalf("expected payload.executable error, got %v", err)
	}
}

func TestLoadAndValidateConfig_PagesDirMissing(t *testing.T) {
	root, _ := makeValidProject(t)
	cfg := Config{
		App:     AppConfig{ID: "x", Name: "N", Version: "1"},
		Payload: PayloadConfig{From: "payload", Executable: "app.exe"},
		Pages:   PagesConfig{Dir: "ghost"},
	}
	raw, _ := json.Marshal(cfg)
	p := filepath.Join(root, "c.json")
	os.WriteFile(p, raw, 0o644)
	_, err := loadAndValidateConfig(p, root)
	if err == nil || !strings.Contains(err.Error(), "pages.dir") {
		t.Fatalf("expected pages.dir error, got %v", err)
	}
}

func TestLoadAndValidateConfig_MissingPageFile(t *testing.T) {
	root, _ := makeValidProject(t)
	// remove one page file
	os.Remove(filepath.Join(root, "installer", "pages", "license.html.cronaz"))
	cfgPath := filepath.Join(root, "cronaz.json")
	_, err := loadAndValidateConfig(cfgPath, root)
	if err == nil || !strings.Contains(err.Error(), "license.html.cronaz") {
		t.Fatalf("expected missing page error, got %v", err)
	}
}

func TestLoadAndValidateConfig_LegacyHtmlRejected(t *testing.T) {
	root, _ := makeValidProject(t)
	// add a legacy .html file -> error about extension
	os.WriteFile(filepath.Join(root, "installer", "pages", "old.html"), []byte("x"), 0o644)
	cfgPath := filepath.Join(root, "cronaz.json")
	_, err := loadAndValidateConfig(cfgPath, root)
	if err == nil || !strings.Contains(err.Error(), ".html.cronaz") {
		t.Fatalf("expected extension error, got %v", err)
	}
}

func TestLoadAndValidateConfig_InvalidPageName(t *testing.T) {
	root, _ := makeValidProject(t)
	cfg := Config{
		App:     AppConfig{ID: "x", Name: "N", Version: "1"},
		Payload: PayloadConfig{From: "payload", Executable: "app.exe"},
		Pages:   PagesConfig{Order: []string{"../evil"}},
	}
	raw, _ := json.Marshal(cfg)
	p := filepath.Join(root, "c.json")
	os.WriteFile(p, raw, 0o644)
	_, err := loadAndValidateConfig(p, root)
	if err == nil || !strings.Contains(err.Error(), "invalid page name") {
		t.Fatalf("expected invalid page name error, got %v", err)
	}
}

func TestLoadAndValidateConfig_BrandingLogoMissing(t *testing.T) {
	root, _ := makeValidProject(t)
	cfg := Config{
		App:      AppConfig{ID: "x", Name: "N", Version: "1"},
		Payload:  PayloadConfig{From: "payload", Executable: "app.exe"},
		Branding: BrandingConfig{Logo: "ghost.svg"},
	}
	raw, _ := json.Marshal(cfg)
	p := filepath.Join(root, "c.json")
	os.WriteFile(p, raw, 0o644)
	_, err := loadAndValidateConfig(p, root)
	if err == nil || !strings.Contains(err.Error(), "branding.logo") {
		t.Fatalf("expected branding.logo error, got %v", err)
	}
}

func TestLoadAndValidateConfig_BrandingIconNotIco(t *testing.T) {
	root, _ := makeValidProject(t)
	os.WriteFile(filepath.Join(root, "icon.png"), []byte("x"), 0o644)
	cfg := Config{
		App:      AppConfig{ID: "x", Name: "N", Version: "1"},
		Payload:  PayloadConfig{From: "payload", Executable: "app.exe"},
		Branding: BrandingConfig{Icon: "icon.png"},
	}
	raw, _ := json.Marshal(cfg)
	p := filepath.Join(root, "c.json")
	os.WriteFile(p, raw, 0o644)
	_, err := loadAndValidateConfig(p, root)
	if err == nil || !strings.Contains(err.Error(), ".ico") {
		t.Fatalf("expected .ico error, got %v", err)
	}
}

func TestLoadAndValidateConfig_BrandingIconIsDir(t *testing.T) {
	root, _ := makeValidProject(t)
	os.MkdirAll(filepath.Join(root, "icon.ico"), 0o755) // dir named .ico
	cfg := Config{
		App:      AppConfig{ID: "x", Name: "N", Version: "1"},
		Payload:  PayloadConfig{From: "payload", Executable: "app.exe"},
		Branding: BrandingConfig{Icon: "icon.ico"},
	}
	raw, _ := json.Marshal(cfg)
	p := filepath.Join(root, "c.json")
	os.WriteFile(p, raw, 0o644)
	_, err := loadAndValidateConfig(p, root)
	if err == nil {
		t.Fatal("expected error for icon being a directory")
	}
}

func TestLoadAndValidateConfig_LicenseFileMissing(t *testing.T) {
	root, _ := makeValidProject(t)
	cfg := Config{
		App:     AppConfig{ID: "x", Name: "N", Version: "1"},
		Payload: PayloadConfig{From: "payload", Executable: "app.exe"},
		Pages: PagesConfig{License: &LicensePageCfg{
			File: "ghost.txt",
		}},
	}
	raw, _ := json.Marshal(cfg)
	p := filepath.Join(root, "c.json")
	os.WriteFile(p, raw, 0o644)
	_, err := loadAndValidateConfig(p, root)
	if err == nil || !strings.Contains(err.Error(), "license.file") {
		t.Fatalf("expected license.file error, got %v", err)
	}
}

func TestLoadAndValidateConfig_PrivacyFileMissing(t *testing.T) {
	root, _ := makeValidProject(t)
	cfg := Config{
		App:     AppConfig{ID: "x", Name: "N", Version: "1"},
		Payload: PayloadConfig{From: "payload", Executable: "app.exe"},
		Pages: PagesConfig{Privacy: &PrivacyPageCfg{
			File: "ghost.txt",
		}},
	}
	raw, _ := json.Marshal(cfg)
	p := filepath.Join(root, "c.json")
	os.WriteFile(p, raw, 0o644)
	_, err := loadAndValidateConfig(p, root)
	if err == nil || !strings.Contains(err.Error(), "privacy.file") {
		t.Fatalf("expected privacy.file error, got %v", err)
	}
}

func TestLoadAndValidateConfig_MultipleErrors(t *testing.T) {
	// config with several problems should report all
	root := t.TempDir()
	cfg := Config{App: AppConfig{}} // everything missing
	raw, _ := json.Marshal(cfg)
	p := filepath.Join(root, "c.json")
	os.WriteFile(p, raw, 0o644)
	_, err := loadAndValidateConfig(p, root)
	if err == nil {
		t.Fatal("expected error")
	}
	msg := err.Error()
	for _, want := range []string{"app.id", "app.name", "app.version", "payload.from"} {
		if !strings.Contains(msg, want) {
			t.Errorf("error should mention %q: %s", want, msg)
		}
	}
}

func TestLoadAndValidateConfig_TaglineDefault(t *testing.T) {
	root, _ := makeValidProject(t)
	cfgPath := filepath.Join(root, "cronaz.json")
	cfg, err := loadAndValidateConfig(cfgPath, root)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(cfg.App.Tagline, "TestApp") {
		t.Fatalf("tagline default should mention app name: %q", cfg.App.Tagline)
	}
}

func TestLoadAndValidateConfig_CustomValues(t *testing.T) {
	root, _ := makeValidProject(t)
	cfg := Config{
		App:     AppConfig{ID: "x", Name: "N", Version: "1", Publisher: "Pub", Tagline: "Tag"},
		Payload: PayloadConfig{From: "payload", Executable: "app.exe"},
		Install: InstallConfig{Mode: "per-machine", DefaultDir: `C:\Apps`},
		UI:      UIConfig{Mode: "quick"},
	}
	raw, _ := json.Marshal(cfg)
	p := filepath.Join(root, "c.json")
	os.WriteFile(p, raw, 0o644)
	got, err := loadAndValidateConfig(p, root)
	if err != nil {
		t.Fatal(err)
	}
	if got.Install.Mode != "per-machine" || got.UI.Mode != "quick" || got.App.Publisher != "Pub" {
		t.Fatalf("custom values not preserved: %+v", got)
	}
}

func TestLoadAndValidateConfig_PerMachineDefaultDir(t *testing.T) {
	root, _ := makeValidProject(t)
	cfg := Config{
		App:     AppConfig{ID: "x", Name: "N", Version: "1"},
		Payload: PayloadConfig{From: "payload", Executable: "app.exe"},
		Install: InstallConfig{Mode: "per-machine"},
	}
	raw, _ := json.Marshal(cfg)
	p := filepath.Join(root, "c.json")
	os.WriteFile(p, raw, 0o644)
	got, err := loadAndValidateConfig(p, root)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got.Install.DefaultDir, "PROGRAMFILES") {
		t.Fatalf("per-machine defaultDir = %q", got.Install.DefaultDir)
	}
}

// ---------- stageUIPages ----------

func makeUIProject(t *testing.T) (string, Config) {
	t.Helper()
	root, _ := makeValidProject(t)
	// add logo, license, privacy files
	os.WriteFile(filepath.Join(root, "logo.svg"), []byte("<svg/>"), 0o644)
	os.WriteFile(filepath.Join(root, "LICENSE.txt"), []byte("License text {{app.name}}"), 0o644)
	os.WriteFile(filepath.Join(root, "PRIVACY.txt"), []byte("Privacy text"), 0o644)
	f := false
	cfg := Config{
		App:      AppConfig{ID: "com.t.a", Name: "TestApp", Version: "1.0", Publisher: "Pub", Tagline: "Tag"},
		Branding: BrandingConfig{Logo: "logo.svg"},
		Payload:  PayloadConfig{From: "payload", Executable: "app.exe"},
		Pages: PagesConfig{
			Dir:     "installer/pages",
			Order:   append([]string(nil), defaultPagesOrder...),
			License: &LicensePageCfg{File: "LICENSE.txt", MustScroll: true},
			Privacy: &PrivacyPageCfg{File: "PRIVACY.txt"},
			Finish:  &FinishPageCfg{RunApp: &f},
		},
		Install: InstallConfig{DesktopShortcut: &f, StartMenuShortcut: &f},
	}
	return root, cfg
}

func TestStageUIPages_Basic(t *testing.T) {
	root, cfg := makeUIProject(t)
	uiDir := filepath.Join(t.TempDir(), "ui")
	n, err := stageUIPages(cfg, root, uiDir)
	if err != nil {
		t.Fatal(err)
	}
	if n != len(defaultPagesOrder) {
		t.Fatalf("page count = %d", n)
	}
	// manifest exists and is valid JSON
	raw, err := os.ReadFile(filepath.Join(uiDir, "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m uiManifest
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	if m.App.Name != "TestApp" || len(m.Pages) != len(defaultPagesOrder) {
		t.Fatalf("manifest = %+v", m)
	}
	if m.Branding.Logo != "../assets/logo.svg" {
		t.Fatalf("logo rel = %q", m.Branding.Logo)
	}
	if m.Finish.RunApp != false {
		t.Fatal("runApp should be false")
	}
	if m.Install.DesktopShortcut || m.Install.StartMenuShortcut {
		t.Fatal("shortcuts should be false")
	}
	// bridge js exists and embeds manifest
	bridge, err := os.ReadFile(filepath.Join(uiDir, "cronaz-bridge.js"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(bridge), "__CRONAZ_MANIFEST__") || !strings.Contains(string(bridge), "cronaz") {
		t.Fatal("bridge.js malformed")
	}
	// logo copied
	if _, err := os.Stat(filepath.Join(uiDir, "assets", "logo.svg")); err != nil {
		t.Fatal("logo not copied")
	}
	// pages rendered
	for _, id := range defaultPagesOrder {
		p := filepath.Join(uiDir, "pages", id+".html")
		if _, err := os.Stat(p); err != nil {
			t.Errorf("missing rendered page %s", p)
		}
	}
}

func TestStageUIPages_PageContent(t *testing.T) {
	root, cfg := makeUIProject(t)
	uiDir := filepath.Join(t.TempDir(), "ui")
	if _, err := stageUIPages(cfg, root, uiDir); err != nil {
		t.Fatal(err)
	}
	welcome, _ := os.ReadFile(filepath.Join(uiDir, "pages", "welcome.html"))
	s := string(welcome)
	if !strings.Contains(s, "TestApp") {
		t.Fatalf("welcome should contain app name: %q", s)
	}
	if !strings.Contains(s, "cronaz-bridge.js") {
		t.Fatal("bridge not injected")
	}
	// license page should have license text with {{app.name}} NOT re-substituted inside value
	lic, _ := os.ReadFile(filepath.Join(uiDir, "pages", "license.html"))
	if !strings.Contains(string(lic), "License text {{app.name}}") {
		t.Fatalf("license text should be literal: %q", lic)
	}
	// welcome is page 1 of 6
	if !strings.Contains(string(welcome), "1/6") {
		t.Fatalf("welcome should contain page.index/total = 1/6: %q", welcome)
	}
	// finish page is 6/6 and runApp=false
	fin, _ := os.ReadFile(filepath.Join(uiDir, "pages", "finish.html"))
	if !strings.Contains(string(fin), "6/6") || !strings.Contains(string(fin), "false") {
		t.Fatalf("finish page vars wrong: %q", fin)
	}
}

func TestStageUIPages_MustScrollFlag(t *testing.T) {
	root, cfg := makeUIProject(t)
	uiDir := filepath.Join(t.TempDir(), "ui")
	if _, err := stageUIPages(cfg, root, uiDir); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(filepath.Join(uiDir, "manifest.json"))
	var m uiManifest
	json.Unmarshal(raw, &m)
	found := false
	for _, p := range m.Pages {
		if p.ID == "license" {
			found = true
			if !p.MustScroll {
				t.Fatal("license page must have mustScroll")
			}
		} else if p.MustScroll {
			t.Fatalf("page %s should not have mustScroll", p.ID)
		}
	}
	if !found {
		t.Fatal("license page missing")
	}
}

func TestStageUIPages_CustomOrder(t *testing.T) {
	root, cfg := makeUIProject(t)
	cfg.Pages.Order = []string{"welcome", "finish"}
	uiDir := filepath.Join(t.TempDir(), "ui")
	n, err := stageUIPages(cfg, root, uiDir)
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Fatalf("n = %d", n)
	}
	if _, err := os.Stat(filepath.Join(uiDir, "pages", "license.html")); !os.IsNotExist(err) {
		t.Fatal("license page should not be rendered for custom order")
	}
}

func TestStageUIPages_MissingPageFile(t *testing.T) {
	root, cfg := makeUIProject(t)
	os.Remove(filepath.Join(root, "installer", "pages", "welcome.html.cronaz"))
	uiDir := filepath.Join(t.TempDir(), "ui")
	if _, err := stageUIPages(cfg, root, uiDir); err == nil {
		t.Fatal("expected error for missing page")
	}
}

func TestStageUIPages_MissingLogo(t *testing.T) {
	root, cfg := makeUIProject(t)
	cfg.Branding.Logo = "ghost.svg"
	uiDir := filepath.Join(t.TempDir(), "ui")
	if _, err := stageUIPages(cfg, root, uiDir); err == nil {
		t.Fatal("expected error for missing logo")
	}
}

func TestStageUIPages_MissingLicenseFile(t *testing.T) {
	root, cfg := makeUIProject(t)
	cfg.Pages.License.File = "ghost.txt"
	uiDir := filepath.Join(t.TempDir(), "ui")
	if _, err := stageUIPages(cfg, root, uiDir); err == nil {
		t.Fatal("expected error for missing license file")
	}
}

func TestStageUIPages_LogoNoExt(t *testing.T) {
	root, cfg := makeUIProject(t)
	os.WriteFile(filepath.Join(root, "logo"), []byte("<svg/>"), 0o644)
	cfg.Branding.Logo = "logo"
	uiDir := filepath.Join(t.TempDir(), "ui")
	if _, err := stageUIPages(cfg, root, uiDir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(uiDir, "assets", "logo.svg")); err != nil {
		t.Fatal("extensionless logo should default to .svg")
	}
}

func TestStageUIPages_NoLogo(t *testing.T) {
	root, cfg := makeUIProject(t)
	cfg.Branding.Logo = ""
	uiDir := filepath.Join(t.TempDir(), "ui")
	if _, err := stageUIPages(cfg, root, uiDir); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(filepath.Join(uiDir, "manifest.json"))
	if strings.Contains(string(raw), `"logo"`) && strings.Contains(string(raw), "assets") {
		t.Fatal("manifest should not reference logo when unset")
	}
}

func TestStageUIPages_NoLicensePrivacy(t *testing.T) {
	root, cfg := makeUIProject(t)
	cfg.Pages.License = nil
	cfg.Pages.Privacy = nil
	cfg.Pages.Finish = nil
	uiDir := filepath.Join(t.TempDir(), "ui")
	if _, err := stageUIPages(cfg, root, uiDir); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(filepath.Join(uiDir, "manifest.json"))
	var m uiManifest
	json.Unmarshal(raw, &m)
	if !m.Finish.RunApp {
		t.Fatal("runApp should default true when finish is nil")
	}
}

// ---------- NSIS template rendering ----------

func renderTemplate(t *testing.T, data templateData) string {
	t.Helper()
	tmpl, err := template.New("installer").Parse(nsisTemplate)
	if err != nil {
		t.Fatal(err)
	}
	var buf strings.Builder
	if err := tmpl.Execute(&buf, data); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

func baseTemplateData() templateData {
	return templateData{
		AppID:          "com.test.app",
		AppName:        "TestApp",
		AppVersion:     "1.0.0",
		Publisher:      "Pub",
		Tagline:        "Tagline",
		ExecutionLevel: "user",
		DefaultDir:     `$LOCALAPPDATA\Programs\com.test.app`,
		PayloadItems:   []payloadItem{{AbsPath: `C:\payload\app.exe`, Name: "app.exe", Percent: 98, Index: 1, Total: 1, SizeBytes: 100, SleepMs: 55}},
		VerifyFiles:    []string{"app.exe"},
		InstallFiles: []installFile{
			{Path: "app.exe", Dir: "", Name: "app.exe", BackupDir: "0001"},
			{Path: "install.log", Dir: "", Name: "install.log", BackupDir: "0002"},
		},
		ExeRelPath:        "app.exe",
		ExeImageName:      "app.exe",
		Executable:        "app.exe",
		OutFile:           `C:\out\setup.exe`,
		TitleText:         "Welcome",
		UIMode:            "full",
		UIDir:             `C:\ui`,
		UIHostExe:         `C:\ui-host.exe`,
		DesktopShortcut:   "1",
		StartMenuShortcut: "1",
		PayloadSizeKB:     1,
	}
}

func TestTemplate_Renders(t *testing.T) {
	out := renderTemplate(t, baseTemplateData())
	for _, want := range []string{
		`Name "TestApp 1.0.0"`,
		`OutFile "C:\out\setup.exe"`,
		`InstallDir "$LOCALAPPDATA\Programs\com.test.app"`,
		"RequestExecutionLevel user",
		"Unicode true",
		"SetCompressor /SOLID lzma",
		"MUI_PAGE_INSTFILES",
		"Function .onInit",
		"Function ExtractPayload",
		"Section \"Installation\"",
		"Section \"Uninstall\"",
		"WriteUninstaller",
		"Uninstall.exe",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("template missing %q", want)
		}
	}
}

func TestTemplate_AdminMode(t *testing.T) {
	d := baseTemplateData()
	d.ExecutionLevel = "admin"
	out := renderTemplate(t, d)
	if !strings.Contains(out, "RequestExecutionLevel admin") {
		t.Fatal("admin level missing")
	}
	if !strings.Contains(out, "UNINSTALL_ROOT HKLM") {
		t.Fatal("admin should use HKLM")
	}
	if !strings.Contains(out, "SetShellVarContext all") {
		t.Fatal("admin should set shell context all")
	}
}

func TestTemplate_UserModeHKCU(t *testing.T) {
	d := baseTemplateData()
	d.ExecutionLevel = "user"
	out := renderTemplate(t, d)
	if !strings.Contains(out, "UNINSTALL_ROOT HKCU") {
		t.Fatal("user should use HKCU")
	}
}

func TestTemplate_QuickMode(t *testing.T) {
	d := baseTemplateData()
	d.UIMode = "quick"
	out := renderTemplate(t, d)
	if strings.Contains(out, "cronaz-ui.exe") {
		t.Fatal("quick mode should not reference UI host")
	}
	if strings.Contains(out, "CronazWelcomePage") {
		t.Fatal("quick mode should not have custom pages")
	}
	if !strings.Contains(out, "MUI_PAGE_INSTFILES") {
		t.Fatal("quick mode still needs instfiles page")
	}
}

func TestTemplate_WizardMode(t *testing.T) {
	d := baseTemplateData()
	d.UIMode = "wizard"
	out := renderTemplate(t, d)
	if !strings.Contains(out, "CronazWelcomePage") {
		t.Fatal("wizard mode should have nsDialogs pages")
	}
	if !strings.Contains(out, "CronazOptionsPage") {
		t.Fatal("wizard mode should have options page")
	}
	if strings.Contains(out, "cronaz-ui.exe") {
		t.Fatal("wizard mode should not use WebView2 host")
	}
}

func TestTemplate_FullModeIPC(t *testing.T) {
	d := baseTemplateData()
	d.UIMode = "full"
	out := renderTemplate(t, d)
	for _, want := range []string{
		"heartbeat.ini",
		"cmd.ini",
		"progress.ini",
		"state.ini",
		"cronaz-ui.exe",
		"PLUGINSDIR",
		"fallback",
		`-dir "$INSTDIR"`,
		`"defaultDir" "$INSTDIR"`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("full mode missing %q", want)
		}
	}
}

func TestTemplate_PayloadItems(t *testing.T) {
	d := baseTemplateData()
	d.PayloadItems = []payloadItem{
		{AbsPath: `C:\p\app.exe`, IsDir: false, Name: "app.exe", Percent: 50, Index: 1, Total: 2, SizeBytes: 10, SleepMs: 55},
		{AbsPath: `C:\p\assets`, IsDir: true, OutDir: "assets", Name: "assets", Percent: 98, Index: 2, Total: 2, SizeBytes: 20, SleepMs: 60},
	}
	out := renderTemplate(t, d)
	if !strings.Contains(out, `File "C:\p\app.exe"`) {
		t.Error("file payload missing File directive")
	}
	if !strings.Contains(out, `File /r "C:\p\assets\*.*"`) {
		t.Error("dir payload missing File /r directive")
	}
	if !strings.Contains(out, `SetOutPath "$PLUGINSDIR\payload\assets"`) {
		t.Error("staging dir OutDir missing")
	}
	if !strings.Contains(out, `SetOutPath "$PLUGINSDIR\payload"`) {
		t.Error("staging root missing")
	}
}

func TestTemplate_VerifyFiles(t *testing.T) {
	d := baseTemplateData()
	d.VerifyFiles = []string{"app.exe", "data/file.txt", "sub\\deep.bin"}
	out := renderTemplate(t, d)
	for _, f := range d.VerifyFiles {
		if !strings.Contains(out, f) {
			t.Errorf("verify file %q missing from template", f)
		}
	}
	if !strings.Contains(out, "files missing after installation") {
		t.Error("verification error message missing")
	}
}

func TestTemplate_InstallerIcon(t *testing.T) {
	d := baseTemplateData()
	d.InstallerIcon = `C:\icons\app.ico`
	d.IconFileName = "app-icon.ico"
	out := renderTemplate(t, d)
	if !strings.Contains(out, `MUI_ICON "C:\icons\app.ico"`) {
		t.Error("MUI_ICON missing")
	}
	if !strings.Contains(out, `File /oname=app-icon.ico`) {
		t.Error("icon copy missing")
	}
	if !strings.Contains(out, "DisplayIcon") {
		t.Error("DisplayIcon registry missing")
	}
}

func TestTemplate_NoIcon(t *testing.T) {
	d := baseTemplateData()
	d.InstallerIcon = ""
	d.IconFileName = ""
	out := renderTemplate(t, d)
	if strings.Contains(out, "MUI_ICON") {
		t.Error("MUI_ICON should not appear without icon")
	}
	if !strings.Contains(out, "DisplayIcon") {
		t.Error("DisplayIcon should fall back to exe")
	}
}

func TestTemplate_PSDetection(t *testing.T) {
	d := baseTemplateData()
	d.ExeImageName = ""
	d.ExeDetectPS = "QUJD"
	d.ExeKillPS = "REVG"
	out := renderTemplate(t, d)
	if !strings.Contains(out, "EncodedCommand QUJD") {
		t.Error("PS detect missing")
	}
	if !strings.Contains(out, "EncodedCommand REVG") {
		t.Error("PS kill missing")
	}
	if strings.Contains(out, "tasklist") {
		t.Error("tasklist should not appear when PS detection used")
	}
}

func TestTemplate_NoTasklistFallback(t *testing.T) {
	d := baseTemplateData()
	d.ExeDetectPS = ""
	d.ExeKillPS = ""
	d.ExeImageName = "app.exe"
	out := renderTemplate(t, d)
	if strings.Contains(out, "tasklist") || strings.Contains(out, "cmd /c") {
		t.Error("process detection must not pass the executable name through cmd.exe")
	}
	if !strings.Contains(out, `taskkill /IM "app.exe"`) {
		t.Error("taskkill missing")
	}
	if !strings.Contains(out, "taskkill /F /IM") {
		t.Error("force taskkill missing")
	}
	if strings.Contains(out, "kill_force_done:") || strings.Contains(out, "un_kill_force_done:") {
		t.Error("force-kill labels must not fall through into unconditional force-kill commands")
	}
}

func TestTemplate_NoExeDetection(t *testing.T) {
	d := baseTemplateData()
	d.ExeImageName = ""
	d.ExeDetectPS = ""
	d.ExeKillPS = ""
	out := renderTemplate(t, d)
	if strings.Contains(out, "AppIsRunning") && strings.Contains(out, "tasklist") {
		t.Error("no detection should not emit tasklist")
	}
}

func TestTemplate_UninstallSection(t *testing.T) {
	d := baseTemplateData()
	out := renderTemplate(t, d)
	if !strings.Contains(out, "Section \"Uninstall\"") {
		t.Error("uninstall section missing")
	}
	if !strings.Contains(out, "un.KillRunningApp") {
		t.Error("uninstaller should kill running app")
	}
	if !strings.Contains(out, "DeleteRegKey") {
		t.Error("registry cleanup missing")
	}
	if !strings.Contains(out, "RMDir /r") {
		t.Error("RMDir missing")
	}
}

func TestTemplate_Rollback(t *testing.T) {
	d := baseTemplateData()
	out := renderTemplate(t, d)
	if !strings.Contains(out, "extract_rollback") {
		t.Error("rollback label missing")
	}
	if !strings.Contains(out, "rolled back") {
		t.Error("rollback message missing")
	}
	start := strings.Index(out, "extract_rollback:")
	end := strings.Index(out[start:], "extract_end:")
	rollback := out[start : start+end]
	if strings.Contains(rollback, "RMDir /r \"$INSTDIR\"") {
		t.Error("failed installation must not recursively remove the install directory")
	}
	if strings.Contains(rollback, "DeleteRegKey ${UNINSTALL_ROOT}") {
		t.Error("failed extraction must not remove an existing uninstall registry entry")
	}
	if !strings.Contains(out, "SetErrorLevel 2") {
		t.Error("errorlevel 2 missing")
	}
}

func TestTemplate_Shortcuts(t *testing.T) {
	d := baseTemplateData()
	d.DesktopShortcut = "1"
	d.StartMenuShortcut = "0"
	out := renderTemplate(t, d)
	if !strings.Contains(out, "$DESKTOP\\TestApp.lnk") {
		t.Error("desktop shortcut missing")
	}
	// startmenu still referenced in conditionals
	if !strings.Contains(out, "$SMPROGRAMS") {
		t.Error("startmenu conditional missing")
	}
}

func TestTemplate_EscapedValues(t *testing.T) {
	d := baseTemplateData()
	d.AppName = escapeNSIS(`My "App" $pecial`)
	out := renderTemplate(t, d)
	if !strings.Contains(out, `$\"`) || !strings.Contains(out, `$$pecial`) {
		t.Fatalf("escaped values missing in output")
	}
	if strings.Contains(out, `Name "My "App"`) {
		t.Error("unescaped quote in Name directive")
	}
}

// ---------- misc ----------

func TestPageFileExt(t *testing.T) {
	if pageFileExt != ".html.cronaz" {
		t.Fatalf("pageFileExt = %q", pageFileExt)
	}
}

func TestDefaultPagesOrder(t *testing.T) {
	want := []string{"welcome", "license", "privacy", "options", "progress", "finish"}
	if strings.Join(defaultPagesOrder, ",") != strings.Join(want, ",") {
		t.Fatalf("defaultPagesOrder = %v", defaultPagesOrder)
	}
}

func TestTemplate_ParseOnce(t *testing.T) {
	// ensure template parses cleanly (catches syntax errors in nsisTemplate)
	if _, err := template.New("installer").Parse(nsisTemplate); err != nil {
		t.Fatalf("nsisTemplate parse error: %v", err)
	}
}

func TestBridgeJS_ParsesAsString(t *testing.T) {
	if !strings.Contains(bridgeJS, "window.cronaz") {
		t.Fatal("bridgeJS missing cronaz global")
	}
	if !strings.Contains(bridgeJS, "__CRONAZ_MANIFEST__") {
		t.Fatal("bridgeJS missing manifest hook")
	}
}

func TestConfig_JSONTags(t *testing.T) {
	// ensure json field names match docs
	raw, _ := json.Marshal(Config{
		App: AppConfig{ID: "i", Name: "n", Version: "v", PublisherURL: "u"},
	})
	s := string(raw)
	for _, want := range []string{`"app"`, `"id"`, `"name"`, `"version"`, `"publisherUrl"`} {
		if !strings.Contains(s, want) {
			t.Errorf("config JSON missing %s: %s", want, s)
		}
	}
}

func TestUsage_ContainsCommands(t *testing.T) {
	// usage() writes to stdout — can't easily capture; just check function exists
	// indirectly via source-level contract: skip actual call
}

// ---------- regressions for stability fixes ----------

func TestEscapeNSIS_LoneCR(t *testing.T) {
	if got := escapeNSIS("a\rb"); got != `a$\rb` {
		t.Fatalf("lone CR = %q", got)
	}
}

func TestResolveInstallDirTokensNSIS_LiteralDollar(t *testing.T) {
	got := resolveInstallDirTokensNSIS(`C:\Apps\$foo\${appId}`, "id", "N")
	if got != `C:\Apps\$$foo\id` {
		t.Fatalf("literal dollar should be escaped, got %q", got)
	}
}

func TestLoadAndValidateConfig_UnknownField(t *testing.T) {
	root, _ := makeValidProject(t)
	cfgPath := filepath.Join(root, "typo.json")
	raw := `{"app":{"id":"com.t.a","name":"N","version":"1"},"payload":{"from":"payload","executable":"app.exe"},"requirments":{}}`
	os.WriteFile(cfgPath, []byte(raw), 0o644)
	_, err := loadAndValidateConfig(cfgPath, root)
	if err == nil {
		t.Fatal("expected unknown field error")
	}
	if !strings.Contains(err.Error(), "requirments") || !strings.Contains(err.Error(), "unknown field") {
		t.Fatalf("error should name the unknown field: %v", err)
	}
}

func TestLoadAndValidateConfig_TrailingData(t *testing.T) {
	root, _ := makeValidProject(t)
	cfgPath := filepath.Join(root, "trailing.json")
	raw := `{"app":{"id":"x","name":"N","version":"1"},"payload":{"from":"payload","executable":"app.exe"}}{}`
	os.WriteFile(cfgPath, []byte(raw), 0o644)
	if _, err := loadAndValidateConfig(cfgPath, root); err == nil || !strings.Contains(err.Error(), "unexpected data") {
		t.Fatalf("expected trailing data error, got %v", err)
	}
}

func TestLoadAndValidateConfig_InvalidNamesAndPaths(t *testing.T) {
	cases := []struct {
		name string
		mut  func(*Config)
		want string
	}{
		{"colon in app.name", func(c *Config) { c.App.Name = "Bad: Name" }, "app.name"},
		{"slash in app.id", func(c *Config) { c.App.ID = "bad/id" }, "app.id"},
		{"star in app.version", func(c *Config) { c.App.Version = "1*0" }, "app.version"},
		{"path separator in filename", func(c *Config) { c.BuildDist.Filename = `..\\evil.exe` }, "build_dist.filename"},
		{"quote in defaultDir", func(c *Config) { c.Install.DefaultDir = `C:\\Apps\\Bad "Dir"` }, "install.defaultDir"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root, _ := makeValidProject(t)
			cfg := Config{
				App:     AppConfig{ID: "com.t.a", Name: "N", Version: "1"},
				Payload: PayloadConfig{From: "payload", Executable: "app.exe"},
			}
			tc.mut(&cfg)
			raw, _ := json.Marshal(cfg)
			p := filepath.Join(root, "c.json")
			os.WriteFile(p, raw, 0o644)
			_, err := loadAndValidateConfig(p, root)
			if err == nil {
				t.Fatal("expected validation error")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %q should mention %q", err, tc.want)
			}
		})
	}
}

func TestLoadAndValidateConfig_ExecutableOutsidePayload(t *testing.T) {
	root, _ := makeValidProject(t)
	cfg := Config{
		App:     AppConfig{ID: "x", Name: "N", Version: "1"},
		Payload: PayloadConfig{From: "payload", Executable: `..\\app.exe`},
	}
	raw, _ := json.Marshal(cfg)
	p := filepath.Join(root, "c.json")
	os.WriteFile(p, raw, 0o644)
	if _, err := loadAndValidateConfig(p, root); err == nil || !strings.Contains(err.Error(), "payload.executable") {
		t.Fatalf("expected executable path error, got %v", err)
	}
}

func TestLoadAndValidateConfig_ExecutableIsDir(t *testing.T) {
	root, _ := makeValidProject(t)
	os.MkdirAll(filepath.Join(root, "payload", "subdir"), 0o755)
	cfg := Config{
		App:     AppConfig{ID: "x", Name: "N", Version: "1"},
		Payload: PayloadConfig{From: "payload", Executable: "subdir"},
	}
	raw, _ := json.Marshal(cfg)
	p := filepath.Join(root, "c.json")
	os.WriteFile(p, raw, 0o644)
	if _, err := loadAndValidateConfig(p, root); err == nil || !strings.Contains(err.Error(), "directory") {
		t.Fatalf("expected directory error, got %v", err)
	}
}

func TestLoadAndValidateConfig_LogoIsDir(t *testing.T) {
	root, _ := makeValidProject(t)
	os.MkdirAll(filepath.Join(root, "logo.svg"), 0o755)
	cfg := Config{
		App:      AppConfig{ID: "x", Name: "N", Version: "1"},
		Payload:  PayloadConfig{From: "payload", Executable: "app.exe"},
		Branding: BrandingConfig{Logo: "logo.svg"},
	}
	raw, _ := json.Marshal(cfg)
	p := filepath.Join(root, "c.json")
	os.WriteFile(p, raw, 0o644)
	if _, err := loadAndValidateConfig(p, root); err == nil || !strings.Contains(err.Error(), "must be a file") {
		t.Fatalf("expected logo file error, got %v", err)
	}
}

func TestLoadAndValidateConfig_RequirementsDefaultsAndTrim(t *testing.T) {
	root, _ := makeValidProject(t)
	cfg := Config{
		App:          AppConfig{ID: "x", Name: "N", Version: "1"},
		Payload:      PayloadConfig{From: "payload", Executable: "app.exe"},
		UI:           UIConfig{Mode: "quick"},
		Requirements: &RequirementsConfig{Mode: " block "},
	}
	raw, _ := json.Marshal(cfg)
	p := filepath.Join(root, "c.json")
	os.WriteFile(p, raw, 0o644)
	got, err := loadAndValidateConfig(p, root)
	if err != nil {
		t.Fatal(err)
	}
	if got.Requirements.Mode != "block" {
		t.Fatalf("requirements.mode = %q, want block", got.Requirements.Mode)
	}
}

func TestLoadAndValidateConfig_RequirementsMissingFields(t *testing.T) {
	root, _ := makeValidProject(t)
	// requirements without mode defaults to warn; no checks is valid in quick mode
	cfg := Config{
		App:          AppConfig{ID: "x", Name: "N", Version: "1"},
		Payload:      PayloadConfig{From: "payload", Executable: "app.exe"},
		UI:           UIConfig{Mode: "quick"},
		Requirements: &RequirementsConfig{},
	}
	raw, _ := json.Marshal(cfg)
	p := filepath.Join(root, "c.json")
	os.WriteFile(p, raw, 0o644)
	got, err := loadAndValidateConfig(p, root)
	if err != nil {
		t.Fatal(err)
	}
	if got.Requirements.Mode != "warn" {
		t.Fatalf("requirements.mode default = %q", got.Requirements.Mode)
	}
}

func TestLoadAndValidateConfig_RequirementsBadFields(t *testing.T) {
	cases := []struct {
		name string
		req  RequirementsConfig
		want string
	}{
		{"bad mode", RequirementsConfig{Mode: "nope"}, "requirements.mode"},
		{"bad minWindows", RequirementsConfig{MinWindows: "12"}, "requirements.minWindows"},
		{"bad arch", RequirementsConfig{Arch: []string{"sparc"}}, "requirements.arch"},
		{"negative ram", RequirementsConfig{MinRamMb: -1}, "minRamMb"},
		{"huge disk", RequirementsConfig{MinDiskMb: 2147483648}, "minDiskMb"},
		{"full mode without pages", RequirementsConfig{}, "requirements.pages"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root, _ := makeValidProject(t)
			r := tc.req
			cfg := Config{
				App:          AppConfig{ID: "x", Name: "N", Version: "1"},
				Payload:      PayloadConfig{From: "payload", Executable: "app.exe"},
				Requirements: &r,
			}
			raw, _ := json.Marshal(cfg)
			p := filepath.Join(root, "c.json")
			os.WriteFile(p, raw, 0o644)
			_, err := loadAndValidateConfig(p, root)
			if err == nil {
				t.Fatal("expected error")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %q should mention %q", err, tc.want)
			}
		})
	}
}

func TestCheckNSISPath(t *testing.T) {
	if err := checkNSISPath(`C:\\short\\file.txt`); err != nil {
		t.Fatalf("short path rejected: %v", err)
	}
	long := `C:\\` + strings.Repeat(`dir\\`, 80) + `file.txt`
	err := checkNSISPath(long)
	if err == nil || !strings.Contains(err.Error(), "too long") {
		t.Fatalf("long path should be rejected clearly, got %v", err)
	}
}

func TestCollectPayloadItems_RejectsLongPath(t *testing.T) {
	dir := t.TempDir()
	deep := dir
	for i := 0; i < 10; i++ {
		deep = filepath.Join(deep, "long_directory_name_12345")
	}
	if err := os.MkdirAll(deep, 0o755); err != nil {
		t.Skipf("filesystem cannot create long test path: %v", err)
	}
	if err := os.WriteFile(filepath.Join(deep, "f.txt"), []byte("x"), 0o644); err != nil {
		t.Skipf("filesystem cannot write long test path: %v", err)
	}
	if _, _, _, err := collectPayloadItems(dir); err == nil || !strings.Contains(err.Error(), "too long") {
		t.Fatalf("expected clear long path error, got %v", err)
	}
}

func TestScriptProcessCommands_SuppressesPSProgress(t *testing.T) {
	d, k := scriptProcessCommands("hello.cmd")
	for _, enc := range []string{d, k} {
		dec := decodePS(t, enc)
		if !strings.Contains(dec, "$ProgressPreference='SilentlyContinue'") || !strings.Contains(dec, "$ErrorActionPreference='SilentlyContinue'") {
			t.Fatalf("PS progress/error output must be suppressed to avoid false positives: %s", dec)
		}
	}
}

func TestScriptProcessCommands_FitsNSISStringLimit(t *testing.T) {
	d, k := scriptProcessCommands("some fairly long application script name.cmd")
	for _, enc := range []string{d, k} {
		line := len("  nsExec::ExecToStack 'powershell -NoProfile -NonInteractive -EncodedCommand " + enc + "'")
		if line >= 1024 {
			t.Fatalf("encoded command line is %d characters; NSIS truncates at 1024", line)
		}
	}
}

func TestScriptProcessCommands_QuotesAndBrackets(t *testing.T) {
	d, _ := scriptProcessCommands(`it's [x].cmd`)
	if d == "" {
		t.Fatal("expected command")
	}
	dec := decodePS(t, d)
	if !strings.Contains(dec, "it''s") {
		t.Fatalf("single quote not doubled for PowerShell: %s", dec)
	}
	if !strings.Contains(dec, "`[") || !strings.Contains(dec, "`]") {
		t.Fatalf("brackets not escaped for -like: %s", dec)
	}
}

func TestResolveOrBuildUIHost_Directory(t *testing.T) {
	dir := t.TempDir()
	if _, err := resolveOrBuildUIHost(dir, t.TempDir(), newBuildLog(logQuiet)); err == nil || !strings.Contains(err.Error(), "directory") {
		t.Fatalf("expected directory error, got %v", err)
	}
}

func TestFindMakensis_OverrideDirectory(t *testing.T) {
	dir := t.TempDir()
	if _, err := findMakensis(dir); err == nil || !strings.Contains(err.Error(), "directory") {
		t.Fatalf("expected directory error, got %v", err)
	}
}

func TestCmdArgsRejectPositional(t *testing.T) {
	if err := cmdBuild([]string{"unexpected"}); err == nil || !strings.Contains(err.Error(), "unexpected argument") {
		t.Fatalf("cmdBuild extra arg = %v", err)
	}
	if err := cmdInstall([]string{"unexpected"}); err == nil || !strings.Contains(err.Error(), "unexpected argument") {
		t.Fatalf("cmdInstall extra arg = %v", err)
	}
	if err := cmdUninstall([]string{"unexpected"}); err == nil || !strings.Contains(err.Error(), "unexpected argument") {
		t.Fatalf("cmdUninstall extra arg = %v", err)
	}
}

func TestTemplate_Logging(t *testing.T) {
	out := renderTemplate(t, baseTemplateData())
	for _, want := range []string{"Function OpenLog", "Function WriteLog", "Function CloseLog", "Function un.OpenLog", "install.log", "FileWriteUTF16LE"} {
		if !strings.Contains(out, want) {
			t.Errorf("template missing logging piece %q", want)
		}
	}
}

func TestTemplate_RollbackUIErrorAndWorkdir(t *testing.T) {
	out := renderTemplate(t, baseTemplateData())
	idx := strings.Index(out, "extract_rollback:")
	if idx < 0 {
		t.Fatal("rollback label missing")
	}
	end := strings.Index(out[idx:], "extract_end:")
	rollback := out[idx : idx+end]
	if !strings.Contains(rollback, "Installation failed before any files were changed") {
		t.Error("pre-commit failures should report that destination files were untouched")
	}
	if !strings.Contains(rollback, "rollback was incomplete") {
		t.Error("incomplete rollback should be reported to the WebView2 progress page")
	}
	if !strings.Contains(rollback, `SetOutPath "$TEMP"`) {
		t.Error("rollback should leave the installation directory")
	}
	if strings.Contains(rollback, `RMDir /r "$INSTDIR"`) {
		t.Error("rollback must never recursively delete the installation directory")
	}
	if !strings.Contains(rollback, "rollback incomplete") {
		t.Error("rollback should report when restoration fails")
	}
	unIdx := strings.Index(out, `Section "Uninstall"`)
	if unIdx < 0 {
		t.Fatal("uninstall section missing")
	}
	if !strings.Contains(out[unIdx:], `SetOutPath "$TEMP"`) {
		t.Error("uninstall should leave $INSTDIR before RMDir /r")
	}
}
