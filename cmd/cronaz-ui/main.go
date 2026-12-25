//go:build windows

package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf16"

	webview2 "github.com/jchv/go-webview2"
	"github.com/jchv/go-webview2/webviewloader"
	"golang.org/x/sys/windows"
)

type Manifest struct {
	App struct {
		ID           string `json:"id"`
		Name         string `json:"name"`
		Version      string `json:"version"`
		Publisher    string `json:"publisher"`
		PublisherURL string `json:"publisherUrl"`
		Tagline      string `json:"tagline"`
	} `json:"app"`
	Branding struct {
		Logo string `json:"logo"`
	} `json:"branding"`
	Install struct {
		DefaultDir        string `json:"defaultDir"`
		Mode              string `json:"mode"`
		DesktopShortcut   bool   `json:"desktopShortcut"`
		StartMenuShortcut bool   `json:"startMenuShortcut"`
		Executable        string `json:"executable"`
	} `json:"install"`
	Finish struct {
		RunApp bool `json:"runApp"`
	} `json:"finish"`
	Pages []struct {
		ID         string `json:"id"`
		File       string `json:"file"`
		MustScroll bool   `json:"mustScroll"`
	} `json:"pages"`
	Requirements *struct {
		Page       string   `json:"page"`
		Mode       string   `json:"mode"`
		MinWindows string   `json:"minWindows"`
		Arch       []string `json:"arch"`
		MinRamMb   int      `json:"minRamMb"`
		MinDiskMb  int      `json:"minDiskMb"`
	} `json:"requirements"`
}

// RequirementCheck is one entry of the hardware/OS check passed to pages as
// window.cronaz.getRequirements() -> [{ key, required, actual, ok }].
type RequirementCheck struct {
	Key      string `json:"key"`
	Required any    `json:"required"`
	Actual   any    `json:"actual"`
	OK       bool   `json:"ok"`
}

type HostMessage struct {
	Type    string          `json:"type"`
	Payload json.RawMessage `json:"payload"`
	State   *UIState        `json:"state"`
}

type UIState struct {
	InstallPath       string `json:"installPath"`
	DesktopShortcut   bool   `json:"desktopShortcut"`
	StartMenuShortcut bool   `json:"startMenuShortcut"`
	LicenseAccepted   bool   `json:"licenseAccepted"`
}

type AppHost struct {
	mu                 sync.Mutex
	w                  webview2.WebView
	uiDir              string
	ipcDir             string
	manifest           Manifest
	state              UIState
	currentIndex       int
	installing         bool
	finished           bool
	exePath            string
	stopPoll           chan struct{}
	stopBeat           chan struct{}
	beat               int
	closed             bool
	requirements       []RequirementCheck
	requirementsMode   string
	requirementsFailed bool
	onRequirements     bool
}

