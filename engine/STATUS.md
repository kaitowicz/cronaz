# CRNZ1 engine — status / handoff

Format spec: `docs/crnz1-format.md` (read first).

## What works (verified end-to-end)

- `crnz-pack <dir> <out.crnz> [--chunk-mb N] [--level N] [--threads N]` — builds container
- `crnz-unpack <in.crnz> <outdir>` — extracts, verifies CRC32 per chunk + per file
- `crnz-stub.exe` + appended `.crnz` = **self-extracting installer**:
  locates payload by scanning for `CRNZ` magic + full validation
  (chunk blobs must end exactly at EOF — interior false positives rejected),
  reads `install.json` from the payload, extracts to install dir,
  writes ARP entry (HKCU/HKLM per `mode`), drops `Uninstall.exe`
  (stub image without overlay), creates desktop/start-menu shortcuts,
  writes ARP entry natively, optionally launches the app.
- `Uninstall.exe` self-detects by filename → removes shortcuts + ARP key
  (native `RegDeleteTreeW`), then self-deletes by copying its own image
  to `%TEMP%\crnz-uninst-<pid>.exe` and spawning it detached with
  `--cleanup <dir>` — the copy removes the install dir and deletes
  itself. No PowerShell anywhere in install finalize or uninstall.
- **Performance pass (benchmarked on 498 MB Electron payload):**
  install ~4.1–4.4 s (was ~10 s), uninstall stub exit ~2–3 s (was ~6–11 s).
  - Registry writes: `engine/stub/winreg.odin` — RegCreateKeyExW /
    RegSetValueExW / RegDeleteTreeW directly, no `reg.exe`/`powershell`.
  - Shortcuts: `engine/stub/lnk.odin` — COM `IShellLinkW` +
    `IPersistFile::Save` in-process (proper IDList, resolves in
    Explorer/WScript.Shell). The earlier hand-rolled MS-SHLLINK binary
    writer produced files WScript.Shell could not resolve (no IDList).
  - Parallel extract: chunks decode on up to 8 `core:thread` workers
    (atomic cursor over chunk list, per-thread temp-allocator arenas,
    dirs pre-created single-threaded, first-failure-wins via atomic
    CAS). Progress ini writes mutex-guarded.
  - Process checks: `image_running` in `winproc.odin` — Toolhelp32
    snapshot scan by image name, replaces the per-call PowerShell
    `Get-Process` detect (was spawning PS on every install/uninstall,
    and once per 500 ms poll while killing a running app).
  - LZMA dict raised to 64 MB (`lzma.odin`) and pack chunk size to
    64 MB (`--chunk-mb 64` in `buildCRNZ1Installer`) for a slightly
    better ratio: 167.21 MB vs Inno 164.11 / pure NSIS 164.45.
- `cronaz build --engine crnz1` produces the whole installer from a
  `cronaz.json` (stages payload + icon + generated install.json,
  runs crnz-pack, concatenates stub+payload). Verified on
  `examples/demo`: install → ARP → uninstall cycle clean.
- **Fixed:** `make_shortcut` passed a stray `allocator` arg to
  `fmt.aprintf` → `%!(EXTRA Allocator{...})` garbage inside the
  PowerShell command → BOTH shortcuts silently failed whenever
  `branding.icon` was set (demo had no icon, so it went unnoticed).
  `run_capture` now logs child stderr / non-zero exit codes.
- **No console windows:** stub builds with `-subsystem:windows` (GUI
  subsystem, added in `ensureCRNZEngine` for the stub package only).
  All child processes (powershell/reg/taskkill/cronaz-ui) go through
  `exec_hidden` in `engine/stub/winproc.odin` — CreateProcessW +
  CREATE_NO_WINDOW + STARTF_USESHOWWINDOW/SW_HIDE, pipes for
  stdout/stderr capture, `normalize_child_output` converts UTF-16LE
  pipe output (PowerShell) to UTF-8. Verified: /S install shows zero
  conhost windows, shortcuts + ARP still work.
- `ensureCRNZEngine` rebuilds engine binaries when `engine/stub/*.odin`
  sources are newer than `crnz-stub.exe` (previously only missing
  binaries triggered a build — stale stubs were silently reused).
- **Wizard UI (ui.mode=full)**: Go stages rendered pages + `cronaz-ui.exe`
  under `__runtime__/` in the payload. The stub extracts them to a temp
  IPC dir, writes `requirements.ini` (windows/arch/ram/disk checks) and
  `state.ini`, launches `cronaz-ui.exe -ui -ipc -dir`, then runs the same
  `cmd.ini`/`progress.ini`/`heartbeat.ini` IPC loop as the NSIS backend
  (install/cancel/close/fallback actions, watchdog stale→silent fallback,
  per-chunk progress → progress.ini UTF-16LE). Verified end-to-end:
  requirements.ini correct, heartbeat ticking, simulated `install` cmd →
  progress.ini `done` + files + ARP, `close` → clean exit, `cancel` → exit.
