# cronaz — one-command installer for Windows.
#
# Paste this into PowerShell:
#   irm https://kaitowicz.github.io/cronaz/install.ps1 | iex
#
# It downloads the latest cronaz release, installs it to
# %LOCALAPPDATA%\Programs\cronaz, adds it to PATH and makes `cronaz build`
# work in the same PowerShell window right after it finishes.

$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'

# GitHub requires TLS 1.2; Windows PowerShell 5.1 does not always negotiate it.
try {
  [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12
} catch { }

$cronazInstallUrl = 'https://github.com/kaitowicz/cronaz/releases/latest/download/cronaz-windows.zip'
$cronazTempDir = Join-Path $env:TEMP ('cronaz-setup-' + [guid]::NewGuid().ToString('N'))
$cronazZip = Join-Path $cronazTempDir 'cronaz-windows.zip'

try {
  Write-Host 'cronaz: downloading latest release...'
  New-Item -ItemType Directory -Path $cronazTempDir -Force | Out-Null
  Invoke-WebRequest -Uri $cronazInstallUrl -OutFile $cronazZip -UseBasicParsing

  Write-Host 'cronaz: extracting...'
  Expand-Archive -Path $cronazZip -DestinationPath $cronazTempDir -Force

  $cronazExe = Get-ChildItem -Path $cronazTempDir -Filter 'cronaz.exe' -Recurse |
    Select-Object -First 1
  if (-not $cronazExe) {
    throw 'cronaz.exe not found in the downloaded archive'
  }

  # Copies cronaz.exe, cronaz-ui.exe and NSIS to %LOCALAPPDATA%\Programs\cronaz
  # and adds that folder to the user PATH.
  & $cronazExe.FullName install
  if ($LASTEXITCODE -ne 0) {
    throw "cronaz install failed (exit code $LASTEXITCODE)"
  }

  $cronazDir = Join-Path $env:LOCALAPPDATA 'Programs\cronaz'
  $cronazWant = $cronazDir.TrimEnd('\')

  # Also add it to PATH in this PowerShell window, so no new terminal is needed.
  $cronazInSession = $false
  foreach ($p in $env:Path.Split(';')) {
    if ($p.TrimEnd('\') -ieq $cronazWant) { $cronazInSession = $true }
  }
  if (-not $cronazInSession) {
    $env:Path = $env:Path.TrimEnd(';') + ';' + $cronazDir
  }

  Write-Host ''
  Write-Host 'cronaz: ready. Build an installer with:'
  Write-Host '  cronaz build -c path\to\cronaz.json'
} finally {
  Remove-Item -Path $cronazTempDir -Recurse -Force -ErrorAction SilentlyContinue
  Remove-Variable cronazInstallUrl, cronazTempDir, cronazZip, cronazExe, cronazDir, cronazWant, cronazInSession -ErrorAction SilentlyContinue
  Remove-Variable p -ErrorAction SilentlyContinue
}
