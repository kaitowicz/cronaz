// crnz-stub: installer backend for CRNZ1 payloads.
//
// The stub binary has the .crnz payload appended as a PE overlay.
// Modes:
//   setup.exe                 wizard install (WebView2 UI via cronaz-ui.exe)
//   setup.exe /S              silent install
//   setup.exe --dir <path>    override install dir
//   Uninstall.exe             remove install dir + ARP entry
package main

import "core:encoding/json"
import "core:fmt"
import "core:mem"
import "core:os"
import "core:strings"
import "core:sync"
import "core:thread"
import "core:time"

import "engine:crnz1"

CONFIG_NAME :: "install.json"
RUNTIME_PREFIX :: "__runtime__/"

die :: proc(msg: string) -> ! {
	fmt.eprintfln("crnz-stub: %s", msg)
	os.exit(1)
}

// ---------- install config (install.json inside the payload) ----------

Requirements_Cfg :: struct {
	mode       : string   `json:"mode"`,
	min_windows: string   `json:"minWindows"`,
	arch       : []string `json:"arch"`,
	min_ram_mb : int      `json:"minRamMb"`,
	min_disk_mb: int      `json:"minDiskMb"`,
}

Install_Cfg :: struct {
	app_id              : string            `json:"app_id"`,
	app_name            : string            `json:"app_name"`,
	version             : string            `json:"version"`,
	description         : string            `json:"description"`,
	publisher           : string            `json:"publisher"`,
	install_dir         : string            `json:"install_dir"`, // raw ${} template
	mode                : string            `json:"mode"`,        // per-user | per-machine
	executable          : string            `json:"executable"`,
	run_after_install   : bool              `json:"run_after_install"`,
	desktop_shortcut    : bool              `json:"desktop_shortcut"`,
	start_menu_shortcut : bool              `json:"start_menu_shortcut"`,
	icon_file           : string            `json:"icon_file"`,
	ui_mode             : string            `json:"ui_mode"`, // full | quick (empty = full)
	exe_image_name      : string            `json:"exe_image_name"`,
	exe_detect_ps       : string            `json:"exe_detect_ps"`, // base64 -EncodedCommand
	exe_kill_ps         : string            `json:"exe_kill_ps"`,   // base64 -EncodedCommand
	requirements        : Requirements_Cfg `json:"requirements"`,
}

// ---------- payload location ----------

Payload :: struct {
	data   : []byte, // whole file image (borrowed)
	off    : int,    // payload start offset inside data
	h      : crnz1.Header,
	chunks : []crnz1.Chunk_Entry,
	files  : []crnz1.File_Entry,
}

// try_parse validates that data looks like a complete CRNZ1 payload
// occupying the whole slice (chunk blobs must end exactly at the end).
try_parse :: proc(data: []byte, allocator: mem.Allocator) -> (p: Payload, ok: bool) {
	h, herr := crnz1.parse_header(data)
	if herr != .None {
		return
	}
	chunks, cerr := crnz1.read_chunk_table(data, h, allocator)
	if cerr != .None {
		return
	}
	files, ferr := crnz1.read_file_table(data, h, allocator)
	if ferr != .None {
		return
	}
	end := u64(0)
	for ce in chunks {
		if ce.comp_size == 0 || ce.comp_off+ce.comp_size > u64(len(data)) || ce.raw_size == 0 {
			return
		}
		if ce.comp_off+ce.comp_size > end {
			end = ce.comp_off + ce.comp_size
		}
	}
	if end != u64(len(data)) {
		return
	}
	for fe in files {
		if fe.chunk >= h.chunk_count {
			return
		}
	}
	return Payload{data = data, h = h, chunks = chunks, files = files}, true
}