- `/S` (or `--silent`, or ui.mode=quick) → silent install, no UI.
  `ui.mode=wizard` is rejected (no nsDialogs equivalent yet).
- Kill-running-app parity: `exe_detect_ps`/`exe_kill_ps` (base64 PS
  commands, same `scriptProcessCommands` output as NSIS) for script
  payloads; `taskkill /IM exe_image_name` (+/F /T escalation) for exes.
- `--engine` defaults to `nsis`; `--engine-dir` (auto-detected: explicit
  flag → `<exe>/engine` → `<exe>/../engine` → `./engine`), `--odin`,
  `--ui-host` flags control the CRNZ1 path. Missing engine binaries are
  built automatically (build_lzma_sdk.bat + odin build ×2). `cronaz
  install` copies the engine dir next to cronaz.exe so `--engine crnz1`
  keeps working after install.
- `--level`/`--threads` are **live**: passed through to the LZMA SDK encoder.
- Roundtrip tested byte-identical (`diff -r` clean): single chunk, multi-chunk,
  store fallback (codec 0), LZMA codec 1, Windows paths.

## LZMA backend = C SDK (LZMA SDK 26.07, public domain)

- Codec lives in `engine/crnz1/lzma.odin` as `foreign _` decls to
  `crnz_lzma_encode` / `crnz_lzma_decode`.
- C side: `engine/third_party/lzma_enc_wrap.c` `#include`s the needed SDK
  `.c` files (Alloc, CpuArch, LzmaDec, LzmaEnc, LzFind, LzFindMt,
  LzFindOpt, Sort, Threads) and defines both one-shot wrappers.
  Encoder props fixed: lc3/lp0/pb2, algo=normal, fb=273, btMode=BT4,
  `writeEndMark=0`; `dictSize = min(raw_size, 32 MiB)`.
- **Odin does NOT compile `.c` files** (dev-2026-12a). SDK is compiled once
  by MSVC into `engine/third_party/lzma_sdk.obj` and linked via
  `-extra-linker-flags`. Odin already links `libcmt`+ucrt → malloc /
  _beginthreadex resolve fine.
- Blob framing: `.lzma` "alone" style — 13-byte header
  (props u8 | dict u32 LE | uncomp u64 LE) + raw stream. The SDK's 5-byte
  props block is byte-identical to header bytes 0..4 → copied straight through.
- The pure-Odin `core:compress/lzma` implementation was removed; no
  Odin-side fallback remains.

## install.json contract (payload root file, consumed by crnz-stub)

```json
{
  "app_id": "...", "app_name": "...", "version": "...",
  "description": "...", "publisher": "...",
  "install_dir": "${LOCALAPPDATA}\\Programs\\${appId}",  // raw template,
                                                     // resolved on target
  "mode": "per-user",                // or "per-machine" (HKLM, needs admin)
  "executable": "app.exe",           // relative to install dir
  "run_after_install": true,
  "desktop_shortcut": true, "start_menu_shortcut": true,
  "icon_file": "icon.ico",           // optional, staged at payload root
  "ui_mode": "full",                 // full (WebView2 wizard) | quick (silent)
  "exe_image_name": "app.exe",       // taskkill target for exe payloads
  "exe_detect_ps": "...",            // base64 PS -EncodedCommand (detect)
  "exe_kill_ps":   "...",            // base64 PS -EncodedCommand (kill, scripts only)
  "requirements": { ... }            // optional; mode/minWindows/arch/minRamMb/minDiskMb
}
```

`__runtime__/` payload prefix is NOT installed — it is the UI host staging
area (`__runtime__/cronaz-ui.exe` + `__runtime__/cronaz-ui/**` = the
`-ui` dir). Extracted to `%TEMP%\cronaz-ipc-<pid>\` at install time.

Supported `${}` tokens in install_dir: `${LOCALAPPDATA}`,
`${PROGRAMFILES}` (ProgramW6432→ProgramFiles), `${APPDATA}`,
`${appId}`, `${appName}` — same set as the NSIS backend.

## Layout

```
engine/
  crnz1/crnz1.odin   format types + LE IO + CRC32-IEEE + Writer
  crnz1/lzma.odin    codec-1 foreign decls + blob helpers
  pack/main.odin     packer
  unpack/main.odin   unpacker (sequential; chunks are independent → parallelize later)
  stub/main.odin     self-extracting installer stub (+ Uninstall.exe mode,
                     install core, Progress, kill-app, arg parsing)
  stub/wizard.odin   wizard orchestration: ini UTF-16LE IO, requirements
                     checks (reg query + PowerShell), __runtime__ extract,
                     cmd.ini IPC loop, silent fallback
  build_lzma_sdk.bat compiles third_party/lzma_enc_wrap.c → lzma_sdk.obj (MSVC)
  third_party/lzma-sdk-c/      LZMA SDK 26.07 sources (public domain)
  third_party/lzma_enc_wrap.c  one-shot encode+decode wrappers
  third_party/lzma_sdk.obj     build artifact (gitignored)
