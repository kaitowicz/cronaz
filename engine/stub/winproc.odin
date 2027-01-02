package main

// Hidden child-process execution for the CRNZ1 stub.
//
// The stub is linked with -subsystem:windows, so it has no console of its
// own. Console helpers (powershell, reg, taskkill) would still flash a
// console window unless they are created with CREATE_NO_WINDOW. All child
// processes therefore go through exec_hidden, which uses CreateProcessW
// directly with STARTF_USESHOWWINDOW/SW_HIDE + CREATE_NO_WINDOW and pipes
// for stdout/stderr capture.

import "core:mem"
import "core:strings"
import "core:unicode/utf8"
import syswin "core:sys/windows"

// CommandLineToArgvW-compatible quoting for building a CreateProcessW
// command line from a list of arguments.
cmd_quote :: proc(arg: string, allocator: mem.Allocator) -> string {
	if arg == "" {
		return `""`
	}
	needs_quote := false
	for i in 0..<len(arg) {
		c := arg[i]
		if c == ' ' || c == '\t' || c == '"' {
			needs_quote = true
			break
		}
	}
	if !needs_quote {
		return arg
	}
	sb := strings.builder_make(allocator)
	strings.write_byte(&sb, '"')
	backslashes := 0
	for i in 0..<len(arg) {
		c := arg[i]
		if c == '\\' {
			backslashes += 1
			continue
		}
		if c == '"' {
			for _ in 0..<(backslashes*2 + 1) {
				strings.write_byte(&sb, '\\')
			}
			backslashes = 0
			strings.write_byte(&sb, '"')
			continue
		}
		for _ in 0..<backslashes {
			strings.write_byte(&sb, '\\')
		}
		backslashes = 0
		strings.write_byte(&sb, c)
	}
	for _ in 0..<(backslashes * 2) {
		strings.write_byte(&sb, '\\')
	}
	strings.write_byte(&sb, '"')
	return strings.to_string(sb)
}

build_cmdline :: proc(args: []string, allocator: mem.Allocator) -> syswin.wstring {
	sb := strings.builder_make(allocator)
	for i in 0..<len(args) {
		if i > 0 {
			strings.write_byte(&sb, ' ')
		}
		strings.write_string(&sb, cmd_quote(args[i], allocator))
	}
	return syswin.utf8_to_wstring(strings.to_string(sb), allocator)
}

pipe_create :: proc() -> (read_end, write_end: syswin.HANDLE, ok: bool) {
	sa := syswin.SECURITY_ATTRIBUTES{
		nLength = size_of(syswin.SECURITY_ATTRIBUTES),
		lpSecurityDescriptor = nil,
		bInheritHandle = syswin.BOOL(true),
	}
	r: syswin.HANDLE
	w: syswin.HANDLE
	if syswin.CreatePipe(&r, &w, &sa, 0) == syswin.FALSE {
		return syswin.INVALID_HANDLE, syswin.INVALID_HANDLE, false
	}
	// The read end must not be inherited by the child.
	flags: syswin.DWORD
	if syswin.GetHandleInformation(r, &flags) == syswin.FALSE {
		syswin.CloseHandle(r)
		syswin.CloseHandle(w)
		return syswin.INVALID_HANDLE, syswin.INVALID_HANDLE, false
	}
	syswin.SetHandleInformation(r, syswin.HANDLE_FLAG_INHERIT, 0)
	return r, w, true
}

read_pipe_all :: proc(h: syswin.HANDLE, allocator: mem.Allocator) -> string {
	sb := strings.builder_make(allocator)
	buf: [4096]u8
	for {
		n: syswin.DWORD
		if syswin.ReadFile(h, &buf[0], 4096, &n, nil) == syswin.FALSE || n == 0 {
			break
		}
		strings.write_bytes(&sb, buf[:n])
	}
	return strings.to_string(sb)
}

