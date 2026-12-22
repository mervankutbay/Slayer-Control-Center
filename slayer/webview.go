//go:build windows

// 🪟 Kendi penceremiz: Edge'i ayrı program olarak açmak yerine Windows'un WebView2 bileşenini kendi penceremize gömüyoruz.
// Daha hızlı açılır, daha az bellek yer, boyut/ekran ölçeği sorunları olmaz. WebView2 yoksa eski yönteme (Edge) döner.
// Başlık çubuğu yok: arayüz kendi çubuğunu çizer; sürükleme, küçültme, kapatma ve kenardan boyutlandırma
// /api/pencere ile buraya gelir (pencereIstegi → pencereIslem).
package main

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

const (
	wmGoster = 0x8000 + 20 // WM_APP+20: pencereyi göster/aç
	wmKapat  = 0x8000 + 21 // WM_APP+21: pencereyi kapat
	wmIslem  = 0x8000 + 22 // WM_APP+22: sürükle/küçült/büyüt/kapat/boyutlandır (wp: işlem, lp: kenar)
)

var (
	ole32             = syscall.NewLazyDLL("ole32.dll")
	dwmapi            = syscall.NewLazyDLL("dwmapi.dll")
	pCoInitializeEx   = ole32.NewProc("CoInitializeEx")
	pGetClientRect    = user32.NewProc("GetClientRect")
	pDestroyWindow    = user32.NewProc("DestroyWindow")
	pPostMessage      = user32.NewProc("PostMessageW")
	pSendMessageW     = user32.NewProc("SendMessageW")
	pLoadCursor       = user32.NewProc("LoadCursorW")
	pReleaseCapture   = user32.NewProc("ReleaseCapture")
	pGetSysMetricsDpi = user32.NewProc("GetSystemMetricsForDpi")
	pDwmSetWindowAttr = dwmapi.NewProc("DwmSetWindowAttribute")

	wv = struct {
		sync.Mutex
		hazir      bool    // WebView2 çalışıyor
		mesajHwnd  uintptr // bu iş parçacığına komut göndermek için gizli pencere
		hwnd       uintptr // açık pencere (0: kapalı)
		env        uintptr // ICoreWebView2Environment
		controller uintptr // ICoreWebView2Controller
		webview    uintptr // ICoreWebView2
		adres      string
		baslangic  chan error
	}{}
)

// ---------- COM yardımcıları ----------
func comCagir(obj uintptr, sira int, arg ...uintptr) uintptr {
	vt := *(*uintptr)(unsafe.Pointer(obj))
	fn := *(*uintptr)(unsafe.Pointer(vt + uintptr(sira)*unsafe.Sizeof(uintptr(0))))
	r, _, _ := syscall.SyscallN(fn, append([]uintptr{obj}, arg...)...)
	return r
}

// Tamamlanma işleyicisi (ICoreWebView2Create...CompletedHandler): QueryInterface, AddRef, Release, Invoke
type isleyici struct {
	vt  *[4]uintptr
	ref int32
}

var (
	isleyiciVt   [4]uintptr
	isleyiciler  = map[uintptr]func(hr, sonuc uintptr){}
	isleyiciTut  []*isleyici
	isleyiciOnce sync.Once
)

func isleyiciKur() {
	isleyiciVt[0] = syscall.NewCallback(func(this, riid, ppv uintptr) uintptr { *(*uintptr)(unsafe.Pointer(ppv)) = this; return 0 })
	isleyiciVt[1] = syscall.NewCallback(func(this uintptr) uintptr { return 1 })
	isleyiciVt[2] = syscall.NewCallback(func(this uintptr) uintptr { return 1 })
	isleyiciVt[3] = syscall.NewCallback(func(this, hr, sonuc uintptr) uintptr {
		if f := isleyiciler[this]; f != nil {
			f(hr, sonuc)
		}
		return 0
	})
}

func yeniIsleyici(f func(hr, sonuc uintptr)) uintptr {
	isleyiciOnce.Do(isleyiciKur)
	h := &isleyici{vt: &isleyiciVt, ref: 1}
	isleyiciTut = append(isleyiciTut, h) // çöp toplayıcı silmesin
	p := uintptr(unsafe.Pointer(h))
	isleyiciler[p] = f
	return p
}

