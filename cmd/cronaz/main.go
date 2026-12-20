package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"html"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"text/template"
	"time"
)

type Config struct {
	App      AppConfig      `json:"app"`
	Branding BrandingConfig `json:"branding"`
	Pages    PagesConfig    `json:"pages"`
	Payload  PayloadConfig  `json:"payload"`
	Install  InstallConfig  `json:"install"`
	Output   OutputConfig   `json:"output"`
}

type AppConfig struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Version      string `json:"version"`
	Publisher    string `json:"publisher"`
	PublisherURL string `json:"publisherUrl"`
	Tagline      string `json:"tagline"`
}

type BrandingConfig struct {
	PrimaryColor    string `json:"primaryColor"`
	AccentColor     string `json:"accentColor"`
	BackgroundColor string `json:"backgroundColor"`
	TextColor       string `json:"textColor"`
	Logo            string `json:"logo"`
}

type PagesConfig struct {
	Dir     string            `json:"dir"`
	Order   []string          `json:"order"`
	License *LicensePageCfg   `json:"license"`
	Privacy *PrivacyPageCfg   `json:"privacy"`
}

type LicensePageCfg struct {
	File       string `json:"file"`
	MustScroll bool   `json:"mustScroll"`
}

type PrivacyPageCfg struct {
	File string `json:"file"`
}

type PayloadConfig struct {
	From       string `json:"from"`
	Executable string `json:"executable"`
}

type InstallConfig struct {
	DefaultDir        string `json:"defaultDir"`
	Mode              string `json:"mode"`
	DesktopShortcut   *bool  `json:"desktopShortcut"`
	StartMenuShortcut *bool  `json:"startMenuShortcut"`
}

type OutputConfig struct {
	Dir      string `json:"dir"`
	Filename string `json:"filename"`
}

type uiManifest struct {
	App      AppConfig      `json:"app"`
	Branding manifestBrand  `json:"branding"`
	Install  manifestInst   `json:"install"`
	Pages    []manifestPage `json:"pages"`
}

type manifestBrand struct {
	PrimaryColor    string `json:"primaryColor"`
	AccentColor     string `json:"accentColor"`
	BackgroundColor string `json:"backgroundColor"`
	TextColor       string `json:"textColor"`
	Logo            string `json:"logo,omitempty"`
}

type manifestInst struct {
	DefaultDir        string `json:"defaultDir"`
	Mode              string `json:"mode"`
	DesktopShortcut   bool   `json:"desktopShortcut"`
	StartMenuShortcut bool   `json:"startMenuShortcut"`
	Executable        string `json:"executable"`
}

type manifestPage struct {
	ID         string `json:"id"`
	File       string `json:"file"`
	MustScroll bool   `json:"mustScroll,omitempty"`
}

type templateData struct {
	AppID          string
	AppName        string
	AppVersion     string
	Publisher      string
	Tagline        string
	ExecutionLevel string
	DefaultDir     string
	PayloadDir     string
	UIDir          string
	Executable     string
	OutFile        string
	TitleText      string
	PageCount      int
}