func main() {
	uiDir := flag.String("ui", "", "katalog z wyrenderowanym UI (manifest.json, pages/, assets/)")
	ipcDir := flag.String("ipc", "", "katalog IPC do komunikacji z NSIS (state.ini, cmd.ini, progress.ini)")
	dirFlag := flag.String("dir", "", "domyślny katalog instalacji ($INSTDIR przekazywany przez instalator)")
	flag.Parse()

	if *uiDir == "" || *ipcDir == "" {
		os.Exit(2)
	}

	absUI, err := filepath.Abs(*uiDir)
	if err != nil {
		os.Exit(1)
	}
	absIPC, err := filepath.Abs(*ipcDir)
	if err != nil {
		os.Exit(1)
	}

	manifestBytes, err := os.ReadFile(filepath.Join(absUI, "manifest.json"))
	if err != nil {
		os.Exit(1)
	}
	var manifest Manifest
	if err := json.Unmarshal(manifestBytes, &manifest); err != nil {
		os.Exit(1)
	}
	if len(manifest.Pages) == 0 {
		os.Exit(1)
	}

	reqMode := "warn"
	if manifest.Requirements != nil && manifest.Requirements.Mode != "" {
		reqMode = manifest.Requirements.Mode
	}
	reqChecks, reqFailed := readRequirements(filepath.Join(absIPC, "requirements.ini"), &reqMode)
	onRequirements := reqFailed && manifest.Requirements != nil && manifest.Requirements.Page != ""

	runtimeVersion, err := webviewloader.GetInstalledVersion()
	if err != nil {
		log.Printf("WebView2 runtime check failed: %v", err)
		if err := writeINI(filepath.Join(absIPC, "cmd.ini"), map[string]string{"action": "fallback"}); err != nil {
			log.Printf("cannot request installer fallback: %v", err)
		}
		os.Exit(3)
	}
	if runtimeVersion == "" {
		if err := writeINI(filepath.Join(absIPC, "cmd.ini"), map[string]string{"action": "fallback"}); err != nil {
			log.Printf("cannot request installer fallback: %v", err)
		}
		os.Exit(3)
	}

	stateINI := readINI(filepath.Join(absIPC, "state.ini"))
	defaultDir := manifest.Install.DefaultDir
	if *dirFlag != "" {
		defaultDir = *dirFlag
	} else if v := strings.TrimSpace(stateINI["defaultDir"]); v != "" {
		defaultDir = v
	}

	// Ensure progress.ini starts as UTF-16LE with BOM so NSIS WriteINIStr preserves Unicode paths.
	progressPath := filepath.Join(absIPC, "progress.ini")
	_ = writeUTF16File(progressPath, "")

	dataPath := filepath.Join(absIPC, "wv2-data")
	_ = os.MkdirAll(dataPath, 0o755)

	title := fmt.Sprintf("%s %s — Instalator", manifest.App.Name, manifest.App.Version)
	user32 := windows.NewLazySystemDLL("user32.dll")
	foregroundWindow, _, _ := user32.NewProc("GetForegroundWindow").Call()
	w := webview2.NewWithOptions(webview2.WebViewOptions{
		Debug:     false,
		AutoFocus: false,
		DataPath:  dataPath,
		WindowOptions: webview2.WindowOptions{
			Title:  title,
			Width:  760,
			Height: 540,
			Center: true,
		},
	})
	restoreForegroundWindow(foregroundWindow)
	if w == nil {
		_ = writeINI(filepath.Join(absIPC, "cmd.ini"), map[string]string{"action": "fallback"})
		os.Exit(3)
	}
	defer w.Destroy()
	w.SetSize(760, 540, webview2.HintFixed)

	host := &AppHost{
		w:        w,
		uiDir:    absUI,
		ipcDir:   absIPC,
		manifest: manifest,
		state: UIState{
			InstallPath:       defaultDir,
			DesktopShortcut:   manifest.Install.DesktopShortcut,
			StartMenuShortcut: manifest.Install.StartMenuShortcut,
		},
		stopPoll:           make(chan struct{}),
		stopBeat:           make(chan struct{}),
		requirements:       reqChecks,
		requirementsMode:   reqMode,
		requirementsFailed: reqFailed,
		onRequirements:     onRequirements,
	}

	// Watchdog heartbeat: NSIS polls heartbeat.ini and falls back to its
	// nsDialogs UI if this process dies or never starts writing.
	go host.writeHeartbeat()

	// Inject real host flag & state before every page loads.
	w.Init(`window.__CRONAZ_NATIVE_HOST__ = true;`)
	_ = w.Bind("__cronazHostSend", host.handleMessage)

	// Navigate to the requirements page when a check failed, otherwise to the
	// first wizard page (welcome.html).
	if onRequirements {
		host.navigateRequirements()
	} else {
		host.navigateIndex(0)
	}

	w.Run()

	host.shutdown()
}

func restoreForegroundWindow(hwnd uintptr) {
	if hwnd == 0 {
		return
	}
	result, _, _ := windows.NewLazySystemDLL("user32.dll").NewProc("SetForegroundWindow").Call(hwnd)
	if result == 0 {
		log.Printf("could not restore the foreground window after creating the WebView2 window")
	}
}

