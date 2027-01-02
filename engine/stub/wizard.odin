// Wizard orchestration for CRNZ1 installers (NSIS .onInit parity).
//
// The stub extracts the __runtime__/ payload prefix into a temp IPC dir,
// launches cronaz-ui.exe (WebView2 host), writes requirements.ini /
// state.ini / progress.ini, and runs the same cmd.ini IPC loop the NSIS
// backend uses. Encoding: all ini files are UTF-16LE with BOM.
package main

import "core:fmt"
import "core:mem"
import "core:os"
import "core:strings"
import "core:time"
import "core:unicode/utf8"
import "core:unicode/utf16"

import "engine:crnz1"

Ini_Pair :: struct {
	key   : string,
	value : string,
}

// ---------- ini helpers (UTF-16LE + BOM, [cronaz] section) ----------

ini_write :: proc(path: string, pairs: []Ini_Pair, allocator: mem.Allocator) {
	sb := strings.builder_make(allocator)
	strings.write_string(&sb, "[cronaz]\r\n")
	for kv in pairs {
		v := kv.value
		v, _ = strings.replace_all(v, "\r", "")
		v, _ = strings.replace_all(v, "\n", " ")
		strings.write_string(&sb, kv.key)
		strings.write_string(&sb, "=")
		strings.write_string(&sb, v)
		strings.write_string(&sb, "\r\n")
	}
	text := strings.to_string(sb)
	write_utf16le(path, text, context.temp_allocator)
}

// write_utf16le writes text as UTF-16LE with BOM via a .tmp + rename so
// readers never see a half-written file.
write_utf16le :: proc(path, text: string, allocator: mem.Allocator) {
	runes, rerr := utf8.string_to_runes(text, allocator)
	if rerr != nil {
		return
	}
	defer delete(runes, allocator)
	// worst case: BOM + 2 u16 units per rune (surrogate pairs)
	units := make([]u16, 1+2*len(runes), allocator)
	defer delete(units, allocator)
	units[0] = 0xFEFF
	n := utf16.encode(units[1:], runes)
	total := n + 1
	buf := make([]byte, total*2, allocator)
	defer delete(buf, allocator)
	for i in 0..<total {
		u := units[i]
		buf[i*2] = u8(u & 0xFF)
		buf[i*2+1] = u8(u >> 8)
	}
	tmp := fmt.aprintf("%s.tmp", path)
	if err := os.write_entire_file_from_bytes(tmp, buf); err != nil {
		return
	}
	_ = os.rename(tmp, path)
}

// ini_read parses an ini file written either as UTF-16LE (BOM) or plain
// text/UTF-8, returning the [cronaz] section key/values.
ini_read :: proc(path: string, allocator: mem.Allocator) -> map[string]string {
	out := make(map[string]string, allocator)
	raw, err := os.read_entire_file_from_path(path, allocator)
	if err != nil || len(raw) == 0 {
		return out
	}
	defer delete(raw, allocator)

	text: string
	if len(raw) >= 2 && raw[0] == 0xFF && raw[1] == 0xFE {
		text = decode_utf16le(raw[2:], allocator)
	} else {
		text = string(raw)
		if strings.has_prefix(text, "\xEF\xBB\xBF") {
			text = text[3:]
		}
	}

	in_section := false
	norm, _ := strings.replace_all(text, "\r\n", "\n")
	lines, _ := strings.split(norm, "\n", allocator)
	for line0 in lines {
		line := strings.trim_space(line0)
		if line == "" || strings.has_prefix(line, ";") || strings.has_prefix(line, "#") {
			continue
		}
		if strings.has_prefix(line, "[") && strings.has_suffix(line, "]") {
			sec := strings.to_lower(strings.trim_space(line[1 : len(line)-1]))
			in_section = sec == "cronaz"
			continue
		}
		if !in_section {
			continue
		}
		idx := strings.index_byte(line, '=')
		if idx <= 0 {
			continue
		}
		key := strings.trim_space(line[:idx])
		val := strings.trim_space(line[idx+1:])
		out[key] = val
	}
	return out
}

