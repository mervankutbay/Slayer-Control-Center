//go:build windows

// 🪟 Ana pencereyi göster: önce kendi WebView2 penceremiz (webview.go); WebView2 yoksa Edge'in uygulama penceresi.
// Edge penceresi açıksa yenisini açmaz, öne getirir; yeri ve boyutu hatırlanır.
// Uygulama ikinci kez açılırsa çalışan kopyaya "pencereni göster" der (calisanaGoster).
package main

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

const pencereGen, pencereYuk = 890, 915 // 96 DPI'da (ekran ölçeğine göre büyütülür)

var (
	pEnumWindows     = user32.NewProc("EnumWindows")
	pGetClassNameW   = user32.NewProc("GetClassNameW")
	pGetWindowTextW  = user32.NewProc("GetWindowTextW")
	pIsWindowVisible = user32.NewProc("IsWindowVisible")
	pIsWindow        = user32.NewProc("IsWindow")
	pGetWindowRect   = user32.NewProc("GetWindowRect")
	pGetDpiForSystem = user32.NewProc("GetDpiForSystem")
	pAllowSetFg      = user32.NewProc("AllowSetForegroundWindow")
	pShowWindowAsync = user32.NewProc("ShowWindowAsync")

	bulunan uintptr
	// Edge'in açtığı "Slayer Control Center" başlıklı uygulama penceresini bulan EnumWindows geri çağrısı
	pencereBulCb = syscall.NewCallback(func(hwnd, _ uintptr) uintptr {
		buf := make([]uint16, 256)
		n, _, _ := pGetClassNameW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), 256)
		if syscall.UTF16ToString(buf[:n]) != "Chrome_WidgetWin_1" {
			return 1
		}
		if v, _, _ := pIsWindowVisible.Call(hwnd); v == 0 {
			return 1
		}
		n, _, _ = pGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), 256)
		if strings.HasPrefix(syscall.UTF16ToString(buf[:n]), "Slayer Control Center") {
			bulunan = hwnd
			return 0
		}
		return 1
	})
	pencereMu sync.Mutex
	sonAcilis time.Time
	bulMu     sync.Mutex
)

func pencereBul() uintptr {
	bulMu.Lock()
	defer bulMu.Unlock()
	bulunan = 0
	pEnumWindows.Call(pencereBulCb, 0)
	return bulunan
}

// Pencereyi göster/öne getir (tepsi simgesi, ikinci açılış, özet ekranı buradan çağırır)
func pencereGoster() {
	if webviewGoster(pencereAdres) {
		return
	}
	pencereMu.Lock()
	defer pencereMu.Unlock()
	if h := pencereBul(); h != 0 {
		if i, _, _ := pIsIconic.Call(h); i != 0 {
			pShowWindow.Call(h, 9) // SW_RESTORE
		} else {
			pShowWindow.Call(h, 5)
		}
		pSetForegroundWin.Call(h)
		return
	}
	if time.Since(sonAcilis) < 5*time.Second { // art arda tıklamada iki pencere açılmasın
		return
	}
	sonAcilis = time.Now()
	pencereAc()
}

// Varsayılan pencere boyutu (ekran ölçeğine göre)
func pencereBoyutu(hwnd uintptr) (int, int) {
	dpi := uintptr(96)
	if hwnd != 0 && pGetDpiForWindow.Find() == nil {
		if d, _, _ := pGetDpiForWindow.Call(hwnd); d > 0 {
			dpi = d
		}
	} else if pGetDpiForSystem.Find() == nil {
		if d, _, _ := pGetDpiForSystem.Call(); d > 0 {
			dpi = d
		}
	}
	return pencereGen * int(dpi) / 96, pencereYuk * int(dpi) / 96
}

// Edge penceresi açılınca hatırlanan yere/boyuta taşı, sonra yer değişikliklerini izle
func boyutla() {
	var h uintptr
	for i := 0; i < 40 && h == 0; i++ { // 8 sn'ye kadar bekle
		time.Sleep(200 * time.Millisecond)
		h = pencereBul()
	}
	if h == 0 {
		return
	}
	ayarMu.Lock()
	k := ayar.Pencere
	ayarMu.Unlock()
	if k[2] > 200 && k[3] > 200 {
		yerlestir := func() {
			pSetWindowPos.Call(h, 0, uintptr(int32(k[0])), uintptr(int32(k[1])), uintptr(k[2]), uintptr(k[3]), 0x0004|0x0010) // NOZORDER | NOACTIVATE
		}
		yerlestir()
		time.Sleep(400 * time.Millisecond) // Edge ilk çizimde boyutu bir kez daha değiştirebiliyor
		yerlestir()
	} else {
		g, y := pencereBoyutu(h)
		pSetWindowPos.Call(h, 0, 0, 0, uintptr(g), uintptr(y), 0x0002|0x0004|0x0010)
	}
	go boyutIzle(h)
}

// Pencere açık kaldıkça yerini ve boyutunu 2 sn'de bir kontrol et, değiştiyse kaydet
func boyutIzle(h uintptr) {
	var onceki [4]int32
	for {
		time.Sleep(2 * time.Second)
		if v, _, _ := pIsWindow.Call(h); v == 0 {
			return
		}
		if i, _, _ := pIsIconic.Call(h); i != 0 {
			continue
		}
		if z, _, _ := pIsZoomed.Call(h); z != 0 {
			continue
		}
		var r [4]int32
		pGetWindowRect.Call(h, uintptr(unsafe.Pointer(&r)))
		if r == onceki || r[2]-r[0] < 200 || r[3]-r[1] < 200 {
			continue
		}
		onceki = r
		k := [4]int{int(r[0]), int(r[1]), int(r[2] - r[0]), int(r[3] - r[1])}
		ayarMu.Lock()
		if ayar.Pencere != k {
			ayar.Pencere = k
			ayarKaydet()
		}
		ayarMu.Unlock()
	}
}

// Uygulama zaten çalışıyorsa ona pencereyi göstermesini söyle. Başardıysa true.
func calisanaGoster() bool {
	b, err := os.ReadFile(filepath.Join(klasor(), "oturum"))
	if err != nil {
		return false
	}
	pAllowSetFg.Call(^uintptr(0)) // ASFW_ANY: çalışan kopya penceresini öne alabilsin
	ist, _ := http.NewRequest("POST", fmt.Sprintf("http://127.0.0.1:%d/api/goster", port), strings.NewReader("{}"))
	ist.Header.Set("x-anahtar", strings.TrimSpace(string(b)))
	c := http.Client{Timeout: 3 * time.Second}
	r, err := c.Do(ist)
	if err != nil {
		return false
	}
	r.Body.Close()
	return r.StatusCode == 200
}