// ---------- WebView2'yi bul ----------
func webviewDLL() (string, error) {
	for _, kok := range []string{os.Getenv("ProgramFiles(x86)"), os.Getenv("ProgramFiles"), filepath.Join(os.Getenv("LOCALAPPDATA"), "Microsoft")} {
		if kok == "" {
			continue
		}
		m, _ := filepath.Glob(filepath.Join(kok, `Microsoft\EdgeWebView\Application\*\EBWebView\x64\EmbeddedBrowserWebView.dll`))
		if len(m) == 0 {
			m, _ = filepath.Glob(filepath.Join(kok, `EdgeWebView\Application\*\EBWebView\x64\EmbeddedBrowserWebView.dll`))
		}
		if len(m) > 0 {
			sort.Strings(m) // en yeni sürüm sonda
			return m[len(m)-1], nil
		}
	}
	return "", errors.New("WebView2 bulunamadı")
}

// ---------- Pencere iş parçacığı ----------
// Bütün WebView2 ve pencere işleri tek bir iş parçacığında (COM kuralı). Diğerleri PostMessage ile ister.
func webviewBaslat() error {
	wv.baslangic = make(chan error, 1)
	go webviewDongusu()
	select {
	case err := <-wv.baslangic:
		return err
	case <-time.After(5 * time.Second):
		return errors.New("WebView2 başlatılamadı (zaman aşımı)")
	}
}

