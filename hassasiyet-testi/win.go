//go:build windows

// Windows API tanımları
package main

import (
	"syscall"
	"unsafe"
)

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	ole32    = syscall.NewLazyDLL("ole32.dll")
	dwmapi   = syscall.NewLazyDLL("dwmapi.dll")

	pRegisterClassExW       = user32.NewProc("RegisterClassExW")
	pCreateWindowExW        = user32.NewProc("CreateWindowExW")
	pDefWindowProcW         = user32.NewProc("DefWindowProcW")
	pGetMessageW            = user32.NewProc("GetMessageW")
	pTranslateMessage       = user32.NewProc("TranslateMessage")
	pDispatchMessageW       = user32.NewProc("DispatchMessageW")
	pShowWindow             = user32.NewProc("ShowWindow")
	pSetForegroundWindow    = user32.NewProc("SetForegroundWindow")
	pGetClientRect          = user32.NewProc("GetClientRect")
	pPostQuitMessage        = user32.NewProc("PostQuitMessage")
	pLoadCursorW            = user32.NewProc("LoadCursorW")
	pLoadImageW             = user32.NewProc("LoadImageW")
	pRegisterRawInput       = user32.NewProc("RegisterRawInputDevices")
	pGetRawInputData        = user32.NewProc("GetRawInputData")
	pRegisterHotKey         = user32.NewProc("RegisterHotKey")
	pGetCursorPos           = user32.NewProc("GetCursorPos")
	pGetForegroundWindow    = user32.NewProc("GetForegroundWindow")
	pGetWindowThreadProcess = user32.NewProc("GetWindowThreadProcessId")
	pGetSystemMetrics       = user32.NewProc("GetSystemMetrics")
	pSystemParametersInfoW  = user32.NewProc("SystemParametersInfoW")
	pMessageBeep            = user32.NewProc("MessageBeep")
	pSetProcessDpiAwareCtx  = user32.NewProc("SetProcessDpiAwarenessContext")
	pMessageBoxW            = user32.NewProc("MessageBoxW")

	pGetModuleHandleW   = kernel32.NewProc("GetModuleHandleW")
	pOpenProcess        = kernel32.NewProc("OpenProcess")
	pQueryFullImageName = kernel32.NewProc("QueryFullProcessImageNameW")
	pCloseHandle        = kernel32.NewProc("CloseHandle")
	pCreateMutexW       = kernel32.NewProc("CreateMutexW")

	pCoInitializeEx   = ole32.NewProc("CoInitializeEx")
	pDwmSetWindowAttr = dwmapi.NewProc("DwmSetWindowAttribute")
)

type wndClassEx struct {
	CbSize        uint32
	Style         uint32
	LpfnWndProc   uintptr
	CbClsExtra    int32
	CbWndExtra    int32
	HInstance     uintptr
	HIcon         uintptr
	HCursor       uintptr
	HbrBackground uintptr
	LpszMenuName  *uint16
	LpszClassName *uint16
	HIconSm       uintptr
}

type nokta struct{ X, Y int32 }

func imlecKonumu() (int32, int32) {
	var n nokta
	pGetCursorPos.Call(uintptr(unsafe.Pointer(&n)))
	return n.X, n.Y
}

// öndeki pencerenin süreç adı (küçük harf, yol olmadan)
func ondekiSurec() string {
	h, _, _ := pGetForegroundWindow.Call()
	if h == 0 {
		return ""
	}
	var pid uint32
	pGetWindowThreadProcess.Call(h, uintptr(unsafe.Pointer(&pid)))
	p, _, _ := pOpenProcess.Call(0x1000 /* PROCESS_QUERY_LIMITED_INFORMATION */, 0, uintptr(pid))
	if p == 0 {
		return ""
	}
	defer pCloseHandle.Call(p)
	var b [520]uint16
	n := uint32(len(b))
	if r, _, _ := pQueryFullImageName.Call(p, 0, uintptr(unsafe.Pointer(&b[0])), uintptr(unsafe.Pointer(&n))); r == 0 {
		return ""
	}
	s := syscall.UTF16ToString(b[:n])
	for i := len(s) - 1; i >= 0; i-- {
		if s[i] == '\\' {
			s = s[i+1:]
			break
		}
	}
	return toLower(s)
}

func toLower(s string) string {
	b := []rune(s)
	for i, r := range b {
		if r >= 'A' && r <= 'Z' {
			b[i] = r + 32
		}
	}
	return string(b)
}

// Windows fare ayarları: imleç hızı (1–20, varsayılan 10) ve "işaretçi hassasiyetini artır"
func windowsFare() (hiz int, ivme bool) {
	var h uint32
	pSystemParametersInfoW.Call(0x0070 /* SPI_GETMOUSESPEED */, 0, uintptr(unsafe.Pointer(&h)), 0)
	var m [3]int32
	pSystemParametersInfoW.Call(0x0003 /* SPI_GETMOUSE */, 0, uintptr(unsafe.Pointer(&m[0])), 0)
	return int(h), m[2] != 0
}

func mesaj(baslik, metin string) {
	b, _ := syscall.UTF16PtrFromString(baslik)
	m, _ := syscall.UTF16PtrFromString(metin)
	pMessageBoxW.Call(0, uintptr(unsafe.Pointer(m)), uintptr(unsafe.Pointer(b)), 0x40)
}
