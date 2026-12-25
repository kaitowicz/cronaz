//go:build windows

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unsafe"

	webview2 "github.com/jchv/go-webview2"
)

// ---------- fake WebView ----------

type fakeWebView struct {
	mu         sync.Mutex
	navigated  []string
	evals      []string
	terminated bool
	destroyed  bool
	dispatched int
}

func (f *fakeWebView) Run() {}
func (f *fakeWebView) Terminate() {
	f.mu.Lock()
	f.terminated = true
	f.mu.Unlock()
}
func (f *fakeWebView) Dispatch(fn func()) {
	f.mu.Lock()
	f.dispatched++
	f.mu.Unlock()
	fn()
}
func (f *fakeWebView) Destroy() {
	f.mu.Lock()
	f.destroyed = true
	f.mu.Unlock()
}
func (f *fakeWebView) Window() unsafe.Pointer          { return nil }
func (f *fakeWebView) SetTitle(string)                 {}
func (f *fakeWebView) SetSize(int, int, webview2.Hint) {}
func (f *fakeWebView) Navigate(url string) {
	f.mu.Lock()
	f.navigated = append(f.navigated, url)
	f.mu.Unlock()
}
func (f *fakeWebView) SetHtml(string) {}
func (f *fakeWebView) Init(string)    {}
func (f *fakeWebView) Eval(js string) {
	f.mu.Lock()
	f.evals = append(f.evals, js)
	f.mu.Unlock()
}
func (f *fakeWebView) Bind(string, interface{}) error { return nil }

func (f *fakeWebView) lastNav() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.navigated) == 0 {
		return ""
	}
	return f.navigated[len(f.navigated)-1]
}

func (f *fakeWebView) evalCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.evals)
}

// ---------- helpers ----------

