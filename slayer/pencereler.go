//go:build windows

package main

// Görev çubuğunda açık duran uygulamalar (kullanıcının gördüğü pencereler). Akıllı güç "yan uygulama"
// derken buna bakar: arka planda kendi kendine çalışan süreçler (Edge'in arka plan işi vb.) sayılmaz.

import (
	"sort"
	"strings"
	"sync"
	"syscall"
	"unsafe"
)

var (
	pGetWindow       = user32.NewProc("GetWindow")
	pGetWindowLongW  = user32.NewProc("GetWindowLongW")
	pGetWindowTextLn = user32.NewProc("GetWindowTextLengthW")
	pDwmGetAttr      = dwmapi.NewProc("DwmGetWindowAttribute")

	gorevMu  sync.Mutex
	gorevPid map[uint32]bool
	gorevCb  = syscall.NewCallback(func(hwnd, _ uintptr) uintptr {
		if v, _, _ := pIsWindowVisible.Call(hwnd); v == 0 {
			return 1
		}
		if o, _, _ := pGetWindow.Call(hwnd, 4 /* GW_OWNER */); o != 0 {
			return 1
		}
		ex, _, _ := pGetWindowLongW.Call(hwnd, ^uintptr(19) /* GWL_EXSTYLE = -20 */)
		if ex&0x80 != 0 && ex&0x40000 == 0 { // araç penceresi (görev çubuğunda yok)
			return 1
		}
		if n, _, _ := pGetWindowTextLn.Call(hwnd); n == 0 {
			return 1
		}
		var gizli uint32 // DWMWA_CLOAKED: başka masaüstünde ya da askıdaki uygulama
		if r, _, _ := pDwmGetAttr.Call(hwnd, 14, uintptr(unsafe.Pointer(&gizli)), 4); r == 0 && gizli != 0 {
			return 1
		}
		buf := make([]uint16, 64)
		n, _, _ := pGetClassNameW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), 64)
		switch syscall.UTF16ToString(buf[:n]) {
		case "Progman", "WorkerW", "Shell_TrayWnd", "Shell_SecondaryTrayWnd", "Windows.UI.Core.CoreWindow":
			return 1
		}
		var pid uint32
		pGetWndThreadPid.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
		gorevPid[pid] = true
		return 1
	})
)

// görev çubuğunda sayılmayanlar: Slayer, Windows kabuğu
var gorevSayilmaz = map[string]bool{
	"slayercontrolcenter": true, "textinputhost": true, "shellexperiencehost": true, "startmenuexperiencehost": true,
	"searchhost": true, "lockapp": true, "applicationframehost": true, "systemsettings": false, "nvidia overlay": true,
}

var gorevGuzelAd = map[string]string{
	"dudescord": "Dudescord", "explorer": "Dosya Gezgini", "olk": "Outlook", "outlook": "Outlook", "calculatorapp": "Hesap Makinesi",
	"code": "VS Code", "notepad": "Not Defteri", "vlc": "VLC", "systemsettings": "Ayarlar",
}

// açık uygulamaların süreç adları (küçük harf, .exe'siz) ve görünen adları; oyun ve istemcisi hariç
func acikUygulamalar(macAdi string) (ham, ad []string) {
	gorevMu.Lock()
	gorevPid = map[uint32]bool{}
	pEnumWindows.Call(gorevCb, 0)
	pidler := gorevPid
	gorevMu.Unlock()
	gor := map[string]bool{}
	for pid := range pidler {
		a := strings.ToLower(surecAdi(pid))
		a = strings.TrimSuffix(a, ".eski") // kendini güncelleyen uygulama (Dudescord) çalışırken exe'si .eski'ye taşınır
		if a == "" || a == macAdi || oyunYardimcisi[a] || gorevSayilmaz[a] || gor[a] {
			continue
		}
		gor[a] = true
		ham = append(ham, a)
	}
	sort.Strings(ham)
	for _, a := range ham {
		g := gorevGuzelAd[a]
		if g == "" {
			g = arkaGuzelAd[a]
		}
		if g == "" {
			g = strings.ToUpper(a[:1]) + a[1:]
		}
		ad = append(ad, g)
	}
	return ham, ad
}