const nsisTemplate = `Unicode true
SetCompressor /SOLID lzma

!include "MUI2.nsh"
!include "nsDialogs.nsh"
!include "LogicLib.nsh"

Name "{{.AppName}} {{.AppVersion}}"
OutFile "{{.OutFile}}"
InstallDir "{{.DefaultDir}}"
RequestExecutionLevel {{.ExecutionLevel}}

!define MUI_ABORTWARNING
!define MUI_BGCOLOR "FFFFFF"

Var Dialog
Var LabelTitle
Var LabelInfo
Var LabelPath
Var LabelUI

Page custom CronazWelcomePage
!insertmacro MUI_PAGE_INSTFILES

!insertmacro MUI_LANGUAGE "Polish"

Function .onInit
  ${IfNot} ${Silent}
    InitPluginsDir
    SetOutPath "$PLUGINSDIR\cronaz-ui"
    File /r "{{.UIDir}}\*.*"
  ${EndIf}
FunctionEnd

; Fallback UI (nsDialogs) do czasu kompilacji natywnego pluginu cronazui.dll (WebView2).
; Spakowane strony HTML znajdują się już w "$PLUGINSDIR\cronaz-ui\pages\*.html".
Function CronazWelcomePage
  !insertmacro MUI_HEADER_TEXT "{{.AppName}}" "Instalacja wersji {{.AppVersion}}"

  nsDialogs::Create 1018
  Pop $Dialog
  ${If} $Dialog == error
    Abort
  ${EndIf}

  ${NSD_CreateLabel} 0 8u 100% 24u "{{.TitleText}}"
  Pop $LabelTitle
  CreateFont $0 "Segoe UI" 13 700
  SendMessage $LabelTitle ${WM_SETFONT} $0 0

  ${NSD_CreateLabel} 0 36u 100% 30u "{{.Tagline}}$\r$\nWydawca: {{.Publisher}}"
  Pop $LabelInfo

  ${NSD_CreateLabel} 0 70u 100% 26u "Folder instalacji:$\r$\n$INSTDIR"
  Pop $LabelPath

  ${NSD_CreateLabel} 0 102u 100% 28u "Tryb zgodności nsDialogs (spakowano {{.PageCount}} stron HTML do pakietu instalatora).$\r$\nKliknij Dalej, aby rozpakować pliki aplikacji."
  Pop $LabelUI

  nsDialogs::Show
FunctionEnd

Section "Instalacja" SecMain
  SetOutPath "$INSTDIR"
  File /r "{{.PayloadDir}}\*.*"
  WriteUninstaller "$INSTDIR\Uninstall.exe"
SectionEnd

Section "Uninstall"
  RMDir /r "$INSTDIR"
SectionEnd
`