func newTestHost(t *testing.T, pages []string) (*AppHost, *fakeWebView, string) {
	t.Helper()
	ipcDir := t.TempDir()
	uiDir := t.TempDir()
	// write minimal manifest
	mf := Manifest{}
	mf.App.Name = "TestApp"
	mf.App.Version = "1.0"
	mf.Install.DefaultDir = `C:\Default`
	mf.Install.Executable = "app.exe"
	mf.Install.DesktopShortcut = true
	mf.Install.StartMenuShortcut = true
	mf.Finish.RunApp = true
	for _, id := range pages {
		mf.Pages = append(mf.Pages, struct {
			ID         string `json:"id"`
			File       string `json:"file"`
			MustScroll bool   `json:"mustScroll"`
		}{ID: id, File: "pages/" + id + ".html"})
	}
	raw, _ := json.Marshal(mf)
	if err := os.WriteFile(filepath.Join(uiDir, "manifest.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	w := &fakeWebView{}
	h := &AppHost{
		w:        w,
		uiDir:    uiDir,
		ipcDir:   ipcDir,
		manifest: mf,
		state: UIState{
			InstallPath:       `C:\Default`,
			DesktopShortcut:   true,
			StartMenuShortcut: true,
		},
		stopPoll: make(chan struct{}),
		stopBeat: make(chan struct{}),
	}
	return h, w, ipcDir
}

func TestNewTestHost_SetsFields(t *testing.T) {
	h, w, ipc := newTestHost(t, []string{"welcome", "progress", "finish"})
	if h.w != w {
		t.Fatal("webview not injected")
	}
	if ipc == "" || h.ipcDir == "" {
		t.Fatal("ipc dir empty")
	}
}

// ---------- fileURL ----------

func TestFileURL_WindowsPath(t *testing.T) {
	u := fileURL(`C:\foo\bar.html`)
	if !strings.HasPrefix(u, "file:///") {
		t.Fatalf("fileURL = %q", u)
	}
	if !strings.Contains(u, "C:/foo/bar.html") {
		t.Fatalf("fileURL = %q", u)
	}
}

func TestFileURL_AlreadySlash(t *testing.T) {
	u := fileURL(`/already/posix`)
	if !strings.HasPrefix(u, "file:////already/posix") && !strings.HasPrefix(u, "file:///already/posix") {
		// ToSlash on windows keeps /already/posix; ensure valid URL
		t.Fatalf("fileURL = %q", u)
	}
}

func TestFileURL_Roundtrip(t *testing.T) {
	u := fileURL(`C:\a b\c.html`)
	if strings.Contains(u, " ") {
		// url.URL.String() should percent-encode space
		if !strings.Contains(u, "%20") {
			t.Fatalf("space not encoded: %q", u)
		}
	}
}

// ---------- writeUTF16File / readINI / writeINI ----------

func TestWriteUTF16File_BOM(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f.bin")
	if err := writeUTF16File(p, "hi"); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(p)
	if len(raw) < 4 || raw[0] != 0xFF || raw[1] != 0xFE {
		t.Fatalf("missing UTF-16LE BOM: %v", raw[:4])
	}
}

func TestWriteUTF16File_Content(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f.bin")
	writeUTF16File(p, "A")
	raw, _ := os.ReadFile(p)
	// BOM(2) + 'A' UTF16LE (2 bytes) = 4
	if len(raw) != 4 {
		t.Fatalf("len = %d", len(raw))
	}
	if raw[2] != 'A' || raw[3] != 0 {
		t.Fatalf("bytes = %v", raw)
	}
}

func TestWriteINI_ReadRoundtrip(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "x.ini")
	if err := writeINI(p, map[string]string{"action": "install", "percent": "42"}); err != nil {
		t.Fatal(err)
	}
	vals := readINI(p)
	if vals["action"] != "install" || vals["percent"] != "42" {
		t.Fatalf("roundtrip = %v", vals)
	}
	// no leftover .tmp
	if _, err := os.Stat(p + ".tmp"); !os.IsNotExist(err) {
		t.Fatal("tmp file left behind")
	}
}

func TestWriteINI_SanitizesNewlines(t *testing.T) {
	p := filepath.Join(t.TempDir(), "x.ini")
	writeINI(p, map[string]string{"msg": "line1\nline2\r\nline3"})
	vals := readINI(p)
	if strings.Contains(vals["msg"], "\n") {
		t.Fatalf("newline not sanitized: %q", vals["msg"])
	}
	if vals["msg"] != "line1 line2 line3" {
		t.Fatalf("sanitized = %q", vals["msg"])
	}
}

func TestReadINI_MissingFile(t *testing.T) {
	vals := readINI(filepath.Join(t.TempDir(), "nope.ini"))
	if len(vals) != 0 {
		t.Fatalf("expected empty map, got %v", vals)
	}
}

func TestReadINI_UTF16(t *testing.T) {
	p := filepath.Join(t.TempDir(), "u.ini")
	writeUTF16File(p, "[cronaz]\r\nkey=value\r\n")
	vals := readINI(p)
	if vals["key"] != "value" {
		t.Fatalf("utf16 read = %v", vals)
	}
}

func TestReadINI_UTF8BOM(t *testing.T) {
	p := filepath.Join(t.TempDir(), "u8.ini")
	os.WriteFile(p, append([]byte{0xEF, 0xBB, 0xBF}, []byte("[cronaz]\nkey=val\n")...), 0o644)
	vals := readINI(p)
	if vals["key"] != "val" {
		t.Fatalf("utf8 read = %v", vals)
	}
}

func TestReadINI_Plain(t *testing.T) {
	p := filepath.Join(t.TempDir(), "p.ini")
	os.WriteFile(p, []byte("[cronaz]\nkey=val\n"), 0o644)
	vals := readINI(p)
	if vals["key"] != "val" {
		t.Fatalf("plain read = %v", vals)
	}
}

func TestReadINI_OtherSectionIgnored(t *testing.T) {
	p := filepath.Join(t.TempDir(), "s.ini")
	os.WriteFile(p, []byte("[other]\nkey=val\n[cronaz]\nreal=yes\n"), 0o644)
	vals := readINI(p)
	if vals["key"] != "" || vals["real"] != "yes" {
		t.Fatalf("section filtering wrong: %v", vals)
	}
}

func TestReadINI_CaseInsensitiveSection(t *testing.T) {
	p := filepath.Join(t.TempDir(), "c.ini")
	os.WriteFile(p, []byte("[CRONAZ]\nkey=val\n"), 0o644)
	vals := readINI(p)
	if vals["key"] != "val" {
		t.Fatalf("case-insensitive section failed: %v", vals)
	}
}

func TestReadINI_CommentsAndBlanks(t *testing.T) {
	p := filepath.Join(t.TempDir(), "cm.ini")
	os.WriteFile(p, []byte("[cronaz]\n; comment\n# hash\n\nkey=val\n"), 0o644)
	vals := readINI(p)
	if len(vals) != 1 || vals["key"] != "val" {
		t.Fatalf("comments not skipped: %v", vals)
	}
}

func TestReadINI_NoEquals(t *testing.T) {
	p := filepath.Join(t.TempDir(), "ne.ini")
	os.WriteFile(p, []byte("[cronaz]\nnoequals\n=emptykey\nkey=\n"), 0o644)
	vals := readINI(p)
	// "noequals" no '=' -> skipped; "=emptykey" idx==0 -> skipped; "key=" -> empty value kept
	if _, ok := vals["noequals"]; ok {
		t.Fatal("line without = should be skipped")
	}
	if v, ok := vals["key"]; !ok || v != "" {
		t.Fatalf("empty value should be kept: %v", vals)
	}
}

func TestReadINI_ValueWithEquals(t *testing.T) {
	p := filepath.Join(t.TempDir(), "eq.ini")
	os.WriteFile(p, []byte("[cronaz]\nexpr=a=b=c\n"), 0o644)
	vals := readINI(p)
	if vals["expr"] != "a=b=c" {
		t.Fatalf("value with = should keep rest: %v", vals)
	}
}

func TestReadINI_Whitespace(t *testing.T) {
	p := filepath.Join(t.TempDir(), "w.ini")
	os.WriteFile(p, []byte("[cronaz]\n  key  =  spaced val  \n"), 0o644)
	vals := readINI(p)
	if vals["key"] != "spaced val" {
		t.Fatalf("whitespace trim wrong: %q", vals["key"])
	}
}

func TestReadINI_CRLF(t *testing.T) {
	p := filepath.Join(t.TempDir(), "crlf.ini")
	os.WriteFile(p, []byte("[cronaz]\r\nkey=val\r\n"), 0o644)
	vals := readINI(p)
	if vals["key"] != "val" {
		t.Fatalf("crlf read: %v", vals)
	}
}

func TestReadINI_EmptyFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "e.ini")
	os.WriteFile(p, []byte{}, 0o644)
	if vals := readINI(p); len(vals) != 0 {
		t.Fatalf("empty file: %v", vals)
	}
}

