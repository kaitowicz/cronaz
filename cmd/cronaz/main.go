package main

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"html"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"text/template"
	"time"
	"unicode/utf16"

	"github.com/kaitowicz/cronaz/internal/logo"
)

type Config struct {
	App       AppConfig      `json:"app"`
	Branding  BrandingConfig `json:"branding"`
	Pages     PagesConfig    `json:"pages"`
	Payload   PayloadConfig  `json:"payload"`
	Install   InstallConfig  `json:"install"`
	UI        UIConfig       `json:"ui"`
	BuildDist OutputConfig   `json:"build_dist"`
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
	Logo string `json:"logo"`
	Icon string `json:"icon"`
}

type PagesConfig struct {
	Dir     string          `json:"dir"`
	Order   []string        `json:"order"`
	License *LicensePageCfg `json:"license"`
	Privacy *PrivacyPageCfg `json:"privacy"`
	Finish  *FinishPageCfg  `json:"finish"`
}

type LicensePageCfg struct {
	File       string `json:"file"`
	MustScroll bool   `json:"mustScroll"`
}

type PrivacyPageCfg struct {
	File string `json:"file"`
}

type FinishPageCfg struct {
	RunApp *bool `json:"runApp"`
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

type UIConfig struct {
	// Mode: "full" (default, WebView2 + pages), "quick" (straight to
	// the NSIS progressbar, no window), "wizard" (classic NSIS nsDialogs,
	// no WebView2).
	Mode string `json:"mode"`
}

type uiManifest struct {
	App      AppConfig      `json:"app"`
	Branding manifestBrand  `json:"branding"`
	Install  manifestInst   `json:"install"`
	Finish   manifestFinish `json:"finish"`
	Pages    []manifestPage `json:"pages"`
}

type manifestBrand struct {
	Logo string `json:"logo,omitempty"`
}

type manifestInst struct {
	DefaultDir        string `json:"defaultDir"`
	Mode              string `json:"mode"`
	DesktopShortcut   bool   `json:"desktopShortcut"`
	StartMenuShortcut bool   `json:"startMenuShortcut"`
	Executable        string `json:"executable"`
}

type manifestFinish struct {
	RunApp bool `json:"runApp"`
}

type manifestPage struct {
	ID         string `json:"id"`
	File       string `json:"file"`
	MustScroll bool   `json:"mustScroll,omitempty"`
}

type payloadItem struct {
	AbsPath   string
	IsDir     bool
	OutDir    string
	Name      string
	Percent   int
	Index     int
	Total     int
	SizeBytes int64
	SleepMs   int
}

type templateData struct {
	AppID             string
	AppName           string
	AppVersion        string
	Publisher         string
	Tagline           string
	ExecutionLevel    string
	DefaultDir        string
	PayloadItems      []payloadItem
	VerifyFiles       []string
	ExeRelPath        string
	ExeImageName      string
	InstallerIcon     string
	IconFileName      string
	ExeDetectPS       string
	ExeKillPS         string
	UIMode            string
	UIDir             string
	UIHostExe         string
	Executable        string
	OutFile           string
	TitleText         string
	PageCount         int
	ShowProgress      bool
	PayloadSizeKB     int64
	DesktopShortcut   string
	StartMenuShortcut string
}

const nsisTemplate = `Unicode true
SetCompressor /SOLID lzma
SetOverwrite on

!include "MUI2.nsh"
!include "nsDialogs.nsh"
!include "LogicLib.nsh"

Name "{{.AppName}} {{.AppVersion}}"
OutFile "{{.OutFile}}"
InstallDir "{{.DefaultDir}}"
RequestExecutionLevel {{.ExecutionLevel}}

!define MUI_ABORTWARNING
!define MUI_BGCOLOR "FFFFFF"
{{if .InstallerIcon}}!define MUI_ICON "{{.InstallerIcon}}"
!define MUI_UNICON "{{.InstallerIcon}}"
{{end}}
{{if eq .ExecutionLevel "admin"}}!define UNINSTALL_ROOT HKLM{{else}}!define UNINSTALL_ROOT HKCU{{end}}

{{if ne .UIMode "quick"}}Var Dialog
Var LabelTitle
Var LabelInfo
Var LabelPath
Var LabelUI
Var OptDirEdit
Var OptDirBrowse
Var OptDesktopCheck
Var OptStartMenuCheck
{{end}}Var OptDesktop
Var OptStartMenu
Var AppCancelled
Var InstallFailed
{{if eq .UIMode "full"}}Var Action
Var ChosenDir
Var Beat
Var LastBeat
Var Stale
Var Installed
{{end}}

{{if ne .UIMode "quick"}}Page custom CronazWelcomePage
Page custom CronazOptionsPage CronazOptionsPageLeave{{end}}
!insertmacro MUI_PAGE_INSTFILES

!insertmacro MUI_LANGUAGE "English"

Function .onInit
  StrCpy $OptDesktop "{{.DesktopShortcut}}"
  StrCpy $OptStartMenu "{{.StartMenuShortcut}}"
{{if eq .UIMode "full"}}  StrCpy $Stale "0"
  StrCpy $LastBeat ""
  StrCpy $Installed "0"
{{end}}{{if eq .ExecutionLevel "admin"}}  SetShellVarContext all
{{end}}
  ${If} ${Silent}
    Return
  ${EndIf}
{{if eq .UIMode "full"}}
  InitPluginsDir
  SetOutPath "$PLUGINSDIR\cronaz-ui"
  File /r "{{.UIDir}}\*.*"

  SetOutPath "$PLUGINSDIR"
  File /oname=cronaz-ui.exe "{{.UIHostExe}}"

  WriteINIStr "$PLUGINSDIR\state.ini" "cronaz" "defaultDir" "$INSTDIR"
  Delete "$PLUGINSDIR\cmd.ini"
  Delete "$PLUGINSDIR\heartbeat.ini"

  Exec '"$PLUGINSDIR\cronaz-ui.exe" -ui "$PLUGINSDIR\cronaz-ui" -ipc "$PLUGINSDIR" -dir "$INSTDIR"'

  ; IPC loop with the WebView2 window (cmd.ini -> actions, progress.ini -> real progress).
  ; heartbeat.ini (rewritten every second by cronaz-ui) is the watchdog: if the UI
  ; process dies or never starts, we fall back to nsDialogs instead of hanging.
  ${Do}
    Sleep 80
    StrCpy $Beat ""
    ReadINIStr $Beat "$PLUGINSDIR\heartbeat.ini" "cronaz" "beat"
    ${If} $Beat == ""
      IntOp $Stale $Stale + 1
      ${If} $Stale > 1000
        ${If} $Installed == "1"
          SetErrorLevel 0
          Quit
        ${Else}
          Return
        ${EndIf}
      ${EndIf}
    ${ElseIf} $Beat == $LastBeat
      IntOp $Stale $Stale + 1
      ${If} $Stale > 150
        ${If} $Installed == "1"
          SetErrorLevel 0
          Quit
        ${Else}
          Return
        ${EndIf}
      ${EndIf}
    ${Else}
      StrCpy $Stale "0"
      StrCpy $LastBeat $Beat
    ${EndIf}
    ${If} ${FileExists} "$PLUGINSDIR\cmd.ini"
      ReadINIStr $Action "$PLUGINSDIR\cmd.ini" "cronaz" "action"

      ${If} $Action == "fallback"
        Delete "$PLUGINSDIR\cmd.ini"
        Return
      ${ElseIf} $Action == "install"
        ReadINIStr $ChosenDir "$PLUGINSDIR\cmd.ini" "cronaz" "installPath"
        ReadINIStr $OptDesktop "$PLUGINSDIR\cmd.ini" "cronaz" "desktopShortcut"
        ReadINIStr $OptStartMenu "$PLUGINSDIR\cmd.ini" "cronaz" "startMenuShortcut"
        ${If} $ChosenDir != ""
          ExpandEnvStrings $R8 "$ChosenDir"
          ${If} $R8 != ""
            StrCpy $INSTDIR "$R8"
          ${EndIf}
        ${EndIf}
        ${If} $OptDesktop == ""
          StrCpy $OptDesktop "{{.DesktopShortcut}}"
        ${EndIf}
        ${If} $OptStartMenu == ""
          StrCpy $OptStartMenu "{{.StartMenuShortcut}}"
        ${EndIf}
        Delete "$PLUGINSDIR\cmd.ini"
        Call KillRunningApp
        ${If} $AppCancelled == "1"
          WriteINIStr "$PLUGINSDIR\progress.ini" "cronaz" "percent" "0"
          WriteINIStr "$PLUGINSDIR\progress.ini" "cronaz" "message" "Installation cancelled: the application is still running."
          WriteINIStr "$PLUGINSDIR\progress.ini" "cronaz" "phase" "error"
          Sleep 300
        ${Else}
          StrCpy $R9 "1"
          Call ExtractPayload
          ${If} $InstallFailed != "1"
            StrCpy $Installed "1"
          ${EndIf}
        ${EndIf}
      ${ElseIf} $Action == "cancel"
        Delete "$PLUGINSDIR\cmd.ini"
        ${If} $Installed == "1"
          SetErrorLevel 0
        ${ElseIf} $InstallFailed == "1"
          SetErrorLevel 2
        ${Else}
          SetErrorLevel 1602
        ${EndIf}
        Quit
      ${ElseIf} $Action == "close"
        Delete "$PLUGINSDIR\cmd.ini"
        ${If} $InstallFailed == "1"
          SetErrorLevel 2
        ${Else}
          SetErrorLevel 0
        ${EndIf}
        Quit
      ${EndIf}
    ${EndIf}
  ${Loop}
{{else}}
  Return
{{end}}
FunctionEnd

; Pushes "1" on the stack when the app's exe image is running, "0" otherwise.
Function AppIsRunning
{{if .ExeDetectPS}}  nsExec::ExecToStack 'powershell -NoProfile -EncodedCommand {{.ExeDetectPS}}'
  Pop $0
  Pop $1
  ${If} $1 != ""
    Push "1"
  ${Else}
    Push "0"
  ${EndIf}
{{else if .ExeImageName}}  nsExec::ExecToStack 'cmd /c tasklist /FI "IMAGENAME eq {{.ExeImageName}}" /FO CSV /NH | findstr /I /C:"{{.ExeImageName}}"'
  Pop $0
  Pop $1
  ${If} $1 != ""
    Push "1"
  ${Else}
    Push "0"
  ${EndIf}
{{else}}  Push "0"
{{end}}FunctionEnd

; Asks the user whether to close the running app (skipped for /S), then kills
; it: script payloads (.cmd/.bat/.ps1/...) go through a PowerShell
; CommandLine match + Stop-Process, .exe payloads get a graceful taskkill /IM
; first and taskkill /F /T escalation if it survives ~5 s.
; Sets $AppCancelled to "1" when the user declines to close the app.
Function KillRunningApp
  StrCpy $AppCancelled "0"
{{if or .ExeImageName .ExeDetectPS}}  Call AppIsRunning
  Pop $0
  ${If} $0 == "1"
    ${IfNot} ${Silent}
      MessageBox MB_YESNO|MB_ICONQUESTION|MB_DEFBUTTON2 "The application is currently running.$\r$\nDo you want to close it and continue?" IDNO kill_declined
    ${EndIf}
{{if .ExeDetectPS}}    nsExec::ExecToLog 'powershell -NoProfile -EncodedCommand {{.ExeKillPS}}'
    Sleep 400
{{else}}    nsExec::ExecToLog 'taskkill /IM "{{.ExeImageName}}"'
    StrCpy $1 0
    ${Do}
      Sleep 500
      Call AppIsRunning
      Pop $2
      ${If} $2 == "0"
        Goto kill_force_done
      ${EndIf}
      IntOp $1 $1 + 1
    ${LoopUntil} $1 >= 10
    kill_force_done:
    nsExec::ExecToLog 'taskkill /F /IM "{{.ExeImageName}}" /T'
    Sleep 400
{{end}}    Goto kill_app_end
    kill_declined:
    StrCpy $AppCancelled "1"
  ${EndIf}
  kill_app_end:
{{end}}FunctionEnd

; Uninstaller-side variant: functions called from the uninstall section must
; be named un.* — same logic so locked files don't survive RMDir.
Function un.AppIsRunning
{{if .ExeDetectPS}}  nsExec::ExecToStack 'powershell -NoProfile -EncodedCommand {{.ExeDetectPS}}'
  Pop $0
  Pop $1
  ${If} $1 != ""
    Push "1"
  ${Else}
    Push "0"
  ${EndIf}
{{else if .ExeImageName}}  nsExec::ExecToStack 'cmd /c tasklist /FI "IMAGENAME eq {{.ExeImageName}}" /FO CSV /NH | findstr /I /C:"{{.ExeImageName}}"'
  Pop $0
  Pop $1
  ${If} $1 != ""
    Push "1"
  ${Else}
    Push "0"
  ${EndIf}
{{else}}  Push "0"
{{end}}FunctionEnd

Function un.KillRunningApp
  StrCpy $AppCancelled "0"
{{if or .ExeImageName .ExeDetectPS}}  Call un.AppIsRunning
  Pop $0
  ${If} $0 == "1"
    ${IfNot} ${Silent}
      MessageBox MB_YESNO|MB_ICONQUESTION|MB_DEFBUTTON2 "The application is currently running.$\r$\nDo you want to close it and continue with the uninstallation?" IDNO un_kill_declined
    ${EndIf}
{{if .ExeDetectPS}}    nsExec::ExecToLog 'powershell -NoProfile -EncodedCommand {{.ExeKillPS}}'
    Sleep 400
{{else}}    nsExec::ExecToLog 'taskkill /IM "{{.ExeImageName}}"'
    StrCpy $1 0
    ${Do}
      Sleep 500
      Call un.AppIsRunning
      Pop $2
      ${If} $2 == "0"
        Goto un_kill_force_done
      ${EndIf}
      IntOp $1 $1 + 1
    ${LoopUntil} $1 >= 10
    un_kill_force_done:
    nsExec::ExecToLog 'taskkill /F /IM "{{.ExeImageName}}" /T'
    Sleep 400
{{end}}    Goto un_kill_app_end
    un_kill_declined:
    StrCpy $AppCancelled "1"
  ${EndIf}
  un_kill_app_end:
{{end}}FunctionEnd

Function ExtractPayload
  StrCpy $InstallFailed "0"
{{range .PayloadItems}}
  {{if .OutDir}}SetOutPath "$INSTDIR\{{.OutDir}}"{{else}}SetOutPath "$INSTDIR"{{end}}
  {{if .IsDir}}File /r "{{.AbsPath}}\*.*"{{else}}File "{{.AbsPath}}"{{end}}
  IfErrors extract_rollback
  ${If} $R9 == "1"
    WriteINIStr "$PLUGINSDIR\progress.ini" "cronaz" "phase" "extract"
    WriteINIStr "$PLUGINSDIR\progress.ini" "cronaz" "percent" "{{.Percent}}"
    WriteINIStr "$PLUGINSDIR\progress.ini" "cronaz" "message" "Extracting: {{.Name}} ({{.Index}}/{{.Total}})"
    Sleep {{.SleepMs}}
  ${EndIf}
{{end}}
{{if .IconFileName}}  SetOutPath "$INSTDIR"
  File /oname={{.IconFileName}} "{{.InstallerIcon}}"
  IfErrors extract_rollback
  ${If} $R9 == "1"
    WriteINIStr "$PLUGINSDIR\progress.ini" "cronaz" "phase" "extract"
    WriteINIStr "$PLUGINSDIR\progress.ini" "cronaz" "message" "Extracting: {{.IconFileName}}"
    Sleep 30
  ${EndIf}
{{end}}

  ; Verification: every payload file must exist after extraction.
  ; File /r may silently skip a file locked by AV or a process.
  StrCpy $R7 "0"
  StrCpy $R8 ""
{{range .VerifyFiles}}  ${IfNot} ${FileExists} "$INSTDIR\{{.}}"
    IntOp $R7 $R7 + 1
    ${If} $R7 <= 8
      StrCpy $R8 "$R8{{.}}; "
    ${EndIf}
  ${EndIf}
{{end}}  ${If} $R7 > 0
    ${If} $R9 == "1"
      WriteINIStr "$PLUGINSDIR\progress.ini" "cronaz" "percent" "98"
      WriteINIStr "$PLUGINSDIR\progress.ini" "cronaz" "message" "Error: $R7 files missing after installation! ($R8...)"
      WriteINIStr "$PLUGINSDIR\progress.ini" "cronaz" "phase" "error"
      Sleep 60
    ${EndIf}
    Goto extract_rollback
  ${EndIf}

  ${If} $R9 == "1"
    ${If} $R7 == "0"
      WriteINIStr "$PLUGINSDIR\progress.ini" "cronaz" "phase" "finalize"
      WriteINIStr "$PLUGINSDIR\progress.ini" "cronaz" "percent" "99"
      WriteINIStr "$PLUGINSDIR\progress.ini" "cronaz" "message" "Configuring shortcuts and uninstaller..."
      Sleep 60
    ${EndIf}
  ${EndIf}

  ; Standard NSIS backend: shortcuts, Add/Remove Programs entry, uninstaller.
  ; Only reached when verification passed — failures jump to extract_rollback.
  ${If} $OptDesktop == "1"
    {{if .IconFileName}}CreateShortcut "$DESKTOP\{{.AppName}}.lnk" "$INSTDIR\{{.Executable}}" "" "$INSTDIR\{{.IconFileName}}" 0{{else}}CreateShortcut "$DESKTOP\{{.AppName}}.lnk" "$INSTDIR\{{.Executable}}"{{end}}
  ${EndIf}
  ${If} $OptStartMenu == "1"
    {{if .IconFileName}}CreateShortcut "$SMPROGRAMS\{{.AppName}}.lnk" "$INSTDIR\{{.Executable}}" "" "$INSTDIR\{{.IconFileName}}" 0{{else}}CreateShortcut "$SMPROGRAMS\{{.AppName}}.lnk" "$INSTDIR\{{.Executable}}"{{end}}
  ${EndIf}

  SetRegView 64
  WriteRegStr ${UNINSTALL_ROOT} "Software\Microsoft\Windows\CurrentVersion\Uninstall\{{.AppID}}" "DisplayName" "{{.AppName}}"
  WriteRegStr ${UNINSTALL_ROOT} "Software\Microsoft\Windows\CurrentVersion\Uninstall\{{.AppID}}" "DisplayVersion" "{{.AppVersion}}"
  WriteRegStr ${UNINSTALL_ROOT} "Software\Microsoft\Windows\CurrentVersion\Uninstall\{{.AppID}}" "Publisher" "{{.Publisher}}"
  WriteRegStr ${UNINSTALL_ROOT} "Software\Microsoft\Windows\CurrentVersion\Uninstall\{{.AppID}}" "InstallLocation" "$INSTDIR"
  WriteRegStr ${UNINSTALL_ROOT} "Software\Microsoft\Windows\CurrentVersion\Uninstall\{{.AppID}}" "UninstallString" "$\"$INSTDIR\Uninstall.exe$\""
  WriteRegStr ${UNINSTALL_ROOT} "Software\Microsoft\Windows\CurrentVersion\Uninstall\{{.AppID}}" "QuietUninstallString" "$\"$INSTDIR\Uninstall.exe$\" /S"
  {{if .IconFileName}}WriteRegStr ${UNINSTALL_ROOT} "Software\Microsoft\Windows\CurrentVersion\Uninstall\{{.AppID}}" "DisplayIcon" "$INSTDIR\{{.IconFileName}},0"{{else}}WriteRegStr ${UNINSTALL_ROOT} "Software\Microsoft\Windows\CurrentVersion\Uninstall\{{.AppID}}" "DisplayIcon" "$INSTDIR\{{.Executable}}"{{end}}
  WriteRegDWORD ${UNINSTALL_ROOT} "Software\Microsoft\Windows\CurrentVersion\Uninstall\{{.AppID}}" "EstimatedSize" {{.PayloadSizeKB}}
  WriteRegDWORD ${UNINSTALL_ROOT} "Software\Microsoft\Windows\CurrentVersion\Uninstall\{{.AppID}}" "NoModify" 1
  WriteRegDWORD ${UNINSTALL_ROOT} "Software\Microsoft\Windows\CurrentVersion\Uninstall\{{.AppID}}" "NoRepair" 1

  WriteUninstaller "$INSTDIR\Uninstall.exe"

  ${If} $R9 == "1"
    ${If} $R7 == "0"
      WriteINIStr "$PLUGINSDIR\progress.ini" "cronaz" "installPath" "$INSTDIR"
      WriteINIStr "$PLUGINSDIR\progress.ini" "cronaz" "exePath" "$INSTDIR\{{.ExeRelPath}}"
      WriteINIStr "$PLUGINSDIR\progress.ini" "cronaz" "percent" "100"
      WriteINIStr "$PLUGINSDIR\progress.ini" "cronaz" "message" "Installation finished!"
      WriteINIStr "$PLUGINSDIR\progress.ini" "cronaz" "phase" "done"
    ${EndIf}
  ${EndIf}
  Goto extract_end

  ; Rollback: remove everything this run may have created so a failed install
  ; never leaves a half-installed app behind.
extract_rollback:
  ${IfNot} ${Silent}
    ${If} $R9 != "1"
      MessageBox MB_ICONSTOP|MB_OK "Installation failed: not all files could be extracted.$\r$\nThe installation was rolled back."
    ${EndIf}
  ${EndIf}
  ${If} $OptDesktop == "1"
    Delete "$DESKTOP\{{.AppName}}.lnk"
  ${EndIf}
  ${If} $OptStartMenu == "1"
    Delete "$SMPROGRAMS\{{.AppName}}.lnk"
  ${EndIf}
  SetRegView 64
  DeleteRegKey ${UNINSTALL_ROOT} "Software\Microsoft\Windows\CurrentVersion\Uninstall\{{.AppID}}"
  Delete "$INSTDIR\Uninstall.exe"
  RMDir /r "$INSTDIR"
  StrCpy $InstallFailed "1"
  SetErrorLevel 2

extract_end:
FunctionEnd

{{if ne .UIMode "quick"}}; Fallback UI (nsDialogs) used only when WebView2 Runtime is missing on the machine.
Function CronazWelcomePage
  !insertmacro MUI_HEADER_TEXT "{{.AppName}}" "Installing version {{.AppVersion}}"

  nsDialogs::Create 1018
  Pop $Dialog
  ${If} $Dialog == error
    Abort
  ${EndIf}

  ${NSD_CreateLabel} 0 8u 100% 24u "{{.TitleText}}"
  Pop $LabelTitle
  CreateFont $0 "Segoe UI" 13 700
  SendMessage $LabelTitle ${WM_SETFONT} $0 0

  ${NSD_CreateLabel} 0 36u 100% 30u "{{.Tagline}}$\r$\nPublisher: {{.Publisher}}"
  Pop $LabelInfo

  ${NSD_CreateLabel} 0 70u 100% 26u "Installation folder:$\r$\n$INSTDIR"
  Pop $LabelPath

  ${NSD_CreateLabel} 0 102u 100% 28u "{{if eq .UIMode "wizard"}}Basic NSIS installer mode.$\r$\nClick Next to choose a folder and unpack the application files.{{else}}WebView2 Runtime is missing — running in nsDialogs compatibility mode.$\r$\nClick Next to unpack the application files.{{end}}"
  Pop $LabelUI

  nsDialogs::Show
FunctionEnd

; Options page (nsDialogs) — shown in "wizard" mode and as the fallback UI
; when WebView2 is missing. Skipped entirely in "quick" mode.
Function CronazOptionsPage
  !insertmacro MUI_HEADER_TEXT "{{.AppName}}" "Installation options"

  nsDialogs::Create 1018
  Pop $Dialog
  ${If} $Dialog == error
    Abort
  ${EndIf}

  ${NSD_CreateLabel} 0 10u 100% 24u "Installation folder:"
  Pop $LabelPath

  ${NSD_CreateText} 0 36u 214u 24u ""
  Pop $OptDirEdit
  SendMessage $OptDirEdit ${WM_SETTEXT} 0 STR:$INSTDIR

  ${NSD_CreateButton} 220u 36u 52u 24u "Browse..."
  Pop $OptDirBrowse
  ${NSD_OnClick} $OptDirBrowse CronazBrowseDir

  ${NSD_CreateCheckbox} 0 78u 100% 20u "Create a &desktop shortcut"
  Pop $OptDesktopCheck
  ${If} $OptDesktop == "1"
    SendMessage $OptDesktopCheck ${BM_SETCHECK} ${BST_CHECKED} 0
  ${EndIf}

  ${NSD_CreateCheckbox} 0 102u 100% 20u "Create a &Start Menu shortcut"
  Pop $OptStartMenuCheck
  ${If} $OptStartMenu == "1"
    SendMessage $OptStartMenuCheck ${BM_SETCHECK} ${BST_CHECKED} 0
  ${EndIf}

  nsDialogs::Show
FunctionEnd

Function CronazOptionsPageLeave
  ${NSD_GetText} $OptDirEdit $R0
  ${If} $R0 != ""
    StrCpy $INSTDIR $R0
  ${EndIf}
  ${NSD_GetState} $OptDesktopCheck $R1
  ${If} $R1 == ${BST_CHECKED}
    StrCpy $OptDesktop "1"
  ${Else}
    StrCpy $OptDesktop "0"
  ${EndIf}
  ${NSD_GetState} $OptStartMenuCheck $R1
  ${If} $R1 == ${BST_CHECKED}
    StrCpy $OptStartMenu "1"
  ${Else}
    StrCpy $OptStartMenu "0"
  ${EndIf}
FunctionEnd

Function CronazBrowseDir
  ${NSD_GetText} $OptDirEdit $R0
  nsDialogs::SelectFolderDialog "Choose installation folder" $R0
  Pop $R1
  ${If} $R1 != "error"
    ${NSD_SetText} $OptDirEdit $R1
  ${EndIf}
FunctionEnd
{{end}}
Section "Installation" SecMain
  Call KillRunningApp
  ${If} $AppCancelled != "1"
    StrCpy $R9 "0"
    Call ExtractPayload
    ${If} $InstallFailed == "1"
      SetErrorLevel 2
      Quit
    ${EndIf}
  ${Else}
    SetErrorLevel 1602
    Quit
  ${EndIf}
SectionEnd

Section "Uninstall"
{{if eq .ExecutionLevel "admin"}}  SetShellVarContext all
{{end}}  Call un.KillRunningApp
  ${If} $AppCancelled != "1"
    Delete "$DESKTOP\{{.AppName}}.lnk"
    Delete "$SMPROGRAMS\{{.AppName}}.lnk"
    SetRegView 64
    DeleteRegKey ${UNINSTALL_ROOT} "Software\Microsoft\Windows\CurrentVersion\Uninstall\{{.AppID}}"
    RMDir /r "$INSTDIR"
  ${Else}
    SetErrorLevel 1602
  ${EndIf}
SectionEnd
`

const bridgeJS = `/* cronaz-bridge.js — bridge between .html.cronaz pages and the WebView2 / NSIS host, or preview mode */
(function () {
  var STORAGE_KEY = 'cronaz_preview_state_v1';
  var manifest = window.__CRONAZ_MANIFEST__ || { app: {}, branding: {}, install: {}, finish: { runApp: true }, pages: [] };
  var pages = manifest.pages || [];
  var isGoHost = !!(window.__CRONAZ_NATIVE_HOST__ && typeof window.__cronazHostSend === 'function');
  var isWebViewPlugin = !!(!isGoHost && window.chrome && window.chrome.webview && typeof window.chrome.webview.postMessage === 'function');
  var isNative = isGoHost || isWebViewPlugin;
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
    if (isGoHost) {
      window.__cronazHostSend(JSON.stringify({ type: type, payload: payload || {}, state: state }));
      return true;
    }
    if (isWebViewPlugin) {
      window.chrome.webview.postMessage({ type: type, payload: payload || {}, state: state });
      return true;
    }
    return false;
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

  function applyConfigVisibility() {
    var runAppEnabled = !manifest.finish || manifest.finish.runApp !== false;
    var launchButtons = document.querySelectorAll('[data-cronaz-action="launch"]');
    for (var i = 0; i < launchButtons.length; i++) {
      launchButtons[i].style.display = runAppEnabled ? '' : 'none';
    }
  }

  function handleIncomingHostMessage(msg) {
    msg = msg || {};
    if (msg.type === 'progress') emitProgress(msg.payload || {});
    if (msg.type === 'dirSelected' && msg.payload && msg.payload.path) {
      state.installPath = msg.payload.path;
      saveState(state);
      syncBoundInputs();
    }
    if (msg.type === 'state' && msg.payload) {
      state = Object.assign({}, state, msg.payload);
      saveState(state);
      syncBoundInputs();
    }
  }

  window.__cronazReceiveHostMessage = handleIncomingHostMessage;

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
    alert('Preview mode: the installer would be closed.');
  }

  function close() {
    if (sendHost('close')) return;
    alert('Preview mode: the installer would be closed.');
  }

  function launch() {
    if (sendHost('launch')) return;
    var exe = (manifest.install && manifest.install.executable) || 'app';
    alert('Preview mode: would launch ' + state.installPath + '\\' + exe);
  }

  function chooseDir() {
    if (sendHost('chooseDir', { current: state.installPath })) return;
    var picked = window.prompt('Choose installation folder (preview mode):', state.installPath);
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
      { percent: 20, phase: 'extract', message: 'Extracting application files...' },
      { percent: 60, phase: 'extract', message: 'Copying resources to the target folder...' },
      { percent: 100, phase: 'done', message: 'Installation finished!' }
    ];
    var i = 0;
    function tick() {
      if (i >= steps.length) {
        setTimeout(function () { navigateTo(currentPageIndex() + 1); }, 500);
        return;
      }
      emitProgress(steps[i]);
      i++;
      setTimeout(tick, 400);
    }
    tick();
  }

  if (isWebViewPlugin && typeof window.chrome.webview.addEventListener === 'function') {
    window.chrome.webview.addEventListener('message', function (ev) {
      handleIncomingHostMessage(ev.data || {});
    });
  }

  window.cronaz = {
    mode: isGoHost ? 'webview2-go' : (isWebViewPlugin ? 'webview2-plugin' : 'preview'),
    config: manifest,
    state: state,
    next: next,
    back: back,
    skip: skip,
    cancel: cancel,
    close: close,
    install: install,
    launch: launch,
    chooseDir: chooseDir,
    setOption: setOption,
    onProgress: function (cb) {
      if (typeof cb === 'function') progressListeners.push(cb);
    }
  };

  document.addEventListener('DOMContentLoaded', function () {
    syncBoundInputs();
    applyConfigVisibility();
    sendHost('ready');

    document.addEventListener('input', function (ev) {
      var el = ev.target;
      if (!el || !el.getAttribute) return;
      if (el.tagName !== 'INPUT' || el.type === 'checkbox') return;
      var key = el.getAttribute('data-cronaz-bind');
      if (!key) return;
      state[key] = el.value;
      saveState(state);
      sendHost('setOption', { key: key, value: el.value });
    });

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
          else if (action === 'close') close();
          else if (action === 'launch') launch();
          return;
        }
        target = target.parentNode;
      }
    });

    var current = pages[currentPageIndex()];
    if (!isNative && current && current.id === 'progress') {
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
			fmt.Fprintf(os.Stderr, "cronaz: error: %v\n", err)
			os.Exit(1)
		}
	case "install":
		if err := cmdInstall(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "cronaz: error: %v\n", err)
			os.Exit(1)
		}
	case "uninstall":
		if err := cmdUninstall(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "cronaz: error: %v\n", err)
			os.Exit(1)
		}
	case "help", "-h", "--help":
		usage()
	default:
		fmt.Fprintf(os.Stderr, "cronaz: unknown command %q\n\n", os.Args[1])
		usage()
		os.Exit(2)
	}
}

func usage() {
	logo.Print(os.Stdout)
	fmt.Println("Usage:")
	fmt.Println("  cronaz build -c <path/to/cronaz.json> [--makensis <path>] [--ui-host <path>] [--keep-nsi] [--keep-ui]")
	fmt.Println("  cronaz install [--dir <path>] [--no-path]   — installs cronaz to %LOCALAPPDATA%\\Programs\\cronaz and adds it to PATH")
	fmt.Println("  cronaz uninstall [--dir <path>]           — removes the cronaz installation and its PATH entry")
}

func cmdBuild(args []string) error {
	fs := flag.NewFlagSet("build", flag.ContinueOnError)
	configPath := fs.String("c", "cronaz.json", "path to the JSON config file")
	makensisOverride := fs.String("makensis", "", "optional path to makensis.exe")
	uiHostOverride := fs.String("ui-host", "", "optional path to a prebuilt cronaz-ui.exe")
	keepNSI := fs.Bool("keep-nsi", false, "keep the generated .nsi file in the output directory")
	keepUI := fs.Bool("keep-ui", false, "keep the rendered ui/ folder in the output directory (HTML preview)")
	if err := fs.Parse(args); err != nil {
		return err
	}

	logo.Print(os.Stdout)

	t0 := time.Now()
	absConfig, err := filepath.Abs(*configPath)
	if err != nil {
		return fmt.Errorf("invalid config path: %w", err)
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
	payloadItems, verifyFiles, payloadSizeKB, err := collectPayloadItems(payloadDir)
	if err != nil {
		return err
	}

	outDir := resolveRel(rootDir, cfg.BuildDist.Dir)
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return fmt.Errorf("cannot create output directory: %w", err)
	}

	tmpDir, err := os.MkdirTemp("", "cronaz-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmpDir)

	if *keepNSI {
		*keepUI = true // the generated .nsi references the rendered ui/ dir — keep it too
	}

	uiMode := cfg.UI.Mode
	if uiMode == "" {
		uiMode = "full"
	}

	var uiDir, uiHostExe string
	pageCount := 0
	if uiMode == "full" {
		if *keepUI {
			uiDir = filepath.Join(outDir, "ui")
			_ = os.RemoveAll(uiDir)
		} else {
			uiDir = filepath.Join(tmpDir, "ui")
		}

		var err error
		pageCount, err = stageUIPages(cfg, rootDir, uiDir)
		if err != nil {
			return err
		}

		uiHostExe, err = resolveOrBuildUIHost(*uiHostOverride, tmpDir)
		if err != nil {
			return err
		}
	}

	filename := applyTemplate(cfg.BuildDist.Filename, map[string]string{
		"name":    strings.ReplaceAll(cfg.App.Name, " ", "-"),
		"version": cfg.App.Version,
	})
	outFile := filepath.Join(outDir, filename)

	defaultDirNSIS := resolveInstallDirTokensNSIS(cfg.Install.DefaultDir, cfg.App.ID, cfg.App.Name)
	execLevel := "user"
	if cfg.Install.Mode == "per-machine" {
		execLevel = "admin"
	}

	desktopShortcut := true
	if cfg.Install.DesktopShortcut != nil {
		desktopShortcut = *cfg.Install.DesktopShortcut
	}
	startMenuShortcut := true
	if cfg.Install.StartMenuShortcut != nil {
		startMenuShortcut = *cfg.Install.StartMenuShortcut
	}

	exeRel := ""
	if rel, err := filepath.Rel(payloadDir, filepath.Join(payloadDir, cfg.Payload.Executable)); err == nil {
		exeRel = escapeNSIS(rel)
	}

	exeDetectPS, exeKillPS := scriptProcessCommands(cfg.Payload.Executable)

	installerIcon := ""
	if cfg.Branding.Icon != "" {
		iconPath := resolveRel(rootDir, cfg.Branding.Icon)
		if st, err := os.Stat(iconPath); err != nil || st.IsDir() {
			return fmt.Errorf("branding.icon does not exist or is not a file: %s", iconPath)
		}
		installerIcon = escapeNSIS(iconPath)
	}

	iconFileName := ""
	if installerIcon != "" {
		iconFileName = pickIconFileName(payloadDir)
		verifyFiles = append(verifyFiles, escapeNSIS(iconFileName))
	}

	data := templateData{
		AppID:             escapeNSIS(cfg.App.ID),
		AppName:           escapeNSIS(cfg.App.Name),
		AppVersion:        escapeNSIS(cfg.App.Version),
		Publisher:         escapeNSIS(cfg.App.Publisher),
		Tagline:           escapeNSIS(cfg.App.Tagline),
		ExecutionLevel:    execLevel,
		DefaultDir:        defaultDirNSIS,
		PayloadItems:      payloadItems,
		VerifyFiles:       verifyFiles,
		ExeRelPath:        exeRel,
		ExeImageName:      escapeNSIS(filepath.Base(cfg.Payload.Executable)),
		InstallerIcon:     installerIcon,
		IconFileName:      escapeNSIS(iconFileName),
		ExeDetectPS:       exeDetectPS,
		ExeKillPS:         exeKillPS,
		UIMode:            uiMode,
		UIDir:             escapeNSIS(uiDir),
		UIHostExe:         escapeNSIS(uiHostExe),
		Executable:        escapeNSIS(cfg.Payload.Executable),
		OutFile:           escapeNSIS(outFile),
		TitleText:         escapeNSIS(fmt.Sprintf("Welcome to the %s installer", cfg.App.Name)),
		PageCount:         pageCount,
		PayloadSizeKB:     payloadSizeKB,
		DesktopShortcut:   nsisFlag(desktopShortcut),
		StartMenuShortcut: nsisFlag(startMenuShortcut),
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
		nsiPath = filepath.Join(tmpDir, "installer.nsi")
	}

	if err := os.WriteFile(nsiPath, buf.Bytes(), 0o644); err != nil {
		return fmt.Errorf("failed to write .nsi script: %w", err)
	}

	fmt.Printf("cronaz: config=%s\n", absConfig)
	fmt.Printf("cronaz: pages=%s (%d pages %s)\n", resolveRel(rootDir, cfg.Pages.Dir), pageCount, pageFileExt)
	fmt.Printf("cronaz: payload=%s (%d items)\n", payloadDir, len(payloadItems))
	fmt.Printf("cronaz: ui-host=%s\n", uiHostExe)
	fmt.Printf("cronaz: makensis=%s\n", makensisPath)
	fmt.Printf("cronaz: building %s...\n", outFile)

	cmd := exec.Command(makensisPath, "/V2", nsiPath)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("makensis failed: %w", err)
	}

	st, err := os.Stat(outFile)
	if err != nil {
		return fmt.Errorf("output file not found %s: %w", outFile, err)
	}

	fmt.Printf("cronaz: done (%s, %d B, %s)\n", outFile, st.Size(), time.Since(t0).Round(time.Millisecond))
	if *keepUI {
		fmt.Printf("cronaz: HTML pages preview saved to %s\n", filepath.Join(uiDir, "pages", cfg.Pages.Order[0]+".html"))
	}
	return nil
}

func defaultInstallDir() (string, error) {
	lad := os.Getenv("LOCALAPPDATA")
	if lad == "" {
		return "", errors.New("LOCALAPPDATA environment variable is not set")
	}
	return filepath.Join(lad, "Programs", "cronaz"), nil
}

func cmdInstall(args []string) error {
	if runtime.GOOS != "windows" {
		return errors.New("cronaz install is only available on Windows")
	}
	fs := flag.NewFlagSet("install", flag.ContinueOnError)
	dirFlag := fs.String("dir", "", "installation directory (default %LOCALAPPDATA%\\Programs\\cronaz)")
	noPath := fs.Bool("no-path", false, "do not add the install directory to the user PATH")
	if err := fs.Parse(args); err != nil {
		return err
	}

	logo.Print(os.Stdout)

	target := *dirFlag
	if target == "" {
		d, err := defaultInstallDir()
		if err != nil {
			return err
		}
		target = d
	}
	target, err := filepath.Abs(target)
	if err != nil {
		return err
	}

	exe, err := os.Executable()
	if err != nil {
		return err
	}
	exe, err = filepath.Abs(exe)
	if err != nil {
		return err
	}

	tmpDir, err := os.MkdirTemp("", "cronaz-install-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmpDir)

	uiHost, err := resolveOrBuildUIHost("", tmpDir)
	if err != nil {
		return err
	}

	nsisDir, err := findNSISDir(exe)
	if err != nil {
		return err
	}

	if err := os.MkdirAll(target, 0o755); err != nil {
		return fmt.Errorf("cannot create install directory: %w", err)
	}

	steps := []struct{ src, dst string }{
		{exe, filepath.Join(target, "cronaz.exe")},
		{uiHost, filepath.Join(target, "cronaz-ui.exe")},
	}
	for _, s := range steps {
		if err := copyFile(s.src, s.dst); err != nil {
			return fmt.Errorf("failed to copy %s: %w", s.src, err)
		}
	}
	nsisDst := filepath.Join(target, "tools", "nsis")
	if err := copyDir(nsisDir, nsisDst); err != nil {
		return fmt.Errorf("failed to copy NSIS: %w", err)
	}

	fmt.Printf("cronaz: installed to %s\n", target)

	if !*noPath {
		if err := ensureUserPath(target); err != nil {
			return fmt.Errorf("files installed, but failed to add to PATH: %w", err)
		}
		fmt.Printf("cronaz: %s added to user PATH (open a new terminal for it to take effect)\n", target)
	}
	return nil
}

func cmdUninstall(args []string) error {
	if runtime.GOOS != "windows" {
		return errors.New("cronaz uninstall is only available on Windows")
	}
	fs := flag.NewFlagSet("uninstall", flag.ContinueOnError)
	dirFlag := fs.String("dir", "", "installation directory (default %LOCALAPPDATA%\\Programs\\cronaz)")
	keepPath := fs.Bool("keep-path", false, "do not remove the PATH entry")
	if err := fs.Parse(args); err != nil {
		return err
	}

	logo.Print(os.Stdout)

	target := *dirFlag
	if target == "" {
		d, err := defaultInstallDir()
		if err != nil {
			return err
		}
		target = d
	}
	target, err := filepath.Abs(target)
	if err != nil {
		return err
	}

	if !*keepPath {
		if err := removeUserPath(target); err != nil {
			return fmt.Errorf("failed to remove PATH entry: %w", err)
		}
	}
	if _, err := os.Stat(target); err == nil {
		if err := os.RemoveAll(target); err != nil {
			return fmt.Errorf("failed to remove %s: %w", target, err)
		}
		fmt.Printf("cronaz: removed %s\n", target)
	} else {
		fmt.Printf("cronaz: %s does not exist — skipping file removal\n", target)
	}
	return nil
}

func findNSISDir(exePath string) (string, error) {
	exeDir := filepath.Dir(exePath)
	candidates := []string{
		filepath.Join(exeDir, "tools", "nsis"),
		filepath.Join("tools", "nsis"),
		filepath.Join(exeDir, "..", "tools", "nsis"),
	}
	for _, c := range candidates {
		if st, err := os.Stat(filepath.Join(c, "makensis.exe")); err == nil && !st.IsDir() {
			return filepath.Abs(c)
		}
	}
	return "", errors.New("tools/nsis/makensis.exe not found")
}

func copyDir(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return os.MkdirAll(dst, 0o755)
		}
		to := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(to, 0o755)
		}
		if !d.Type().IsRegular() {
			return nil
		}
		if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
			return err
		}
		return copyFile(path, to)
	})
}

// userPathRaw reads the value and type (REG_SZ/REG_EXPAND_SZ) of Path from HKCU\Environment.
func userPathRaw() (value, typ string, err error) {
	out, err := exec.Command("reg", "query", `HKCU\Environment`, "/v", "Path").Output()
	if err != nil {
		return "", "", fmt.Errorf("reg query failed: %w", err)
	}
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "Path") {
			continue
		}
		fields := strings.Fields(line)
		for _, f := range fields {
			if strings.HasPrefix(f, "REG_") {
				typ = f
				idx := strings.Index(line, f) + len(f)
				value = strings.TrimSpace(line[idx:])
				return value, typ, nil
			}
		}
	}
	return "", "REG_EXPAND_SZ", nil
}

func pathContains(pathValue, dir string) bool {
	want := strings.ToLower(strings.TrimRight(filepath.Clean(dir), `\`))
	for _, p := range strings.Split(pathValue, ";") {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if strings.ToLower(strings.TrimRight(filepath.Clean(p), `\`)) == want {
			return true
		}
	}
	return false
}

func ensureUserPath(dir string) error {
	value, typ, err := userPathRaw()
	if err != nil {
		return err
	}
	if pathContains(value, dir) {
		return nil
	}
	if typ == "" {
		typ = "REG_EXPAND_SZ"
	}
	newValue := value
	if newValue != "" && !strings.HasSuffix(newValue, ";") {
		newValue += ";"
	}
	newValue += dir
	return exec.Command("reg", "add", `HKCU\Environment`, "/v", "Path", "/t", typ, "/d", newValue, "/f").Run()
}

func removeUserPath(dir string) error {
	value, typ, err := userPathRaw()
	if err != nil {
		return err
	}
	if value == "" {
		return nil
	}
	parts := strings.Split(value, ";")
	kept := parts[:0]
	removed := false
	for _, p := range parts {
		if pathContains(p, dir) && strings.TrimSpace(p) != "" {
			removed = true
			continue
		}
		kept = append(kept, p)
	}
	if !removed {
		return nil
	}
	newValue := strings.Join(kept, ";")
	newValue = strings.Trim(newValue, ";")
	if typ == "" {
		typ = "REG_EXPAND_SZ"
	}
	return exec.Command("reg", "add", `HKCU\Environment`, "/v", "Path", "/t", typ, "/d", newValue, "/f").Run()
}

// collectPayloadItems groups the payload by top-level entries
// (file -> File, directory -> File /r) — the canonical NSIS mechanism.
// It also returns a list of all files (relative to $INSTDIR, for post-extraction
// verification) and the total payload size in KB (for EstimatedSize).
func collectPayloadItems(payloadDir string) ([]payloadItem, []string, int64, error) {
	// Size and file count per top-level item (to skip empty directories).
	type agg struct {
		size  int64
		files int
	}
	aggs := map[string]*agg{}
	var totalSize int64
	var verifyFiles []string
	err := filepath.WalkDir(payloadDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(payloadDir, path)
		if err != nil {
			return err
		}
		top := strings.SplitN(filepath.ToSlash(rel), "/", 2)[0]
		if d.IsDir() {
			return nil
		}
		verifyFiles = append(verifyFiles, escapeNSIS(filepath.FromSlash(filepath.ToSlash(rel))))
		a := aggs[top]
		if a == nil {
			a = &agg{}
			aggs[top] = a
		}
		if info, err := d.Info(); err == nil {
			a.size += info.Size()
			a.files++
			totalSize += info.Size()
		}
		return nil
	})
	if err != nil {
		return nil, nil, 0, fmt.Errorf("cannot scan payload %s: %w", payloadDir, err)
	}

	topEntries, err := os.ReadDir(payloadDir)
	if err != nil {
		return nil, nil, 0, fmt.Errorf("cannot read payload %s: %w", payloadDir, err)
	}
	if len(topEntries) == 0 {
		return nil, nil, 0, fmt.Errorf("payload folder is empty: %s", payloadDir)
	}

	items := make([]payloadItem, 0, len(topEntries))
	var cumSize int64
	for _, e := range topEntries {
		a := aggs[e.Name()]
		if a == nil || a.files == 0 {
			continue // skip empty directories
		}
		abs := filepath.Join(payloadDir, e.Name())
		outDir := ""
		if e.IsDir() {
			outDir = e.Name()
		}
		cumSize += a.size
		pct := 0
		if totalSize > 0 {
			pct = int(95 * cumSize / totalSize)
			if pct > 97 {
				pct = 97
			}
		}
		sleepMs := 55 + int(a.size/(32<<20))
		if sleepMs > 300 {
			sleepMs = 300
		}
		items = append(items, payloadItem{
			AbsPath:   escapeNSIS(abs),
			IsDir:     e.IsDir(),
			OutDir:    escapeNSIS(outDir),
			Name:      escapeNSIS(e.Name()),
			Percent:   pct,
			SizeBytes: a.size,
			SleepMs:   sleepMs,
		})
	}
	if len(items) == 0 {
		return nil, nil, 0, fmt.Errorf("payload folder is empty: %s", payloadDir)
	}

	total := len(items)
	for i := range items {
		if totalSize == 0 {
			items[i].Percent = ((i + 1) * 95) / total
		}
		if i+1 == total {
			items[i].Percent = 98
		}
		items[i].Index = i + 1
		items[i].Total = total
	}
	return items, verifyFiles, totalSize / 1024, nil
}

// scriptExts are payload "executables" that don't run as their own process
// image — they execute inside a host (cmd.exe, powershell.exe, wscript.exe...),
// so the running-app check must match Win32_Process.CommandLine instead of
// tasklist /IM.
var scriptExts = map[string]bool{
	".cmd": true, ".bat": true, ".ps1": true, ".vbs": true, ".vbe": true,
	".js": true, ".jse": true, ".wsf": true, ".wsh": true,
}

// scriptProcessCommands returns base64-encoded PowerShell commands (for
// powershell -EncodedCommand) that detect and kill a running instance of a
// script payload by matching the host process CommandLine against the file
// name. Returns empty strings for regular .exe payloads.
func scriptProcessCommands(executable string) (detect, kill string) {
	if !scriptExts[strings.ToLower(filepath.Ext(executable))] {
		return "", ""
	}
	pat := "*" + filepath.Base(executable) + "*"
	hosts := "($_.Name -eq 'cmd.exe' -or $_.Name -eq 'powershell.exe' -or $_.Name -eq 'pwsh.exe' -or $_.Name -eq 'wscript.exe' -or $_.Name -eq 'cscript.exe')"
	query := fmt.Sprintf("Get-CimInstance Win32_Process | Where-Object { %s -and $_.CommandLine -like '%s' }", hosts, pat)
	detect = encodePSCommand(query + " | Select-Object -First 1 -ExpandProperty ProcessId")
	kill = encodePSCommand(query + " | ForEach-Object { Stop-Process -Id $_.ProcessId -Force -ErrorAction SilentlyContinue }")
	return detect, kill
}

// encodePSCommand encodes a PowerShell script for -EncodedCommand
// (UTF-16LE, base64).
func encodePSCommand(script string) string {
	u := utf16.Encode([]rune(script))
	b := make([]byte, len(u)*2)
	for i, c := range u {
		binary.LittleEndian.PutUint16(b[i*2:], c)
	}
	return base64.StdEncoding.EncodeToString(b)
}

// pickIconFileName chooses a filename inside $INSTDIR for the branding .ico
// that shortcuts and the uninstall registry entry will point at, avoiding
// collisions with files already present in the payload.
func pickIconFileName(payloadDir string) string {
	for _, name := range []string{"icon.ico", "app-icon.ico", "app-icon-2.ico"} {
		if _, err := os.Stat(filepath.Join(payloadDir, name)); err != nil {
			return name
		}
	}
	return "app-icon-2.ico"
}

func resolveOrBuildUIHost(override, tmpDir string) (string, error) {
	if override != "" {
		if _, err := os.Stat(override); err != nil {
			return "", fmt.Errorf("specified --ui-host does not exist: %s", override)
		}
		return filepath.Abs(override)
	}

	// Build fresh from cmd/cronaz-ui when available so UI host changes are always picked up.
	// Look for go.mod both from the cwd and from the directory of the running cronaz.exe.
	repoRoot := findRepoRoot()
	if repoRoot == "" {
		if exe, err := os.Executable(); err == nil {
			repoRoot = findRepoRootFrom(filepath.Dir(exe))
		}
	}
	if repoRoot != "" {
		if _, err := os.Stat(filepath.Join(repoRoot, "cmd", "cronaz-ui", "main.go")); err == nil {
			out := filepath.Join(tmpDir, "cronaz-ui.exe")
			fmt.Println("cronaz: building WebView2 host (cronaz-ui.exe)...")
			cmd := exec.Command("go", "build", "-mod=readonly", "-ldflags=-H=windowsgui -s -w", "-o", out, "./cmd/cronaz-ui")
			cmd.Dir = repoRoot
			cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS=windows")
			cmd.Stdout = os.Stdout
			cmd.Stderr = os.Stderr
			if err := cmd.Run(); err != nil {
				return "", fmt.Errorf("failed to build cronaz-ui.exe: %w", err)
			}
			return out, nil
		}
	}

	candidates := []string{
		filepath.Join("build", "cronaz-ui.exe"),
	}
	if exe, err := os.Executable(); err == nil {
		exeDir := filepath.Dir(exe)
		candidates = append(candidates,
			filepath.Join(exeDir, "cronaz-ui.exe"),
			filepath.Join(exeDir, "build", "cronaz-ui.exe"),
			filepath.Join(exeDir, "..", "build", "cronaz-ui.exe"),
		)
	}
	for _, c := range candidates {
		if _, err := os.Stat(c); err == nil {
			return filepath.Abs(c)
		}
	}

	return "", errors.New("neither cmd/cronaz-ui sources nor a prebuilt cronaz-ui.exe found")
}

func findRepoRoot() string {
	dir, err := os.Getwd()
	if err != nil {
		return ""
	}
	return findRepoRootFrom(dir)
}

func findRepoRootFrom(dir string) string {
	for i := 0; i < 6; i++ {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return ""
}

func stageUIPages(cfg Config, rootDir, uiDir string) (int, error) {
	pagesOutDir := filepath.Join(uiDir, "pages")
	assetsOutDir := filepath.Join(uiDir, "assets")
	if err := os.MkdirAll(pagesOutDir, 0o755); err != nil {
		return 0, fmt.Errorf("cannot create UI directory: %w", err)
	}
	if err := os.MkdirAll(assetsOutDir, 0o755); err != nil {
		return 0, fmt.Errorf("cannot create UI assets directory: %w", err)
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
			return 0, fmt.Errorf("failed to copy logo: %w", err)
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
				return 0, fmt.Errorf("cannot read license file: %w", err)
			}
			licenseText = string(b)
		}
	}

	privacyText := ""
	if cfg.Pages.Privacy != nil && cfg.Pages.Privacy.File != "" {
		b, err := os.ReadFile(resolveRel(rootDir, cfg.Pages.Privacy.File))
		if err != nil {
			return 0, fmt.Errorf("cannot read privacy file: %w", err)
		}
		privacyText = string(b)
	}

	runApp := true
	if cfg.Pages.Finish != nil && cfg.Pages.Finish.RunApp != nil {
		runApp = *cfg.Pages.Finish.RunApp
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
			Logo: logoRel,
		},
		Install: manifestInst{
			DefaultDir:        displayDefaultDir,
			Mode:              cfg.Install.Mode,
			DesktopShortcut:   desktopShortcut,
			StartMenuShortcut: startMenuShortcut,
			Executable:        cfg.Payload.Executable,
		},
		Finish: manifestFinish{
			RunApp: runApp,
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
			return 0, fmt.Errorf("missing page %s (required extension %s): %w", srcPath, pageFileExt, err)
		}

		vars := map[string]string{
			"app.id":             html.EscapeString(cfg.App.ID),
			"app.name":           html.EscapeString(cfg.App.Name),
			"app.version":        html.EscapeString(cfg.App.Version),
			"app.publisher":      html.EscapeString(cfg.App.Publisher),
			"app.publisherUrl":   html.EscapeString(cfg.App.PublisherURL),
			"app.tagline":        html.EscapeString(cfg.App.Tagline),
			"branding.logo":      html.EscapeString(logoRel),
			"install.defaultDir": html.EscapeString(displayDefaultDir),
			"install.mode":       html.EscapeString(cfg.Install.Mode),
			"license.text":       html.EscapeString(licenseText),
			"license.mustScroll": fmt.Sprintf("%t", mustScroll),
			"privacy.text":       html.EscapeString(privacyText),
			"finish.runApp":      fmt.Sprintf("%t", runApp),
			"page.id":            html.EscapeString(id),
			"page.index":         fmt.Sprintf("%d", idx+1),
			"page.total":         fmt.Sprintf("%d", total),
		}

		rendered := renderHTML(string(raw), vars)
		dstPath := filepath.Join(pagesOutDir, id+".html")
		if err := os.WriteFile(dstPath, []byte(rendered), 0o644); err != nil {
			return 0, fmt.Errorf("failed to write page %s: %w", dstPath, err)
		}
	}

	return total, nil
}

func renderHTML(src string, vars map[string]string) string {
	// Single-pass {{key}} substitution: inserted values are never rescanned,
	// so a license/text containing a literal "{{app.name}}" stays untouched.
	var b strings.Builder
	b.Grow(len(src) + 512)
	for i := 0; i < len(src); {
		j := strings.Index(src[i:], "{{")
		if j < 0 {
			b.WriteString(src[i:])
			break
		}
		j += i
		b.WriteString(src[i:j])
		end := strings.Index(src[j+2:], "}}")
		if end < 0 {
			b.WriteString(src[j:])
			break
		}
		key := src[j+2 : j+2+end]
		if v, ok := vars[key]; ok {
			b.WriteString(v)
		} else {
			b.WriteString(src[j : j+2+end+2])
		}
		i = j + 2 + end + 2
	}
	out := b.String()

	inject := ""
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
		return Config{}, fmt.Errorf("cannot read config %s: %w", path, err)
	}
	raw = bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})

	var cfg Config
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return Config{}, fmt.Errorf("JSON syntax error in %s: %w", path, err)
	}

	if cfg.App.Publisher == "" {
		cfg.App.Publisher = "Unknown Publisher"
	}
	if cfg.App.Tagline == "" {
		cfg.App.Tagline = fmt.Sprintf("This wizard will install %s on your computer.", cfg.App.Name)
	}
	if cfg.Pages.Dir == "" {
		cfg.Pages.Dir = "installer/pages"
	}
	if len(cfg.Pages.Order) == 0 {
		cfg.Pages.Order = append([]string(nil), defaultPagesOrder...)
	}
	if cfg.UI.Mode == "" {
		cfg.UI.Mode = "full"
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
	if cfg.BuildDist.Dir == "" {
		cfg.BuildDist.Dir = "dist-installer"
	}
	if cfg.BuildDist.Filename == "" {
		cfg.BuildDist.Filename = "${name}-Setup-${version}.exe"
	}

	var errs []string
	if strings.TrimSpace(cfg.App.ID) == "" {
		errs = append(errs, "app.id is required")
	}
	if strings.TrimSpace(cfg.App.Name) == "" {
		errs = append(errs, "app.name is required")
	}
	if strings.TrimSpace(cfg.App.Version) == "" {
		errs = append(errs, "app.version is required")
	}
	if cfg.Install.Mode != "per-user" && cfg.Install.Mode != "per-machine" {
		errs = append(errs, "install.mode must be 'per-user' or 'per-machine'")
	}
	if cfg.UI.Mode != "full" && cfg.UI.Mode != "quick" && cfg.UI.Mode != "wizard" {
		errs = append(errs, "ui.mode must be 'full', 'quick' or 'wizard'")
	}
	if strings.TrimSpace(cfg.Payload.From) == "" {
		errs = append(errs, "payload.from is required")
	} else {
		payloadDir := resolveRel(rootDir, cfg.Payload.From)
		if info, err := os.Stat(payloadDir); err != nil || !info.IsDir() {
			errs = append(errs, fmt.Sprintf("payload.from does not exist or is not a folder: %s", payloadDir))
		} else if strings.TrimSpace(cfg.Payload.Executable) == "" {
			errs = append(errs, "payload.executable is required")
		} else {
			exePath := filepath.Join(payloadDir, cfg.Payload.Executable)
			if _, err := os.Stat(exePath); err != nil {
				errs = append(errs, fmt.Sprintf("payload.executable does not exist: %s", exePath))
			}
		}
	}

	pagesDir := resolveRel(rootDir, cfg.Pages.Dir)
	if info, err := os.Stat(pagesDir); err != nil || !info.IsDir() {
		errs = append(errs, fmt.Sprintf("pages.dir does not exist or is not a folder: %s", pagesDir))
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
						"found %s in %s — cronaz pages must use the %s extension (rename to %s)",
						name, pagesDir, pageFileExt, expected,
					))
				}
			}
		}

		for _, id := range cfg.Pages.Order {
			if strings.ContainsAny(id, `/\..`) {
				errs = append(errs, fmt.Sprintf("invalid page name in pages.order: %q", id))
				continue
			}
			expectedName := id + pageFileExt
			p := filepath.Join(pagesDir, expectedName)
			if _, err := os.Stat(p); err != nil {
				legacyName := id + ".html"
				if reportedWrongExt[strings.ToLower(legacyName)] {
					continue
				}
				errs = append(errs, fmt.Sprintf("missing required page file: %s (expected name: %s)", p, expectedName))
			}
		}
	}
	if cfg.Branding.Logo != "" {
		if _, err := os.Stat(resolveRel(rootDir, cfg.Branding.Logo)); err != nil {
			errs = append(errs, fmt.Sprintf("branding.logo does not exist: %s", resolveRel(rootDir, cfg.Branding.Logo)))
		}
	}
	if cfg.Branding.Icon != "" {
		iconPath := resolveRel(rootDir, cfg.Branding.Icon)
		if st, err := os.Stat(iconPath); err != nil || st.IsDir() {
			errs = append(errs, fmt.Sprintf("branding.icon does not exist or is not a file: %s", iconPath))
		} else if !strings.EqualFold(filepath.Ext(iconPath), ".ico") {
			errs = append(errs, fmt.Sprintf("branding.icon must be a .ico file: %s", iconPath))
		}
	}
	if cfg.Pages.License != nil && cfg.Pages.License.File != "" {
		if _, err := os.Stat(resolveRel(rootDir, cfg.Pages.License.File)); err != nil {
			errs = append(errs, fmt.Sprintf("pages.license.file does not exist: %s", resolveRel(rootDir, cfg.Pages.License.File)))
		}
	}
	if cfg.Pages.Privacy != nil && cfg.Pages.Privacy.File != "" {
		if _, err := os.Stat(resolveRel(rootDir, cfg.Pages.Privacy.File)); err != nil {
			errs = append(errs, fmt.Sprintf("pages.privacy.file does not exist: %s", resolveRel(rootDir, cfg.Pages.Privacy.File)))
		}
	}

	if len(errs) > 0 {
		return Config{}, errors.New("invalid config:\n  - " + strings.Join(errs, "\n  - "))
	}

	return cfg, nil
}

func findMakensis(override string) (string, error) {
	if override != "" {
		if _, err := os.Stat(override); err != nil {
			return "", fmt.Errorf("specified makensis does not exist: %s", override)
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

	return "", errors.New("makensis.exe not found (checked --makensis, MAKENSIS, tools/nsis/makensis.exe, PATH and Program Files)")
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

func nsisFlag(v bool) string {
	if v {
		return "1"
	}
	return "0"
}

func escapeNSIS(s string) string {
	s = strings.ReplaceAll(s, "$", "$$")
	s = strings.ReplaceAll(s, `"`, `$\"`)
	s = strings.ReplaceAll(s, "\r\n", `$\r$\n`)
	s = strings.ReplaceAll(s, "\n", `$\r$\n`)
	return s
}