// decode_utf16le converts UTF-16LE bytes (no BOM) to a UTF-8 string.
decode_utf16le :: proc(raw: []byte, allocator: mem.Allocator) -> string {
	n := len(raw) / 2
	u16s := make([]u16, n, allocator)
	defer delete(u16s, allocator)
	for i in 0..<n {
		u16s[i] = u16(raw[i*2]) | u16(raw[i*2+1]) << 8
	}
	runes := make([]rune, 2*n+1, allocator)
	defer delete(runes, allocator)
	count := utf16.decode(runes, u16s)
	s, serr := utf8.runes_to_string(runes[:count], allocator)
	if serr != nil {
		return ""
	}
	// runes_to_string allocates with `allocator`; the caller's map keeps
	// values alive only while `allocator` lives — ini_read passes the
	// same allocator, acceptable for our short-lived usage.
	return s
}

// ---------- runtime extraction ----------

// extract_runtime decodes only the chunks containing __runtime__/ files
// and writes them under ipc_dir (prefix stripped).
extract_runtime :: proc(p: ^Payload, ipc_dir: string, allocator: mem.Allocator) -> bool {
	n_files := p.h.file_count
	n_chunks := p.h.chunk_count
	ok := true
	for ci in 0..<n_chunks {
		has_rt := false
		for fi in 0..<n_files {
			fe := p.files[fi]
			if fe.chunk == u32(ci) && strings.has_prefix(fe.path, RUNTIME_PREFIX) {
				has_rt = true
				break
			}
		}
		if !has_rt {
			continue
		}
		raw, rerr := decode_chunk(p, int(ci), allocator)
		if rerr != .None {
			fmt.eprintfln("crnz-stub: decode runtime chunk %d: %v", ci, rerr)
			ok = false
			continue
		}
		for fi in 0..<n_files {
			fe := p.files[fi]
			if fe.chunk != u32(ci) || !strings.has_prefix(fe.path, RUNTIME_PREFIX) {
				continue
			}
			rel := fe.path[len(RUNTIME_PREFIX):]
			outpath := safe_join(ipc_dir, rel)
			if slash := strings.last_index(outpath, "/"); slash >= 0 {
				dir, _ := strings.replace_all(outpath[:slash], `/`, `\`)
				_ = os.make_directory_all(dir)
			}
			outpath, _ = strings.replace_all(outpath, `/`, `\`)
			start := int(fe.chunk_off)
			end := start + int(fe.size)
			if end > len(raw) {
				ok = false
				continue
			}
			if err := os.write_entire_file_from_bytes(outpath, raw[start:end]); err != nil {
				fmt.eprintfln("crnz-stub: write %s: %v", outpath, err)
				ok = false
			}
		}
		delete(raw, allocator)
	}
	return ok
}

// ---------- requirements ----------

// parse_min_windows parses "10" / "10.0" / "10.0.19041" into components.
parse_min_windows :: proc(s: string, allocator: mem.Allocator) -> (major, minor, build: int) {
	parts, _ := strings.split(s, ".", allocator)
	if len(parts) >= 1 {
		major = atoi(parts[0])
	}
	if len(parts) >= 2 {
		minor = atoi(parts[1])
	}
	if len(parts) >= 3 {
		build = atoi(parts[2])
	}
	_ = allocator
	return
}

atoi :: proc(s: string) -> int {
	n := 0
	for i := 0; i < len(s); i += 1 {
		c := s[i]
		if c < '0' || c > '9' {
			break
		}
		n = n*10 + int(c - '0')
	}
	return n
}

// reg_query_value returns the DWORD value of a registry value as int.
reg_query_dword :: proc(key_path, name: string, allocator: mem.Allocator) -> (int, bool) {
	out, ok := run_capture_out([]string{
		"reg", "query", key_path, "/v", name,
	}, allocator)
	if !ok {
		return 0, false
	}
	// output line: "    Name    REG_DWORD    0xa"
	fields, _ := strings.fields(out, allocator)
	for fi in 0..<len(fields) {
		f := fields[fi]
		if strings.equal_fold(f, name) && fi+2 < len(fields) {
			v := fields[fi+2]
			if strings.has_prefix(v, "0x") {
				return parse_hex(v[2:]), true
			}
			return atoi(v), true
		}
	}
	return 0, false
}

parse_hex :: proc(s: string) -> int {
	n := 0
	for i := 0; i < len(s); i += 1 {
		c := s[i]
		d: int
		switch {
		case c >= '0' && c <= '9':
			d = int(c - '0')
		case c >= 'a' && c <= 'f':
			d = int(c-'a') + 10
		case c >= 'A' && c <= 'F':
			d = int(c-'A') + 10
		case:
			return n
		}
		n = n*16 + d
	}
	return n
}

// check_windows returns (actual "maj.min.build", ok) vs min_windows.
check_windows :: proc(min_windows: string, allocator: mem.Allocator) -> (actual: string, ok: bool) {
	key := `HKLM\SOFTWARE\Microsoft\Windows NT\CurrentVersion`
	maj, mok1 := reg_query_dword(key, "CurrentMajorVersionNumber", allocator)
	min, mok2 := reg_query_dword(key, "CurrentMinorVersionNumber", allocator)
	bld, mok3 := reg_query_dword(key, "CurrentBuildNumber", allocator)
	if !(mok1 && mok2 && mok3) {
		return "unknown", false
	}
	actual = fmt.aprintf("%d.%d.%d", maj, min, bld)
	rmaj, rmin, rbld := parse_min_windows(min_windows, allocator)
	if maj > rmaj {
		return actual, true
	}
	if maj == rmaj {
		if min > rmin {
			return actual, true
		}
		if min == rmin && bld >= rbld {
			return actual, true
		}
	}
	return actual, false
}

check_arch :: proc(required: []string, allocator: mem.Allocator) -> (actual: string, ok: bool) {
	arch := os.get_env("PROCESSOR_ARCHITEW6432", allocator)
	if arch == "" {
		arch = os.get_env("PROCESSOR_ARCHITECTURE", allocator)
	}
	mapped := arch
	switch arch {
	case "AMD64":
		mapped = "x64"
	case "x86":
		mapped = "x86"
	case "ARM64":
		mapped = "arm64"
	case "ARM":
		mapped = "arm"
	}
	for r in required {
		if strings.equal_fold(mapped, r) {
			return mapped, true
		}
	}
	return mapped, false
}

// check_ram_disk runs one PowerShell call returning "ramMb diskMb".
check_ram_disk :: proc(install_dir: string, allocator: mem.Allocator) -> (ram_mb, disk_mb: int, ok: bool) {
	dir_ps, _ := strings.replace_all(install_dir, `'`, `''`)
	ps := fmt.aprintf(
		`$r=[math]::Floor((Get-CimInstance Win32_ComputerSystem).TotalPhysicalMemory/1MB);` +
			`$d=[math]::Floor((New-Object System.IO.DriveInfo([System.IO.Path]::GetPathRoot('%s'))).AvailableFreeSpace/1MB);` +
			`"$r $d"`,
		dir_ps,
	)
	out, ok2 := run_capture_out([]string{
		"powershell", "-NoProfile", "-NonInteractive", "-Command", ps,
	}, allocator)
	if !ok2 {
		return 0, 0, false
	}
	fields, _ := strings.fields(out, allocator)
	if len(fields) >= 2 {
		return atoi(fields[0]), atoi(fields[1]), true
	}
	return 0, 0, false
}

// has_requirements reports whether install.json carried a requirements
// section (any configured check or a mode).
has_requirements :: proc(cfg: ^Install_Cfg) -> bool {
	rc := cfg.requirements
	return rc.mode != "" || rc.min_windows != "" || len(rc.arch) > 0 ||
		rc.min_ram_mb > 0 || rc.min_disk_mb > 0
}

// requirements_run writes requirements.ini and returns failed==1.
requirements_run :: proc(cfg: ^Install_Cfg, install_dir: string, req_path: string, allocator: mem.Allocator) -> bool {
	if !has_requirements(cfg) {
		return false
	}
	rc := cfg.requirements
	pairs: [dynamic]Ini_Pair
	pairs.allocator = allocator
	append(&pairs, Ini_Pair{"mode", rc.mode})
	failed := false
	missing := ""

	if rc.min_windows != "" {
		actual, ok := check_windows(rc.min_windows, allocator)
		append(&pairs, Ini_Pair{"windows.required", rc.min_windows})
		append(&pairs, Ini_Pair{"windows.actual", actual})
		append(&pairs, Ini_Pair{"windows.ok", ok_str(ok)})
		if !ok {
			failed = true
			missing = fmt.aprintf("%s\r\n- Windows %s or newer (found: %s)", missing, rc.min_windows, actual)
		}
	}
	if len(rc.arch) > 0 {
		disp := ""
		for ai in 0..<len(rc.arch) {
			a := rc.arch[ai]
			if ai > 0 {
				disp = fmt.aprintf("%s, ", disp)
			}
			disp = fmt.aprintf("%s%s", disp, a)
		}
		actual, ok := check_arch(rc.arch, allocator)
		append(&pairs, Ini_Pair{"arch.required", disp})
		append(&pairs, Ini_Pair{"arch.actual", actual})
		append(&pairs, Ini_Pair{"arch.ok", ok_str(ok)})
		if !ok {
			failed = true
			missing = fmt.aprintf("%s\r\n- Architecture: %s (found: %s)", missing, disp, actual)
		}
	}
	if rc.min_ram_mb > 0 || rc.min_disk_mb > 0 {
		ram_mb, disk_mb, ok := check_ram_disk(install_dir, allocator)
		if rc.min_ram_mb > 0 {
			rok := ok && ram_mb >= rc.min_ram_mb
			append(&pairs, Ini_Pair{"ram.required", fmt.aprintf("%d", rc.min_ram_mb)})
			append(&pairs, Ini_Pair{"ram.actual", fmt.aprintf("%d", ram_mb)})
			append(&pairs, Ini_Pair{"ram.ok", ok_str(rok)})
			if !rok {
				failed = true
				missing = fmt.aprintf("%s\r\n- RAM: %d MB (found: %d MB)", missing, rc.min_ram_mb, ram_mb)
			}
		}
		if rc.min_disk_mb > 0 {
			dok := ok && disk_mb >= rc.min_disk_mb
			append(&pairs, Ini_Pair{"disk.required", fmt.aprintf("%d", rc.min_disk_mb)})
			append(&pairs, Ini_Pair{"disk.actual", fmt.aprintf("%d", disk_mb)})
			append(&pairs, Ini_Pair{"disk.ok", ok_str(dok)})
			if !dok {
				failed = true
				missing = fmt.aprintf("%s\r\n- Free disk space: %d MB (found: %d MB)", missing, rc.min_disk_mb, disk_mb)
			}
		}
	}
	append(&pairs, Ini_Pair{"failed", ok_str(failed)})
	ini_write(req_path, pairs[:], allocator)
	_ = missing
	return failed
}

ok_str :: proc(ok: bool) -> string {
	if ok {
		return "1"
	}
	return "0"
}

// ---------- wizard orchestration ----------

// wizard_run is the full-UI install path. Returns process exit code.
wizard_run :: proc(p: ^Payload, data: []byte, cfg: ^Install_Cfg, override_dir: string, allocator: mem.Allocator) -> int {
	// resolved default install dir (tokens + %VARS%)
	default_dir := resolve_install_dir(cfg, allocator)
	default_dir = expand_env_vars(default_dir, allocator)

	// fresh IPC dir
	ipc_dir, err := os.temp_directory(allocator)
	if err != nil {
		die("no temp dir")
	}
	ipc_dir = fmt.aprintf("%s\\cronaz-ipc-%d", ipc_dir, os.get_pid())
	_ = os.remove_all(ipc_dir)
	if err := os.make_directory_all(ipc_dir); err != nil {
		die(fmt.aprintf("cannot create ipc dir: %v", err))
	}
	defer os.remove_all(ipc_dir)

	// extract UI runtime (__runtime__/ → ipc_dir)
	if !extract_runtime(p, ipc_dir, allocator) {
		fmt.eprintfln("crnz-stub: runtime extraction failed — falling back to silent install")
		return silent_fallback(p, data, cfg, override_dir, allocator)
	}
	ui_exe := fmt.aprintf(`%s\cronaz-ui.exe`, ipc_dir)
	ui_dir := fmt.aprintf(`%s\cronaz-ui`, ipc_dir)
	if _, err := os.stat(ui_exe, allocator); err != nil {
		fmt.eprintfln("crnz-stub: cronaz-ui.exe missing in payload — silent install")
		return silent_fallback(p, data, cfg, override_dir, allocator)
	}

	// requirements.ini BEFORE launching UI (it reads it at startup)
	req_failed := false
	if has_requirements(cfg) {
		req_failed = requirements_run(cfg, default_dir, fmt.aprintf(`%s\requirements.ini`, ipc_dir), allocator)
	}

	// state.ini + clean cmd/heartbeat
	ini_write(fmt.aprintf(`%s\state.ini`, ipc_dir), []Ini_Pair{
		{"defaultDir", default_dir},
	}, allocator)
	_ = os.remove(fmt.aprintf(`%s\cmd.ini`, ipc_dir))
	_ = os.remove(fmt.aprintf(`%s\heartbeat.ini`, ipc_dir))

	// launch UI host (detached — backend drives via ini files)
	run_detached([]string{
		ui_exe, "-ui", ui_dir, "-ipc", ipc_dir, "-dir", default_dir,
	})

	prog := progress_new(fmt.aprintf(`%s\progress.ini`, ipc_dir), allocator)
	progress_write(prog, "prepare", fmt.aprintf("Launching installer UI for %s...", cfg.app_name), 0)

	// IPC loop — port of the NSIS .onInit loop.
	stale := 0
	last_beat := ""
	installed := false
	install_failed := false
	chosen_dir := override_dir
	opt_desktop := cfg.desktop_shortcut
	opt_startmenu := cfg.start_menu_shortcut
	cmd_path := fmt.aprintf(`%s\cmd.ini`, ipc_dir)
	hb_path := fmt.aprintf(`%s\heartbeat.ini`, ipc_dir)

	for {
		time.sleep(80 * time.Millisecond)

		// watchdog
		beat := ""
		if hb := ini_read(hb_path, allocator); len(hb) > 0 {
			beat = hb["beat"]
		}
		if beat == "" {
			stale += 1
			if stale > 1000 {
				if installed {
					return 0
				}
				return silent_fallback(p, data, cfg, chosen_dir, allocator)
			}
		} else if beat == last_beat {
			stale += 1
			if stale > 150 {
				if installed {
					return 0
				}
				return silent_fallback(p, data, cfg, chosen_dir, allocator)
			}
		} else {
			stale = 0
			last_beat = beat
		}

		// command?
		cmd := ini_read(cmd_path, allocator)
		if len(cmd) == 0 {
			continue
		}
		action := cmd["action"]
		_ = os.remove(cmd_path)

		switch action {
		case "fallback":
			// WebView2 missing → NSIS would drop to nsDialogs; we run
			// the silent install instead.
			if req_failed && has_requirements(cfg) && cfg.requirements.mode == "block" {
				fmt.eprintfln("crnz-stub: requirements not met (block mode)")
				return 1602
			}
			return silent_fallback(p, data, cfg, chosen_dir, allocator)

		case "install":
			if v := cmd["installPath"]; v != "" {
				exp := expand_env_vars(v, allocator)
				if exp != "" {
					chosen_dir = exp
				}
			}
			if v := cmd["desktopShortcut"]; v != "" {
				opt_desktop = v == "1" || strings.equal_fold(v, "true")
			}
			if v := cmd["startMenuShortcut"]; v != "" {
				opt_startmenu = v == "1" || strings.equal_fold(v, "true")
			}
			// kill running app instance first (NSIS KillRunningApp)
			kill_running_app(cfg, allocator)
			if app_is_running(cfg, allocator) {
				progress_write(prog, "error", "Installation cancelled: the application is still running.", 0)
				time.sleep(300 * time.Millisecond)
				continue
			}
			// apply user's shortcut choices for this run
			saved_d := cfg.desktop_shortcut
			saved_s := cfg.start_menu_shortcut
			cfg.desktop_shortcut = opt_desktop
			cfg.start_menu_shortcut = opt_startmenu
			target := chosen_dir
			if target == "" {
				target = default_dir
			}
			ok := do_install(p, data, cfg, target, prog, allocator)
			cfg.desktop_shortcut = saved_d
			cfg.start_menu_shortcut = saved_s
			if ok {
				installed = true
			} else {
				install_failed = true
			}

		case "cancel":
			if installed {
				return 0
			}
			if install_failed {
				return 2
			}
			return 1602

		case "close":
			if install_failed {
				return 2
			}
			return 0

		case:
			// unknown action — ignore
		}
	}
}

// silent_fallback runs a plain silent install (used when the WebView2 UI
// is unavailable or dies). Honors requirements block mode.
silent_fallback :: proc(p: ^Payload, data: []byte, cfg: ^Install_Cfg, override_dir: string, allocator: mem.Allocator) -> int {
	if has_requirements(cfg) {
		dir := override_dir
		if dir == "" {
			dir = resolve_install_dir(cfg, allocator)
		}
		dir = expand_env_vars(dir, allocator)
		tmp, terr := os.temp_directory(allocator)
		if terr == nil {
			req_path := fmt.aprintf(`%s\cronaz-req-%d.ini`, tmp, os.get_pid())
			if requirements_run(cfg, dir, req_path, allocator) && cfg.requirements.mode == "block" {
				fmt.eprintfln("crnz-stub: requirements not met (block mode)")
				return 1602
			}
			_ = os.remove(req_path)
		}
	}
	ok := install_silent(p, data, cfg, override_dir, allocator)
	if !ok {
		return 2
	}
	return 0
}