func (h *AppHost) handleMessage(raw string) {
	var msg HostMessage
	if err := json.Unmarshal([]byte(raw), &msg); err != nil {
		return
	}

	h.mu.Lock()
	if msg.State != nil {
		if msg.State.InstallPath != "" {
			h.state.InstallPath = msg.State.InstallPath
		}
		h.state.DesktopShortcut = msg.State.DesktopShortcut
		h.state.StartMenuShortcut = msg.State.StartMenuShortcut
		h.state.LicenseAccepted = msg.State.LicenseAccepted
	}
	h.mu.Unlock()

	switch msg.Type {
	case "ready":
		h.pushState()
		h.pushRequirements()
	case "continue":
		h.continueRequirements()
	case "next":
		if h.isOnRequirements() {
			h.continueRequirements()
		} else {
			h.step(1)
		}
	case "skip":
		if h.isOnRequirements() {
			h.continueRequirements()
		} else {
			h.step(1)
		}
	case "back":
		if !h.isOnRequirements() {
			h.step(-1)
		}
	case "setOption":
		var opt struct {
			Key   string          `json:"key"`
			Value json.RawMessage `json:"value"`
		}
		if err := json.Unmarshal(msg.Payload, &opt); err == nil {
			h.applyOption(opt.Key, opt.Value)
		}
	case "chooseDir":
		h.mu.Lock()
		current := h.state.InstallPath
		h.mu.Unlock()
		h.w.Dispatch(func() {
			picked, ok := pickFolder(uintptr(h.w.Window()), "Wybierz folder instalacji", current)
			if !ok || strings.TrimSpace(picked) == "" {
				return
			}
			h.mu.Lock()
			h.state.InstallPath = picked
			h.mu.Unlock()
			h.pushEvent("dirSelected", map[string]string{"path": picked})
			h.pushState()
		})
	case "install":
		h.startInstall()
	case "launch":
		h.launchInstalledApp()
	case "cancel", "close":
		h.mu.Lock()
		done := h.finished
		h.mu.Unlock()
		action := "cancel"
		if done || msg.Type == "close" {
			action = "close"
		}
		_ = writeINI(filepath.Join(h.ipcDir, "cmd.ini"), map[string]string{"action": action})
		h.mu.Lock()
		h.closed = true
		h.mu.Unlock()
		h.w.Terminate()
	}
}

func (h *AppHost) applyOption(key string, rawVal json.RawMessage) {
	h.mu.Lock()
	defer h.mu.Unlock()
	switch key {
	case "installPath":
		var v string
		if json.Unmarshal(rawVal, &v) == nil && strings.TrimSpace(v) != "" {
			h.state.InstallPath = v
		}
	case "desktopShortcut":
		var v bool
		if json.Unmarshal(rawVal, &v) == nil {
			h.state.DesktopShortcut = v
		}
	case "startMenuShortcut":
		var v bool
		if json.Unmarshal(rawVal, &v) == nil {
			h.state.StartMenuShortcut = v
		}
	case "licenseAccepted":
		var v bool
		if json.Unmarshal(rawVal, &v) == nil {
			h.state.LicenseAccepted = v
		}
	}
}

func (h *AppHost) step(delta int) {
	h.mu.Lock()
	next := h.currentIndex + delta
	if next < 0 || next >= len(h.manifest.Pages) {
		h.mu.Unlock()
		return
	}
	h.mu.Unlock()
	h.navigateIndex(next)
}

func (h *AppHost) isOnRequirements() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.onRequirements
}

// continueRequirements leaves the requirements page for the first wizard page.
// It only works in "warn" mode; in "block" mode the page cannot be left.
func (h *AppHost) continueRequirements() {
	h.mu.Lock()
	if !h.onRequirements || h.requirementsMode == "block" {
		h.mu.Unlock()
		return
	}
	h.onRequirements = false
	h.mu.Unlock()
	h.navigateIndex(0)
}

func (h *AppHost) navigateRequirements() {
	if h.manifest.Requirements == nil || h.manifest.Requirements.Page == "" {
		return
	}
	fullPath := filepath.Join(h.uiDir, filepath.FromSlash(h.manifest.Requirements.Page))
	u := fileURL(fullPath)
	h.w.Dispatch(func() {
		h.w.Navigate(u)
	})
}