// find_payload scans the file image for the appended CRNZ1 payload.
// The payload is a suffix of the file; interior false positives are
// rejected by try_parse's bounds/end checks.
find_payload :: proc(data: []byte, allocator: mem.Allocator) -> (p: Payload, off: int) {
	s := string(data)
	pos := 0
	for pos+4 <= len(s) {
		idx := strings.index(s[pos:], "CRNZ")
		if idx < 0 {
			break
		}
		off := pos + idx
		cand, ok := try_parse(data[off:], allocator)
		if ok {
			cand.off = off
			return cand, off
		}
		pos = off + 4
	}
	die("no CRNZ1 payload found (is this a cronaz-built installer?)")
}

// ---------- chunk decoding ----------

decode_chunk :: proc(p: ^Payload, ci: int, allocator: mem.Allocator) -> ([]byte, crnz1.Error) {
	ce := p.chunks[ci]
	// comp_off is relative to the payload start; p.data is already the
	// payload suffix (file image sliced at p.off).
	blob := p.data[int(ce.comp_off) : int(ce.comp_off+ce.comp_size)]

	raw: []byte
	rerr: crnz1.Error
	switch ce.codec {
	case crnz1.CODEC_STORE:
		raw = make([]byte, int(ce.raw_size), allocator)
		copy(raw, blob)
	case crnz1.CODEC_LZMA:
		raw, rerr = crnz1.lzma_decompress(blob, int(ce.raw_size), allocator)
	case:
		return nil, .Bad_Layout
	}
	if rerr != .None {
		return nil, rerr
	}
	if crc := crnz1.crc32(raw); crc != ce.crc32 {
		delete(raw, allocator)
		return nil, .Crc_Mismatch
	}
	return raw, .None
}

// file_bytes returns the decompressed bytes of file entry fi.
file_bytes :: proc(p: ^Payload, fi: int, allocator: mem.Allocator) -> ([]byte, crnz1.Error) {
	fe := p.files[fi]
	raw, rerr := decode_chunk(p, int(fe.chunk), allocator)
	if rerr != .None {
		return nil, rerr
	}
	defer delete(raw, allocator)
	start := int(fe.chunk_off)
	end := start + int(fe.size)
	if end > len(raw) {
		return nil, .Bad_Layout
	}
	out := make([]byte, fe.size, allocator)
	copy(out, raw[start:end])
	return out, .None
}

