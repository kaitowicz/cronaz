//go:build windows

package main

import (
	"syscall"
	"unsafe"
)

var (
	modShell32              = syscall.NewLazyDLL("shell32.dll")
	modOle32                = syscall.NewLazyDLL("ole32.dll")
	procSHBrowseForFolderW  = modShell32.NewProc("SHBrowseForFolderW")
	procSHGetPathFromIDList = modShell32.NewProc("SHGetPathFromIDListW")
	procCoTaskMemFree       = modOle32.NewProc("CoTaskMemFree")
	procCoInitializeEx      = modOle32.NewProc("CoInitializeEx")
)

const (
	bifReturnOnlyFSDirs = 0x0001
	bifEditBox          = 0x0010
	bifNewDialogStyle   = 0x0040
	bffmInitialized     = 1
	bffmSetSelectionW   = 0x0400 + 103
	coinitApartment     = 0x2
	maxPath             = 260
)

type browseInfoW struct {
	hwndOwner      uintptr
	pidlRoot       uintptr
	pszDisplayName *uint16
	lpszTitle      *uint16
	ulFlags        uint32
	lpfn           uintptr
	lParam         uintptr
	iImage         int32
}

var browseInitialDir string

func browseCallback(hwnd uintptr, uMsg uint32, lParam, lpData uintptr) uintptr {
	if uMsg == bffmInitialized && browseInitialDir != "" {
		if ptr, err := syscall.UTF16PtrFromString(browseInitialDir); err == nil {
			modUser32 := syscall.NewLazyDLL("user32.dll")
			sendMsg := modUser32.NewProc("SendMessageW")
			sendMsg.Call(hwnd, bffmSetSelectionW, 1, uintptr(unsafe.Pointer(ptr)))
		}
	}
	return 0
}

var browseCallbackPtr = syscall.NewCallback(browseCallback)

func pickFolder(ownerHWND uintptr, title, initialDir string) (string, bool) {
	procCoInitializeEx.Call(0, coinitApartment)
	browseInitialDir = initialDir

	titlePtr, err := syscall.UTF16PtrFromString(title)
	if err != nil {
		return "", false
	}

	var displayName [maxPath]uint16
	bi := browseInfoW{
		hwndOwner:      ownerHWND,
		pszDisplayName: &displayName[0],
		lpszTitle:      titlePtr,
		ulFlags:        bifReturnOnlyFSDirs | bifEditBox | bifNewDialogStyle,
		lpfn:           browseCallbackPtr,
	}

	pidl, _, _ := procSHBrowseForFolderW.Call(uintptr(unsafe.Pointer(&bi)))
	if pidl == 0 {
		return "", false
	}
	defer procCoTaskMemFree.Call(pidl)

	var pathBuf [maxPath]uint16
	ok, _, _ := procSHGetPathFromIDList.Call(pidl, uintptr(unsafe.Pointer(&pathBuf[0])))
	if ok == 0 {
		return "", false
	}
	return syscall.UTF16ToString(pathBuf[:]), true
}