func webviewDongusu() {
	runtime.LockOSThread()
	pCoInitializeEx.Call(0, 2) // COINIT_APARTMENTTHREADED
	hInst, _, _ := pGetModuleHandleW.Call(0)
	imlec, _, _ := pLoadCursor.Call(0, 32512)

	// Gizli komut penceresi
	ks, _ := syscall.UTF16PtrFromString("SlayerKomut")
	kwc := wndClassEx{LpszClassName: ks, HInstance: hInst}
	kwc.CbSize = uint32(unsafe.Sizeof(kwc))
	kwc.LpfnWndProc = syscall.NewCallback(func(hwnd, msg, wp, lp uintptr) uintptr {
		switch msg {
		case wmGoster:
			webviewGosterIc()
			return 0
		case wmKapat:
			if wv.hwnd != 0 {
				olay("pencere uygulama tarafından kapatıldı")
			}
			webviewKapatIc()
			return 0
		case wmIslem:
			pencereIslem(int(wp), int(lp))
			return 0
		}
		r, _, _ := pDefWindowProcW.Call(hwnd, msg, wp, lp)
		return r
	})
	pRegisterClassExW.Call(uintptr(unsafe.Pointer(&kwc)))
	wv.mesajHwnd, _, _ = pCreateWindowExW.Call(0, uintptr(unsafe.Pointer(ks)), 0, 0, 0, 0, 0, 0, ^uintptr(2) /* HWND_MESSAGE */, 0, hInst, 0)

	// Ana pencere sınıfı
	ps, _ := syscall.UTF16PtrFromString("SlayerPencere")
	ikonB, _, _ := pLoadImageW.Call(hInst, 1, 1 /* IMAGE_ICON */, 0, 0, 0x40 /* LR_DEFAULTSIZE */) // exe'deki simge (kaynak 1)
	if ikonB == 0 {
		ikonB = trayNid.HIcon
	}
	pwc := wndClassEx{LpszClassName: ps, HInstance: hInst, HIcon: ikonB, HIconSm: ikonB, HCursor: imlec}
	pwc.CbSize = uint32(unsafe.Sizeof(pwc))
	pwc.HbrBackground, _, _ = pCreateSolidBrush.Call(rgb(18, 19, 22))
	pwc.LpfnWndProc = syscall.NewCallback(webviewPencereProc)
	pRegisterClassExW.Call(uintptr(unsafe.Pointer(&pwc)))

	// WebView2 ortamını kur
	dll, err := webviewDLL()
	if err != nil {
		wv.baslangic <- err
		return
	}
	mod := syscall.NewLazyDLL(dll)
	olustur := mod.NewProc("CreateWebViewEnvironmentWithOptionsInternal")
	if olustur.Find() != nil {
		wv.baslangic <- errors.New("WebView2 sürümü uyumsuz")
		return
	}
	veri, _ := syscall.UTF16PtrFromString(filepath.Join(klasor(), "webview"))
	h := yeniIsleyici(func(hr, env uintptr) {
		if hr != 0 || env == 0 {
			wv.baslangic <- errors.New("WebView2 ortamı kurulamadı")
			return
		}
		comCagir(env, 1) // AddRef: saklıyoruz
		wv.env = env
		wv.hazir = true
		wv.baslangic <- nil
	})
	if r, _, _ := olustur.Call(1, 0, uintptr(unsafe.Pointer(veri)), 0, h); r != 0 {
		wv.baslangic <- errors.New("WebView2 başlatılamadı")
		return
	}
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

func webviewBoyutla() {
	if wv.controller == 0 || wv.hwnd == 0 {
		return
	}
	var r [4]int32
	pGetClientRect.Call(wv.hwnd, uintptr(unsafe.Pointer(&r)))
	comCagir(wv.controller, 6, uintptr(unsafe.Pointer(&r))) // put_Bounds (RECT, x64'te işaretçiyle)
}

// Arayüzden gelen pencere işlemleri (pencere iş parçacığında):
// 1 sürükle, 2 küçült, 3 büyüt/eski boyut, 4 kapat, 5 kenardan boyutlandır (yon: HTLEFT..HTBOTTOMRIGHT = 10..17)
func pencereIslem(islem, yon int) {
	h := wv.hwnd
	if h == 0 {
		return
	}
	switch islem {
	case 1:
		pReleaseCapture.Call()
		pSendMessageW.Call(h, 0x00A1 /* WM_NCLBUTTONDOWN */, 2 /* HTCAPTION */, 0)
	case 2:
		pShowWindow.Call(h, 6) // SW_MINIMIZE
	case 3:
		if z, _, _ := pIsZoomed.Call(h); z != 0 {
			pShowWindow.Call(h, 9) // SW_RESTORE
		} else {
			pShowWindow.Call(h, 3) // SW_MAXIMIZE
		}
	case 4:
		olay("pencere: kapat düğmesi")
		pPostMessage.Call(h, 0x0010 /* WM_CLOSE */, 0, 0)
	case 5:
		if yon >= 10 && yon <= 17 {
			pReleaseCapture.Call()
			pSendMessageW.Call(h, 0x00A1, uintptr(yon), 0)
		}
	}
}

func webviewPencereProc(hwnd, msg, wp, lp uintptr) uintptr {
	switch msg {
	case 0x0083: // WM_NCCALCSIZE: başlık çubuğu ve çerçeve yok, her yer bizim
		if wp == 1 {
			if z, _, _ := pIsZoomed.Call(hwnd); z != 0 { // ekranı kaplarken kenarlar taşmasın
				dpi, _, _ := pGetDpiForWindow.Call(hwnd)
				if dpi == 0 {
					dpi = 96
				}
				fx, _, _ := pGetSysMetricsDpi.Call(32 /* SM_CXFRAME */, dpi)
				fy, _, _ := pGetSysMetricsDpi.Call(33 /* SM_CYFRAME */, dpi)
				pb, _, _ := pGetSysMetricsDpi.Call(92 /* SM_CXPADDEDBORDER */, dpi)
				r := (*[4]int32)(unsafe.Pointer(lp))
				r[0] += int32(fx + pb)
				r[1] += int32(fy + pb)
				r[2] -= int32(fx + pb)
				r[3] -= int32(fy + pb)
			}
			return 0
		}
	case 0x0005: // WM_SIZE
		webviewBoyutla()
	case 0x0232: // WM_EXITSIZEMOVE: yeri ve boyutu hatırla
		pencereKonumKaydet(hwnd)
	case 0x02E0: // WM_DPICHANGED: Windows'un önerdiği boyuta geç
		r := (*[4]int32)(unsafe.Pointer(lp))
		pSetWindowPos.Call(hwnd, 0, uintptr(r[0]), uintptr(r[1]), uintptr(r[2]-r[0]), uintptr(r[3]-r[1]), 0x0004|0x0010)
		return 0
	case 0x0112: // WM_SYSCOMMAND
		if wp&0xFFF0 == 0xF060 { // SC_CLOSE: Alt+F4 ya da görev çubuğundan kapat
			olay("pencere: Alt+F4 / görev çubuğundan kapat")
		}
	case 0x0010: // WM_CLOSE: pencereyi kapat (uygulama tepside çalışmaya devam eder), belleği bırak
		olay("pencere kapandı")
		pencereKonumKaydet(hwnd)
		webviewKapatIc()
		return 0
	}
	r, _, _ := pDefWindowProcW.Call(hwnd, msg, wp, lp)
	return r
}

func pencereKonumKaydet(hwnd uintptr) {
	if i, _, _ := pIsIconic.Call(hwnd); i != 0 {
		return
	}
	if z, _, _ := pIsZoomed.Call(hwnd); z != 0 {
		return
	}
	var r [4]int32
	pGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&r)))
	k := [4]int{int(r[0]), int(r[1]), int(r[2] - r[0]), int(r[3] - r[1])}
	if k[2] < 200 || k[3] < 200 {
		return
	}
	ayarMu.Lock()
	if ayar.Pencere != k {
		ayar.Pencere = k
		ayarKaydet()
	}
	ayarMu.Unlock()
}