const bridgeJS = `/* cronaz-bridge.js — mostek stron HTML <-> host NSIS (WebView2) lub tryb podglądu */
(function () {
  var STORAGE_KEY = 'cronaz_preview_state_v1';
  var manifest = window.__CRONAZ_MANIFEST__ || { app: {}, branding: {}, install: {}, pages: [] };
  var pages = manifest.pages || [];
  var isWebViewHost = !!(window.chrome && window.chrome.webview && typeof window.chrome.webview.postMessage === 'function');
  var progressListeners = [];

  function loadState() {
    try {
      var raw = sessionStorage.getItem(STORAGE_KEY);
      if (raw) return JSON.parse(raw);
    } catch (_) {}
    return {
      installPath: (manifest.install && manifest.install.defaultDir) || '',
      desktopShortcut: manifest.install ? manifest.install.desktopShortcut !== false : true,
      startMenuShortcut: manifest.install ? manifest.install.startMenuShortcut !== false : true,
      licenseAccepted: false
    };
  }

  function saveState(state) {
    try {
      sessionStorage.setItem(STORAGE_KEY, JSON.stringify(state));
    } catch (_) {}
  }

  var state = loadState();

  function currentPageIndex() {
    var path = window.location.pathname.replace(/\\/g, '/');
    for (var i = 0; i < pages.length; i++) {
      if (path.endsWith('/' + pages[i].id + '.html') || path.endsWith('/' + pages[i].file)) {
        return i;
      }
    }
    return 0;
  }

  function navigateTo(index) {
    if (index < 0 || index >= pages.length) return;
    window.location.href = pages[index].id + '.html';
  }

  function sendHost(type, payload) {
    if (!isWebViewHost) return false;
    window.chrome.webview.postMessage({ type: type, payload: payload || {}, state: state });
    return true;
  }

  function emitProgress(ev) {
    for (var i = 0; i < progressListeners.length; i++) {
      try { progressListeners[i](ev); } catch (_) {}
    }
  }

  function syncBoundInputs() {
    var nodes = document.querySelectorAll('[data-cronaz-bind]');
    for (var i = 0; i < nodes.length; i++) {
      var el = nodes[i];
      var key = el.getAttribute('data-cronaz-bind');
      if (!key) continue;
      if (el.type === 'checkbox') {
        el.checked = !!state[key];
      } else if ('value' in el && el.tagName !== 'BUTTON') {
        if (state[key] !== undefined && state[key] !== null) el.value = String(state[key]);
      } else {
        if (state[key] !== undefined && state[key] !== null) el.textContent = String(state[key]);
      }
    }
  }

  function setOption(key, value) {
    state[key] = value;
    saveState(state);
    sendHost('setOption', { key: key, value: value });
    syncBoundInputs();
  }

  function next() {
    if (sendHost('next')) return;
    navigateTo(currentPageIndex() + 1);
  }

  function back() {
    if (sendHost('back')) return;
    navigateTo(currentPageIndex() - 1);
  }

  function skip() {
    if (sendHost('skip')) return;
    navigateTo(currentPageIndex() + 1);
  }

  function cancel() {
    if (sendHost('cancel')) return;
    alert('Tryb podglądu: instalator zostałby zamknięty.');
  }

  function launch() {
    if (sendHost('launch')) return;
    var exe = (manifest.install && manifest.install.executable) || 'app';
    alert('Tryb podglądu: uruchomiono by ' + state.installPath + '\\' + exe);
  }

  function chooseDir() {
    if (sendHost('chooseDir', { current: state.installPath })) return;
    var picked = window.prompt('Wybierz folder instalacji (tryb podglądu):', state.installPath);
    if (picked && picked.trim()) {
      setOption('installPath', picked.trim());
    }
  }

  function install() {
    if (sendHost('install', state)) return;
    var idx = -1;
    for (var i = 0; i < pages.length; i++) {
      if (pages[i].id === 'progress') { idx = i; break; }
    }
    if (idx >= 0 && currentPageIndex() !== idx) {
      navigateTo(idx);
      return;
    }
    startPreviewProgress();
  }

  function startPreviewProgress() {
    var steps = [
      { percent: 15, phase: 'extract', message: 'Rozpakowywanie plików aplikacji...' },
      { percent: 55, phase: 'extract', message: 'Kopiowanie zasobów do folderu docelowego...' },
      { percent: 75, phase: 'shortcuts', message: 'Tworzenie skrótów...' },
      { percent: 90, phase: 'registry', message: 'Rejestracja w Panelu sterowania...' },
      { percent: 100, phase: 'done', message: 'Instalacja zakończona!' }
    ];
    var i = 0;
    function tick() {
      if (i >= steps.length) {
        setTimeout(function () { navigateTo(currentPageIndex() + 1); }, 650);
        return;
      }
      emitProgress(steps[i]);
      i++;
      setTimeout(tick, 450);
    }
    tick();
  }

  if (isWebViewHost && typeof window.chrome.webview.addEventListener === 'function') {
    window.chrome.webview.addEventListener('message', function (ev) {
      var msg = ev.data || {};
      if (msg.type === 'progress') emitProgress(msg.payload || {});
      if (msg.type === 'dirSelected' && msg.payload && msg.payload.path) {
        setOption('installPath', msg.payload.path);
      }
      if (msg.type === 'state' && msg.payload) {
        state = Object.assign({}, state, msg.payload);
        saveState(state);
        syncBoundInputs();
      }
    });
  }

  window.cronaz = {
    mode: isWebViewHost ? 'webview2' : 'preview',
    config: manifest,
    state: state,
    next: next,
    back: back,
    skip: skip,
    cancel: cancel,
    install: install,
    launch: launch,
    chooseDir: chooseDir,
    setOption: setOption,
    onProgress: function (cb) {
      if (typeof cb === 'function') progressListeners.push(cb);
    },
    _startPreviewProgress: startPreviewProgress
  };

  document.addEventListener('DOMContentLoaded', function () {
    syncBoundInputs();

    document.addEventListener('change', function (ev) {
      var el = ev.target;
      if (!el || !el.getAttribute) return;
      var key = el.getAttribute('data-cronaz-bind');
      if (!key) return;
      var val = el.type === 'checkbox' ? !!el.checked : el.value;
      setOption(key, val);
    });

    document.addEventListener('click', function (ev) {
      var target = ev.target;
      while (target && target !== document) {
        var action = target.getAttribute && target.getAttribute('data-cronaz-action');
        if (action) {
          ev.preventDefault();
          if (action === 'next') next();
          else if (action === 'back') back();
          else if (action === 'skip') skip();
          else if (action === 'install') install();
          else if (action === 'choose-dir') chooseDir();
          else if (action === 'cancel') cancel();
          else if (action === 'launch') launch();
          return;
        }
        target = target.parentNode;
      }
    });

    var current = pages[currentPageIndex()];
    if (!isWebViewHost && current && current.id === 'progress') {
      startPreviewProgress();
    }
  });
})();
`

const pageFileExt = ".html.cronaz"

var defaultPagesOrder = []string{"welcome", "license", "privacy", "options", "progress", "finish"}

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}

	switch os.Args[1] {
	case "build":
		if err := cmdBuild(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "cronaz: błąd: %v\n", err)
			os.Exit(1)
		}
	case "help", "-h", "--help":
		usage()
	default:
		fmt.Fprintf(os.Stderr, "cronaz: nieznana komenda %q\n\n", os.Args[1])
		usage()
		os.Exit(2)
	}
}

