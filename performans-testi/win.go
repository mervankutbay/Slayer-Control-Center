//go:build windows

// Windows API tanımları (kütüphane kullanmadan, doğrudan sistem DLL'lerinden)
package main

import (
	"syscall"
	"unsafe"
)

var (
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	user32   = syscall.NewLazyDLL("user32.dll")
	gdi32    = syscall.NewLazyDLL("gdi32.dll")
	shell32  = syscall.NewLazyDLL("shell32.dll")
	advapi32 = syscall.NewLazyDLL("advapi32.dll")
	pdh      = syscall.NewLazyDLL("pdh.dll")

	pGetSystemTimes         = kernel32.NewProc("GetSystemTimes")
	pGlobalMemoryStatusEx   = kernel32.NewProc("GlobalMemoryStatusEx")
	pOpenProcess            = kernel32.NewProc("OpenProcess")
	pOpenThread             = kernel32.NewProc("OpenThread")
	pCloseHandle            = kernel32.NewProc("CloseHandle")
	pGetProcessTimes        = kernel32.NewProc("GetProcessTimes")
	pGetThreadTimes         = kernel32.NewProc("GetThreadTimes")
	pGetCurrentProcessId    = kernel32.NewProc("GetCurrentProcessId")
	pCreateToolhelp32       = kernel32.NewProc("CreateToolhelp32Snapshot")
	pProcess32FirstW        = kernel32.NewProc("Process32FirstW")
	pProcess32NextW         = kernel32.NewProc("Process32NextW")
	pThread32First          = kernel32.NewProc("Thread32First")
	pThread32Next           = kernel32.NewProc("Thread32Next")
	pQueryFullName          = kernel32.NewProc("QueryFullProcessImageNameW")
	pQPF                    = kernel32.NewProc("QueryPerformanceFrequency")
	pQPC                    = kernel32.NewProc("QueryPerformanceCounter")
	pGetSystemPowerStatus   = kernel32.NewProc("GetSystemPowerStatus")
	pCreateMutexW           = kernel32.NewProc("CreateMutexW")
	pCreateEventW           = kernel32.NewProc("CreateEventW")
	pOpenEventW             = kernel32.NewProc("OpenEventW")
	pSetEvent               = kernel32.NewProc("SetEvent")
	pWaitForSingleObject    = kernel32.NewProc("WaitForSingleObject")
	pGetModuleHandleW       = kernel32.NewProc("GetModuleHandleW")
	pBeep                   = kernel32.NewProc("Beep")
	pGetCurrentProcess      = kernel32.NewProc("GetCurrentProcess")
	pSetPriorityClass       = kernel32.NewProc("SetPriorityClass")
	pIsUserAnAdmin          = shell32.NewProc("IsUserAnAdmin")
	pShellExecuteW          = shell32.NewProc("ShellExecuteW")
	pMessageBoxW            = user32.NewProc("MessageBoxW")
	pRegisterClassExW       = user32.NewProc("RegisterClassExW")
	pCreateWindowExW        = user32.NewProc("CreateWindowExW")
	pDefWindowProcW         = user32.NewProc("DefWindowProcW")
	pGetMessageW            = user32.NewProc("GetMessageW")
	pTranslateMessage       = user32.NewProc("TranslateMessage")
	pDispatchMessageW       = user32.NewProc("DispatchMessageW")
	pPostMessageW           = user32.NewProc("PostMessageW")
	pPostQuitMessage        = user32.NewProc("PostQuitMessage")
	pShowWindow             = user32.NewProc("ShowWindow")
	pSetWindowPos           = user32.NewProc("SetWindowPos")
	pGetWindowRect          = user32.NewProc("GetWindowRect")
	pSetLayeredAttr         = user32.NewProc("SetLayeredWindowAttributes")
	pSetWindowRgn           = user32.NewProc("SetWindowRgn")
	pInvalidateRect         = user32.NewProc("InvalidateRect")
	pBeginPaint             = user32.NewProc("BeginPaint")
	pEndPaint               = user32.NewProc("EndPaint")
	pFillRect               = user32.NewProc("FillRect")
	pLoadCursorW            = user32.NewProc("LoadCursorW")
	pLoadImageW             = user32.NewProc("LoadImageW")
	pCreatePopupMenu        = user32.NewProc("CreatePopupMenu")
	pAppendMenuW            = user32.NewProc("AppendMenuW")
	pTrackPopupMenu         = user32.NewProc("TrackPopupMenu")
	pDestroyMenu            = user32.NewProc("DestroyMenu")
	pGetCursorPos           = user32.NewProc("GetCursorPos")
	pScreenToClient         = user32.NewProc("ScreenToClient")
	pSetForegroundWindow    = user32.NewProc("SetForegroundWindow")
	pGetForegroundWindow    = user32.NewProc("GetForegroundWindow")
	pGetWindowThreadPid     = user32.NewProc("GetWindowThreadProcessId")
	pRegisterHotKey         = user32.NewProc("RegisterHotKey")
	pGetDpiForWindow        = user32.NewProc("GetDpiForWindow")
	pSetProcessDpiAwareCt   = user32.NewProc("SetProcessDpiAwarenessContext")
	pGetSystemMetrics       = user32.NewProc("GetSystemMetrics")
	pEnumDisplaySettingsW   = user32.NewProc("EnumDisplaySettingsW")
	pMessageBeep            = user32.NewProc("MessageBeep")
	pCreateFontW            = gdi32.NewProc("CreateFontW")
	pSelectObject           = gdi32.NewProc("SelectObject")
	pDeleteObject           = gdi32.NewProc("DeleteObject")
	pSetTextColor           = gdi32.NewProc("SetTextColor")
	pSetBkMode              = gdi32.NewProc("SetBkMode")
	pTextOutW               = gdi32.NewProc("TextOutW")
	pCreateSolidBrush       = gdi32.NewProc("CreateSolidBrush")
	pCreateRoundRectRgn     = gdi32.NewProc("CreateRoundRectRgn")
	pCreateCompatibleDC     = gdi32.NewProc("CreateCompatibleDC")
	pCreateCompatibleBitmap = gdi32.NewProc("CreateCompatibleBitmap")
	pBitBlt                 = gdi32.NewProc("BitBlt")
	pDeleteDC               = gdi32.NewProc("DeleteDC")
	pEllipse                = gdi32.NewProc("Ellipse")
	pGetStockObject         = gdi32.NewProc("GetStockObject")
)