func (h *AppHost) navigateIndex(idx int) {
	h.mu.Lock()
	if idx < 0 || idx >= len(h.manifest.Pages) {
		h.mu.Unlock()
		return
	}
	h.currentIndex = idx
	h.onRequirements = false
	page := h.manifest.Pages[idx]
	h.mu.Unlock()

	fullPath := filepath.Join(h.uiDir, filepath.FromSlash(page.File))
	u := fileURL(fullPath)
	h.w.Dispatch(func() {
		h.w.Navigate(u)
	})
}

func (h *AppHost) navigateByID(id string) bool {
	h.mu.Lock()
	idx := -1
	for i, p := range h.manifest.Pages {
		if p.ID == id {
			idx = i
			break
		}
	}
	h.mu.Unlock()
	if idx < 0 {
		return false
	}
	h.navigateIndex(idx)
	return true
}

func (h *AppHost) startInstall() {
	h.mu.Lock()
	if h.installing || h.finished || h.onRequirements {
		h.mu.Unlock()
		return
	}
	h.installing = true
	st := h.state
	h.mu.Unlock()

	h.navigateByID("progress")

	desktop := "0"
	if st.DesktopShortcut {
		desktop = "1"
	}
	startMenu := "0"
	if st.StartMenuShortcut {
		startMenu = "1"
	}

	_ = writeINI(filepath.Join(h.ipcDir, "cmd.ini"), map[string]string{
		"action":            "install",
		"installPath":       st.InstallPath,
		"desktopShortcut":   desktop,
		"startMenuShortcut": startMenu,
	})

	go h.pollProgress()
}

func (h *AppHost) pollProgress() {
	progressPath := filepath.Join(h.ipcDir, "progress.ini")
	ticker := time.NewTicker(40 * time.Millisecond)
	defer ticker.Stop()

	lastKey := ""
	for {
		select {
		case <-h.stopPoll:
			return
		case <-ticker.C:
			vals := readINI(progressPath)
			if len(vals) == 0 {
				continue
			}
			pctStr := vals["percent"]
			phase := vals["phase"]
			msg := vals["message"]
			key := pctStr + "|" + phase + "|" + msg
			if key == lastKey {
				continue
			}
			lastKey = key

			pct, _ := strconv.Atoi(pctStr)
			h.pushEvent("progress", map[string]any{
				"percent": pct,
				"phase":   phase,
				"message": msg,
			})

			if phase == "done" {
				h.mu.Lock()
				h.installing = false
				h.finished = true
				if v := vals["installPath"]; v != "" {
					h.state.InstallPath = v
				}
				if v := vals["exePath"]; v != "" {
					h.exePath = v
				} else {
					h.exePath = filepath.Join(h.state.InstallPath, h.manifest.Install.Executable)
				}
				h.mu.Unlock()

				time.Sleep(350 * time.Millisecond)
				h.navigateByID("finish")
				return
			}
			if phase == "error" {
				h.mu.Lock()
				h.installing = false
				h.mu.Unlock()
				return
			}
		}
	}
}

func (h *AppHost) launchInstalledApp() {
	h.mu.Lock()
	exe := h.exePath
	dir := h.state.InstallPath
	if exe == "" {
		exe = filepath.Join(dir, h.manifest.Install.Executable)
	}
	h.mu.Unlock()

	ext := strings.ToLower(filepath.Ext(exe))
	var cmd *exec.Cmd
	if ext == ".cmd" || ext == ".bat" {
		cmd = exec.Command("cmd.exe", "/C", "start", "", exe)
	} else {
		cmd = exec.Command(exe)
	}
	cmd.Dir = dir
	_ = cmd.Start()
}

func (h *AppHost) writeHeartbeat() {
	path := filepath.Join(h.ipcDir, "heartbeat.ini")
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-h.stopBeat:
			return
		case <-ticker.C:
			h.beat++
			_ = writeINI(path, map[string]string{"beat": strconv.Itoa(h.beat)})
		}
	}
}

func (h *AppHost) pushState() {
	h.mu.Lock()
	st := h.state
	h.mu.Unlock()
	h.pushEvent("state", st)
}

func (h *AppHost) pushRequirements() {
	h.mu.Lock()
	checks := h.requirements
	mode := h.requirementsMode
	failed := h.requirementsFailed
	h.mu.Unlock()
	if len(checks) == 0 {
		return
	}
	h.pushEvent("requirements", map[string]any{
		"mode":   mode,
		"failed": failed,
		"checks": checks,
	})
}