func usage() {
	fmt.Println("Użycie:")
	fmt.Println("  cronaz build -c <sciezka/do/cronaz.json> [--makensis <sciezka>] [--keep-nsi] [--keep-ui]")
}

func cmdBuild(args []string) error {
	fs := flag.NewFlagSet("build", flag.ContinueOnError)
	configPath := fs.String("c", "cronaz.json", "ścieżka do pliku konfiguracyjnego JSON")
	makensisOverride := fs.String("makensis", "", "opcjonalna ścieżka do makensis.exe")
	keepNSI := fs.Bool("keep-nsi", false, "zachowaj wygenerowany plik .nsi w katalogu wyjściowym")
	keepUI := fs.Bool("keep-ui", false, "zachowaj wyrenderowany folder ui/ w katalogu wyjściowym (podgląd HTML)")
	if err := fs.Parse(args); err != nil {
		return err
	}

	t0 := time.Now()
	absConfig, err := filepath.Abs(*configPath)
	if err != nil {
		return fmt.Errorf("nieprawidłowa ścieżka configu: %w", err)
	}
	rootDir := filepath.Dir(absConfig)

	cfg, err := loadAndValidateConfig(absConfig, rootDir)
	if err != nil {
		return err
	}

	makensisPath, err := findMakensis(*makensisOverride)
	if err != nil {
		return err
	}

	payloadDir := resolveRel(rootDir, cfg.Payload.From)
	outDir := resolveRel(rootDir, cfg.Output.Dir)
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return fmt.Errorf("nie można utworzyć katalogu wyjściowego: %w", err)
	}

	var uiDir string
	var tmpDir string
	cleanupTmp := func() {
		if tmpDir != "" {
			_ = os.RemoveAll(tmpDir)
		}
	}
	defer cleanupTmp()

	if *keepUI {
		uiDir = filepath.Join(outDir, "ui")
		_ = os.RemoveAll(uiDir)
	} else {
		tmpDir, err = os.MkdirTemp("", "cronaz-*")
		if err != nil {
			return err
		}
		uiDir = filepath.Join(tmpDir, "ui")
	}

	pageCount, err := stageUIPages(cfg, rootDir, uiDir)
	if err != nil {
		return err
	}

	filename := applyTemplate(cfg.Output.Filename, map[string]string{
		"name":    strings.ReplaceAll(cfg.App.Name, " ", "-"),
		"version": cfg.App.Version,
	})
	outFile := filepath.Join(outDir, filename)

	defaultDirNSIS := resolveInstallDirTokensNSIS(cfg.Install.DefaultDir, cfg.App.ID, cfg.App.Name)
	execLevel := "user"
	if cfg.Install.Mode == "per-machine" {
		execLevel = "admin"
	}

	data := templateData{
		AppID:          escapeNSIS(cfg.App.ID),
		AppName:        escapeNSIS(cfg.App.Name),
		AppVersion:     escapeNSIS(cfg.App.Version),
		Publisher:      escapeNSIS(cfg.App.Publisher),
		Tagline:        escapeNSIS(cfg.App.Tagline),
		ExecutionLevel: execLevel,
		DefaultDir:     defaultDirNSIS,
		PayloadDir:     escapeNSIS(payloadDir),
		UIDir:          escapeNSIS(uiDir),
		Executable:     escapeNSIS(cfg.Payload.Executable),
		OutFile:        escapeNSIS(outFile),
		TitleText:      escapeNSIS(fmt.Sprintf("Witaj w instalatorze %s", cfg.App.Name)),
		PageCount:      pageCount,
	}

	var buf bytes.Buffer
	buf.Write([]byte{0xEF, 0xBB, 0xBF})

	tmpl, err := template.New("installer").Parse(nsisTemplate)
	if err != nil {
		return err
	}
	if err := tmpl.Execute(&buf, data); err != nil {
		return err
	}

	var nsiPath string
	if *keepNSI {
		nsiPath = filepath.Join(outDir, "installer.nsi")
	} else {
		if tmpDir == "" {
			tmpDir, err = os.MkdirTemp("", "cronaz-*")
			if err != nil {
				return err
			}
		}
		nsiPath = filepath.Join(tmpDir, "installer.nsi")
	}

	if err := os.WriteFile(nsiPath, buf.Bytes(), 0o644); err != nil {
		return fmt.Errorf("zapis skryptu .nsi nie powiódł się: %w", err)
	}

	fmt.Printf("cronaz: config=%s\n", absConfig)
	fmt.Printf("cronaz: pages=%s (%d stron)\n", resolveRel(rootDir, cfg.Pages.Dir), pageCount)
	fmt.Printf("cronaz: makensis=%s\n", makensisPath)
	fmt.Printf("cronaz: budowanie %s...\n", outFile)

	cmd := exec.Command(makensisPath, "/V2", nsiPath)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("makensis zwrócił błąd: %w", err)
	}

	st, err := os.Stat(outFile)
	if err != nil {
		return fmt.Errorf("nie znaleziono pliku wynikowego %s: %w", outFile, err)
	}

	fmt.Printf("cronaz: gotowe (%s, %d B, %s)\n", outFile, st.Size(), time.Since(t0).Round(time.Millisecond))
	if *keepUI {
		fmt.Printf("cronaz: podgląd stron HTML zapisany w %s\n", filepath.Join(uiDir, "pages", cfg.Pages.Order[0]+".html"))
	}
	return nil
}

