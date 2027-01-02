package main

// Native Win32 helpers for the CRNZ1 stub: registry writes without
// spawning reg.exe, and .lnk shortcut files written directly (no
// PowerShell). Both eliminate child-process spawns during install
// finalize and uninstall.

import "core:mem"
import "core:strings"
import "core:unicode/utf16"
import syswin "core:sys/windows"

foreign import winreg_extra "system:Advapi32.lib"

@(default_calling_convention = "system")
foreign winreg_extra {
	RegDeleteTreeW :: proc(hKey: syswin.HKEY, lpSubKey: syswin.LPCWSTR) -> syswin.LSTATUS ---
	RegDeleteKeyW  :: proc(hKey: syswin.HKEY, lpSubKey: syswin.LPCWSTR) -> syswin.LSTATUS ---
}

// reg_root splits "HKCU\..." / "HKLM\..." paths into HKEY + subkey.
reg_root :: proc(path: string) -> (root: syswin.HKEY, subkey: string, ok: bool) {
	if strings.has_prefix(path, `HKLM\`) {
		return syswin.HKEY_LOCAL_MACHINE, path[5:], true
	}
	if strings.has_prefix(path, `HKCU\`) {
		return syswin.HKEY_CURRENT_USER, path[5:], true
	}
	return syswin.HKEY(syswin.INVALID_HANDLE), "", false
}

// reg_open creates/opens the key for writing.
reg_open :: proc(key_path: string, allocator: mem.Allocator) -> (syswin.HKEY, bool) {
	root, sub, ok := reg_root(key_path)
	if !ok {
		return syswin.HKEY(syswin.INVALID_HANDLE), false
	}
	ws := syswin.utf8_to_wstring(sub, allocator)
	defer delete_cstring16(ws, allocator)
	hk: syswin.HKEY
	st := syswin.RegCreateKeyExW(
		root, ws, 0, nil, 0,
		syswin.KEY_WRITE, nil, &hk, nil,
	)
	if st != 0 {
		return syswin.HKEY(syswin.INVALID_HANDLE), false
	}
	return hk, true
}

reg_set_str :: proc(key_path, name, value: string, allocator: mem.Allocator) -> bool {
	hk, ok := reg_open(key_path, allocator)
	if !ok {
		return false
	}
	defer syswin.RegCloseKey(hk)

	// UTF-16LE + NUL terminator (2*u16 per byte is a safe upper bound)
	buf := make([]u16, 2*len(value)+2, allocator)
	defer delete(buf, allocator)
	n := utf16.encode_string(buf, value)
	buf[n] = 0

	wn := syswin.utf8_to_wstring(name, allocator)
	defer delete_cstring16(wn, allocator)
	st := syswin.RegSetValueExW(
		hk, wn, 0, syswin.REG_SZ,
		cast(^syswin.BYTE)(&buf[0]), syswin.DWORD((n+1)*2),
	)
	return st == 0
}

reg_set_dword :: proc(key_path, name: string, value: int, allocator: mem.Allocator) -> bool {
	hk, ok := reg_open(key_path, allocator)
	if !ok {
		return false
	}
	defer syswin.RegCloseKey(hk)

	d := syswin.DWORD(value)
	wn := syswin.utf8_to_wstring(name, allocator)
	defer delete_cstring16(wn, allocator)
	st := syswin.RegSetValueExW(
		hk, wn, 0, syswin.REG_DWORD,
		cast(^syswin.BYTE)(&d), 4,
	)
	return st == 0
}

// reg_delete removes a whole key subtree (used for the ARP entry).
reg_delete :: proc(key_path: string, allocator: mem.Allocator) -> bool {
	root, sub, ok := reg_root(key_path)
	if !ok {
		return false
	}
	ws := syswin.utf8_to_wstring(sub, allocator)
	defer delete_cstring16(ws, allocator)
	st := RegDeleteTreeW(root, ws)
	return st == 0
}