const gizliPencere = 0x08000000 // CREATE_NO_WINDOW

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

type filetime struct{ Lo, Hi uint32 }

func (f filetime) u() uint64 { return uint64(f.Hi)<<32 | uint64(f.Lo) }

type processEntry32 struct {
	Size            uint32
	Usage           uint32
	ProcessID       uint32
	DefaultHeapID   uintptr
	ModuleID        uint32
	Threads         uint32
	ParentProcessID uint32
	PriClassBase    int32
	Flags           uint32
	ExeFile         [260]uint16
}

type threadEntry32 struct {
	Size           uint32
	Usage          uint32
	ThreadID       uint32
	OwnerProcessID uint32
	BasePri        int32
	DeltaPri       int32
	Flags          uint32
}

func u16(s string) *uint16 { p, _ := syscall.UTF16PtrFromString(s); return p }

func mesaj(metin string) {
	pMessageBoxW.Call(0, uintptr(unsafe.Pointer(u16(metin))), uintptr(unsafe.Pointer(u16("Performans Testi"))), 0x40)
}

// Dosyayı/klasörü/adresi Windows'un varsayılan programıyla aç
func ac(yol string) {
	pShellExecuteW.Call(0, uintptr(unsafe.Pointer(u16("open"))), uintptr(unsafe.Pointer(u16(yol))), 0, 0, 1)
}