func stageUIPages(cfg Config, rootDir, uiDir string) (int, error) {
	pagesOutDir := filepath.Join(uiDir, "pages")
	assetsOutDir := filepath.Join(uiDir, "assets")
	if err := os.MkdirAll(pagesOutDir, 0o755); err != nil {
		return 0, fmt.Errorf("nie można utworzyć katalogu UI: %w", err)
	}
	if err := os.MkdirAll(assetsOutDir, 0o755); err != nil {
		return 0, fmt.Errorf("nie można utworzyć katalogu zasobów UI: %w", err)
	}

	logoRel := ""
	if cfg.Branding.Logo != "" {
		logoSrc := resolveRel(rootDir, cfg.Branding.Logo)
		ext := strings.ToLower(filepath.Ext(logoSrc))
		if ext == "" {
			ext = ".svg"
		}
		logoDst := filepath.Join(assetsOutDir, "logo"+ext)
		if err := copyFile(logoSrc, logoDst); err != nil {
			return 0, fmt.Errorf("nie udało się skopiować logo: %w", err)
		}
		logoRel = "../assets/logo" + ext
	}

	licenseText := ""
	mustScroll := false
	if cfg.Pages.License != nil {
		mustScroll = cfg.Pages.License.MustScroll
		if cfg.Pages.License.File != "" {
			b, err := os.ReadFile(resolveRel(rootDir, cfg.Pages.License.File))
			if err != nil {
				return 0, fmt.Errorf("nie można odczytać pliku licencji: %w", err)
			}
			licenseText = string(b)
		}
	}

	privacyText := ""
	if cfg.Pages.Privacy != nil && cfg.Pages.Privacy.File != "" {
		b, err := os.ReadFile(resolveRel(rootDir, cfg.Pages.Privacy.File))
		if err != nil {
			return 0, fmt.Errorf("nie można odczytać pliku prywatności: %w", err)
		}
		privacyText = string(b)
	}

	desktopShortcut := true
	if cfg.Install.DesktopShortcut != nil {
		desktopShortcut = *cfg.Install.DesktopShortcut
	}
	startMenuShortcut := true
	if cfg.Install.StartMenuShortcut != nil {
		startMenuShortcut = *cfg.Install.StartMenuShortcut
	}

	displayDefaultDir := resolveInstallDirTokensDisplay(cfg.Install.DefaultDir, cfg.App.ID, cfg.App.Name)

	manifest := uiManifest{
		App: cfg.App,
		Branding: manifestBrand{
			PrimaryColor:    cfg.Branding.PrimaryColor,
			AccentColor:     cfg.Branding.AccentColor,
			BackgroundColor: cfg.Branding.BackgroundColor,
			TextColor:       cfg.Branding.TextColor,
			Logo:            logoRel,
		},
		Install: manifestInst{
			DefaultDir:        displayDefaultDir,
			Mode:              cfg.Install.Mode,
			DesktopShortcut:   desktopShortcut,
			StartMenuShortcut: startMenuShortcut,
			Executable:        cfg.Payload.Executable,
		},
	}

	pagesSrcDir := resolveRel(rootDir, cfg.Pages.Dir)
	for _, id := range cfg.Pages.Order {
		ms := false
		if id == "license" && mustScroll {
			ms = true
		}
		manifest.Pages = append(manifest.Pages, manifestPage{
			ID:         id,
			File:       "pages/" + id + ".html",
			MustScroll: ms,
		})
	}

	manifestJSON, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return 0, err
	}
	if err := os.WriteFile(filepath.Join(uiDir, "manifest.json"), manifestJSON, 0o644); err != nil {
		return 0, err
	}

	manifestJS := "window.__CRONAZ_MANIFEST__ = " + string(manifestJSON) + ";\n\n" + bridgeJS
	if err := os.WriteFile(filepath.Join(uiDir, "cronaz-bridge.js"), []byte(manifestJS), 0o644); err != nil {
		return 0, err
	}

	total := len(cfg.Pages.Order)
	for idx, id := range cfg.Pages.Order {
		srcPath := filepath.Join(pagesSrcDir, id+pageFileExt)
		raw, err := os.ReadFile(srcPath)
		if err != nil {
			return 0, fmt.Errorf("brak strony %s (wymagane rozszerzenie %s): %w", srcPath, pageFileExt, err)
		}

		vars := map[string]string{
			"app.id":                   html.EscapeString(cfg.App.ID),
			"app.name":                 html.EscapeString(cfg.App.Name),
			"app.version":              html.EscapeString(cfg.App.Version),
			"app.publisher":            html.EscapeString(cfg.App.Publisher),
			"app.publisherUrl":         html.EscapeString(cfg.App.PublisherURL),
			"app.tagline":              html.EscapeString(cfg.App.Tagline),
			"branding.primaryColor":    html.EscapeString(cfg.Branding.PrimaryColor),
			"branding.accentColor":     html.EscapeString(cfg.Branding.AccentColor),
			"branding.backgroundColor": html.EscapeString(cfg.Branding.BackgroundColor),
			"branding.textColor":       html.EscapeString(cfg.Branding.TextColor),
			"branding.logo":            html.EscapeString(logoRel),
			"install.defaultDir":       html.EscapeString(displayDefaultDir),
			"install.mode":             html.EscapeString(cfg.Install.Mode),
			"license.text":             html.EscapeString(licenseText),
			"license.mustScroll":       fmt.Sprintf("%t", mustScroll),
			"privacy.text":             html.EscapeString(privacyText),
			"page.id":                  html.EscapeString(id),
			"page.index":               fmt.Sprintf("%d", idx+1),
			"page.total":               fmt.Sprintf("%d", total),
		}

		rendered := renderHTML(string(raw), vars, cfg.Branding)
		dstPath := filepath.Join(pagesOutDir, id+".html")
		if err := os.WriteFile(dstPath, []byte(rendered), 0o644); err != nil {
			return 0, fmt.Errorf("nie udało się zapisać strony %s: %w", dstPath, err)
		}
	}

	return total, nil
}