safe_join :: proc(outdir, rel: string) -> string {
	r, _ := strings.replace_all(rel, `\`, "/")
	if strings.has_prefix(r, "/") || strings.contains(r, "..") {
		die(fmt.aprintf("unsafe path in payload: %s", r))
	}
	return fmt.aprintf("%s/%s", outdir, r)
}

// ---------- install dir resolution ----------

resolve_install_dir :: proc(cfg: ^Install_Cfg, allocator: mem.Allocator) -> string {
	tpl := cfg.install_dir
	if tpl == "" {
		die("install.json missing install_dir")
	}
	// ${LOCALAPPDATA} / ${PROGRAMFILES} / ${APPDATA} / ${appId} / ${appName}
	// — same token set as the NSIS backend, resolved on the target machine.
	local_appdata := os.get_env("LOCALAPPDATA", allocator)
	prog_files := os.get_env("ProgramW6432", allocator)
	if prog_files == "" {
		prog_files = os.get_env("ProgramFiles", allocator)
	}
	appdata := os.get_env("APPDATA", allocator)

	b: [dynamic]u8
	b.allocator = allocator
	for i := 0; i < len(tpl); {
		rest := tpl[i:]
		if strings.has_prefix(rest, "${LOCALAPPDATA}") {
			_, _ = append(&b, local_appdata)
			i += len("${LOCALAPPDATA}")
		} else if strings.has_prefix(rest, "${PROGRAMFILES}") {
			_, _ = append(&b, prog_files)
			i += len("${PROGRAMFILES}")
		} else if strings.has_prefix(rest, "${APPDATA}") {
			_, _ = append(&b, appdata)
			i += len("${APPDATA}")
		} else if strings.has_prefix(rest, "${appId}") {
			_, _ = append(&b, cfg.app_id)
			i += len("${appId}")
		} else if strings.has_prefix(rest, "${appName}") {
			_, _ = append(&b, cfg.app_name)
			i += len("${appName}")
		} else {
			_, _ = append(&b, tpl[i])
			i += 1
		}
	}
	out := string(b[:])
	out, _ = strings.replace_all(out, `/`, `\`)
	return out
}

// expand_env_vars expands %VAR% references (NSIS ExpandEnvStrings parity)
// using the current process environment.
expand_env_vars :: proc(s: string, allocator: mem.Allocator) -> string {
	b: [dynamic]u8
	b.allocator = allocator
	for i := 0; i < len(s); {
		if s[i] == '%' {
			end := strings.index_byte(s[i+1:], '%')
			if end > 0 {
				name := s[i+1 : i+1+end]
				val := os.get_env(name, allocator)
				if val != "" {
					_, _ = append(&b, val)
					i += end + 2
					continue
				}
			}
		}
		_, _ = append(&b, s[i])
		i += 1
	}
	return string(b[:])
}

// ---------- external commands ----------

run_capture :: proc(args: []string, allocator: mem.Allocator) -> bool {
	if len(args) == 0 {
		return false
	}
	_, stderr, code, ok := exec_hidden(args, allocator, true)
	if !ok {
		fmt.eprintfln("crnz-stub: cannot spawn %s", args[0])
		return false
	}
	if len(stderr) > 0 {
		fmt.eprintfln("crnz-stub: %s stderr: %s", args[0], stderr)
	}
	if code != 0 {
		fmt.eprintfln("crnz-stub: %s exited with code %d", args[0], code)
	}
	return true
}

run_capture_out :: proc(args: []string, allocator: mem.Allocator) -> (string, bool) {
	if len(args) == 0 {
		return "", false
	}
	out, _, _, ok := exec_hidden(args, allocator, true)
	if !ok {
		return "", false
	}
	out = normalize_child_output(out, allocator)
	return strings.trim_space(out), true
}

run_detached :: proc(args: []string) {
	if len(args) == 0 {
		return
	}
	if !run_detached_bool(args) {
		fmt.eprintfln("crnz-stub: cannot start %s", args[0])
	}
}

run_detached_bool :: proc(args: []string) -> bool {
	if len(args) == 0 {
		return false
	}
	_, _, _, ok := exec_hidden(args, context.temp_allocator, false)
	return ok
}

reg_add :: proc(key_path, name, value: string, allocator: mem.Allocator) -> bool {
	return reg_set_str(key_path, name, value, allocator)
}

reg_add_dword :: proc(key_path, name: string, value: int, allocator: mem.Allocator) -> bool {
	return reg_set_dword(key_path, name, value, allocator)
}

arp_root :: proc(cfg: ^Install_Cfg) -> string {
	if cfg.mode == "per-machine" {
		return `HKLM\Software\Microsoft\Windows\CurrentVersion\Uninstall`
	}
	return `HKCU\Software\Microsoft\Windows\CurrentVersion\Uninstall`
}

make_shortcut :: proc(lnk_path, target, work_dir, icon: string, allocator: mem.Allocator) {
	// NAME_STRING = file name without extension
	name := lnk_path
	if slash := strings.last_index(name, `\`); slash >= 0 {
		name = name[slash+1:]
	}
	if dot := strings.last_index(name, `.`); dot > 0 {
		name = name[:dot]
	}
	if !lnk_write(lnk_path, name, target, work_dir, icon, 0, allocator) {
		fmt.eprintfln("crnz-stub: cannot write shortcut %s", lnk_path)
	}
}

// ---------- kill running app (NSIS KillRunningApp parity) ----------
// Script payloads are matched by CommandLine via the pre-encoded PS
// commands; exe payloads by image name via taskkill.

app_is_running :: proc(cfg: ^Install_Cfg, allocator: mem.Allocator) -> bool {
	// exe payloads: native Toolhelp32 scan — no PowerShell spawn
	if strings.has_suffix(strings.to_lower(cfg.exe_image_name), ".exe") {
		return image_running(cfg.exe_image_name, allocator)
	}
	if cfg.exe_detect_ps == "" {
		return false
	}
	out, ok := run_capture_out([]string{
		"powershell", "-NoProfile", "-NonInteractive", "-EncodedCommand", cfg.exe_detect_ps,
	}, allocator)
	return ok && strings.trim_space(out) != ""
}

kill_running_app :: proc(cfg: ^Install_Cfg, allocator: mem.Allocator) {
	if !app_is_running(cfg, allocator) {
		return
	}
	if cfg.exe_kill_ps != "" {
		run_capture([]string{
			"powershell", "-NoProfile", "-NonInteractive", "-EncodedCommand", cfg.exe_kill_ps,
		}, allocator)
		time.sleep(400 * time.Millisecond)
		return
	}
	if cfg.exe_image_name == "" {
		return
	}
	run_capture([]string{"taskkill", "/IM", cfg.exe_image_name}, allocator)
	// graceful taskkill may need a moment; escalate if the process survives
	for i in 0..<10 {
		if !app_is_running(cfg, allocator) {
			return
		}
		time.sleep(500 * time.Millisecond)
		_ = i
	}
	run_capture([]string{"taskkill", "/F", "/IM", cfg.exe_image_name, "/T"}, allocator)
	time.sleep(400 * time.Millisecond)
}

// ---------- progress reporting ----------

Progress :: struct {
	ini_path : string, // "" = console mode
	allocator: mem.Allocator,
	last_key : string,
	mu       : sync.Mutex,
}

progress_new :: proc(ini_path: string, allocator: mem.Allocator) -> ^Progress {
	p := new(Progress, allocator)
	p.ini_path = ini_path
	p.allocator = allocator
	return p
}

progress_write :: proc(p: ^Progress, phase, msg: string, pct: int) {
	if p.ini_path == "" {
		if pct >= 0 {
			fmt.printfln("  [%3d%%] %s: %s", pct, phase, msg)
		} else {
			fmt.printfln("  %s: %s", phase, msg)
		}
		return
	}
	key := fmt.aprintf("%s|%d|%s", phase, pct, msg)
	if key == p.last_key {
		return
	}
	p.last_key = key
	sync.mutex_lock(&p.mu)
	defer sync.mutex_unlock(&p.mu)
	ini_write(p.ini_path, []Ini_Pair{
		{"phase", phase},
		{"percent", fmt.aprintf("%d", pct)},
		{"message", msg},
	}, p.allocator)
}

progress_chunk :: proc(p: ^Progress, ci, total: int) {
	pct := -1
	if total > 0 {
		pct = int(100 * ci / total)
	}
	progress_write(p, "extract", fmt.aprintf("Extracting chunk %d/%d", ci+1, total), pct)
}

progress_done :: proc(p: ^Progress, target, exe_rel: string) {
	if p.ini_path == "" {
		fmt.printfln("crnz-stub: done — %s", target)
		return
	}
	ini_write(p.ini_path, []Ini_Pair{
		{"phase", "done"},
		{"percent", "100"},
		{"message", "Installation finished!"},
		{"installPath", target},
		{"exePath", exe_rel},
	}, p.allocator)
}

progress_error :: proc(p: ^Progress, msg: string) {
	if p.ini_path == "" {
		fmt.eprintfln("crnz-stub: %s", msg)
		return
	}
	ini_write(p.ini_path, []Ini_Pair{
		{"phase", "error"},
		{"percent", "98"},
		{"message", msg},
	}, p.allocator)
}

// ---------- install ----------

// Extract_Job feeds decode work to worker threads: each worker pulls the
// next chunk index via an atomic cursor, decodes it and writes its files.
Extract_Job :: struct {
	p         : ^Payload,
	target    : string,
	chunks    : [dynamic]int,
	prog      : ^Progress,
	total     : int,
	next      : int,
	done      : int,
	failed    : int, // atomic flag
	err_chunk : int,
	err_text  : string,
}

extract_worker :: proc(t: ^thread.Thread) {
	job := cast(^Extract_Job)(t.data)
	allocator := context.temp_allocator
	n_files := job.p.h.file_count
	for {
		ci := int(sync.atomic_add(&job.next, 1))
		if ci >= len(job.chunks) || sync.atomic_load(&job.failed) != 0 {
			break
		}
		chunk_idx := job.chunks[ci]
		raw, rerr := decode_chunk(job.p, chunk_idx, allocator)
		write_err := ""
		if rerr == .None {
			for fi in 0..<n_files {
				fe := job.p.files[fi]
				if fe.chunk != u32(chunk_idx) || strings.has_prefix(fe.path, RUNTIME_PREFIX) {
					continue
				}
				start := int(fe.chunk_off)
				end := start + int(fe.size)
				if end > len(raw) {
					write_err = fmt.aprintf("file %s out of chunk bounds", fe.path)
					break
				}
				if crc := crnz1.crc32(raw[start:end]); crc != fe.crc32 {
					write_err = fmt.aprintf("file %s crc mismatch", fe.path)
					break
				}
				outpath := safe_join(job.target, fe.path)
				outpath, _ = strings.replace_all(outpath, `/`, `\`)
				if err := os.write_entire_file_from_bytes(outpath, raw[start:end]); err != nil {
					write_err = fmt.aprintf("write %s: %v", outpath, err)
					break
				}
			}
		} else {
			write_err = fmt.aprintf("decode chunk %d: %v", chunk_idx, rerr)
		}
		if len(raw) > 0 {
			delete(raw, allocator)
		}
		if write_err != "" {
			// first failure wins
			_, won := sync.atomic_compare_exchange_strong(&job.failed, 0, 1)
			if won {
				job.err_chunk = chunk_idx
				job.err_text = write_err
			}
		}
		d := int(sync.atomic_add(&job.done, 1))
		progress_chunk(job.prog, d-1, job.total)
	}
}

// do_install performs the full install: extract payload to target,
// write Uninstall.exe, shortcuts, ARP entry. prog may be nil-safe
// (console mode when ini_path == "").
do_install :: proc(p: ^Payload, data: []byte, cfg: ^Install_Cfg, target_in: string, prog: ^Progress, allocator: mem.Allocator) -> bool {
	target := target_in
	target, _ = strings.replace_all(target, `/`, `\`)
	target = strings.trim_right(target, `\\`)
	progress_write(prog, "prepare", fmt.aprintf("Installing %s %s", cfg.app_name, cfg.version), -1)

	if err := os.make_directory_all(target); err != nil {
		progress_error(prog, fmt.aprintf("cannot create %s: %v", target, err))
		return false
	}

	// extract every file except __runtime__/* (UI host files are not
	// part of the installed app). Chunks decode in parallel worker
	// threads — LZMA decode is the bottleneck, so N workers cut wall
	// time roughly by N.
	n_files := p.h.file_count
	n_chunks := p.h.chunk_count

	// work list: chunks containing at least one non-runtime file
	job := Extract_Job{
		p        = p,
		target   = target,
		prog     = prog,
		total    = int(n_chunks),
		err_chunk = -1,
	}
	for ci in 0..<n_chunks {
		has_app := false
		for fi in 0..<n_files {
			fe := p.files[fi]
			if fe.chunk == u32(ci) && !strings.has_prefix(fe.path, RUNTIME_PREFIX) {
				has_app = true
				break
			}
		}
		if has_app {
			_ = append(&job.chunks, int(ci)) or_else die("oom")
		}
	}

	// pre-create every target directory single-threaded so workers
	// never race on mkdir
	for fi in 0..<n_files {
		fe := p.files[fi]
		if strings.has_prefix(fe.path, RUNTIME_PREFIX) {
			continue
		}
		slash := strings.last_index(fe.path, "/")
		if slash < 0 {
			continue
		}
		dir := safe_join(target, fe.path[:slash])
		dir, _ = strings.replace_all(dir, `/`, `\`)
		if err := os.make_directory_all(dir); err != nil {
			progress_error(prog, fmt.aprintf("mkdir %s: %v", dir, err))
			return false
		}
	}

	if len(job.chunks) > 0 {
		nthreads := min(8, len(job.chunks))
		threads := make([]^thread.Thread, nthreads, allocator)
		for i in 0..<nthreads {
			t := thread.create(extract_worker, .Normal, "crnz-extract")
			t.data = &job
			thread.start(t)
			threads[i] = t
		}
		for t in threads {
			thread.join(t)
			thread.destroy(t)
		}
		delete(threads, allocator)
	}
	delete(job.chunks)
	if sync.atomic_load(&job.failed) != 0 {
		progress_error(prog, job.err_text)
		return false
	}
	progress_write(prog, "finalize", "Configuring shortcuts and uninstaller...", 99)

	// uninstaller = stub image without the overlay
	uninst_path := fmt.aprintf(`%s\Uninstall.exe`, target)
	if err := os.write_entire_file_from_bytes(uninst_path, data[:p.off]); err != nil {
		progress_error(prog, fmt.aprintf("write uninstaller: %v", err))
		return false
	}

	// shortcuts (best effort)
	icon := ""
	if cfg.icon_file != "" {
		icon = fmt.aprintf(`%s\%s`, target, cfg.icon_file)
	}
	exe_inst := ""
	if cfg.executable != "" {
		exe_inst = fmt.aprintf(`%s\%s`, target, cfg.executable)
		exe_inst, _ = strings.replace_all(exe_inst, `/`, `\`)
	}
	userprofile := os.get_env("USERPROFILE", allocator)
	if userprofile == "" {
		userprofile = `C:\Users\Public`
	}
	if cfg.desktop_shortcut && exe_inst != "" {
		desktop := fmt.aprintf(`%s\Desktop\%s.lnk`, userprofile, cfg.app_name)
		desktop, _ = strings.replace_all(desktop, `/`, `\`)
		make_shortcut(desktop, exe_inst, target, icon, allocator)
	}
	if cfg.start_menu_shortcut && exe_inst != "" {
		appdata2 := os.get_env("APPDATA", allocator)
		if appdata2 != "" {
			sm := fmt.aprintf(`%s\Microsoft\Windows\Start Menu\Programs\%s.lnk`, appdata2, cfg.app_name)
			sm, _ = strings.replace_all(sm, `/`, `\`)
			make_shortcut(sm, exe_inst, target, icon, allocator)
		}
	}

	// Add/Remove Programs entry
	key := fmt.aprintf(`%s\%s`, arp_root(cfg), cfg.app_id)
	reg_add(key, "DisplayName", cfg.app_name, allocator)
	reg_add(key, "DisplayVersion", cfg.version, allocator)
	if cfg.description != "" {
		reg_add(key, "Comments", cfg.description, allocator)
	}
	reg_add(key, "Publisher", cfg.publisher, allocator)
	reg_add(key, "InstallLocation", target, allocator)
	reg_add(key, "UninstallString", fmt.aprintf(`"%s"`, uninst_path), allocator)
	reg_add(key, "QuietUninstallString", fmt.aprintf(`"%s" /uninstall`, uninst_path), allocator)
	if icon != "" {
		reg_add(key, "DisplayIcon", fmt.aprintf(`%s,0`, icon), allocator)
	} else if exe_inst != "" {
		reg_add(key, "DisplayIcon", exe_inst, allocator)
	}
	reg_add_dword(key, "EstimatedSize", int(p.h.uncompressed_total/1024), allocator)
	reg_add_dword(key, "NoModify", 1, allocator)
	reg_add_dword(key, "NoRepair", 1, allocator)

	progress_done(prog, target, exe_inst)
	return true
}

// read_cfg locates install.json inside the payload and parses it.
read_cfg :: proc(p: ^Payload, allocator: mem.Allocator) -> (cfg: ^Install_Cfg) {
	cfg = new(Install_Cfg, allocator)
	cfg_idx := -1
	for i in 0..<p.h.file_count {
		if strings.equal_fold(p.files[i].path, CONFIG_NAME) {
			cfg_idx = int(i)
			break
		}
	}
	if cfg_idx < 0 {
		die("payload has no install.json — not a cronaz installer?")
	}
	raw, rerr := file_bytes(p, cfg_idx, allocator)
	if rerr != .None {
		die(fmt.aprintf("cannot read %s: %v", CONFIG_NAME, rerr))
	}
	defer delete(raw, allocator)
	if jerr := json.unmarshal(raw, cfg); jerr != nil {
		die(fmt.aprintf("bad %s: %v", CONFIG_NAME, jerr))
	}
	if cfg.app_id == "" || cfg.app_name == "" {
		die("install.json missing app_id/app_name")
	}
	return
}

// ---------- silent / quick install ----------

install_silent :: proc(p: ^Payload, data: []byte, cfg: ^Install_Cfg, override_dir: string, allocator: mem.Allocator) -> bool {
	target := override_dir
	if target == "" {
		target = resolve_install_dir(cfg, allocator)
	}
	target, _ = strings.replace_all(target, `/`, `\`)
	target = strings.trim_right(target, `\\`)
	prog := progress_new("", allocator)
	kill_running_app(cfg, allocator)
	return do_install(p, data, cfg, target, prog, allocator)
}

// ---------- uninstall ----------

uninstall :: proc(exe_dir: string, allocator: mem.Allocator) {
	cfg_path := fmt.aprintf(`%s\%s`, exe_dir, CONFIG_NAME)
	cfg_path, _ = strings.replace_all(cfg_path, `/`, `\`)
	raw, err := os.read_entire_file_from_path(cfg_path, allocator)
	if err != nil {
		die(fmt.aprintf("cannot read %s — nothing to uninstall?", cfg_path))
	}
	defer delete(raw, allocator)
	cfg := Install_Cfg{}
	if jerr := json.unmarshal(raw, &cfg); jerr != nil {
		die(fmt.aprintf("bad %s: %v", cfg_path, jerr))
	}
	if cfg.app_id == "" {
		die("install.json missing app_id")
	}
	key := fmt.aprintf(`%s\%s`, arp_root(&cfg), cfg.app_id)
	fmt.printfln("crnz-stub: removing %s (%s)", cfg.app_name, key)

	kill_running_app(&cfg, allocator)

	// remove shortcuts + ARP key (NSIS uninstall parity)
	userprofile := os.get_env("USERPROFILE", allocator)
	if userprofile == "" {
		userprofile = `C:\Users\Public`
	}
	desktop := fmt.aprintf(`%s\Desktop\%s.lnk`, userprofile, cfg.app_name)
	desktop, _ = strings.replace_all(desktop, `/`, `\`)
	_ = os.remove(desktop)
	appdata2 := os.get_env("APPDATA", allocator)
	if appdata2 != "" {
		sm := fmt.aprintf(`%s\Microsoft\Windows\Start Menu\Programs\%s.lnk`, appdata2, cfg.app_name)
		sm, _ = strings.replace_all(sm, `/`, `\`)
		_ = os.remove(sm)
	}
	reg_delete(key, allocator)

	// self-delete: copy own image to %TEMP% and respawn it with
	// --cleanup; the copy waits for this process to exit, removes the
	// install dir and then deletes itself. No child shell needed.
	self_path, _ := os.get_executable_path(allocator)
	dir, _ := strings.replace_all(exe_dir, `/`, `\`)
	dir = strings.trim_right(dir, `\\`)
	if dir != "" && dir != `\` {
		self_delete_schedule(self_path, dir, allocator)
	}
	fmt.printfln("crnz-stub: uninstall scheduled")
}

// self_delete_schedule copies the running exe to %TEMP% and launches the
// copy detached with "--cleanup <dir>"; the copy removes <dir> once this
// process is gone, then deletes itself.
self_delete_schedule :: proc(exe_path, dir: string, allocator: mem.Allocator) -> bool {
	tmp, err := os.temp_directory(allocator)
	if err != nil {
		return false
	}
	pid := os.get_pid()
	copy_path := fmt.aprintf("%s\\crnz-uninst-%d.exe", tmp, pid)
	copy_path, _ = strings.replace_all(copy_path, `/`, `\`)

	img, ierr := os.read_entire_file_from_path(exe_path, allocator)
	if ierr != nil {
		return false
	}
	defer delete(img, allocator)
	if werr := os.write_entire_file_from_bytes(copy_path, img); werr != nil {
		return false
	}
	return run_detached_bool([]string{copy_path, "--cleanup", dir})
}

// cleanup_self is the --cleanup entry point: remove the install dir
// (retrying while the parent stub is still exiting), then delete own
// image and exit.
cleanup_self :: proc(dir: string, allocator: mem.Allocator) -> int {
	self, err := os.get_executable_path(allocator)
	if err == nil {
		self, _ = strings.replace_all(self, `/`, `\`)
	}
	for attempt in 0..<20 {
		if os.remove_all(dir) == nil {
			break
		}
		time.sleep(250 * time.Millisecond)
		_ = attempt
	}
	if self != "" {
		_ = os.remove(self)
	}
	return 0
}

main :: proc() {
	allocator := context.allocator

	args := os.args[1:]
	override_dir := ""
	uninstall_mode := false
	silent := false
	cleanup_dir := ""
	for i := 0; i < len(args); i += 1 {
		switch args[i] {
		case "--cleanup":
			i += 1
			if i >= len(args) {
				die("--cleanup requires a path")
			}
			cleanup_dir = args[i]
		case "/uninstall", "--uninstall", "-uninstall":
			uninstall_mode = true
		case "/S", "/s", "--silent", "-s":
			silent = true
		case "--dir":
			i += 1
			if i >= len(args) {
				die("--dir requires a path")
			}
			override_dir = args[i]
		case "--quiet", "/q", "-q":
			// accepted for NSIS-parity
		case "--help", "/?", "-h":
			fmt.printfln("usage: setup.exe [--dir <path>] [/S] [/uninstall] [--help]")
			os.exit(0)
		case:
			die(fmt.aprintf("unknown argument: %s", args[i]))
		}
	}

	// temp self-delete helper — runs before any payload logic
	if cleanup_dir != "" {
		os.exit(cleanup_self(cleanup_dir, allocator))
	}

	exe_path, err := os.get_executable_path(allocator)
	if err != nil {
		die(fmt.aprintf("cannot locate own exe: %v", err))
	}
	exe_dir := ""
	{
		slash := strings.last_index(exe_path, `\`)
		if slash >= 0 {
			exe_dir = exe_path[:slash]
		}
	}

	// a copy named Uninstall.exe is the uninstaller — ARP invokes it
	// with no arguments, so detect by filename.
	if !uninstall_mode {
		base := exe_path
		if slash := strings.last_index(base, `\`); slash >= 0 {
			base = base[slash+1:]
		}
		if strings.equal_fold(base, "Uninstall.exe") {
			uninstall_mode = true
		}
	}

	if uninstall_mode {
		uninstall(exe_dir, allocator)
		return
	}

	data, rerr := os.read_entire_file_from_path(exe_path, allocator)
	if rerr != nil {
		die(fmt.aprintf("cannot read own image %s: %v", exe_path, rerr))
	}
	defer delete(data, allocator)

	p, _ := find_payload(data, allocator)
	cfg := read_cfg(&p, allocator)

	// mode selection: /S or ui_mode=quick → silent; otherwise wizard
	// (full UI via cronaz-ui.exe WebView2 host).
	ui_mode := cfg.ui_mode
	if ui_mode == "" {
		ui_mode = "full"
	}
	if silent || ui_mode == "quick" {
		ok := install_silent(&p, data, cfg, override_dir, allocator)
		if !ok {
			os.exit(2)
		}
		return
	}
	if ui_mode != "full" {
		die(fmt.aprintf("unknown ui_mode %q in install.json", ui_mode))
	}
	code := wizard_run(&p, data, cfg, override_dir, allocator)
	os.exit(code)
}
