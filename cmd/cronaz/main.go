package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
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
	Payload  PayloadConfig  `json:"payload"`
	Install  InstallConfig  `json:"install"`
	Output   OutputConfig   `json:"output"`
}

type AppConfig struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Version   string `json:"version"`
	Publisher string `json:"publisher"`
	Tagline   string `json:"tagline"`
}

type BrandingConfig struct {
	PrimaryColor string `json:"primaryColor"`
	Logo         string `json:"logo"`
}

type PayloadConfig struct {
	From       string `json:"from"`
	Executable string `json:"executable"`
}

type InstallConfig struct {
	DefaultDir string `json:"defaultDir"`
	Mode       string `json:"mode"`
}

type OutputConfig struct {
	Dir      string `json:"dir"`
	Filename string `json:"filename"`
}

type templateData struct {
	AppID           string
	AppName         string
	AppVersion      string
	Publisher       string
	Tagline         string
	ExecutionLevel  string
	DefaultDir      string
	PayloadDir      string
	Executable      string
	OutFile         string
	PrimaryColorHex string
	TitleText       string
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

Page custom CronazWelcomePage
!insertmacro MUI_PAGE_INSTFILES

!insertmacro MUI_LANGUAGE "Polish"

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

  ${NSD_CreateLabel} 0 38u 100% 34u "{{.Tagline}}$\r$\nWydawca: {{.Publisher}}"
  Pop $LabelInfo

  ${NSD_CreateLabel} 0 82u 100% 28u "Folder instalacji:$\r$\n$INSTDIR"
  Pop $LabelPath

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
	fmt.Println("  cronaz build -c <sciezka/do/cronaz.json> [--makensis <sciezka>] [--keep-nsi]")
}

func cmdBuild(args []string) error {
	fs := flag.NewFlagSet("build", flag.ContinueOnError)
	configPath := fs.String("c", "cronaz.json", "ścieżka do pliku konfiguracyjnego JSON")
	makensisOverride := fs.String("makensis", "", "opcjonalna ścieżka do makensis.exe")
	keepNSI := fs.Bool("keep-nsi", false, "zachowaj wygenerowany plik .nsi w katalogu wyjściowym")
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

	filename := applyTemplate(cfg.Output.Filename, map[string]string{
		"name":    strings.ReplaceAll(cfg.App.Name, " ", "-"),
		"version": cfg.App.Version,
	})
	outFile := filepath.Join(outDir, filename)

	defaultDir := resolveInstallDirTokens(cfg.Install.DefaultDir, cfg.App.ID, cfg.App.Name)
	execLevel := "user"
	if cfg.Install.Mode == "per-machine" {
		execLevel = "admin"
	}

	tagline := cfg.App.Tagline
	if tagline == "" {
		tagline = fmt.Sprintf("Ten kreator zainstaluje aplikację %s na Twoim komputerze.", cfg.App.Name)
	}

	data := templateData{
		AppID:           escapeNSIS(cfg.App.ID),
		AppName:         escapeNSIS(cfg.App.Name),
		AppVersion:      escapeNSIS(cfg.App.Version),
		Publisher:       escapeNSIS(cfg.App.Publisher),
		Tagline:         escapeNSIS(tagline),
		ExecutionLevel:  execLevel,
		DefaultDir:      defaultDir,
		PayloadDir:      escapeNSIS(payloadDir),
		Executable:      escapeNSIS(cfg.Payload.Executable),
		OutFile:         escapeNSIS(outFile),
		PrimaryColorHex: strings.TrimPrefix(cfg.Branding.PrimaryColor, "#"),
		TitleText:       escapeNSIS(fmt.Sprintf("Witaj w instalatorze %s", cfg.App.Name)),
	}

	var buf bytes.Buffer
	// UTF-8 BOM so NSIS always parses Polish characters cleanly.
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
		tmpDir, err := os.MkdirTemp("", "cronaz-*")
		if err != nil {
			return err
		}
		defer os.RemoveAll(tmpDir)
		nsiPath = filepath.Join(tmpDir, "installer.nsi")
	}

	if err := os.WriteFile(nsiPath, buf.Bytes(), 0o644); err != nil {
		return fmt.Errorf("zapis skryptu .nsi nie powiódł się: %w", err)
	}

	fmt.Printf("cronaz: config=%s\n", absConfig)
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
	return nil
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

func resolveInstallDirTokens(tpl, appID, appName string) string {
	r := strings.NewReplacer(
		"${LOCALAPPDATA}", "$LOCALAPPDATA",
		"${PROGRAMFILES}", "$PROGRAMFILES64",
		"${appId}", escapeNSIS(appID),
		"${appName}", escapeNSIS(appName),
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