// ---------- applyOption ----------

func TestApplyOption_InstallPath(t *testing.T) {
	h, _, _ := newTestHost(t, nil)
	h.applyOption("installPath", json.RawMessage(`"D:\\NewDir"`))
	if h.state.InstallPath != `D:\NewDir` {
		t.Fatalf("installPath = %q", h.state.InstallPath)
	}
}

func TestApplyOption_InstallPathEmpty(t *testing.T) {
	h, _, _ := newTestHost(t, nil)
	h.applyOption("installPath", json.RawMessage(`""`))
	if h.state.InstallPath != `C:\Default` {
		t.Fatal("empty installPath should be ignored")
	}
	h.applyOption("installPath", json.RawMessage(`"   "`))
	if h.state.InstallPath != `C:\Default` {
		t.Fatal("whitespace installPath should be ignored")
	}
}

func TestApplyOption_InstallPathWrongType(t *testing.T) {
	h, _, _ := newTestHost(t, nil)
	h.applyOption("installPath", json.RawMessage(`123`))
	if h.state.InstallPath != `C:\Default` {
		t.Fatal("non-string installPath should be ignored")
	}
}

func TestApplyOption_DesktopShortcut(t *testing.T) {
	h, _, _ := newTestHost(t, nil)
	h.state.DesktopShortcut = true
	h.applyOption("desktopShortcut", json.RawMessage(`false`))
	if h.state.DesktopShortcut {
		t.Fatal("should be false")
	}
	h.applyOption("desktopShortcut", json.RawMessage(`true`))
	if !h.state.DesktopShortcut {
		t.Fatal("should be true")
	}
}