func renderHTML(src string, vars map[string]string, brand BrandingConfig) string {
	out := src
	for k, v := range vars {
		out = strings.ReplaceAll(out, "{{"+k+"}}", v)
	}

	inject := fmt.Sprintf(
		"<style id=\"cronaz-vars\">:root{--cronaz-primary:%s;--cronaz-accent:%s;--cronaz-bg:%s;--cronaz-text:%s;}</style>\n",
		brand.PrimaryColor,
		brand.AccentColor,
		brand.BackgroundColor,
		brand.TextColor,
	)
	if !strings.Contains(out, "cronaz-bridge.js") {
		inject += "<script src=\"../cronaz-bridge.js\" defer></script>\n"
	}

	lower := strings.ToLower(out)
	if idx := strings.Index(lower, "</head>"); idx >= 0 {
		out = out[:idx] + inject + out[idx:]
	} else {
		out = inject + out
	}
	return out
}

func loadAndValidateConfig(path, rootDir string) (Config, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return Config{}, fmt.Errorf("nie można odczytać configu %s: %w", path, err)
	}

	var cfg Config
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return Config{}, fmt.Errorf("błąd składni JSON w %s: %w", path, err)
	}

	// Defaults
	if cfg.App.Publisher == "" {
		cfg.App.Publisher = "Unknown Publisher"
	}
	if cfg.App.Tagline == "" {
		cfg.App.Tagline = fmt.Sprintf("Ten kreator zainstaluje aplikację %s na Twoim komputerze.", cfg.App.Name)
	}
	if cfg.Branding.PrimaryColor == "" {
		cfg.Branding.PrimaryColor = "#4f46e5"
	}
	if cfg.Branding.AccentColor == "" {
		cfg.Branding.AccentColor = "#a855f7"
	}
	if cfg.Branding.BackgroundColor == "" {
		cfg.Branding.BackgroundColor = "#0b0d14"
	}
	if cfg.Branding.TextColor == "" {
		cfg.Branding.TextColor = "#f3f4f6"
	}
	if cfg.Pages.Dir == "" {
		cfg.Pages.Dir = "installer/pages"
	}
	if len(cfg.Pages.Order) == 0 {
		cfg.Pages.Order = append([]string(nil), defaultPagesOrder...)
	}
	if cfg.Install.Mode == "" {
		cfg.Install.Mode = "per-user"
	}
	if cfg.Install.DefaultDir == "" {
		if cfg.Install.Mode == "per-machine" {
			cfg.Install.DefaultDir = `${PROGRAMFILES}\${appName}`
		} else {
			cfg.Install.DefaultDir = `${LOCALAPPDATA}\Programs\${appId}`
		}
	}
	if cfg.Output.Dir == "" {
		cfg.Output.Dir = "dist-installer"
	}
	if cfg.Output.Filename == "" {
		cfg.Output.Filename = "${name}-Setup-${version}.exe"
	}

	// Validation
	var errs []string
	if strings.TrimSpace(cfg.App.ID) == "" {
		errs = append(errs, "app.id jest wymagane")
	}
	if strings.TrimSpace(cfg.App.Name) == "" {
		errs = append(errs, "app.name jest wymagane")
	}
	if strings.TrimSpace(cfg.App.Version) == "" {
		errs = append(errs, "app.version jest wymagane")
	}
	if cfg.Install.Mode != "per-user" && cfg.Install.Mode != "per-machine" {
		errs = append(errs, "install.mode musi być 'per-user' albo 'per-machine'")
	}
	if strings.TrimSpace(cfg.Payload.From) == "" {
		errs = append(errs, "payload.from jest wymagane")
	} else {
		payloadDir := resolveRel(rootDir, cfg.Payload.From)
		if info, err := os.Stat(payloadDir); err != nil || !info.IsDir() {
			errs = append(errs, fmt.Sprintf("payload.from nie istnieje lub nie jest folderem: %s", payloadDir))
		} else if strings.TrimSpace(cfg.Payload.Executable) == "" {
			errs = append(errs, "payload.executable jest wymagane")
		} else {
			exePath := filepath.Join(payloadDir, cfg.Payload.Executable)
			if _, err := os.Stat(exePath); err != nil {
				errs = append(errs, fmt.Sprintf("payload.executable nie istnieje: %s", exePath))
			}
		}
	}

	pagesDir := resolveRel(rootDir, cfg.Pages.Dir)
	if info, err := os.Stat(pagesDir); err != nil || !info.IsDir() {
		errs = append(errs, fmt.Sprintf("pages.dir nie istnieje lub nie jest folderem: %s", pagesDir))
	} else {
		reportedWrongExt := map[string]bool{}
		if entries, err := os.ReadDir(pagesDir); err == nil {
			for _, e := range entries {
				if e.IsDir() {
					continue
				}
				name := e.Name()
				lower := strings.ToLower(name)
				if strings.HasSuffix(lower, ".html") || strings.HasSuffix(lower, ".htm") {
					base := strings.TrimSuffix(name, filepath.Ext(name))
					expected := base + pageFileExt
					reportedWrongExt[strings.ToLower(name)] = true
					errs = append(errs, fmt.Sprintf(
						"znaleziono %s w %s — strony cronaz muszą mieć rozszerzenie %s (zmień nazwę na %s)",
						name, pagesDir, pageFileExt, expected,
					))
				}
			}
		}

		for _, id := range cfg.Pages.Order {
			if strings.ContainsAny(id, `/\..`) {
				errs = append(errs, fmt.Sprintf("nieprawidłowa nazwa strony w pages.order: %q", id))
				continue
			}
			expectedName := id + pageFileExt
			p := filepath.Join(pagesDir, expectedName)
			if _, err := os.Stat(p); err != nil {
				legacyName := id + ".html"
				if reportedWrongExt[strings.ToLower(legacyName)] {
					continue
				}
				errs = append(errs, fmt.Sprintf("brak wymaganego pliku strony: %s (oczekiwana nazwa: %s)", p, expectedName))
			}
		}
	}
	if cfg.Branding.Logo != "" {
		if _, err := os.Stat(resolveRel(rootDir, cfg.Branding.Logo)); err != nil {
			errs = append(errs, fmt.Sprintf("branding.logo nie istnieje: %s", resolveRel(rootDir, cfg.Branding.Logo)))
		}
	}
	if cfg.Pages.License != nil && cfg.Pages.License.File != "" {
		if _, err := os.Stat(resolveRel(rootDir, cfg.Pages.License.File)); err != nil {
			errs = append(errs, fmt.Sprintf("pages.license.file nie istnieje: %s", resolveRel(rootDir, cfg.Pages.License.File)))
		}
	}
	if cfg.Pages.Privacy != nil && cfg.Pages.Privacy.File != "" {
		if _, err := os.Stat(resolveRel(rootDir, cfg.Pages.Privacy.File)); err != nil {
			errs = append(errs, fmt.Sprintf("pages.privacy.file nie istnieje: %s", resolveRel(rootDir, cfg.Pages.Privacy.File)))
		}
	}

	if len(errs) > 0 {
		return Config{}, errors.New("nieprawidłowy config:\n  - " + strings.Join(errs, "\n  - "))
	}

	return cfg, nil
}

