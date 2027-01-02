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
	App          AppConfig           `json:"app"`
	Branding     BrandingConfig      `json:"branding"`
	Pages        PagesConfig         `json:"pages"`
	Payload      PayloadConfig       `json:"payload"`
	Install      InstallConfig       `json:"install"`
	UI           UIConfig            `json:"ui"`
	Requirements *RequirementsConfig `json:"requirements"`
	BuildDist    OutputConfig        `json:"build_dist"`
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

// RequirementsConfig describes optional hardware/OS checks run in NSIS
// before the first wizard page. The whole section is optional.
type RequirementsConfig struct {
	Pages      string   `json:"pages"`
	Mode       string   `json:"mode"`
	MinWindows string   `json:"minWindows"`
	Arch       []string `json:"arch"`
	MinRamMb   int      `json:"minRamMb"`
	MinDiskMb  int      `json:"minDiskMb"`
}

type uiManifest struct {
	App          AppConfig             `json:"app"`
	Branding     manifestBrand         `json:"branding"`
	Install      manifestInst          `json:"install"`
	Finish       manifestFinish        `json:"finish"`
	Pages        []manifestPage        `json:"pages"`
	Requirements *manifestRequirements `json:"requirements,omitempty"`
}

type manifestRequirements struct {
	Page       string   `json:"page,omitempty"`
	Mode       string   `json:"mode"`
	MinWindows string   `json:"minWindows,omitempty"`
	Arch       []string `json:"arch,omitempty"`
	MinRamMb   int      `json:"minRamMb,omitempty"`
	MinDiskMb  int      `json:"minDiskMb,omitempty"`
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

type installFile struct {
	Path      string
	Dir       string
	Name      string
	BackupDir string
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
	InstallFiles      []installFile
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

	HasRequirements bool
	ReqMode         string
	ReqCheckWindows bool
	ReqMinWindows   string
	ReqWinMajor     int
	ReqWinMinor     int
	ReqWinBuild     int
	ReqCheckArch    bool
	ReqArchList     []string
	ReqArchDisplay  string
	ReqCheckRam     bool
	ReqMinRamMb     int
	ReqCheckDisk    bool
	ReqMinDiskMb    int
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
Var RollbackFailed
Var FilesTouched
Var LogHandle
Var LogText
{{if eq .UIMode "full"}}Var Action
Var ChosenDir
Var Beat
Var LastBeat
Var Stale
Var Installed
{{end}}{{if .HasRequirements}}Var ReqFailed
Var ReqMissing
Var ReqAbort
{{end}}

{{if ne .UIMode "quick"}}Page custom CronazWelcomePage
Page custom CronazOptionsPage CronazOptionsPageLeave{{end}}
!insertmacro MUI_PAGE_INSTFILES

!insertmacro MUI_LANGUAGE "English"

; Installer log in $INSTDIR\install.log (UTF-16LE with BOM). Written with plain
; NSIS file commands because this NSIS build has no NSIS_CONFIG_LOG.
Function OpenLog
  StrCpy $LogHandle ""
  FileOpen $LogHandle "$PLUGINSDIR\install.log" w
  ${If} $LogHandle != ""
    FileWriteByte $LogHandle 255
    FileWriteByte $LogHandle 254
  ${EndIf}
FunctionEnd

Function WriteLog
  ${If} $LogHandle != ""
    FileWriteUTF16LE $LogHandle "$LogText$\r$\n"
  ${EndIf}
FunctionEnd

Function CloseLog
  ${If} $LogHandle != ""
    FileClose $LogHandle
    StrCpy $LogHandle ""
  ${EndIf}
FunctionEnd

Function un.OpenLog
  StrCpy $LogHandle ""
  CreateDirectory "$INSTDIR"
  FileOpen $LogHandle "$INSTDIR\install.log" w
  ${If} $LogHandle != ""
    FileWriteByte $LogHandle 255
    FileWriteByte $LogHandle 254
  ${EndIf}
FunctionEnd

Function un.WriteLog
  ${If} $LogHandle != ""
    FileWriteUTF16LE $LogHandle "$LogText$\r$\n"
  ${EndIf}
FunctionEnd

Function un.CloseLog
  ${If} $LogHandle != ""
    FileClose $LogHandle
    StrCpy $LogHandle ""
  ${EndIf}
FunctionEnd

{{if .HasRequirements}}; Checks the machine against the optional requirements section. Writes the
; result (mode, failed and per-check required/actual/ok) to requirements.ini
; so the WebView2 host can show it on the custom requirements page.
Function CheckRequirements
  Delete "$PLUGINSDIR\requirements.ini"
  WriteINIStr "$PLUGINSDIR\requirements.ini" "cronaz" "mode" "{{.ReqMode}}"
  StrCpy $ReqFailed "0"
  StrCpy $ReqMissing ""
{{if .ReqCheckWindows}}
  ; Windows version via ntdll!RtlGetVersion (GetVersionEx lies without a manifest).
  System::Alloc 276
  Pop $R0
  System::Call '*$R0(i 276)'
  System::Call 'ntdll::RtlGetVersion(p $R0)i.r0'
  System::Call '*$R0(i .R1, i .R2, i .R3, i .R4)'
  System::Free $R0
  StrCpy $R5 "unknown"
  StrCpy $R6 "0"
  IntCmp $0 0 win_compare win_store win_store
win_compare:
  StrCpy $R5 "$R2.$R3.$R4"
  IntCmp $R2 {{.ReqWinMajor}} win_eq win_store win_yes
win_eq:
  IntCmp $R3 {{.ReqWinMinor}} win_min_eq win_store win_yes
win_min_eq:
  IntCmp $R4 {{.ReqWinBuild}} win_yes win_store win_yes
win_yes:
  StrCpy $R6 "1"
win_store:
  WriteINIStr "$PLUGINSDIR\requirements.ini" "cronaz" "windows.required" "{{.ReqMinWindows}}"
  WriteINIStr "$PLUGINSDIR\requirements.ini" "cronaz" "windows.actual" "$R5"
  WriteINIStr "$PLUGINSDIR\requirements.ini" "cronaz" "windows.ok" "$R6"
  ${If} $R6 == "0"
    StrCpy $ReqFailed "1"
    StrCpy $ReqMissing "$ReqMissing$\r$\n- Windows {{.ReqMinWindows}} or newer (found: $R5)"
  ${EndIf}
{{end}}{{if .ReqCheckArch}}
  ReadEnvStr $R5 "PROCESSOR_ARCHITEW6432"
  ${If} $R5 == ""
    ReadEnvStr $R5 "PROCESSOR_ARCHITECTURE"
  ${EndIf}
  ${If} $R5 == "AMD64"
    StrCpy $R5 "x64"
  ${ElseIf} $R5 == "x86"
    StrCpy $R5 "x86"
  ${ElseIf} $R5 == "ARM64"
    StrCpy $R5 "arm64"
  ${ElseIf} $R5 == "ARM"
    StrCpy $R5 "arm"
  ${EndIf}
  StrCpy $R6 "0"
{{range .ReqArchList}}  ${If} $R5 == "{{.}}"
    StrCpy $R6 "1"
  ${EndIf}
{{end}}  WriteINIStr "$PLUGINSDIR\requirements.ini" "cronaz" "arch.required" "{{.ReqArchDisplay}}"
  WriteINIStr "$PLUGINSDIR\requirements.ini" "cronaz" "arch.actual" "$R5"
  WriteINIStr "$PLUGINSDIR\requirements.ini" "cronaz" "arch.ok" "$R6"
  ${If} $R6 == "0"
    StrCpy $ReqFailed "1"
    StrCpy $ReqMissing "$ReqMissing$\r$\n- Architecture: {{.ReqArchDisplay}} (found: $R5)"
  ${EndIf}
{{end}}{{if .ReqCheckRam}}
  System::Alloc 64
  Pop $R0
  System::Call '*$R0(i 64)'
  System::Call 'kernel32::GlobalMemoryStatusEx(p $R0)i.r0'
  System::Call '*$R0(i .R1, i .R2, l .R3)'
  System::Free $R0
  StrCpy $R5 "0"
  IntCmp $0 0 ram_store ram_read ram_read
ram_read:
  System::Int64Op $R3 / 1048576
  Pop $R5
ram_store:
  StrCpy $R6 "1"
  IntCmp $R5 {{.ReqMinRamMb}} ram_ok ram_fail ram_ok
ram_fail:
  StrCpy $R6 "0"
ram_ok:
  WriteINIStr "$PLUGINSDIR\requirements.ini" "cronaz" "ram.required" "{{.ReqMinRamMb}}"
  WriteINIStr "$PLUGINSDIR\requirements.ini" "cronaz" "ram.actual" "$R5"
  WriteINIStr "$PLUGINSDIR\requirements.ini" "cronaz" "ram.ok" "$R6"
  ${If} $R6 == "0"
    StrCpy $ReqFailed "1"
    StrCpy $ReqMissing "$ReqMissing$\r$\n- RAM: {{.ReqMinRamMb}} MB (found: $R5 MB)"
  ${EndIf}
{{end}}{{if .ReqCheckDisk}}
  ; Free space on the drive of the target install folder ($INSTDIR).
  StrCpy $R5 "0"
  System::Call 'kernel32::GetDiskFreeSpaceExW(t "$INSTDIR", *l .R1, *l .R2, *l .R3) i.r0'
  IntCmp $0 0 disk_try_root disk_compute disk_compute
disk_try_root:
  StrCpy $R4 $INSTDIR 2
  StrCpy $R6 $INSTDIR 1 1
  ${If} $R6 == ":"
    StrCpy $R4 "$R4\"
    System::Call 'kernel32::GetDiskFreeSpaceExW(t "$R4", *l .R1, *l .R2, *l .R3) i.r0'
  ${EndIf}
  IntCmp $0 0 disk_zero disk_compute disk_compute
disk_compute:
  System::Int64Op $R1 / 1048576
  Pop $R5
disk_zero:
  StrCpy $R6 "1"
  IntCmp $R5 {{.ReqMinDiskMb}} disk_ok disk_fail disk_ok
disk_fail:
  StrCpy $R6 "0"
disk_ok:
  WriteINIStr "$PLUGINSDIR\requirements.ini" "cronaz" "disk.required" "{{.ReqMinDiskMb}}"
  WriteINIStr "$PLUGINSDIR\requirements.ini" "cronaz" "disk.actual" "$R5"
  WriteINIStr "$PLUGINSDIR\requirements.ini" "cronaz" "disk.ok" "$R6"
  ${If} $R6 == "0"
    StrCpy $ReqFailed "1"
    StrCpy $ReqMissing "$ReqMissing$\r$\n- Free disk space: {{.ReqMinDiskMb}} MB (found: $R5 MB)"
  ${EndIf}
{{end}}  WriteINIStr "$PLUGINSDIR\requirements.ini" "cronaz" "failed" "$ReqFailed"
FunctionEnd

; Message-box variant of the requirements warning, used in quick/wizard modes
; and when WebView2 is unavailable (no HTML page). Sets $ReqAbort to "1" to stop.
Function ShowRequirementsMessage
  StrCpy $ReqAbort "0"
{{if eq .ReqMode "block"}}  MessageBox MB_OK|MB_ICONSTOP "This computer does not meet the requirements for {{.AppName}}:$ReqMissing$\r$\n$\r$\nInstallation cannot continue." /SD IDOK
  StrCpy $ReqAbort "1"
{{else}}  MessageBox MB_YESNO|MB_ICONEXCLAMATION|MB_DEFBUTTON2 "This computer does not meet all requirements for {{.AppName}}:$ReqMissing$\r$\n$\r$\nDo you want to continue the installation anyway?" IDYES req_msg_continue IDNO req_msg_abort
req_msg_abort:
  StrCpy $ReqAbort "1"
req_msg_continue:
{{end}}FunctionEnd
{{end}}
Function .onInit
  StrCpy $OptDesktop "{{.DesktopShortcut}}"
  StrCpy $OptStartMenu "{{.StartMenuShortcut}}"
{{if eq .UIMode "full"}}  StrCpy $Stale "0"
  StrCpy $LastBeat ""
  StrCpy $Installed "0"
{{end}}{{if eq .ExecutionLevel "admin"}}  SetShellVarContext all
{{end}}
  InitPluginsDir
  ${If} ${Silent}
    Return
  ${EndIf}
{{if .HasRequirements}}  Call CheckRequirements
{{if ne .UIMode "full"}}  Call ShowRequirementsMessage
  ${If} $ReqAbort == "1"
    SetErrorLevel 1602
    Quit
  ${EndIf}
{{end}}{{end}}{{if eq .UIMode "full"}}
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
{{if .HasRequirements}}        ${If} $ReqFailed == "1"
          Call ShowRequirementsMessage
          ${If} $ReqAbort == "1"
            SetErrorLevel 1602
            Quit
          ${EndIf}
        ${EndIf}
{{end}}        Return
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
{{if .ExeDetectPS}}  nsExec::ExecToStack 'powershell -NoProfile -NonInteractive -EncodedCommand {{.ExeDetectPS}}'
  Pop $0
  Pop $1
  ${If} $1 != ""
    Push "1"
  ${Else}
    Push "0"
  ${EndIf}
{{else if .ExeImageName}}  Push "0"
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
{{if .ExeKillPS}}    nsExec::ExecToLog 'powershell -NoProfile -NonInteractive -EncodedCommand {{.ExeKillPS}}'
    Sleep 400
{{else}}    nsExec::ExecToLog 'taskkill /IM "{{.ExeImageName}}"'
    StrCpy $1 0
    ${Do}
      Sleep 500
      Call AppIsRunning
      Pop $2
      ${If} $2 == "0"
        Goto kill_app_end
      ${EndIf}
      IntOp $1 $1 + 1
    ${LoopUntil} $1 >= 10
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
{{if .ExeDetectPS}}  nsExec::ExecToStack 'powershell -NoProfile -NonInteractive -EncodedCommand {{.ExeDetectPS}}'
  Pop $0
  Pop $1
  ${If} $1 != ""
    Push "1"
  ${Else}
    Push "0"
  ${EndIf}
{{else if .ExeImageName}}  Push "0"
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
{{if .ExeKillPS}}    nsExec::ExecToLog 'powershell -NoProfile -NonInteractive -EncodedCommand {{.ExeKillPS}}'
    Sleep 400
{{else}}    nsExec::ExecToLog 'taskkill /IM "{{.ExeImageName}}"'
    StrCpy $1 0
    ${Do}
      Sleep 500
      Call un.AppIsRunning
      Pop $2
      ${If} $2 == "0"
        Goto un_kill_app_end
      ${EndIf}
      IntOp $1 $1 + 1
    ${LoopUntil} $1 >= 10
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
  StrCpy $RollbackFailed "0"
  StrCpy $FilesTouched "0"
  StrCpy $R7 "0"
  Call OpenLog
  StrCpy $LogText "install start: {{.AppName}} {{.AppVersion}}"
  Call WriteLog
  StrCpy $LogText "target: $INSTDIR"
  Call WriteLog
{{range .PayloadItems}}
  StrCpy $LogText "extract: {{.Name}}"
  Call WriteLog
  {{if .OutDir}}SetOutPath "$PLUGINSDIR\payload\{{.OutDir}}"{{else}}SetOutPath "$PLUGINSDIR\payload"{{end}}
  {{if .IsDir}}File /r "{{.AbsPath}}\*.*"{{else}}File "{{.AbsPath}}"{{end}}
  IfErrors extract_rollback
  ${If} $R9 == "1"
    WriteINIStr "$PLUGINSDIR\progress.ini" "cronaz" "phase" "extract"
    WriteINIStr "$PLUGINSDIR\progress.ini" "cronaz" "percent" "{{.Percent}}"
    WriteINIStr "$PLUGINSDIR\progress.ini" "cronaz" "message" "Extracting: {{.Name}} ({{.Index}}/{{.Total}})"
    Sleep {{.SleepMs}}
  ${EndIf}
{{end}}
{{if .IconFileName}}  SetOutPath "$PLUGINSDIR\payload"
  StrCpy $LogText "extract: {{.IconFileName}}"
  Call WriteLog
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
{{range .VerifyFiles}}  ${IfNot} ${FileExists} "$PLUGINSDIR\payload\{{.}}"
    IntOp $R7 $R7 + 1
    ${If} $R7 <= 8
      StrCpy $R8 "$R8{{.}}; "
    ${EndIf}
  ${EndIf}
{{end}}  ${If} $R7 > 0
    StrCpy $LogText "verification failed: $R7 missing files"
    Call WriteLog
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

  ; Keep a copy of each destination file so a failed commit can restore it.
{{range .InstallFiles}}  ClearErrors
  CreateDirectory "$PLUGINSDIR\rollback\{{.BackupDir}}"
  IfErrors extract_rollback
  ${If} ${FileExists} "$INSTDIR\{{.Path}}"
    ClearErrors
    CopyFiles /SILENT "$INSTDIR\{{.Path}}" "$PLUGINSDIR\rollback\{{.BackupDir}}"
    IfErrors extract_rollback
  ${EndIf}
{{end}}  StrCpy $LogText "commit started"
  Call WriteLog
  Call CloseLog
  ClearErrors
  CopyFiles /SILENT "$PLUGINSDIR\install.log" "$PLUGINSDIR\payload"
  IfErrors extract_rollback
{{range .InstallFiles}}  ClearErrors
  CreateDirectory "$INSTDIR\{{.Dir}}"
  IfErrors extract_rollback
  ClearErrors
  FileOpen $R0 "$PLUGINSDIR\rollback\{{.BackupDir}}\committed" w
  IfErrors extract_rollback
  FileClose $R0
  StrCpy $FilesTouched "1"
  ClearErrors
  CopyFiles /SILENT "$PLUGINSDIR\payload\{{.Path}}" "$INSTDIR\{{.Dir}}"
  IfErrors extract_rollback
{{end}}  FileOpen $LogHandle "$INSTDIR\install.log" a
  StrCpy $LogText "payload committed"
  Call WriteLog

  ; Standard NSIS backend: shortcuts, Add/Remove Programs entry, uninstaller.
  ${If} $OptDesktop == "1"
    {{if .IconFileName}}CreateShortcut "$DESKTOP\{{.AppName}}.lnk" "$INSTDIR\{{.Executable}}" "" "$INSTDIR\{{.IconFileName}}" 0{{else}}CreateShortcut "$DESKTOP\{{.AppName}}.lnk" "$INSTDIR\{{.Executable}}"{{end}}
    StrCpy $LogText "desktop shortcut created"
    Call WriteLog
  ${EndIf}
  ${If} $OptStartMenu == "1"
    {{if .IconFileName}}CreateShortcut "$SMPROGRAMS\{{.AppName}}.lnk" "$INSTDIR\{{.Executable}}" "" "$INSTDIR\{{.IconFileName}}" 0{{else}}CreateShortcut "$SMPROGRAMS\{{.AppName}}.lnk" "$INSTDIR\{{.Executable}}"{{end}}
    StrCpy $LogText "start menu shortcut created"
    Call WriteLog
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
  StrCpy $LogText "registry entry written"
  Call WriteLog
  StrCpy $LogText "uninstaller written"
  Call WriteLog
  StrCpy $LogText "install finished"
  Call WriteLog
  Call CloseLog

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

extract_rollback:
  ${If} $R7 == "0"
    StrCpy $LogText "installation failed during extraction or commit"
    Call WriteLog
  ${EndIf}
  StrCpy $LogText "rollback started"
  Call WriteLog
  Call CloseLog
  SetOutPath "$TEMP"
{{range .InstallFiles}}  ${If} ${FileExists} "$PLUGINSDIR\rollback\{{.BackupDir}}\committed"
    ${If} ${FileExists} "$PLUGINSDIR\rollback\{{.BackupDir}}\{{.Name}}"
      ClearErrors
      Delete "$INSTDIR\{{.Path}}"
      IfErrors rollback_delete_failed_{{.BackupDir}}
      Goto rollback_delete_done_{{.BackupDir}}
      rollback_delete_failed_{{.BackupDir}}:
        StrCpy $RollbackFailed "1"
      rollback_delete_done_{{.BackupDir}}:
      CreateDirectory "$INSTDIR\{{.Dir}}"
      ClearErrors
      CopyFiles /SILENT "$PLUGINSDIR\rollback\{{.BackupDir}}\{{.Name}}" "$INSTDIR\{{.Dir}}"
      IfErrors rollback_copy_failed_{{.BackupDir}}
      Goto rollback_copy_done_{{.BackupDir}}
      rollback_copy_failed_{{.BackupDir}}:
        StrCpy $RollbackFailed "1"
      rollback_copy_done_{{.BackupDir}}:
    ${Else}
      ClearErrors
      Delete "$INSTDIR\{{.Path}}"
      IfErrors rollback_new_delete_failed_{{.BackupDir}}
      Goto rollback_new_delete_done_{{.BackupDir}}
      rollback_new_delete_failed_{{.BackupDir}}:
        StrCpy $RollbackFailed "1"
      rollback_new_delete_done_{{.BackupDir}}:
    ${EndIf}
  ${EndIf}
{{end}}  ${If} $RollbackFailed == "0"
  ${If} $FilesTouched == "1"
    StrCpy $LogText "rollback completed"
  ${Else}
    StrCpy $LogText "installation failed before destination files were changed"
  ${EndIf}
  ${Else}
    StrCpy $LogText "rollback incomplete: one or more files could not be restored"
  ${EndIf}
  FileOpen $LogHandle "$PLUGINSDIR\install.log" a
  Call WriteLog
  Call CloseLog
  ${IfNot} ${Silent}
    ${If} $R9 != "1"
      ${If} $RollbackFailed == "0"
        ${If} $FilesTouched == "1"
          MessageBox MB_ICONSTOP|MB_OK "Installation failed while preparing or writing files.$\r$\nThe installation was rolled back; existing files were preserved."
        ${Else}
          MessageBox MB_ICONSTOP|MB_OK "Installation failed before any files were changed. Existing files were preserved."
        ${EndIf}
      ${Else}
        MessageBox MB_ICONSTOP|MB_OK "Installation failed and rollback was incomplete. Some files may remain in the installation folder."
      ${EndIf}
    ${EndIf}
  ${EndIf}
  ${If} $R9 == "1"
    WriteINIStr "$PLUGINSDIR\progress.ini" "cronaz" "percent" "98"
    ${If} $RollbackFailed == "0"
      ${If} $FilesTouched == "1"
        WriteINIStr "$PLUGINSDIR\progress.ini" "cronaz" "message" "Installation failed while preparing or writing files. Existing files were restored."
      ${Else}
        WriteINIStr "$PLUGINSDIR\progress.ini" "cronaz" "message" "Installation failed before any files were changed. Existing files were preserved."
      ${EndIf}
    ${Else}
      WriteINIStr "$PLUGINSDIR\progress.ini" "cronaz" "message" "Installation failed; rollback was incomplete. Some files may remain."
    ${EndIf}
    WriteINIStr "$PLUGINSDIR\progress.ini" "cronaz" "phase" "error"
    Sleep 60
  ${EndIf}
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
{{end}}  Call un.OpenLog
  StrCpy $LogText "uninstall start: {{.AppName}} {{.AppVersion}}"
  Call un.WriteLog
  Call un.KillRunningApp
  ${If} $AppCancelled != "1"
    StrCpy $LogText "removing shortcuts and registry"
    Call un.WriteLog
    Delete "$DESKTOP\{{.AppName}}.lnk"
    Delete "$SMPROGRAMS\{{.AppName}}.lnk"
    SetRegView 64
    DeleteRegKey ${UNINSTALL_ROOT} "Software\Microsoft\Windows\CurrentVersion\Uninstall\{{.AppID}}"
    StrCpy $LogText "uninstall finished"
    Call un.WriteLog
    Call un.CloseLog
    SetOutPath "$TEMP"
    RMDir /r "$INSTDIR"
  ${Else}
    StrCpy $LogText "uninstall cancelled: application is still running"
    Call un.WriteLog
    Call un.CloseLog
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
  var requirements = [];
  var requirementsLoaded = false;
  var requirementsListeners = [];
  var requirementsMode = (manifest.requirements && manifest.requirements.mode) || 'warn';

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

  function emitRequirements() {
    for (var i = 0; i < requirementsListeners.length; i++) {
      try { requirementsListeners[i](requirements.slice()); } catch (_) {}
    }
  }

  function previewRequirements() {
    var cfg = manifest.requirements;
    if (!cfg) return;
    var list = [];
    if (cfg.minWindows) list.push({ key: 'windows', required: cfg.minWindows, actual: 'preview', ok: false });
    if (cfg.arch && cfg.arch.length) list.push({ key: 'arch', required: cfg.arch.join(', '), actual: 'preview', ok: false });
    if (cfg.minRamMb) list.push({ key: 'ram', required: cfg.minRamMb, actual: 0, ok: false });
    if (cfg.minDiskMb) list.push({ key: 'disk', required: cfg.minDiskMb, actual: 0, ok: false });
    requirements = list;
    requirementsLoaded = true;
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
    if (msg.type === 'requirements' && msg.payload) {
      var rp = msg.payload;
      if (rp.checks) requirements = rp.checks;
      if (rp.mode) requirementsMode = rp.mode;
      requirementsLoaded = true;
      emitRequirements();
    }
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

  function continueInstall() {
    if (requirementsMode === 'block') return;
    if (sendHost('continue')) return;
    navigateTo(0);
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
    getRequirementsMode: function () { return requirementsMode; },
    getRequirements: function () { return requirements.slice(); },
    onRequirements: function (cb) {
      if (typeof cb !== 'function') return;
      requirementsListeners.push(cb);
      if (requirementsLoaded) {
        try { cb(requirements.slice()); } catch (_) {}
      }
    },
    continueInstall: continueInstall,
    continue: continueInstall,
    onProgress: function (cb) {
      if (typeof cb === 'function') progressListeners.push(cb);
    }
  };

  document.addEventListener('DOMContentLoaded', function () {
    syncBoundInputs();
    applyConfigVisibility();
    if (!isNative && manifest.requirements) {
      previewRequirements();
      emitRequirements();
    }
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
          else if (action === 'continue') continueInstall();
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

const version = "0.3.0"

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
	case "version", "-version", "--version":
		logo.Print(os.Stdout)
		fmt.Printf("cronaz %s\n", version)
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
	fmt.Printf("cronaz %s\n\n", version)
	fmt.Println("Usage:")
	fmt.Println("  cronaz build -c <path/to/cronaz.json> [--makensis <path>] [--ui-host <path>] [--keep-nsi] [--keep-ui] [--verbose] [--quiet]")
	fmt.Println("  cronaz install [--dir <path>] [--no-path]   — installs cronaz to %LOCALAPPDATA%\\Programs\\cronaz and adds it to PATH")
	fmt.Println("  cronaz uninstall [--dir <path>]           — removes the cronaz installation and its PATH entry")
	fmt.Println("  cronaz version                           — prints the cronaz version")
}

const (
	logQuiet   = 0
	logNormal  = 1
	logVerbose = 2
)

// buildLog writes build progress to stdout (normal/verbose) and errors to
// stderr. Level 0 (quiet) keeps only the final result and errors.
type buildLog struct {
	level int
	out   io.Writer
	err   io.Writer
}

func newBuildLog(level int) *buildLog {
	return &buildLog{level: level, out: os.Stdout, err: os.Stderr}
}

func (l *buildLog) info(format string, a ...any) {
	if l != nil && l.level >= logNormal {
		fmt.Fprintf(l.out, "cronaz: "+format+"\n", a...)
	}
}

func (l *buildLog) detail(format string, a ...any) {
	if l != nil && l.level >= logVerbose {
		fmt.Fprintf(l.out, "cronaz:   "+format+"\n", a...)
	}
}

func (l *buildLog) errorf(format string, a ...any) {
	if l != nil && l.err != nil {
		fmt.Fprintf(l.err, "cronaz: "+format+"\n", a...)
	}
}

// shortenPath keeps the tail of a long path so log lines do not wrap.
func shortenPath(p string, max int) string {
	if max < 8 {
		max = 8
	}
	r := []rune(p)
	if len(r) <= max {
		return p
	}
	keep := max - 1 // room for the leading ellipsis
	start := len(r) - keep
	for start < len(r) && r[start-1] != '\\' && r[start-1] != '/' {
		start++
	}
	if start >= len(r) {
		start = len(r) - keep
	}
	return "…" + string(r[start:])
}

// displayPath makes a path relative to the project root when possible and
// shortens it to max characters (0 = default 64).
func displayPath(root, p string) string {
	if root != "" {
		if rel, err := filepath.Rel(root, p); err == nil && rel != "." && !strings.HasPrefix(rel, "..") {
			p = rel
		}
	}
	return shortenPath(p, 64)
}

func humanBytes(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.2f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
	default:
		return fmt.Sprintf("%d B", n)
	}
}

func fileInfoString(path string) string {
	if st, err := os.Stat(path); err == nil && !st.IsDir() {
		return humanBytes(st.Size())
	}
	return "missing"
}

func makensisVersion(path string) string {
	out, err := exec.Command(path, "/VERSION").Output()
	if err != nil {
		return "unknown"
	}
	v := strings.TrimSpace(string(out))
	if i := strings.LastIndexAny(v, "\r\n"); i >= 0 {
		v = strings.TrimSpace(v[i+1:])
	}
	return v
}

func quoteCommandArg(s string, root string) string {
	s = displayPath(root, s)
	if strings.ContainsAny(s, " \t") {
		return `"` + s + `"`
	}
	return s
}

func cmdBuild(args []string) error {
	fs := flag.NewFlagSet("build", flag.ContinueOnError)
	configPath := fs.String("c", "cronaz.json", "path to the JSON config file")
	makensisOverride := fs.String("makensis", "", "optional path to makensis.exe")
	uiHostOverride := fs.String("ui-host", "", "optional path to a prebuilt cronaz-ui.exe")
	keepNSI := fs.Bool("keep-nsi", false, "keep the generated .nsi file in the output directory")
	keepUI := fs.Bool("keep-ui", false, "keep the rendered ui/ folder in the output directory (HTML preview)")
	verbose := fs.Bool("verbose", false, "print every build step, command and file")
	quiet := fs.Bool("quiet", false, "print only the final result and errors")
	engineKind := fs.String("engine", "nsis", "installer engine: nsis (default) or crnz1 (Odin self-extracting stub)")
	engineDir := fs.String("engine-dir", "", "path to the CRNZ1 engine directory (default: auto-detect)")
	odinPath := fs.String("odin", "odin", "path to the odin compiler (crnz1 engine only, built if binaries are missing)")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	if *verbose && *quiet {
		return errors.New("--verbose and --quiet cannot be used together")
	}
	level := logNormal
	if *verbose {
		level = logVerbose
	} else if *quiet {
		level = logQuiet
	}
	log := newBuildLog(level)

	t0 := time.Now()
	if level >= logNormal {
		logo.Print(os.Stdout)
	}
	log.info("build started (mode=%s)", func() string {
		if *verbose {
			return "verbose"
		}
		if *quiet {
			return "quiet"
		}
		return "normal"
	}())

	absConfig, err := filepath.Abs(*configPath)
	if err != nil {
		return fmt.Errorf("invalid config path: %w", err)
	}
	rootDir := filepath.Dir(absConfig)
	log.info("config: %s", displayPath("", absConfig))

	cfg, err := loadAndValidateConfig(absConfig, rootDir)
	if err != nil {
		log.errorf("validation: FAILED")
		return err
	}
	log.info("validation: OK (app=%s %s, ui.mode=%s, install.mode=%s)", cfg.App.Name, cfg.App.Version, cfg.UI.Mode, cfg.Install.Mode)
	log.detail("app.id=%s publisher=%s pages.dir=%s", cfg.App.ID, cfg.App.Publisher, displayPath(rootDir, resolveRel(rootDir, cfg.Pages.Dir)))

	if *engineKind == "crnz1" {
		return buildCRNZ1Installer(cfg, absConfig, rootDir, *engineDir, *odinPath, *uiHostOverride, log, t0, level)
	}
	if *engineKind != "nsis" {
		return fmt.Errorf("unknown --engine %q (want nsis or crnz1)", *engineKind)
	}
	if cfg.Requirements != nil {
		log.detail("requirements: mode=%s minWindows=%s arch=%v minRamMb=%d minDiskMb=%d", cfg.Requirements.Mode, cfg.Requirements.MinWindows, cfg.Requirements.Arch, cfg.Requirements.MinRamMb, cfg.Requirements.MinDiskMb)
	}

	makensisPath, err := findMakensis(*makensisOverride)
	if err != nil {
		return err
	}
	mkVersion := makensisVersion(makensisPath)
	log.info("makensis: %s (%s)", displayPath("", makensisPath), mkVersion)

	payloadDir := resolveRel(rootDir, cfg.Payload.From)
	payloadItems, verifyFiles, payloadSizeKB, err := collectPayloadItems(payloadDir)
	if err != nil {
		return err
	}
	var payloadBytes int64
	for _, it := range payloadItems {
		payloadBytes += it.SizeBytes
	}
	log.info("payload: %s (%d files, %s)", displayPath(rootDir, payloadDir), len(verifyFiles), humanBytes(payloadBytes))
	for _, it := range payloadItems {
		kind := "file"
		if it.IsDir {
			kind = "dir"
		}
		log.detail("payload[%d/%d]: %s (%s, %s)", it.Index, it.Total, it.Name, kind, humanBytes(it.SizeBytes))
	}
	if cfg.Branding.Logo != "" {
		logoSrc := resolveRel(rootDir, cfg.Branding.Logo)
		log.info("logo: %s (%s)", displayPath(rootDir, logoSrc), fileInfoString(logoSrc))
	} else {
		log.info("logo: (none)")
	}
	if cfg.Branding.Icon != "" {
		iconSrc := resolveRel(rootDir, cfg.Branding.Icon)
		log.info("icon: %s (%s)", displayPath(rootDir, iconSrc), fileInfoString(iconSrc))
	} else {
		log.info("icon: (none)")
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

	log.info("pages: %s (%d pages, extension %s)", displayPath(rootDir, resolveRel(rootDir, cfg.Pages.Dir)), len(cfg.Pages.Order), pageFileExt)
	if cfg.Requirements != nil && cfg.Requirements.Pages != "" {
		log.info("requirements page: %s (%s)", displayPath(rootDir, resolveRel(rootDir, cfg.Requirements.Pages)), fileInfoString(resolveRel(rootDir, cfg.Requirements.Pages)))
	}
	log.detail("output dir: %s", displayPath(rootDir, outDir))

	var uiDir, uiHostExe string
	pageCount := 0
	htmlPages := 0
	var htmlBytes int64
	if uiMode == "full" {
		if *keepUI {
			uiDir = filepath.Join(outDir, "ui")
			_ = os.RemoveAll(uiDir)
		} else {
			uiDir = filepath.Join(tmpDir, "ui")
		}

		log.info("staging UI: rendering pages into %s", displayPath(rootDir, uiDir))
		var err error
		pageCount, err = stageUIPages(cfg, rootDir, uiDir)
		if err != nil {
			return err
		}

		pageIDs := append([]string(nil), cfg.Pages.Order...)
		if cfg.Requirements != nil && cfg.Requirements.Pages != "" {
			pageIDs = append(pageIDs, "requirements")
		}
		for _, id := range pageIDs {
			p := filepath.Join(uiDir, "pages", id+".html")
			htmlPages++
			if st, err := os.Stat(p); err == nil {
				htmlBytes += st.Size()
				log.detail("page: pages/%s.html (%s)", id, humanBytes(st.Size()))
			}
		}
		manifestPath := filepath.Join(uiDir, "manifest.json")
		bridgePath := filepath.Join(uiDir, "cronaz-bridge.js")
		log.info("generated: %d HTML pages (%s)", htmlPages, humanBytes(htmlBytes))
		log.info("manifest: %s (%s)", displayPath(rootDir, manifestPath), fileInfoString(manifestPath))
		log.info("bridge: %s (%s)", displayPath(rootDir, bridgePath), fileInfoString(bridgePath))
		if cfg.Branding.Logo != "" {
			logoSrc := resolveRel(rootDir, cfg.Branding.Logo)
			ext := strings.ToLower(filepath.Ext(logoSrc))
			if ext == "" {
				ext = ".svg"
			}
			copiedLogo := filepath.Join(uiDir, "assets", "logo"+ext)
			log.detail("asset: assets/logo%s (%s)", ext, fileInfoString(copiedLogo))
		}
		if cfg.Requirements != nil {
			log.info("requirements.ini: generated at install time by NSIS check (mode=%s)", cfg.Requirements.Mode)
			log.detail("requirements.ini path: $PLUGINSDIR\\requirements.ini (section [cronaz])")
		}

		uiHostExe, err = resolveOrBuildUIHost(*uiHostOverride, tmpDir, log)
		if err != nil {
			return err
		}
		if *uiHostOverride != "" {
			log.info("WebView2 host: %s (%s, prebuilt)", displayPath(rootDir, uiHostExe), fileInfoString(uiHostExe))
		} else {
			log.info("WebView2 host: %s (%s)", displayPath(rootDir, uiHostExe), fileInfoString(uiHostExe))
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
	installFiles := makeInstallFiles(verifyFiles)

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
		InstallFiles:      installFiles,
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

	if cfg.Requirements != nil {
		r := cfg.Requirements
		data.HasRequirements = true
		data.ReqMode = r.Mode
		if r.MinWindows != "" {
			maj, min, build, _ := parseMinWindows(r.MinWindows)
			data.ReqCheckWindows = true
			data.ReqMinWindows = r.MinWindows
			data.ReqWinMajor = maj
			data.ReqWinMinor = min
			data.ReqWinBuild = build
		}
		if len(r.Arch) > 0 {
			data.ReqCheckArch = true
			data.ReqArchList = append([]string(nil), r.Arch...)
			data.ReqArchDisplay = strings.Join(r.Arch, ", ")
		}
		if r.MinRamMb > 0 {
			data.ReqCheckRam = true
			data.ReqMinRamMb = r.MinRamMb
		}
		if r.MinDiskMb > 0 {
			data.ReqCheckDisk = true
			data.ReqMinDiskMb = r.MinDiskMb
		}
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
	log.info("NSIS script: %s (%s)", displayPath(rootDir, nsiPath), fileInfoString(nsiPath))
	if uiMode == "full" {
		log.info("embedding: %d HTML pages + UI assets into installer", htmlPages)
		log.info("embedding: WebView2 host into installer (%s)", fileInfoString(uiHostExe))
	}

	nsisVerbosity := "/V2"
	if level == logQuiet {
		nsisVerbosity = "/V1"
	} else if level >= logVerbose {
		nsisVerbosity = "/V3"
	}
	quoted := []string{nsisVerbosity, quoteCommandArg(nsiPath, rootDir)}
	log.info("makensis command: %s %s", quoteCommandArg(makensisPath, rootDir), strings.Join(quoted, " "))

	exeArgs := append([]string{nsisVerbosity}, nsiPath)
	cmd := exec.Command(makensisPath, exeArgs...)
	var outBuf, errBuf bytes.Buffer
	if level >= logVerbose {
		cmd.Stdout = io.MultiWriter(os.Stdout, &outBuf)
		cmd.Stderr = io.MultiWriter(os.Stderr, &errBuf)
	} else {
		cmd.Stdout = &outBuf
		cmd.Stderr = &errBuf
	}
	compileStart := time.Now()
	err = cmd.Run()
	compileDur := time.Since(compileStart)
	if err != nil {
		if level < logVerbose {
			if outBuf.Len() > 0 {
				fmt.Fprint(os.Stderr, outBuf.String())
			}
			if errBuf.Len() > 0 {
				fmt.Fprint(os.Stderr, errBuf.String())
			}
		}
		log.errorf("NSIS compile: FAILED after %s", compileDur.Round(time.Millisecond))
		return fmt.Errorf("makensis failed: %w", err)
	}
	log.info("NSIS compile: OK in %s", compileDur.Round(time.Millisecond))

	st, err := os.Stat(outFile)
	if err != nil {
		return fmt.Errorf("output file not found %s: %w", outFile, err)
	}

	elapsed := time.Since(t0).Round(time.Millisecond)
	if level == logQuiet {
		fmt.Fprintf(os.Stdout, "cronaz: %s (%s, %d bytes) in %s\n", displayPath(rootDir, outFile), humanBytes(st.Size()), st.Size(), elapsed)
	} else {
		log.info("installer: %s (%s, %d bytes)", displayPath(rootDir, outFile), humanBytes(st.Size()), st.Size())
		log.info("build time: %s", elapsed)
	}
	if *keepUI {
		log.info("HTML pages preview saved to %s", displayPath(rootDir, filepath.Join(uiDir, "pages", cfg.Pages.Order[0]+".html")))
	}
	return nil
}

// buildCRNZ1Installer produces a self-extracting installer with the CRNZ1
// engine (engine/ in Odin): payload is packed into a .crnz container and
// appended to the crnz-stub.exe overlay. ui.mode=full embeds the WebView2
// host + rendered pages under __runtime__/ so the stub can run the same
// wizard IPC as the NSIS backend; ui.mode=quick (or /S) installs silently.
func buildCRNZ1Installer(cfg Config, absConfig, rootDir, engineDirFlag, odinFlag, uiHostOverride string, log *buildLog, t0 time.Time, level int) error {
	engineDir, err := findEngineDir(engineDirFlag)
	if err != nil {
		return err
	}
	log.info("engine: crnz1 (%s)", displayPath("", engineDir))

	uiMode := cfg.UI.Mode
	if uiMode == "" {
		uiMode = "full"
	}
	if uiMode == "wizard" {
		return fmt.Errorf("crnz1 engine does not support ui.mode=wizard (nsDialogs fallback); use full or quick")
	}

	payloadDir := resolveRel(rootDir, cfg.Payload.From)
	payloadItems, _, payloadSizeKB, err := collectPayloadItems(payloadDir)
	if err != nil {
		return err
	}
	var payloadBytes int64
	for _, it := range payloadItems {
		payloadBytes += it.SizeBytes
	}
	log.info("payload: %s (%d items, %s)", displayPath(rootDir, payloadDir), len(payloadItems), humanBytes(payloadBytes))

	outDir := resolveRel(rootDir, cfg.BuildDist.Dir)
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return fmt.Errorf("cannot create output directory: %w", err)
	}
	tmpDir, err := os.MkdirTemp("", "cronaz-crnz-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmpDir)

	packExe, stubExe, err := ensureCRNZEngine(engineDir, odinFlag, log)
	if err != nil {
		return err
	}

	// stage = payload tree + branding icon + install.json
	stageDir := filepath.Join(tmpDir, "stage")
	if err := copyDir(payloadDir, stageDir); err != nil {
		return fmt.Errorf("cannot stage payload: %w", err)
	}

	iconFile := ""
	if cfg.Branding.Icon != "" {
		iconSrc := resolveRel(rootDir, cfg.Branding.Icon)
		if st, err := os.Stat(iconSrc); err != nil || st.IsDir() {
			return fmt.Errorf("branding.icon does not exist or is not a file: %s", iconSrc)
		}
		iconFile = pickIconFileName(payloadDir)
		if err := copyFile(iconSrc, filepath.Join(stageDir, iconFile)); err != nil {
			return fmt.Errorf("cannot stage icon: %w", err)
		}
	}

	desktopShortcut := true
	if cfg.Install.DesktopShortcut != nil {
		desktopShortcut = *cfg.Install.DesktopShortcut
	}
	startMenuShortcut := true
	if cfg.Install.StartMenuShortcut != nil {
		startMenuShortcut = *cfg.Install.StartMenuShortcut
	}
	runAfterInstall := true
	if cfg.Pages.Finish != nil && cfg.Pages.Finish.RunApp != nil {
		runAfterInstall = *cfg.Pages.Finish.RunApp
	}

	// full UI: embed the WebView2 host + rendered pages as __runtime__/*
	if uiMode == "full" {
		runtimeUI := filepath.Join(stageDir, "__runtime__", "cronaz-ui")
		pageCount, err := stageUIPages(cfg, rootDir, runtimeUI)
		if err != nil {
			return err
		}
		uiHostExe, err := resolveOrBuildUIHost(uiHostOverride, tmpDir, log)
		if err != nil {
			return err
		}
		if err := copyFile(uiHostExe, filepath.Join(stageDir, "__runtime__", "cronaz-ui.exe")); err != nil {
			return fmt.Errorf("cannot stage cronaz-ui.exe: %w", err)
		}
		log.info("ui runtime: %d pages + cronaz-ui.exe staged under __runtime__/", pageCount)
	}

	exeDetectPS, exeKillPS := scriptProcessCommands(cfg.Payload.Executable)
	exeImageName := filepath.Base(cfg.Payload.Executable)

	installCfg := map[string]any{
		"app_id":              cfg.App.ID,
		"app_name":            cfg.App.Name,
		"version":             cfg.App.Version,
		"description":         cfg.App.Tagline,
		"publisher":           cfg.App.Publisher,
		"install_dir":         cfg.Install.DefaultDir, // raw ${} template — resolved by the stub on the target machine
		"mode":                cfg.Install.Mode,
		"executable":          filepath.ToSlash(cfg.Payload.Executable),
		"run_after_install":   runAfterInstall,
		"desktop_shortcut":    desktopShortcut,
		"start_menu_shortcut": startMenuShortcut,
		"icon_file":           iconFile,
		"ui_mode":             uiMode,
		"exe_image_name":      exeImageName,
		"exe_detect_ps":       exeDetectPS,
		"exe_kill_ps":         exeKillPS,
		"requirements":        cfg.Requirements,
	}
	installJSON, err := json.MarshalIndent(installCfg, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(stageDir, "install.json"), installJSON, 0o644); err != nil {
		return fmt.Errorf("cannot write install.json: %w", err)
	}

	filename := applyTemplate(cfg.BuildDist.Filename, map[string]string{
		"name":    strings.ReplaceAll(cfg.App.Name, " ", "-"),
		"version": cfg.App.Version,
	})
	outFile := filepath.Join(outDir, filename)

	stagedBytes := dirSizeBytes(stageDir)

	payloadCRNZ := filepath.Join(tmpDir, "payload.crnz")
	packArgs := []string{stageDir, payloadCRNZ, "--chunk-mb", "64", "--level", "9", "--threads", "4"}
	log.info("crnz-pack: %s", displayPath(rootDir, packExe))
	packCmd := exec.Command(packExe, packArgs...)
	packOut, packErr := packCmd.CombinedOutput()
	if level >= logVerbose {
		fmt.Fprint(os.Stderr, string(packOut))
	}
	if packErr != nil {
		return fmt.Errorf("crnz-pack failed: %w\n%s", packErr, packOut)
	}

	stubBytes, err := os.ReadFile(stubExe)
	if err != nil {
		return fmt.Errorf("cannot read stub: %w", err)
	}
	payloadBytes2, err := os.ReadFile(payloadCRNZ)
	if err != nil {
		return fmt.Errorf("cannot read payload: %w", err)
	}
	installer := make([]byte, 0, len(stubBytes)+len(payloadBytes2))
	installer = append(installer, stubBytes...)
	installer = append(installer, payloadBytes2...)
	if err := os.WriteFile(outFile, installer, 0o755); err != nil {
		return fmt.Errorf("cannot write installer: %w", err)
	}

	st, err := os.Stat(outFile)
	if err != nil {
		return fmt.Errorf("output file not found %s: %w", outFile, err)
	}
	elapsed := time.Since(t0).Round(time.Millisecond)
	if level == logQuiet {
		fmt.Fprintf(os.Stdout, "cronaz: %s (%s, %d bytes) in %s\n", displayPath(rootDir, outFile), humanBytes(st.Size()), st.Size(), elapsed)
	} else {
		log.info("installer: %s (%s, %d bytes)", displayPath(rootDir, outFile), humanBytes(st.Size()), st.Size())
		log.info("payload crnz: %s (%s, %.1f%% of staged raw)", displayPath(rootDir, payloadCRNZ), humanBytes(int64(len(payloadBytes2))), 100*float64(len(payloadBytes2))/float64(max(stagedBytes, 1)))
		log.info("build time: %s", elapsed)
		if uiMode == "full" {
			log.info("note: crnz1 installer uses the WebView2 wizard (ui.mode=full); /S installs silently")
		} else {
			log.info("note: crnz1 installer runs silently on launch (ui.mode=quick); /S also accepted")
		}
	}
	_ = payloadSizeKB
	return nil
}

// ensureCRNZEngine locates (or builds) crnz-pack.exe and crnz-stub.exe
// plus the prebuilt lzma_sdk.obj the Odin binaries link against.
func ensureCRNZEngine(engineDir, odinFlag string, log *buildLog) (packExe, stubExe string, err error) {
	objPath := filepath.Join(engineDir, "third_party", "lzma_sdk.obj")
	packExe = filepath.Join(engineDir, "pack", "crnz-pack.exe")
	stubExe = filepath.Join(engineDir, "stub", "crnz-stub.exe")

	needBuild := false
	for _, p := range []string{packExe, stubExe, objPath} {
		if _, err := os.Stat(p); err != nil {
			needBuild = true
			break
		}
	}
	if !needBuild {
		// Rebuild when engine sources are newer than the binaries.
		stubInfo, err := os.Stat(stubExe)
		if err != nil {
			needBuild = true
		} else {
			entries, _ := os.ReadDir(filepath.Join(engineDir, "stub"))
			for _, e := range entries {
				if filepath.Ext(e.Name()) != ".odin" {
					continue
				}
				info, err := e.Info()
				if err == nil && info.ModTime().After(stubInfo.ModTime()) {
					needBuild = true
					break
				}
			}
		}
	}
	if !needBuild {
		return packExe, stubExe, nil
	}

	odinPath, err := exec.LookPath(odinFlag)
	if err != nil {
		return "", "", fmt.Errorf("CRNZ1 engine binaries missing and odin not found on PATH (use --odin): %w", err)
	}
	log.info("engine: building CRNZ1 binaries with %s", odinPath)

	if _, err := os.Stat(objPath); err != nil {
		bat := filepath.Join(engineDir, "build_lzma_sdk.bat")
		log.info("engine: compiling lzma_sdk.obj via %s", displayPath("", bat))
		cmd := exec.Command("cmd", "/c", `call "`+bat+`"`)
		if out, err := cmd.CombinedOutput(); err != nil {
			return "", "", fmt.Errorf("build_lzma_sdk.bat failed: %w\n%s", err, out)
		}
	}

	for _, pkg := range []struct {
		dir, out string
		windows  bool
	}{
		{filepath.Join(engineDir, "pack"), packExe, false},
		{filepath.Join(engineDir, "stub"), stubExe, true},
	} {
		args := []string{
			"build", pkg.dir,
			"-collection:engine=" + engineDir,
			"-out:" + pkg.out,
			"-o:speed",
			"-extra-linker-flags:" + objPath,
		}
		if pkg.windows {
			// GUI-subsystem stub: no console window, children spawned
			// hidden via CREATE_NO_WINDOW (see engine/stub/winproc.odin).
			args = append(args, "-subsystem:windows")
		}
		log.info("engine: odin %s", strings.Join(args, " "))
		cmd := exec.Command(odinPath, args...)
		cmd.Dir = rootDirForOdin(engineDir)
		if out, err := cmd.CombinedOutput(); err != nil {
			return "", "", fmt.Errorf("odin build %s failed: %w\n%s", pkg.dir, err, out)
		}
	}
	return packExe, stubExe, nil
}

func rootDirForOdin(engineDir string) string {
	// engineDir is <root>/engine; odin collection path is relative to cwd,
	// so run from the parent of engineDir with a relative collection path.
	return filepath.Dir(engineDir)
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
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q", fs.Arg(0))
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

	uiHost, err := resolveOrBuildUIHost("", tmpDir, newBuildLog(logNormal))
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
	if engineDir, err := findEngineDir(""); err == nil {
		if err := copyDir(engineDir, filepath.Join(target, "engine")); err != nil {
			return fmt.Errorf("failed to copy CRNZ1 engine: %w", err)
		}
	} else {
		fmt.Printf("cronaz: note: %v\n", err)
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
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q", fs.Arg(0))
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
		if err := checkNSISPath(path); err != nil {
			return err
		}
		rel, err := filepath.Rel(payloadDir, path)
		if err != nil {
			return err
		}
		if err := checkNSISPath(rel); err != nil {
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
// powershell -EncodedCommand) that detect the target process. Script payloads
// are matched by CommandLine; executable payloads are matched by process name.
func escapePSLike(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch r {
		case '`', '*', '?', '[', ']':
			b.WriteRune('`')
		}
		b.WriteRune(r)
	}
	return b.String()
}

func scriptProcessCommands(executable string) (detect, kill string) {
	if !scriptExts[strings.ToLower(filepath.Ext(executable))] {
		name := strings.TrimSuffix(filepath.Base(executable), filepath.Ext(executable))
		name = strings.ReplaceAll(name, "'", "''")
		query := "$ProgressPreference='SilentlyContinue';$ErrorActionPreference='SilentlyContinue';Get-Process -Name '" + name + "' -ErrorAction SilentlyContinue|select -First 1 -Expand Id"
		return encodePSCommand(query), ""
	}
	pat := "*" + escapePSLike(filepath.Base(executable)) + "*"
	pat = strings.ReplaceAll(pat, "'", "''")
	hosts := "$_.Name -match '^(cmd|powershell|pwsh|wscript|cscript)\\.exe$'"
	query := fmt.Sprintf("Get-CimInstance Win32_Process|?{%s -and $_.CommandLine -like '%s'}", hosts, pat)
	// Suppress PowerShell progress/error output: nsExec::ExecToStack captures
	// stderr too, so a harmless progress record would look like a running app.
	// Keep the encoded command short: NSIS truncates strings at 1024 characters.
	prefix := "$ProgressPreference='SilentlyContinue';$ErrorActionPreference='SilentlyContinue';"
	detect = encodePSCommand(prefix + query + "|select -First 1 -Expand ProcessId")
	kill = encodePSCommand(prefix + query + "|%{Stop-Process -Id $_.ProcessId -Force -ErrorAction SilentlyContinue}")
	return detect, kill
}

func makeInstallFiles(verifyFiles []string) []installFile {
	paths := append([]string(nil), verifyFiles...)
	hasInstallLog := false
	for _, path := range paths {
		path = strings.ReplaceAll(filepath.ToSlash(path), "/", `\`)
		if strings.EqualFold(path, "install.log") {
			hasInstallLog = true
			break
		}
	}
	if !hasInstallLog {
		paths = append(paths, "install.log")
	}

	files := make([]installFile, 0, len(paths))
	for i, path := range paths {
		path = strings.ReplaceAll(filepath.ToSlash(path), "/", `\`)
		dir, name := "", path
		if sep := strings.LastIndex(path, `\`); sep >= 0 {
			dir, name = path[:sep], path[sep+1:]
		}
		files = append(files, installFile{
			Path:      path,
			Dir:       dir,
			Name:      name,
			BackupDir: fmt.Sprintf("%04d", i+1),
		})
	}
	return files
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
	for i := 0; ; i++ {
		name := "icon.ico"
		switch {
		case i == 1:
			name = "app-icon.ico"
		case i > 1:
			name = fmt.Sprintf("app-icon-%d.ico", i)
		}
		if _, err := os.Stat(filepath.Join(payloadDir, name)); err != nil {
			return name
		}
	}
}

func resolveOrBuildUIHost(override, tmpDir string, log *buildLog) (string, error) {
	if override != "" {
		st, err := os.Stat(override)
		if err != nil {
			return "", fmt.Errorf("specified --ui-host does not exist: %s", override)
		}
		if st.IsDir() {
			return "", fmt.Errorf("specified --ui-host is a directory, not an executable: %s", override)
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
			log.info("building WebView2 host (cronaz-ui.exe)...")
			log.detail("go build -mod=readonly -ldflags=\"-H=windowsgui -s -w\" -o %s ./cmd/cronaz-ui (in %s)", displayPath(repoRoot, out), displayPath("", repoRoot))
			cmd := exec.Command("go", "build", "-mod=readonly", "-ldflags=-H=windowsgui -s -w", "-o", out, "./cmd/cronaz-ui")
			cmd.Dir = repoRoot
			cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS=windows")
			var buf bytes.Buffer
			cmd.Stdout = &buf
			cmd.Stderr = &buf
			buildStart := time.Now()
			err := cmd.Run()
			buildDur := time.Since(buildStart)
			if err != nil {
				if buf.Len() > 0 {
					fmt.Fprint(log.err, buf.String())
				}
				log.errorf("WebView2 host build: FAILED after %s", buildDur.Round(time.Millisecond))
				return "", fmt.Errorf("failed to build cronaz-ui.exe: %w", err)
			}
			log.info("WebView2 host build: OK in %s", buildDur.Round(time.Millisecond))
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
	if cfg.Requirements != nil {
		manifest.Requirements = &manifestRequirements{
			Page:       "pages/requirements.html",
			Mode:       cfg.Requirements.Mode,
			MinWindows: cfg.Requirements.MinWindows,
			Arch:       cfg.Requirements.Arch,
			MinRamMb:   cfg.Requirements.MinRamMb,
			MinDiskMb:  cfg.Requirements.MinDiskMb,
		}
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

	if cfg.Requirements != nil && cfg.Requirements.Pages != "" {
		srcPath := resolveRel(rootDir, cfg.Requirements.Pages)
		raw, err := os.ReadFile(srcPath)
		if err != nil {
			return 0, fmt.Errorf("cannot read requirements page %s: %w", srcPath, err)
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
			"page.id":            "requirements",
			"page.index":         "0",
			"page.total":         fmt.Sprintf("%d", total),
		}
		rendered := renderHTML(string(raw), vars)
		dstPath := filepath.Join(pagesOutDir, "requirements.html")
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
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&cfg); err != nil {
		return Config{}, fmt.Errorf("JSON syntax error in %s: %w", path, err)
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		return Config{}, fmt.Errorf("JSON syntax error in %s: unexpected data after JSON object", path)
	}

	cfg.UI.Mode = strings.TrimSpace(cfg.UI.Mode)
	cfg.Install.Mode = strings.TrimSpace(cfg.Install.Mode)
	if cfg.Requirements != nil {
		cfg.Requirements.Mode = strings.TrimSpace(cfg.Requirements.Mode)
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
	if strings.TrimSpace(cfg.Install.DefaultDir) == "" {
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
	if cfg.Requirements != nil {
		r := cfg.Requirements
		if r.Mode == "" {
			r.Mode = "warn"
		}
		r.MinWindows = strings.TrimSpace(r.MinWindows)
		cleanArch := r.Arch[:0]
		for _, a := range r.Arch {
			a = strings.ToLower(strings.TrimSpace(a))
			if a != "" {
				cleanArch = append(cleanArch, a)
			}
		}
		r.Arch = cleanArch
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
	for _, f := range []struct{ name, value string }{
		{"app.id", cfg.App.ID},
		{"app.name", cfg.App.Name},
		{"app.version", cfg.App.Version},
	} {
		if hasInvalidFileChar(f.value) {
			errs = append(errs, fmt.Sprintf("%s must not contain <>:\"/\\|?* or control characters: %q", f.name, f.value))
		}
	}
	if hasInvalidFileChar(cfg.BuildDist.Filename) {
		errs = append(errs, fmt.Sprintf("build_dist.filename must be a plain file name without path separators or <>:\"/\\|?*: %q", cfg.BuildDist.Filename))
	} else if cfg.BuildDist.Filename != "" {
		outName := applyTemplate(cfg.BuildDist.Filename, map[string]string{
			"name":    strings.ReplaceAll(cfg.App.Name, " ", "-"),
			"version": cfg.App.Version,
		})
		if outName == "" || outName == "." || outName == ".." || hasInvalidFileChar(outName) {
			errs = append(errs, fmt.Sprintf("build_dist.filename produces an invalid file name after ${name}/${version} substitution: %q", outName))
		}
	}
	if strings.ContainsAny(cfg.Install.DefaultDir, "\"\r\n") || hasControlRune(cfg.Install.DefaultDir) {
		errs = append(errs, fmt.Sprintf("install.defaultDir must not contain double quotes or control characters: %q", cfg.Install.DefaultDir))
	}
	if cfg.Install.Mode != "per-user" && cfg.Install.Mode != "per-machine" {
		errs = append(errs, "install.mode must be 'per-user' or 'per-machine'")
	}
	if cfg.UI.Mode != "full" && cfg.UI.Mode != "quick" && cfg.UI.Mode != "wizard" {
		errs = append(errs, "ui.mode must be 'full', 'quick' or 'wizard'")
	}
	if cfg.Requirements != nil {
		r := cfg.Requirements
		if r.Mode != "warn" && r.Mode != "block" {
			errs = append(errs, "requirements.mode must be 'warn' or 'block'")
		}
		if r.MinWindows != "" {
			if _, _, _, ok := parseMinWindows(r.MinWindows); !ok {
				errs = append(errs, "requirements.minWindows must be one of: 7, 8, 8.1, 10, 11")
			}
		}
		for _, a := range r.Arch {
			switch a {
			case "x86", "x64", "arm64", "arm":
			default:
				errs = append(errs, fmt.Sprintf("requirements.arch contains unsupported value %q (allowed: x86, x64, arm64, arm)", a))
			}
		}
		if r.MinRamMb < 0 {
			errs = append(errs, "requirements.minRamMb cannot be negative")
		} else if r.MinRamMb > 2147483647 {
			errs = append(errs, "requirements.minRamMb is too large for NSIS (maximum 2147483647)")
		}
		if r.MinDiskMb < 0 {
			errs = append(errs, "requirements.minDiskMb cannot be negative")
		} else if r.MinDiskMb > 2147483647 {
			errs = append(errs, "requirements.minDiskMb is too large for NSIS (maximum 2147483647)")
		}
		if r.Pages != "" {
			if !strings.HasSuffix(strings.ToLower(r.Pages), pageFileExt) {
				errs = append(errs, fmt.Sprintf("requirements.pages must use the %s extension: %s", pageFileExt, r.Pages))
			} else if st, err := os.Stat(resolveRel(rootDir, r.Pages)); err != nil || st.IsDir() {
				errs = append(errs, fmt.Sprintf("requirements.pages does not exist: %s", resolveRel(rootDir, r.Pages)))
			}
		} else if cfg.UI.Mode == "full" {
			errs = append(errs, "requirements.pages is required when ui.mode is 'full'")
		}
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
			cleanExe := filepath.Clean(cfg.Payload.Executable)
			if filepath.IsAbs(cfg.Payload.Executable) || cleanExe == ".." || strings.HasPrefix(cleanExe, ".."+string(filepath.Separator)) {
				errs = append(errs, fmt.Sprintf("payload.executable must be a relative path inside payload.from: %s", cfg.Payload.Executable))
			} else if st, err := os.Stat(exePath); err != nil {
				errs = append(errs, fmt.Sprintf("payload.executable does not exist: %s", exePath))
			} else if st.IsDir() {
				errs = append(errs, fmt.Sprintf("payload.executable is a directory, not a file: %s", exePath))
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
		logoPath := resolveRel(rootDir, cfg.Branding.Logo)
		if st, err := os.Stat(logoPath); err != nil {
			errs = append(errs, fmt.Sprintf("branding.logo does not exist: %s", logoPath))
		} else if st.IsDir() {
			errs = append(errs, fmt.Sprintf("branding.logo must be a file: %s", logoPath))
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
		p := resolveRel(rootDir, cfg.Pages.License.File)
		if st, err := os.Stat(p); err != nil {
			errs = append(errs, fmt.Sprintf("pages.license.file does not exist: %s", p))
		} else if st.IsDir() {
			errs = append(errs, fmt.Sprintf("pages.license.file must be a file: %s", p))
		}
	}
	if cfg.Pages.Privacy != nil && cfg.Pages.Privacy.File != "" {
		p := resolveRel(rootDir, cfg.Pages.Privacy.File)
		if st, err := os.Stat(p); err != nil {
			errs = append(errs, fmt.Sprintf("pages.privacy.file does not exist: %s", p))
		} else if st.IsDir() {
			errs = append(errs, fmt.Sprintf("pages.privacy.file must be a file: %s", p))
		}
	}

	if len(errs) > 0 {
		return Config{}, errors.New("invalid config:\n  - " + strings.Join(errs, "\n  - "))
	}

	return cfg, nil
}

// parseMinWindows maps the requirements.minWindows value to the minimum
// major.minor.build numbers compared in NSIS (Windows 10 build 10240,
// Windows 11 build 22000).
func parseMinWindows(v string) (major, minor, build int, ok bool) {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "7":
		return 6, 1, 0, true
	case "8":
		return 6, 2, 0, true
	case "8.1":
		return 6, 3, 0, true
	case "10":
		return 10, 0, 10240, true
	case "11":
		return 10, 0, 22000, true
	}
	return 0, 0, 0, false
}

// findEngineDir locates the CRNZ1 engine checkout. An explicit --engine-dir
// wins; otherwise it searches next to the cronaz executable and in the
// current directory (same layout as findNSISDir/findMakensis).
func findEngineDir(override string) (string, error) {
	valid := func(dir string) bool {
		if st, err := os.Stat(filepath.Join(dir, "crnz1", "crnz1.odin")); err == nil && !st.IsDir() {
			return true
		}
		// prebuilt-only layout: pack + stub binaries without sources
		for _, p := range []string{
			filepath.Join(dir, "pack", "crnz-pack.exe"),
			filepath.Join(dir, "stub", "crnz-stub.exe"),
			filepath.Join(dir, "third_party", "lzma_sdk.obj"),
		} {
			if _, err := os.Stat(p); err != nil {
				return false
			}
		}
		return true
	}
	if override != "" {
		abs, err := filepath.Abs(override)
		if err != nil {
			return "", fmt.Errorf("invalid --engine-dir: %w", err)
		}
		if !valid(abs) {
			return "", fmt.Errorf("--engine-dir does not look like a CRNZ1 engine directory: %s", abs)
		}
		return abs, nil
	}
	var candidates []string
	if exe, err := os.Executable(); err == nil {
		exeDir := filepath.Dir(exe)
		candidates = append(candidates,
			filepath.Join(exeDir, "engine"),
			filepath.Join(exeDir, "..", "engine"),
		)
	}
	candidates = append(candidates, "engine")
	for _, c := range candidates {
		if valid(c) {
			return filepath.Abs(c)
		}
	}
	return "", errors.New("CRNZ1 engine not found (checked --engine-dir, <exe>/engine, <exe>/../engine and ./engine)")
}

func findMakensis(override string) (string, error) {
	if override != "" {
		st, err := os.Stat(override)
		if err != nil {
			return "", fmt.Errorf("specified makensis does not exist: %s", override)
		}
		if st.IsDir() {
			return "", fmt.Errorf("specified makensis is a directory, not an executable: %s", override)
		}
		return filepath.Abs(override)
	}
	if env := os.Getenv("MAKENSIS"); env != "" {
		if st, err := os.Stat(env); err == nil && !st.IsDir() {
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

func dirSizeBytes(root string) int64 {
	var total int64
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if info, err := d.Info(); err == nil {
			total += info.Size()
		}
		return nil
	})
	return total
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
	var b strings.Builder
	for i := 0; i < len(tpl); {
		switch {
		case strings.HasPrefix(tpl[i:], "${LOCALAPPDATA}"):
			b.WriteString("$LOCALAPPDATA")
			i += len("${LOCALAPPDATA}")
		case strings.HasPrefix(tpl[i:], "${PROGRAMFILES}"):
			b.WriteString("$PROGRAMFILES64")
			i += len("${PROGRAMFILES}")
		case strings.HasPrefix(tpl[i:], "${appId}"):
			b.WriteString(escapeNSIS(appID))
			i += len("${appId}")
		case strings.HasPrefix(tpl[i:], "${appName}"):
			b.WriteString(escapeNSIS(appName))
			i += len("${appName}")
		default:
			if tpl[i] == '$' {
				b.WriteString("$$") // literal dollar sign, not an NSIS variable
			} else {
				b.WriteByte(tpl[i])
			}
			i++
		}
	}
	return b.String()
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
	s = strings.ReplaceAll(s, "\r", `$\r`)
	return s
}

func hasControlRune(s string) bool {
	for _, r := range s {
		if r < 32 || r == 127 {
			return true
		}
	}
	return false
}

func hasInvalidFileChar(s string) bool {
	return strings.ContainsAny(s, `<>:"/\|?*`) || hasControlRune(s)
}

const maxNSISPathChars = 259

func pathLengthUTF16(s string) int {
	return len(utf16.Encode([]rune(s)))
}

func checkNSISPath(path string) error {
	if n := pathLengthUTF16(path); n > maxNSISPathChars {
		return fmt.Errorf("path is too long for NSIS (%d characters, maximum %d): %s", n, maxNSISPathChars, path)
	}
	return nil
}