cmd/cronaz/main.go   buildCRNZ1Installer + ensureCRNZEngine (--engine crnz1)
```

## Build

```bat
:: one-time / after SDK changes (needs VS 2022 Build Tools):
engine\build_lzma_sdk.bat
```

```bash
# engine binaries (from repo root):
LZMAOBJ="C:\\Users\\Prezes\\Desktop\\repo\\cronaz\\engine\\third_party\\lzma_sdk.obj"
ODIN="C:\\tools\\odin\\odin.exe"
"$ODIN" build engine/pack   -collection:engine=engine -out:engine/pack/crnz-pack.exe   -o:speed "-extra-linker-flags:$LZMAOBJ"
"$ODIN" build engine/unpack -collection:engine=engine -out:engine/unpack/crnz-unpack.exe -o:speed "-extra-linker-flags:$LZMAOBJ"
"$ODIN" build engine/stub   -collection:engine=engine -out:engine/stub/crnz-stub.exe    -o:speed "-extra-linker-flags:$LZMAOBJ"

# installer via cronaz (builds missing engine binaries automatically):
go run ./cmd/cronaz build -c examples/demo/cronaz.json --engine crnz1
```

Odin at `C:\tools\odin\odin.exe` (dev-2026-12a, on user PATH).
MSVC Build Tools at `C:\Program Files (x86)\Microsoft Visual Studio\2022\BuildTools`.

## Odin gotchas learned (dev-2026-12a)

- Imports use collections: `import "engine:crnz1"` + `-collection:engine=engine`
- **`.c` files are NOT auto-compiled** — foreign symbols need a prebuilt
  .obj/.lib via `-extra-linker-flags`
- Foreign decls for same-binary C symbols:
  `@(default_calling_convention="c") foreign _ { f :: proc(...) -> T --- }`;
  `foreign import lib "C"` / `foreign lib "C" {}` are NOT valid here
- `os.Error` and `json` errors are **unions — compare with `nil`**;
  `crnz1.Error` is an enum — compare with `.None`
- `var x: T` declarations are NOT valid — use `x: T` or `x := expr`
- `for i in 0..<u32val` yields u32 — cast to int when needed
- `strings.replace_all` returns `(string, int)`; `os.get_env(k, alloc) -> string`
- `fmt.aprintf` eats `{`/`}` as verbs — literal braces break the format;
  use `strings.Builder` for scripts containing braces
- `os.process_start`/`process_exec` quote argv correctly (MSVCRT rules);
  `cmd /c "...\"...\""` still mangles inner quotes — prefer PowerShell
  `-Command` with single-quoted args for deferred/self-delete work
- `append(&[dynamic]u8, "string")` hits the string overload (no `..` spread);
  `append(&b, byte)` for elements
- `.gitignore` rule `third_party/` matches at ANY depth — `engine/third_party/`
  needed an explicit `!` negation
- `for a, b in slice` yields **element, index** (not index, value)
- `strings.split`/`fields`/`replace_all` return tuples — destructure with `, _`
- `json.unmarshal` cannot decode into `^Struct` fields — use value type +
  a `has_*()` helper to detect presence
- `os.stat` needs the allocator arg; proc params are immutable (copy to a
  local before mutating); `new(T, alloc)` takes no field initializers
- `%TEMP%\cronaz-ipc-*` may survive uninstall-time cleanup while
  cronaz-ui.exe still runs from it (file lock) — OS temp reaps it

## TODO next

1. Rollback on install failure (NSIS ExtractPayload backs up + restores;
   crnz1 currently fails mid-write without rollback)
2. ~~Parallel chunk decode in stub~~ — done (8 workers, ~2.5× faster
   install); finer per-file progress % still open
3. `ui.mode=wizard` nsDialogs-style fallback UI (currently rejected)
4. `cronaz uninstall`-side parity: quiet flag handling
5. BCJ x86 filter before LZMA for exe/dll payloads (codec=2) — SDK has
   `Bra86`/`x86_Convert`; add `crnz_lzma_encode_bcj` wrapper + codec field
6. Web installer (V): fetch .crnz over HTTP, segmented download, then run unpack
7. Tests: `engine/crnz1` roundtrip unit test (`odin test`), fuzz corrupt input
8. Per-machine mode needs elevation flow (manifest requireAdministrator)
9. Make crnz1 the default `--engine` once rollback + real-UI pass done

## Decisions made

- Packer+unpacker+stub all in **Odin**; cronaz stays Go (CLI/GUI); V reserved
  for the future web installer
- Format is chunked LZMA with per-chunk codec field → codec-pluggable
- LZMA = vendored C SDK compiled to .obj via MSVC (needs toolchain once);
  pure-Odin `core:compress/lzma` evaluated and dropped — slower, no MT, no BCJ
- crnz1 installer = full NSIS-parity target: ui.mode=full runs the real
  WebView2 wizard via the same ini IPC; /S and ui.mode=quick are silent;
  NSIS remains the default engine until rollback lands
- Payload location = scan for `CRNZ` + validate (no PE parsing needed);
  payload must end at EOF — enforced by try_parse