func findMakensis(override string) (string, error) {
	if override != "" {
		if _, err := os.Stat(override); err != nil {
			return "", fmt.Errorf("podany makensis nie istnieje: %s", override)
		}
		return filepath.Abs(override)
	}
	if env := os.Getenv("MAKENSIS"); env != "" {
		if _, err := os.Stat(env); err == nil {
			return filepath.Abs(env)
		}
	}

	candidates := []string{
		filepath.Join("tools", "nsis", "makensis.exe"),
	}
	if exe, err := os.Executable(); err == nil {
		exeDir := filepath.Dir(exe)
		candidates = append(candidates,
			filepath.Join(exeDir, "tools", "nsis", "makensis.exe"),
			filepath.Join(exeDir, "..", "tools", "nsis", "makensis.exe"),
		)
	}
	for _, c := range candidates {
		if _, err := os.Stat(c); err == nil {
			return filepath.Abs(c)
		}
	}

	if p, err := exec.LookPath("makensis"); err == nil {
		return p, nil
	}

	systemCandidates := []string{
		`C:\Program Files (x86)\NSIS\makensis.exe`,
		`C:\Program Files\NSIS\makensis.exe`,
	}
	for _, c := range systemCandidates {
		if _, err := os.Stat(c); err == nil {
			return c, nil
		}
	}

	return "", errors.New("nie znaleziono makensis.exe (sprawdzono --makensis, MAKENSIS, tools/nsis/makensis.exe, PATH i Program Files)")
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer out.Close()

	if _, err := io.Copy(out, in); err != nil {
		return err
	}
	return out.Close()
}