func TestApplyOption_StartMenuShortcut(t *testing.T) {
	h, _, _ := newTestHost(t, nil)
	h.state.StartMenuShortcut = true
	h.applyOption("startMenuShortcut", json.RawMessage(`false`))
	if h.state.StartMenuShortcut {
		t.Fatal("should be false")
	}
}

func TestApplyOption_LicenseAccepted(t *testing.T) {
	h, _, _ := newTestHost(t, nil)
	h.applyOption("licenseAccepted", json.RawMessage(`true`))
	if !h.state.LicenseAccepted {
		t.Fatal("should be true")
	}
}

func TestApplyOption_UnknownKey(t *testing.T) {
	h, _, _ := newTestHost(t, nil)
	before := h.state
	h.applyOption("bogus", json.RawMessage(`"x"`))
	if h.state != before {
		t.Fatal("unknown key should not change state")
	}
}

func TestApplyOption_BoolWrongType(t *testing.T) {
	h, _, _ := newTestHost(t, nil)
	h.state.DesktopShortcut = true
	h.applyOption("desktopShortcut", json.RawMessage(`"yes"`))
	if !h.state.DesktopShortcut {
		t.Fatal("string bool should be ignored")
	}
}

func TestApplyOption_InvalidJSON(t *testing.T) {
	h, _, _ := newTestHost(t, nil)
	h.applyOption("installPath", json.RawMessage(`{bad`))
	if h.state.InstallPath != `C:\Default` {
		t.Fatal("invalid JSON should be ignored")
	}
}

// ---------- step / navigateIndex / navigateByID ----------

func TestStep_Next(t *testing.T) {
	h, w, _ := newTestHost(t, []string{"welcome", "options", "finish"})
	h.currentIndex = 0
	h.step(1)
	if h.currentIndex != 1 {
		t.Fatalf("index = %d", h.currentIndex)
	}
	if !strings.Contains(w.lastNav(), "options.html") {
		t.Fatalf("nav = %q", w.lastNav())
	}
}

func TestStep_Back(t *testing.T) {
	h, w, _ := newTestHost(t, []string{"welcome", "options", "finish"})
	h.currentIndex = 2
	h.step(-1)
	if h.currentIndex != 1 {
		t.Fatalf("index = %d", h.currentIndex)
	}
	if !strings.Contains(w.lastNav(), "options.html") {
		t.Fatalf("nav = %q", w.lastNav())
	}
}

func TestStep_Bounds(t *testing.T) {
	h, _, _ := newTestHost(t, []string{"a", "b"})
	h.currentIndex = 0
	h.step(-1) // below 0
	if h.currentIndex != 0 {
		t.Fatal("should clamp at 0")
	}
	h.currentIndex = 1
	h.step(1) // beyond end
	if h.currentIndex != 1 {
		t.Fatal("should clamp at end")
	}
}

func TestStep_EmptyPages(t *testing.T) {
	h, _, _ := newTestHost(t, nil)
	h.step(1) // should not panic
	if h.currentIndex != 0 {
		t.Fatal("no pages -> index stays 0")
	}
}

func TestNavigateIndex_URL(t *testing.T) {
	h, w, uiDir := newTestHost(t, []string{"welcome"})
	h.navigateIndex(0)
	nav := w.lastNav()
	if !strings.HasPrefix(nav, "file:///") {
		t.Fatalf("nav should be file URL, got %q", nav)
	}
	if !strings.HasSuffix(nav, "welcome.html") {
		t.Fatalf("nav should end with welcome.html, got %q", nav)
	}
	_ = uiDir
}

