//go:build windows

// 🔔 Bildirim alanı simgesi (saatin yanı): sol tık pencereyi açar, sağ tık menü (modlar, özet ekranı, tamamen kapat).
// Pencere kapatılınca uygulama burada çalışmaya devam eder (Windows tuşu kilidi, ısı sınırı, özet ekranı).
package main

import (
	_ "embed"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"unsafe"
)

//go:embed slayer-simge.ico
var simgeVerisi []byte

var (
	pShellNotifyIconW  = shell32.NewProc("Shell_NotifyIconW")
	pRegisterClassExW  = user32.NewProc("RegisterClassExW")
	pCreateWindowExW   = user32.NewProc("CreateWindowExW")
	pDefWindowProcW    = user32.NewProc("DefWindowProcW")
	pTranslateMessage  = user32.NewProc("TranslateMessage")
	pDispatchMessageW  = user32.NewProc("DispatchMessageW")
	pGetModuleHandleW  = kernel32.NewProc("GetModuleHandleW")
	pLoadImageW        = user32.NewProc("LoadImageW")
	pCreatePopupMenu   = user32.NewProc("CreatePopupMenu")
	pAppendMenuW       = user32.NewProc("AppendMenuW")
	pTrackPopupMenu    = user32.NewProc("TrackPopupMenu")
	pDestroyMenu       = user32.NewProc("DestroyMenu")
	pGetCursorPos      = user32.NewProc("GetCursorPos")
	pSetForegroundWnd  = user32.NewProc("SetForegroundWindow")
	pSetForegroundWin  = pSetForegroundWnd
	pShowWindow        = user32.NewProc("ShowWindow")
	pSetWindowPos      = user32.NewProc("SetWindowPos")
	pIsIconic          = user32.NewProc("IsIconic")
	pIsZoomed          = user32.NewProc("IsZoomed")
	pGetDpiForWindow   = user32.NewProc("GetDpiForWindow")
	pRegisterWindowMsg = user32.NewProc("RegisterWindowMessageW")
	pPostMessageW      = user32.NewProc("PostMessageW")
	pGetSystemMetrics  = user32.NewProc("GetSystemMetrics")
)