func resolveRel(rootDir, p string) string {
	if filepath.IsAbs(p) {
		return filepath.Clean(p)
	}
	return filepath.Clean(filepath.Join(rootDir, p))
}

func applyTemplate(tpl string, vars map[string]string) string {
	out := tpl
	for k, v := range vars {
		out = strings.ReplaceAll(out, "${"+k+"}", v)
	}
	return out
}

func resolveInstallDirTokensNSIS(tpl, appID, appName string) string {
	r := strings.NewReplacer(
		"${LOCALAPPDATA}", "$LOCALAPPDATA",
		"${PROGRAMFILES}", "$PROGRAMFILES64",
		"${appId}", escapeNSIS(appID),
		"${appName}", escapeNSIS(appName),
	)
	return r.Replace(tpl)
}

func resolveInstallDirTokensDisplay(tpl, appID, appName string) string {
	r := strings.NewReplacer(
		"${LOCALAPPDATA}", `%LOCALAPPDATA%`,
		"${PROGRAMFILES}", `%PROGRAMFILES%`,
		"${appId}", appID,
		"${appName}", appName,
	)
	return r.Replace(tpl)
}

func escapeNSIS(s string) string {
	s = strings.ReplaceAll(s, "$", "$$")
	s = strings.ReplaceAll(s, `"`, `$\"`)
	s = strings.ReplaceAll(s, "\r\n", `$\r$\n`)
	s = strings.ReplaceAll(s, "\n", `$\r$\n`)
	return s
}