func TestNavigateIndex_OutOfBounds(t *testing.T) {
	h, w, _ := newTestHost(t, []string{"a"})
	h.navigateIndex(-1)
	h.navigateIndex(5)
	if w.lastNav() != "" {
		t.Fatal("out-of-bounds navigate should not navigate")
	}
}

func TestNavigateByID(t *testing.T) {
	h, w, _ := newTestHost(t, []string{"welcome", "progress", "finish"})
	if !h.navigateByID("finish") {
		t.Fatal("should find finish")
	}
	if h.currentIndex != 2 {
		t.Fatalf("index = %d", h.currentIndex)
	}
	if !strings.Contains(w.lastNav(), "finish.html") {
		t.Fatalf("nav = %q", w.lastNav())
	}
	if h.navigateByID("nonexistent") {
		t.Fatal("should return false for unknown id")
	}
}

// ---------- handleMessage ----------

func sendMsg(h *AppHost, msg string) {
	h.handleMessage(msg)
}

func TestHandleMessage_InvalidJSON(t *testing.T) {
	h, _, _ := newTestHost(t, []string{"a"})
	sendMsg(h, `{bad json`)
	// no panic = pass
}

func TestHandleMessage_Next(t *testing.T) {
	h, w, _ := newTestHost(t, []string{"a", "b", "c"})
	h.currentIndex = 0
	sendMsg(h, `{"type":"next"}`)
	if h.currentIndex != 1 {
		t.Fatalf("index = %d", h.currentIndex)
	}
	if !strings.Contains(w.lastNav(), "b.html") {
		t.Fatalf("nav = %q", w.lastNav())
	}
}

func TestHandleMessage_Skip(t *testing.T) {
	h, _, _ := newTestHost(t, []string{"a", "b"})
	h.currentIndex = 0
	sendMsg(h, `{"type":"skip"}`)
	if h.currentIndex != 1 {
		t.Fatalf("index = %d", h.currentIndex)
	}
}

func TestHandleMessage_Back(t *testing.T) {
	h, _, _ := newTestHost(t, []string{"a", "b"})
	h.currentIndex = 1
	sendMsg(h, `{"type":"back"}`)
	if h.currentIndex != 0 {
		t.Fatalf("index = %d", h.currentIndex)
	}
}

func TestHandleMessage_SetOption(t *testing.T) {
	h, _, _ := newTestHost(t, nil)
	sendMsg(h, `{"type":"setOption","payload":{"key":"installPath","value":"E:\\Apps"}}`)
	if h.state.InstallPath != `E:\Apps` {
		t.Fatalf("installPath = %q", h.state.InstallPath)
	}
}

func TestHandleMessage_StateMerge(t *testing.T) {
	h, _, _ := newTestHost(t, nil)
	sendMsg(h, `{"type":"whatever","state":{"installPath":"F:\\X","desktopShortcut":false,"licenseAccepted":true}}`)
	if h.state.InstallPath != `F:\X` || h.state.DesktopShortcut || !h.state.LicenseAccepted {
		t.Fatalf("state = %+v", h.state)
	}
}

func TestHandleMessage_Cancel_WritesCmdINI(t *testing.T) {
	h, w, ipc := newTestHost(t, []string{"a"})
	sendMsg(h, `{"type":"cancel"}`)
	vals := readINI(filepath.Join(ipc, "cmd.ini"))
	if vals["action"] != "cancel" {
		t.Fatalf("cmd.ini = %v", vals)
	}
	if !w.terminated {
		t.Fatal("webview should be terminated")
	}
	h.mu.Lock()
	closed := h.closed
	h.mu.Unlock()
	if !closed {
		t.Fatal("closed flag should be set")
	}
}