// readRequirements parses requirements.ini written by NSIS CheckRequirements.
func readRequirements(path string, mode *string) ([]RequirementCheck, bool) {
	vals := readINI(path)
	if len(vals) == 0 {
		return nil, false
	}
	if m := vals["mode"]; m != "" {
		*mode = m
	}
	var checks []RequirementCheck
	addCheck := func(key string, numeric bool) {
		req, ok := vals[key+".required"]
		if !ok || req == "" {
			return
		}
		act := vals[key+".actual"]
		c := RequirementCheck{Key: key, Required: req, Actual: act, OK: vals[key+".ok"] == "1"}
		if numeric {
			if n, err := strconv.Atoi(req); err == nil {
				c.Required = n
			}
			if n, err := strconv.Atoi(act); err == nil {
				c.Actual = n
			}
		}
		checks = append(checks, c)
	}
	addCheck("windows", false)
	addCheck("arch", false)
	addCheck("ram", true)
	addCheck("disk", true)
	return checks, vals["failed"] == "1"
}

func (h *AppHost) pushEvent(evType string, payload any) {
	data, err := json.Marshal(map[string]any{
		"type":    evType,
		"payload": payload,
	})
	if err != nil {
		return
	}
	js := fmt.Sprintf("window.__cronazReceiveHostMessage && window.__cronazReceiveHostMessage(%s);", string(data))
	h.w.Dispatch(func() {
		h.w.Eval(js)
	})
}

func (h *AppHost) shutdown() {
	h.mu.Lock()
	alreadyClosed := h.closed
	done := h.finished
	h.closed = true
	h.mu.Unlock()
	close(h.stopPoll)
	close(h.stopBeat)

	if !alreadyClosed {
		action := "cancel"
		if done {
			action = "close"
		}
		_ = writeINI(filepath.Join(h.ipcDir, "cmd.ini"), map[string]string{"action": action})
	}
}

func fileURL(winPath string) string {
	slash := filepath.ToSlash(winPath)
	if !strings.HasPrefix(slash, "/") {
		slash = "/" + slash
	}
	u := url.URL{
		Scheme: "file",
		Path:   slash,
	}
	return u.String()
}

func writeINI(path string, kv map[string]string) error {
	var b strings.Builder
	b.WriteString("[cronaz]\r\n")
	for k, v := range kv {
		clean := strings.ReplaceAll(strings.ReplaceAll(v, "\r", ""), "\n", " ")
		b.WriteString(k)
		b.WriteString("=")
		b.WriteString(clean)
		b.WriteString("\r\n")
	}
	tmp := path + ".tmp"
	if err := writeUTF16File(tmp, b.String()); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func writeUTF16File(path, content string) error {
	runes := utf16.Encode([]rune(content))
	var buf bytes.Buffer
	buf.Write([]byte{0xFF, 0xFE}) // UTF-16LE BOM
	for _, r := range runes {
		_ = binary.Write(&buf, binary.LittleEndian, r)
	}
	return os.WriteFile(path, buf.Bytes(), 0o644)
}

func readINI(path string) map[string]string {
	out := map[string]string{}
	raw, err := os.ReadFile(path)
	if err != nil || len(raw) == 0 {
		return out
	}

	var text string
	if len(raw) >= 2 && raw[0] == 0xFF && raw[1] == 0xFE {
		u16 := make([]uint16, (len(raw)-2)/2)
		for i := range u16 {
			u16[i] = binary.LittleEndian.Uint16(raw[2+i*2:])
		}
		text = string(utf16.Decode(u16))
	} else {
		text = string(bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF}))
	}

	inSection := false
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, ";") || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			sec := strings.ToLower(strings.TrimSpace(line[1 : len(line)-1]))
			inSection = (sec == "cronaz")
			continue
		}
		if !inSection {
			continue
		}
		idx := strings.IndexByte(line, '=')
		if idx <= 0 {
			continue
		}
		k := strings.TrimSpace(line[:idx])
		v := strings.TrimSpace(line[idx+1:])
		out[k] = v
	}
	return out
}