func webviewGosterIc() {
	if wv.hwnd != 0 { // açık: öne getir
		if i, _, _ := pIsIconic.Call(wv.hwnd); i != 0 {
			pShowWindow.Call(wv.hwnd, 9)
		}
		pSetForegroundWin.Call(wv.hwnd)
		return
	}
	ayarMu.Lock()
	k := ayar.Pencere
	ayarMu.Unlock()
	x, y, w, h := int32(-2147483648), int32(0), int32(0), int32(0) // CW_USEDEFAULT
	if k[2] > 200 && k[3] > 200 {
		x, y, w, h = int32(k[0]), int32(k[1]), int32(k[2]), int32(k[3])
	}
	ps, _ := syscall.UTF16PtrFromString("SlayerPencere")
	ad, _ := syscall.UTF16PtrFromString("Slayer Control Center")
	hInst, _, _ := pGetModuleHandleW.Call(0)
	hwnd, _, _ := pCreateWindowExW.Call(0, uintptr(unsafe.Pointer(ps)), uintptr(unsafe.Pointer(ad)), 0x00CF0000 /* WS_OVERLAPPEDWINDOW */, uintptr(x), uintptr(y), uintptr(w), uintptr(h), 0, 0, hInst, 0)
	if hwnd == 0 {
		return
	}
	if k[2] <= 200 { // ilk açılış: ekran ölçeğine göre varsayılan boyut
		g, y := pencereBoyutu(hwnd)
		pSetWindowPos.Call(hwnd, 0, 0, 0, uintptr(g), uintptr(y), 0x0002|0x0004)
	}
	// Koyu tema, yuvarlak köşeler (Windows 11); çerçeveyi yeniden hesaplat (başlık çubuğu kalksın)
	if pDwmSetWindowAttr.Find() == nil {
		bir, yuvarlak := int32(1), int32(2)
		pDwmSetWindowAttr.Call(hwnd, 20 /* DWMWA_USE_IMMERSIVE_DARK_MODE */, uintptr(unsafe.Pointer(&bir)), 4)
		pDwmSetWindowAttr.Call(hwnd, 33 /* DWMWA_WINDOW_CORNER_PREFERENCE */, uintptr(unsafe.Pointer(&yuvarlak)), 4)
	}
	pSetWindowPos.Call(hwnd, 0, 0, 0, 0, 0, 0x0027 /* NOSIZE|NOMOVE|NOZORDER|FRAMECHANGED */)
	wv.hwnd = hwnd
	olay("pencere açıldı")
	pShowWindow.Call(hwnd, 5)
	pSetForegroundWin.Call(hwnd)
	ch := yeniIsleyici(func(hr, ctrl uintptr) {
		if hr != 0 || ctrl == 0 || wv.hwnd != hwnd {
			return
		}
		comCagir(ctrl, 1) // AddRef
		wv.controller = ctrl
		var w uintptr
		comCagir(ctrl, 25, uintptr(unsafe.Pointer(&w))) // get_CoreWebView2
		wv.webview = w
		webviewBoyutla()
		u, _ := syscall.UTF16PtrFromString(wv.adres)
		comCagir(w, 5, uintptr(unsafe.Pointer(u))) // Navigate
	})
	comCagir(wv.env, 3, hwnd, ch) // CreateCoreWebView2Controller
}

// Pencereyi kapat ve WebView'i bırak (bellek geri gelir); uygulama tepside çalışır
func webviewKapatIc() {
	if wv.controller != 0 {
		comCagir(wv.controller, 24) // Close
		comCagir(wv.controller, 2)  // Release
	}
	wv.controller, wv.webview = 0, 0
	if wv.hwnd != 0 {
		h := wv.hwnd
		wv.hwnd = 0
		pDestroyWindow.Call(h)
	}
}

// Diğer iş parçacıklarından çağrılır
func webviewGoster(adres string) bool {
	if !wv.hazir || wv.mesajHwnd == 0 {
		return false
	}
	wv.adres = adres
	pPostMessage.Call(wv.mesajHwnd, wmGoster, 0, 0)
	return true
}

// /api/pencere: arayüzün kendi başlık çubuğundan gelen istek
func pencereIstegi(islem string, yon int) {
	if !wv.hazir || wv.mesajHwnd == 0 {
		return
	}
	no := map[string]int{"surukle": 1, "kucult": 2, "buyut": 3, "kapat": 4, "boyut": 5}[islem]
	if no == 0 {
		return
	}
	pPostMessage.Call(wv.mesajHwnd, wmIslem, uintptr(no), uintptr(yon))
}