// exec_hidden runs args hidden (no console window). When capture is true,
// the child's stdout and stderr are collected into pipes and the process is
// waited on. When false, the process is started and handles closed
// immediately (fire-and-forget).
exec_hidden :: proc(args: []string, allocator: mem.Allocator, capture: bool) -> (stdout, stderr: string, exit_code: int, ok: bool) {
	if len(args) == 0 {
		return "", "", -1, false
	}
	cmd_w := build_cmdline(args, allocator)
	defer delete_cstring16(cmd_w, allocator)

	out_r: syswin.HANDLE
	out_w: syswin.HANDLE
	err_r: syswin.HANDLE
	err_w: syswin.HANDLE
	out_r = syswin.INVALID_HANDLE
	out_w = syswin.INVALID_HANDLE
	err_r = syswin.INVALID_HANDLE
	err_w = syswin.INVALID_HANDLE
	nul_h := syswin.INVALID_HANDLE
	have_pipes := false

	if capture {
		ok_pipe: bool
		out_r, out_w, ok_pipe = pipe_create()
		if !ok_pipe {
			return "", "", -1, false
		}
		err_r, err_w, ok_pipe = pipe_create()
		if !ok_pipe {
			syswin.CloseHandle(out_r)
			syswin.CloseHandle(out_w)
			return "", "", -1, false
		}
		have_pipes = true
		// stdin from NUL so children never block reading input.
		nul_w := syswin.utf8_to_wstring(`\\.\NUL`, allocator)
		nul_h = syswin.CreateFileW(
			nul_w,
			syswin.GENERIC_READ,
			syswin.FILE_SHARE_READ | syswin.FILE_SHARE_WRITE,
			nil,
			syswin.OPEN_EXISTING,
			0,
			syswin.INVALID_HANDLE,
		)
	}

	si := syswin.STARTUPINFOW{
		cb = size_of(syswin.STARTUPINFOW),
		dwFlags = syswin.STARTF_USESHOWWINDOW,
		// SW_SHOWDEFAULT: console children get no window anyway thanks to
		// CREATE_NO_WINDOW, but GUI children (cronaz-ui.exe) must NOT get
		// SW_HIDE — it would hide their main window.
		wShowWindow = syswin.WORD(u16(syswin.SW_SHOWDEFAULT)),
	}
	use_std := have_pipes && nul_h != syswin.INVALID_HANDLE
	if use_std {
		si.dwFlags = syswin.STARTF_USESHOWWINDOW | syswin.STARTF_USESTDHANDLES
		si.hStdInput = nul_h
		si.hStdOutput = out_w
		si.hStdError = err_w
	}

	pi: syswin.PROCESS_INFORMATION
	created := syswin.CreateProcessW(
		nil,
		cmd_w,
		nil,
		nil,
		syswin.BOOL(use_std),
		syswin.CREATE_NO_WINDOW,
		nil,
		nil,
		&si,
		&pi,
	)

	if created == syswin.FALSE {
		if have_pipes {
			syswin.CloseHandle(out_r)
			syswin.CloseHandle(out_w)
			syswin.CloseHandle(err_r)
			syswin.CloseHandle(err_w)
		}
		if nul_h != syswin.INVALID_HANDLE {
			syswin.CloseHandle(nul_h)
		}
		return "", "", -1, false
	}

	syswin.CloseHandle(pi.hThread)

	if !capture {
		syswin.CloseHandle(pi.hProcess)
		return "", "", 0, true
	}

	// Parent must close its copies of the write ends so ReadFile sees EOF.
	syswin.CloseHandle(out_w)
	syswin.CloseHandle(err_w)
	if nul_h != syswin.INVALID_HANDLE {
		syswin.CloseHandle(nul_h)
	}

	stdout = read_pipe_all(out_r, allocator)
	stderr = read_pipe_all(err_r, allocator)
	syswin.CloseHandle(out_r)
	syswin.CloseHandle(err_r)

	syswin.WaitForSingleObject(pi.hProcess, syswin.INFINITE)
	code: syswin.DWORD
	syswin.GetExitCodeProcess(pi.hProcess, &code)
	syswin.CloseHandle(pi.hProcess)

	return stdout, stderr, int(code), true
}

// wstr_eq_fold compares a NUL-terminated UTF-16 buffer with a UTF-8
// string, case-insensitively.
w_lower :: proc(c: u16) -> u8 {
	if 'A' <= u8(c) && u8(c) <= 'Z' && c < 0x80 {
		return u8(c) + ('a' - 'A')
	}
	return u8(c)
}

// wstr_eq_fold compares a NUL-terminated UTF-16 buffer with a UTF-8
// string, ASCII case-insensitively.
wstr_eq_fold :: proc(w: []u16, s: string) -> bool {
	if len(s) == 0 {
		return false
	}
	i := 0
	for i < len(w) && w[i] != 0 {
		if i >= len(s) {
			return false
		}
		c := s[i]
		if 'A' <= c && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != w_lower(w[i]) || w[i] > 0x7F {
			return false
		}
		i += 1
	}
	return i == len(s)
}

// image_running reports whether a process with the given exe image name
// (e.g. "app.exe") is currently running. Uses Toolhelp32 — no child
// process spawn, unlike the PowerShell Get-Process fallback.
image_running :: proc(image_name: string, allocator: mem.Allocator) -> bool {
	if image_name == "" {
		return false
	}
	snap := syswin.CreateToolhelp32Snapshot(syswin.TH32CS_SNAPPROCESS, 0)
	if snap == syswin.INVALID_HANDLE {
		return false
	}
	defer syswin.CloseHandle(snap)

	pe := syswin.PROCESSENTRY32W{
		dwSize = u32(size_of(syswin.PROCESSENTRY32W)),
	}
	if syswin.Process32FirstW(snap, &pe) == syswin.FALSE {
		return false
	}
	for {
		if wstr_eq_fold(pe.szExeFile[:], image_name) {
			return true
		}
		pe.dwSize = u32(size_of(syswin.PROCESSENTRY32W))
		if syswin.Process32NextW(snap, &pe) == syswin.FALSE {
			break
		}
	}
	return false
}

// normalize_child_output converts UTF-16LE child output (typical for
// PowerShell writing to a pipe) into UTF-8. Plain 8-bit output passes
// through unchanged.
normalize_child_output :: proc(s_in: string, allocator: mem.Allocator) -> string {
	s := s_in
	if len(s) >= 2 && u8(s[0]) == 0xFF && u8(s[1]) == 0xFE {
		s = s[2:]
	}
	if len(s) < 4 || u8(s[1]) != 0 || u8(s[3]) != 0 {
		return s
	}
	n := len(s) / 2
	u16s := make([]u16, n, allocator)
	for i in 0..<n {
		u16s[i] = u16(u8(s[i*2])) | (u16(u8(s[i*2+1])) << 8)
	}
	sb := strings.builder_make(allocator)
	for i := 0; i < len(u16s); {
		u := u16s[i]
		r: rune
		if u >= 0xD800 && u <= 0xDBFF && i+1 < len(u16s) {
			u2 := u16s[i+1]
			if u2 >= 0xDC00 && u2 <= 0xDFFF {
				r = 0x10000 + (rune(u-0xD800) << 10) + rune(u2-0xDC00)
				i += 2
			} else {
				r = 0xFFFD
				i += 1
			}
		} else if u >= 0xDC00 && u <= 0xDFFF {
			r = 0xFFFD
			i += 1
		} else {
			r = rune(u)
			i += 1
		}
		ebuf, nenc := utf8.encode_rune(r)
		strings.write_bytes(&sb, ebuf[:nenc])
	}
	return strings.to_string(sb)
}
