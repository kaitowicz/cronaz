package main

// Shortcut creation via COM IShellLinkW + IPersistFile — the same
// mechanism PowerShell's WScript.Shell uses, but in-process.
// Produces fully-formed .lnk files with a proper IDList, so they
// resolve in Explorer, WScript.Shell and the Start Menu.

import "core:fmt"
import "core:mem"
import syswin "core:sys/windows"

CLSID_ShellLink :: syswin.GUID{
	Data1 = 0x00021401, Data2 = 0, Data3 = 0,
	Data4 = {0xC0, 0, 0, 0, 0, 0, 0, 0x46},
}
IID_IShellLinkW :: syswin.GUID{
	Data1 = 0x000214F9, Data2 = 0, Data3 = 0,
	Data4 = {0xC0, 0, 0, 0, 0, 0, 0, 0x46},
}
IID_IPersistFile :: syswin.GUID{
	Data1 = 0x0000010B, Data2 = 0, Data3 = 0,
	Data4 = {0xC0, 0, 0, 0, 0, 0, 0, 0x46},
}

IShellLinkW :: struct {
	vtbl: ^IShellLinkW_Vtbl,
}

// Vtable slots used: 9 SetWorkingDirectory, 17 SetIconLocation,
// 20 SetPath, 0 QueryInterface, 2 Release.
IShellLinkW_Vtbl :: struct {
	fns: [24]rawptr,
}

IPersistFile :: struct {
	vtbl: ^IPersistFile_Vtbl,
}

// Slots used: 0 QueryInterface(n/a), 2 Release, 6 Save.
IPersistFile_Vtbl :: struct {
	fns: [9]rawptr,
}

ISL_SetPath :: #type proc "com" (this: ^IShellLinkW, pszFile: syswin.LPCWSTR) -> syswin.HRESULT
ISL_SetWorkingDirectory :: #type proc "com" (this: ^IShellLinkW, pszDir: syswin.LPCWSTR) -> syswin.HRESULT
ISL_SetIconLocation :: #type proc "com" (this: ^IShellLinkW, pszIconPath: syswin.LPCWSTR, iIcon: syswin.INT) -> syswin.HRESULT
ISL_Release :: #type proc "com" (this: ^IShellLinkW) -> syswin.ULONG

ISL_QueryInterface :: #type proc "com" (this: ^IShellLinkW, riid: syswin.REFIID, ppv: ^syswin.LPVOID) -> syswin.HRESULT

IPF_Save :: #type proc "com" (this: ^IPersistFile, pszFileName: syswin.LPCWSTR, fRemember: syswin.BOOL) -> syswin.HRESULT
IPF_Release :: #type proc "com" (this: ^IPersistFile) -> syswin.ULONG

// lnk_write creates a Windows shortcut via COM.
// name is unused by IShellLinkW (description is cosmetic); kept for
// signature parity with the old writer.
lnk_write :: proc(lnk_path, name, target, work_dir, icon: string, icon_index: int, allocator: mem.Allocator) -> bool {
	_ = name
	_ = icon_index

	hr := syswin.CoInitializeEx(nil, .APARTMENTTHREADED)
	if hr != syswin.S_OK && hr != syswin.S_FALSE {
		return false
	}
	defer syswin.CoUninitialize()

	clsid := CLSID_ShellLink
	iid_lnk := IID_IShellLinkW
	ppv: syswin.LPVOID
	hr = syswin.CoCreateInstance(
		&clsid, nil, syswin.CLSCTX_INPROC_SERVER|syswin.CLSCTX_LOCAL_SERVER,
		&iid_lnk, &ppv,
	)
	if hr != syswin.S_OK || ppv == nil {
		return false
	}
	link := cast(^IShellLinkW)(ppv)
	defer {
		release := cast(ISL_Release)(link.vtbl.fns[2])
		_ = release(link)
	}

	wt := syswin.utf8_to_wstring(target, allocator)
	defer delete_cstring16(wt, allocator)
	wd := syswin.utf8_to_wstring(work_dir, allocator)
	defer delete_cstring16(wd, allocator)
	wl := syswin.utf8_to_wstring(lnk_path, allocator)
	defer delete_cstring16(wl, allocator)

	set_path := cast(ISL_SetPath)(link.vtbl.fns[20])
	if hr = set_path(link, wt); hr != syswin.S_OK {
		fmt.eprintfln("crnz-stub: IShellLinkW::SetPath failed hr=%x", hr)
		return false
	}
	set_wd := cast(ISL_SetWorkingDirectory)(link.vtbl.fns[9])
	_ = set_wd(link, wd)
	if icon != "" {
		wi := syswin.utf8_to_wstring(icon, allocator)
		defer delete_cstring16(wi, allocator)
		set_icon := cast(ISL_SetIconLocation)(link.vtbl.fns[17])
		_ = set_icon(link, wi, 0)
	}

	// IPersistFile::Save via QueryInterface
	pf_ptr: syswin.LPVOID
	iid_pf := IID_IPersistFile
	qi := cast(ISL_QueryInterface)(link.vtbl.fns[0])
	if hr = qi(link, &iid_pf, &pf_ptr); hr != syswin.S_OK || pf_ptr == nil {
		fmt.eprintfln("crnz-stub: QI(IPersistFile) failed hr=%x", hr)
		return false
	}
	pf := cast(^IPersistFile)(pf_ptr)
	save := cast(IPF_Save)(pf.vtbl.fns[6])
	if hr = save(pf, wl, syswin.TRUE); hr != syswin.S_OK {
		fmt.eprintfln("crnz-stub: IPersistFile::Save failed hr=%x", hr)
		pf_release := cast(IPF_Release)(pf.vtbl.fns[2])
		_ = pf_release(pf)
		return false
	}
	pf_release := cast(IPF_Release)(pf.vtbl.fns[2])
	_ = pf_release(pf)
	return true
}