func TestHandleMessage_Close_AfterFinish(t *testing.T) {
	h, w, ipc := newTestHost(t, []string{"a"})
	h.mu.Lock()
	h.finished = true
	h.mu.Unlock()
	sendMsg(h, `{"type":"cancel"}`) // cancel after finish -> action close
	vals := readINI(filepath.Join(ipc, "cmd.ini"))
	if vals["action"] != "close" {
		t.Fatalf("expected close, got %v", vals)
	}
	if !w.terminated {
		t.Fatal("should terminate")
	}
}

func TestHandleMessage_Close_Type(t *testing.T) {
	h, _, ipc := newTestHost(t, []string{"a"})
	sendMsg(h, `{"type":"close"}`)
	vals := readINI(filepath.Join(ipc, "cmd.ini"))
	if vals["action"] != "close" {
		t.Fatalf("close type should write close, got %v", vals)
	}
}

func TestHandleMessage_Ready_PushesState(t *testing.T) {
	h, w, _ := newTestHost(t, nil)
	sendMsg(h, `{"type":"ready"}`)
	if w.evalCount() == 0 {
		t.Fatal("ready should push state via Eval")
	}
	// eval should contain state JSON
	found := false
	for _, e := range w.evals {
		if strings.Contains(e, "installPath") {
			found = true
		}
	}
	if !found {
		t.Fatal("state push missing installPath")
	}
}

func TestHandleMessage_UnknownType(t *testing.T) {
	h, _, _ := newTestHost(t, []string{"a"})
	sendMsg(h, `{"type":"bogus"}`)
	// should be ignored without panic
}

// ---------- startInstall / pollProgress ----------

func TestStartInstall_WritesCmdINI(t *testing.T) {
	h, _, ipc := newTestHost(t, []string{"welcome", "progress", "finish"})
	defer h.shutdown()
	h.startInstall()
	vals := readINI(filepath.Join(ipc, "cmd.ini"))
	if vals["action"] != "install" {
		t.Fatalf("cmd.ini = %v", vals)
	}
	if vals["installPath"] != `C:\Default` {
		t.Fatalf("installPath = %q", vals["installPath"])
	}
	if vals["desktopShortcut"] != "1" || vals["startMenuShortcut"] != "1" {
		t.Fatalf("shortcuts = %v", vals)
	}
}

func TestStartInstall_NavigatesToProgress(t *testing.T) {
	h, w, _ := newTestHost(t, []string{"welcome", "progress", "finish"})
	defer h.shutdown()
	h.startInstall()
	if !strings.Contains(w.lastNav(), "progress.html") {
		t.Fatalf("should navigate to progress, got %q", w.lastNav())
	}
}

func TestStartInstall_Idempotent(t *testing.T) {
	h, _, ipc := newTestHost(t, []string{"welcome", "progress"})
	defer h.shutdown()
	h.startInstall()
	// second call should be ignored (installing=true)
	firstNav := h.currentIndex
	h.startInstall()
	if h.currentIndex != firstNav {
		t.Fatal("second install should be ignored")
	}
	_ = ipc
}

func TestStartInstall_ShortcutsOff(t *testing.T) {
	h, _, ipc := newTestHost(t, []string{"welcome", "progress"})
	defer h.shutdown()
	h.state.DesktopShortcut = false
	h.state.StartMenuShortcut = false
	h.startInstall()
	vals := readINI(filepath.Join(ipc, "cmd.ini"))
	if vals["desktopShortcut"] != "0" || vals["startMenuShortcut"] != "0" {
		t.Fatalf("shortcuts should be 0: %v", vals)
	}
}