const (
	tpmReturn  = 0x0100 | 0x0002 // TPM_RETURNCMD | TPM_RIGHTBUTTON
	wmTray     = 0x8001          // WM_APP+1: simgeye tıklandı
	mfAyrac    = 0x0800
	mfIsaretli = 0x0008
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

// NOTIFYICONDATAW (64 bit: 976 bayt)
type notifyIconData struct {
	CbSize           uint32
	HWnd             uintptr
	UID              uint32
	UFlags           uint32
	UCallbackMessage uint32
	HIcon            uintptr
	SzTip            [128]uint16
	DwState          uint32
	DwStateMask      uint32
	SzInfo           [256]uint16
	UVersion         uint32
	SzInfoTitle      [64]uint16
	DwInfoFlags      uint32
	GuidItem         [16]byte
	HBalloonIcon     uintptr
}

var (
	trayNid       notifyIconData
	trayHwnd      uintptr
	taskbarYeni   uintptr // Gezgin yeniden başlayınca gelen ileti: simgeyi tekrar ekle
	trayEklendi   bool
	menuEylemleri = map[uintptr]string{1: "ac", 2: "performans", 3: "dengeli", 4: "silent", 5: "pil", 7: "ozet", 9: "cik"}
)

func trayYaz(hedef []uint16, metin string) {
	u, _ := syscall.UTF16FromString(metin)
	if len(u) > len(hedef) {
		u = append(u[:len(hedef)-1], 0)
	}
	copy(hedef, u)
}

func trayEkle() {
	trayNid.CbSize = uint32(unsafe.Sizeof(trayNid))
	trayNid.HWnd = trayHwnd
	trayNid.UID = 1
	trayNid.UFlags = 0x1 | 0x2 | 0x4 // NIF_MESSAGE | NIF_ICON | NIF_TIP
	trayNid.UCallbackMessage = wmTray
	trayYaz(trayNid.SzTip[:], "Slayer Control Center · "+ipucuMetni())
	pShellNotifyIconW.Call(0 /* NIM_ADD */, uintptr(unsafe.Pointer(&trayNid)))
	trayEklendi = true
}

// Simgenin üstüne gelince görünen yazı: aktif mod ve sıcaklıklar
func trayIpucu() {
	if !trayEklendi {
		return
	}
	n := trayNid
	n.UFlags = 0x4 // NIF_TIP
	trayYaz(n.SzTip[:], "Slayer Control Center · "+ipucuMetni())
	pShellNotifyIconW.Call(1 /* NIM_MODIFY */, uintptr(unsafe.Pointer(&n)))
}

func ipucuMetni() string {
	ozetMu.Lock()
	b := ozetVeri
	ozetMu.Unlock()
	if b.mod == "" {
		return "çalışıyor"
	}
	if !b.tamam {
		return b.mod
	}
	return fmt.Sprintf("%s · CPU %d °C · GPU %d °C", b.mod, b.cpuC, b.gpuC)
}

func trayKaldir() {
	if trayEklendi {
		pShellNotifyIconW.Call(2 /* NIM_DELETE */, uintptr(unsafe.Pointer(&trayNid)))
		trayEklendi = false
	}
}

func menuGoster(hwnd uintptr) {
	m, _, _ := pCreatePopupMenu.Call()
	ekle := func(id uintptr, metin string, isaretli bool) {
		p, _ := syscall.UTF16PtrFromString(metin)
		bayrak := uintptr(0)
		if isaretli {
			bayrak = mfIsaretli
		}
		pAppendMenuW.Call(m, bayrak, id, uintptr(unsafe.Pointer(p)))
	}
	olcumMu.Lock()
	mod := ""
	if sonDurum != nil {
		mod, _ = sonDurum["mod"].(string)
	}
	olcumMu.Unlock()
	ekle(1, "Slayer Control Center'ı aç", false)
	pAppendMenuW.Call(m, mfAyrac, 0, 0)
	ekle(2, "Yüksek Performans", mod == "performans")
	ekle(3, "Dengeli", mod == "dengeli")
	ekle(4, "Silent", mod == "silent")
	ekle(5, "Süper Pil Ömrü", mod == "pil")
	pAppendMenuW.Call(m, mfAyrac, 0, 0)
	ekle(7, "Özet ekranı (saydam)", ozetAcikMi())
	pAppendMenuW.Call(m, mfAyrac, 0, 0)
	ekle(9, "Tamamen kapat", false)
	var n struct{ X, Y int32 }
	pGetCursorPos.Call(uintptr(unsafe.Pointer(&n)))
	pSetForegroundWnd.Call(hwnd) // menü dışına tıklanınca kapansın
	sec, _, _ := pTrackPopupMenu.Call(m, tpmReturn, uintptr(n.X), uintptr(n.Y), 0, hwnd, 0)
	pDestroyMenu.Call(m)
	switch e := menuEylemleri[sec]; e {
	case "":
	case "ac":
		go pencereGoster()
	case "ozet":
		go ozetAyarla(!ozetAcikMi())
	case "cik":
		cikis()
	default:
		go func() {
			if err := modUygula(e); err != nil {
				mesaj("Slayer Control Center", "Mod değiştirilemedi: "+err.Error())
			}
		}()
	}
}

// Simge penceresi (görünmez) ve mesaj döngüsü
func tray() {
	runtime.LockOSThread()
	hInst, _, _ := pGetModuleHandleW.Call(0)
	yol := filepath.Join(klasor(), "slayer-simge.ico")
	os.MkdirAll(klasor(), 0o755)
	os.WriteFile(yol, simgeVerisi, 0o644)
	yolP, _ := syscall.UTF16PtrFromString(yol)
	// Ekran ölçeğine uygun küçük simge boyutu (bulanık olmasın)
	gen, _, _ := pGetSystemMetrics.Call(49 /* SM_CXSMICON */)
	yuk, _, _ := pGetSystemMetrics.Call(50 /* SM_CYSMICON */)
	trayNid.HIcon, _, _ = pLoadImageW.Call(0, uintptr(unsafe.Pointer(yolP)), 1 /* IMAGE_ICON */, gen, yuk, 0x10 /* LR_LOADFROMFILE */)
	if trayNid.HIcon == 0 {
		trayNid.HIcon, _, _ = pLoadImageW.Call(hInst, 1, 1, gen, yuk, 0)
	}
	ad, _ := syscall.UTF16PtrFromString("TaskbarCreated")
	taskbarYeni, _, _ = pRegisterWindowMsg.Call(uintptr(unsafe.Pointer(ad)))
	sinif, _ := syscall.UTF16PtrFromString("SlayerControlCenterTray")
	wc := wndClassEx{LpszClassName: sinif, HInstance: hInst}
	wc.CbSize = uint32(unsafe.Sizeof(wc))
	wc.LpfnWndProc = syscall.NewCallback(func(hwnd, msg, wp, lp uintptr) uintptr {
		switch {
		case msg == wmTray:
			switch lp & 0xFFFF {
			case 0x0202: // WM_LBUTTONUP
				go pencereGoster()
			case 0x0205: // WM_RBUTTONUP
				menuGoster(hwnd)
			}
			return 0
		case msg == taskbarYeni && taskbarYeni != 0:
			trayEkle()
			return 0
		}
		r, _, _ := pDefWindowProcW.Call(hwnd, msg, wp, lp)
		return r
	})
	pRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	baslik, _ := syscall.UTF16PtrFromString("Slayer Control Center")
	trayHwnd, _, _ = pCreateWindowExW.Call(0, uintptr(unsafe.Pointer(sinif)), uintptr(unsafe.Pointer(baslik)), 0, 0, 0, 0, 0, 0, 0, hInst, 0)
	trayEkle()
	var msg [48]byte
	for {
		r, _, _ := pGetMessageW.Call(uintptr(unsafe.Pointer(&msg[0])), 0, 0, 0)
		if int32(r) <= 0 {
			return
		}
		pTranslateMessage.Call(uintptr(unsafe.Pointer(&msg[0])))
		pDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg[0])))
	}
}