func TestPollProgress_Done(t *testing.T) {
	h, w, ipc := newTestHost(t, []string{"welcome", "progress", "finish"})
	defer h.shutdown()
	h.startInstall()
	// write progress.ini phase=done
	writeINI(filepath.Join(ipc, "progress.ini"), map[string]string{
		"percent":     "100",
		"phase":       "done",
		"message":     "Installation finished!",
		"installPath": `D:\Installed`,
		"exePath":     `D:\Installed\app.exe`,
	})
	// wait for pollProgress to pick it up (40ms ticker + 350ms sleep before finish nav)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		h.mu.Lock()
		done := h.finished
		h.mu.Unlock()
		if done {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	h.mu.Lock()
	finished := h.finished
	exe := h.exePath
	h.mu.Unlock()
	if !finished {
		t.Fatal("should be finished after phase=done")
	}
	if exe != `D:\Installed\app.exe` {
		t.Fatalf("exePath = %q", exe)
	}
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if strings.Contains(w.lastNav(), "finish.html") {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("should navigate to finish, last nav = %q", w.lastNav())
}

func TestPollProgress_Error(t *testing.T) {
	h, _, ipc := newTestHost(t, []string{"welcome", "progress"})
	defer h.shutdown()
	h.startInstall()
	writeINI(filepath.Join(ipc, "progress.ini"), map[string]string{
		"percent": "50",
		"phase":   "error",
		"message": "fail",
	})
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		h.mu.Lock()
		inst := h.installing
		h.mu.Unlock()
		if !inst {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("installing should be cleared on error phase")
}

func TestPollProgress_PushesEvents(t *testing.T) {
	h, w, ipc := newTestHost(t, []string{"welcome", "progress"})
	defer h.shutdown()
	h.startInstall()
	writeINI(filepath.Join(ipc, "progress.ini"), map[string]string{
		"percent": "33",
		"phase":   "extract",
		"message": "working",
	})
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		for _, e := range w.evals {
			if strings.Contains(e, "progress") && strings.Contains(e, "33") {
				return
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("progress event not pushed")
}

// ---------- launchInstalledApp ----------

func TestLaunchInstalledApp_NoExe(t *testing.T) {
	h, _, _ := newTestHost(t, nil)
	// exePath empty + installPath set -> builds path from manifest executable; Start will fail silently
	h.launchInstalledApp()
	// no panic = pass
}

func TestLaunchInstalledApp_BatUsesCmd(t *testing.T) {
	h, _, _ := newTestHost(t, nil)
	h.mu.Lock()
	h.exePath = `C:\nonexistent\tool.bat`
	h.state.InstallPath = `C:\nonexistent`
	h.mu.Unlock()
	// cmd /C start with nonexistent file — should not panic
	h.launchInstalledApp()
}

// ---------- shutdown ----------

func TestShutdown_WritesCancel(t *testing.T) {
	h, _, ipc := newTestHost(t, []string{"a"})
	h.shutdown()
	vals := readINI(filepath.Join(ipc, "cmd.ini"))
	if vals["action"] != "cancel" {
		t.Fatalf("expected cancel, got %v", vals)
	}
}

func TestShutdown_WritesCloseWhenFinished(t *testing.T) {
	h, _, ipc := newTestHost(t, []string{"a"})
	h.mu.Lock()
	h.finished = true
	h.mu.Unlock()
	h.shutdown()
	vals := readINI(filepath.Join(ipc, "cmd.ini"))
	if vals["action"] != "close" {
		t.Fatalf("expected close, got %v", vals)
	}
}

func TestShutdown_SkipsWhenAlreadyClosed(t *testing.T) {
	h, _, ipc := newTestHost(t, []string{"a"})
	h.mu.Lock()
	h.closed = true
	h.mu.Unlock()
	// remove cmd.ini, shutdown should not rewrite
	os.Remove(filepath.Join(ipc, "cmd.ini"))
	h.shutdown()
	if _, err := os.Stat(filepath.Join(ipc, "cmd.ini")); !os.IsNotExist(err) {
		t.Fatal("shutdown should not write cmd.ini when already closed")
	}
}

func TestShutdown_ClosesChannels(t *testing.T) {
	h, _, _ := newTestHost(t, []string{"a"})
	h.shutdown()
	select {
	case <-h.stopPoll:
	case <-time.After(time.Second):
		t.Fatal("stopPoll not closed")
	}
	select {
	case <-h.stopBeat:
	case <-time.After(time.Second):
		t.Fatal("stopBeat not closed")
	}
}

// ---------- writeHeartbeat ----------

func TestWriteHeartbeat_WritesFile(t *testing.T) {
	h, _, ipc := newTestHost(t, nil)
	go h.writeHeartbeat()
	deadline := time.Now().Add(2500 * time.Millisecond)
	var vals map[string]string
	for time.Now().Before(deadline) {
		vals = readINI(filepath.Join(ipc, "heartbeat.ini"))
		if vals["beat"] != "" {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	h.shutdown()
	if vals["beat"] == "" {
		t.Fatal("heartbeat.ini not written")
	}
	if vals["beat"] != "1" {
		t.Fatalf("first beat = %q", vals["beat"])
	}
}

// ---------- Manifest / HostMessage JSON ----------

func TestManifest_JSONRoundtrip(t *testing.T) {
	mf := Manifest{}
	mf.App.ID = "com.x"
	mf.App.Name = "N"
	mf.Pages = append(mf.Pages, struct {
		ID         string `json:"id"`
		File       string `json:"file"`
		MustScroll bool   `json:"mustScroll"`
	}{ID: "welcome", File: "pages/welcome.html", MustScroll: true})
	raw, _ := json.Marshal(mf)
	var back Manifest
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	if back.App.ID != "com.x" || back.Pages[0].ID != "welcome" || !back.Pages[0].MustScroll {
		t.Fatalf("roundtrip = %+v", back)
	}
}

func TestHostMessage_Unmarshal(t *testing.T) {
	raw := `{"type":"next","payload":{"x":1},"state":{"installPath":"D:\\P"}}`
	var msg HostMessage
	if err := json.Unmarshal([]byte(raw), &msg); err != nil {
		t.Fatal(err)
	}
	if msg.Type != "next" {
		t.Fatalf("type = %q", msg.Type)
	}
	if msg.State == nil || msg.State.InstallPath != `D:\P` {
		t.Fatalf("state = %+v", msg.State)
	}
	var p map[string]any
	if err := json.Unmarshal(msg.Payload, &p); err != nil || p["x"].(float64) != 1 {
		t.Fatalf("payload = %v", msg.Payload)
	}
}

func TestUIState_JSONTags(t *testing.T) {
	raw, _ := json.Marshal(UIState{InstallPath: "x", DesktopShortcut: true})
	s := string(raw)
	for _, want := range []string{`"installPath"`, `"desktopShortcut"`, `"licenseAccepted"`} {
		if !strings.Contains(s, want) {
			t.Errorf("UIState missing %s: %s", want, s)
		}
	}
}

func TestStartInstall_BlockedOnRequirementsBlock(t *testing.T) {
	h, _, ipc := newTestHost(t, []string{"welcome", "progress", "finish"})
	defer h.shutdown()
	h.mu.Lock()
	h.onRequirements = true
	h.requirementsMode = "block"
	h.mu.Unlock()
	h.startInstall()
	if _, err := os.Stat(filepath.Join(ipc, "cmd.ini")); !os.IsNotExist(err) {
		t.Fatal("startInstall must not write cmd.ini while requirements are blocking")
	}
	h.mu.Lock()
	inst := h.installing
	h.mu.Unlock()
	if inst {
		t.Fatal("installing must stay false while requirements are blocking")
	}
}

func TestStartInstall_BlockedUntilRequirementsContinue(t *testing.T) {
	h, _, ipc := newTestHost(t, []string{"welcome", "progress", "finish"})
	defer h.shutdown()
	h.mu.Lock()
	h.onRequirements = true
	h.requirementsMode = "warn"
	h.mu.Unlock()
	h.startInstall()
	if _, err := os.Stat(filepath.Join(ipc, "cmd.ini")); !os.IsNotExist(err) {
		t.Fatal("install must wait until the requirements page is left")
	}
	h.continueRequirements()
	if h.isOnRequirements() {
		t.Fatal("continueRequirements should leave requirements in warn mode")
	}
	h.startInstall()
	vals := readINI(filepath.Join(ipc, "cmd.ini"))
	if vals["action"] != "install" {
		t.Fatalf("install should start after continue, cmd.ini = %v", vals)
	}
}
