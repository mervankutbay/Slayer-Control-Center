//go:build windows

// 🖥️ Özet ekranı: her zaman üstte duran, yarı saydam, sürüklenebilir küçük pencere.
// Mod, FPS, işlemci/ekran kartı sıcaklığı ve kullanımı, VRAM, RAM, fanlar, ısı sınırı, pil ve saat.
// ⚙ çarkından hangi satırların görüneceği seçilir; ⏺ düğmesi oyun kaydını başlatır/bitirir (kayit.go).
// İkinci ekrana koyup oyunda bakmak için.
package main

import (
	"fmt"
	"math"
	"runtime"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

var (
	gdi32                 = syscall.NewLazyDLL("gdi32.dll")
	pCreateFontW          = gdi32.NewProc("CreateFontW")
	pSelectObject         = gdi32.NewProc("SelectObject")
	pDeleteObject         = gdi32.NewProc("DeleteObject")
	pSetTextColor         = gdi32.NewProc("SetTextColor")
	pSetBkMode            = gdi32.NewProc("SetBkMode")
	pTextOutW             = gdi32.NewProc("TextOutW")
	pCreateSolidBrush     = gdi32.NewProc("CreateSolidBrush")
	pCreateRoundRectRgn   = gdi32.NewProc("CreateRoundRectRgn")
	pCreateCompatibleDC   = gdi32.NewProc("CreateCompatibleDC")
	pCreateCompatibleBmp  = gdi32.NewProc("CreateCompatibleBitmap")
	pBitBlt               = gdi32.NewProc("BitBlt")
	pDeleteDC             = gdi32.NewProc("DeleteDC")
	pEllipse              = gdi32.NewProc("Ellipse")
	pGetStockObject       = gdi32.NewProc("GetStockObject")
	pBeginPaint           = user32.NewProc("BeginPaint")
	pEndPaint             = user32.NewProc("EndPaint")
	pFillRect             = user32.NewProc("FillRect")
	pInvalidateRect       = user32.NewProc("InvalidateRect")
	pSetLayeredAttr       = user32.NewProc("SetLayeredWindowAttributes")
	pSetWindowRgn         = user32.NewProc("SetWindowRgn")
	pScreenToClient       = user32.NewProc("ScreenToClient")
	pSetProcessDpiAwareCt = user32.NewProc("SetProcessDpiAwarenessContext")

	ozetHwnd  uintptr
	ozetKomut uintptr // özet iş parçacığına komut için gizli pencere
	ozetMu    sync.Mutex
	ozetVeri  ozetBilgi
	ozetFont  [3]uintptr // normal, kalın, simge
	ozetDpi   uintptr    = 96
)

const (
	wmOzetGoster = 0x8000 + 0x1F // wp: 1 göster, 0 gizle
	wmOzetYenile = 0x8000 + 0x1E // satırlar değişti: boyutu yeniden hesapla
)

type ozetBilgi struct {
	mod                    string
	cpuC, gpuC             int
	cpuY, gpuY, gpuW, cpuW float64
	cpuGHz                 float64
	vramKul, vramTop       float64 // MB
	ramKul, ramTop         float64 // GB
	fan1, fan2             int
	sinir                  string
	tamam                  bool
	fpsAcik, fpsVar        bool
	fps                    fpsSonuc
	pil                    int
	pilVar, prizde         bool
}

// Seçilebilen satırlar (⚙ menüsü). "saat" başlık satırının sağında görünür.
var ozetSatirlari = []struct{ kod, ad string }{
	{"fps", "FPS"}, {"cpu", "CPU"}, {"gpu", "GPU"}, {"vram", "VRAM"}, {"ram", "RAM"},
	{"fan", "Fan"}, {"sinir", "Sınır"}, {"pil", "Pil"}, {"saat", "Saat"},
}

const (
	ozetGen, ozetSatir, ozetUstBos = 300, 24, 12
	kolon1, kolon2, kolon3         = 16, 66, 150
	kayitX, kayitY                 = 258, ozetUstBos + 12 // ⏺ düğmesinin merkezi
	carkX                          = 274                  // ⚙ çarkının solu
)

func olc(v int) int32 { return int32(v * int(ozetDpi) / 96) }

func rgb(r, g, b int) uintptr { return uintptr(r | g<<8 | b<<16) }

func isiRenk(c int) uintptr {
	switch {
	case c >= 85:
		return rgb(255, 77, 77)
	case c >= 75:
		return rgb(255, 176, 112)
	}
	return rgb(236, 236, 240)
}

func sayiAl(v any) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case int:
		return float64(x)
	}
	return 0
}

// Veriyi arka planda topla (pencereyi kilitlemesin). Özet ekranı ve kayıt kapalıyken hiçbir şey ölçmez.
func ozetVeriDongusu() {
	sonIpucu := time.Time{}
	for {
		ozetMu.Lock()
		acik := ozetHwnd != 0
		ozetMu.Unlock()
		kayitta, _ := kayitAktif()
		// FPS ölçümü (ETW) sadece gerektiğinde açık: özet ekranında FPS satırı görünürken ya da kayıtta
		ayarMu.Lock()
		fpsGerek := (acik && ayar.OzetFPS) || kayitta || profAktif != nil // oyun profili açıkken: oturum kaydı için
		ayarMu.Unlock()
		oaMu.Lock()
		fpsGerek = fpsGerek || otoFpsBiz // otomatik ayar maçı FPS'ten izliyor: kapatma
		oaMu.Unlock()
		if fpsGerek && !fpsAcikMi() {
			fpsBaslat()
		} else if !fpsGerek && fpsAcikMi() {
			fpsDurdur()
		}
		if !acik && !kayitta {
			time.Sleep(time.Second)
			continue
		}
		sonIstekMu.Lock()
		sonIstek = time.Now() // PowerShell yardımcısı kapanmasın
		sonIstekMu.Unlock()
		d := durum()
		b := ozetBilgi{cpuW: -1}
		if ec, ok := d["ec"].(map[string]any); ok {
			if t, _ := ec["ok"].(bool); t {
				b.tamam = true
				b.cpuC, b.gpuC = ecSayi(ec, "cpuIsi"), ecSayi(ec, "gpuIsi")
				if f, ok := ec["fan"].([]any); ok && len(f) == 2 {
					b.fan1, b.fan2 = int(sayiAl(f[0])), int(sayiAl(f[1]))
				}
			}
		}
		b.cpuY = sayiAl(d["cpu"])
		if g, ok := d["gpu"].(map[string]any); ok {
			if v, _ := g["var"].(bool); v {
				b.gpuY, b.gpuW = sayiAl(g["kullanim"]), sayiAl(g["guc"])
				b.vramKul, b.vramTop = sayiAl(g["vramKul"]), sayiAl(g["vramTop"])
			}
		}
		b.cpuW = sayiAl(d["cpuW"])
		b.ramTop = sayiAl(d["ramGB"])
		b.ramKul = b.ramTop * sayiAl(d["ram"]) / 100
		if s, ok := d["sinir"].(map[string]any); ok {
			b.cpuGHz = sayiAl(s["mhz"]) / 1000
		}
		b.pil, b.prizde, b.pilVar = pilDurumu()
		b.fpsAcik = fpsAcikMi()
		if b.fpsAcik {
			b.fps, b.fpsVar = fpsOlc()
		}
		if m, ok := modlar[fmt.Sprint(d["mod"])]; ok {
			b.mod = m.Ad
		}
		if s, ok := d["sinir"].(map[string]any); ok {
			h := int(sayiAl(s["hedefAyar"]))
			switch {
			case h == 0:
				b.sinir = "kapalı"
			case sayiAl(s["sinirMHz"]) > 0:
				b.sinir = fmt.Sprintf("%d °C · %.1f GHz'e kıstı", h, sayiAl(s["sinirMHz"])/1000)
			default:
				b.sinir = fmt.Sprintf("%d °C · serbest", h)
			}
		}
		kayitEkle(b)
		ozetMu.Lock()
		ozetVeri = b
		h := ozetHwnd
		ozetMu.Unlock()
		if h != 0 {
			pInvalidateRect.Call(h, 0, 0)
		}
		if time.Since(sonIpucu) > 5*time.Second {
			trayIpucu()
			sonIpucu = time.Now()
		}
		time.Sleep(time.Second)
	}
}

func ozetFontKur() {
	for _, f := range ozetFont {
		if f != 0 {
			pDeleteObject.Call(f)
		}
	}
	ad, _ := syscall.UTF16PtrFromString("Segoe UI")
	for i, kalin := range []uintptr{400, 700} {
		f, _, _ := pCreateFontW.Call(uintptr(uint32(-olc(15))), 0, 0, 0, kalin, 0, 0, 0, 1, 0, 0, 5 /* CLEARTYPE */, 0, uintptr(unsafe.Pointer(ad)))
		ozetFont[i] = f
	}
	sembol, _ := syscall.UTF16PtrFromString("Segoe UI Symbol")
	ozetFont[2], _, _ = pCreateFontW.Call(uintptr(uint32(-olc(17))), 0, 0, 0, 400, 0, 0, 0, 1, 0, 0, 5, 0, uintptr(unsafe.Pointer(sembol)))
}

func ozetYukseklik() int { return ozetUstBos*2 + ozetSatir*(1+len(ozetGorunenler())) }

func ozetBoyutla(h uintptr) {
	w, y := olc(ozetGen), olc(ozetYukseklik())
	pSetWindowPos.Call(h, ^uintptr(0) /* HWND_TOPMOST */, 0, 0, uintptr(w), uintptr(y), 0x0002|0x0010) // NOMOVE|NOACTIVATE
	rgn, _, _ := pCreateRoundRectRgn.Call(0, 0, uintptr(w+1), uintptr(y+1), uintptr(olc(16)), uintptr(olc(16)))
	pSetWindowRgn.Call(h, rgn, 1)
}

func yaz(dc uintptr, x, y int, metin string, renk uintptr, font int) {
	pSelectObject.Call(dc, ozetFont[font])
	pSetTextColor.Call(dc, renk)
	u, _ := syscall.UTF16FromString(metin)
	pTextOutW.Call(dc, uintptr(olc(x)), uintptr(olc(y)), uintptr(unsafe.Pointer(&u[0])), uintptr(len(u)-1))
}

func ozetCiz(hwnd uintptr) {
	var ps [72]byte
	hdc, _, _ := pBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps[0])))
	w, y := olc(ozetGen), olc(ozetYukseklik())
	mdc, _, _ := pCreateCompatibleDC.Call(hdc)
	bmp, _, _ := pCreateCompatibleBmp.Call(hdc, uintptr(w), uintptr(y))
	eski, _, _ := pSelectObject.Call(mdc, bmp)
	dikdortgen := func(r [4]int32, renk uintptr) {
		f, _, _ := pCreateSolidBrush.Call(renk)
		pFillRect.Call(mdc, uintptr(unsafe.Pointer(&r)), f)
		pDeleteObject.Call(f)
	}
	dikdortgen([4]int32{0, 0, w, y}, rgb(18, 19, 22))
	dikdortgen([4]int32{0, olc(14), olc(3), y - olc(14)}, rgb(255, 122, 26)) // solda turuncu şerit
	pSetBkMode.Call(mdc, 1)                                                  // TRANSPARENT

	ozetMu.Lock()
	b := ozetVeri
	ozetMu.Unlock()
	soluk, beyaz, turuncu, yesil, kirmizi := rgb(141, 143, 153), rgb(236, 236, 240), rgb(255, 122, 26), rgb(126, 231, 135), rgb(255, 77, 77)
	sat := func(i int) int { return ozetUstBos + i*ozetSatir }

	// Başlık satırı: mod · (saat ya da kayıt durumu) · ⏺ · ⚙
	mod := b.mod
	if mod == "" {
		mod = "Mod okunuyor…"
	}
	yaz(mdc, kolon1, sat(0), mod, turuncu, 1)
	kayitta, sure := kayitAktif()
	if !kayitta && ptKayitta() { // Performans Testi kaydı
		kayitta, sure = true, ptKayitSuresi()
	}
	switch {
	case kayitta && sure < 0:
		yaz(mdc, 170, sat(0), fmt.Sprintf("BAŞLIYOR %d", int(math.Ceil(-sure.Seconds()))), rgb(255, 176, 112), 1)
	case kayitta:
		s := int(sure.Seconds())
		yaz(mdc, 170, sat(0), fmt.Sprintf("KAYIT %d:%02d", s/60, s%60), kirmizi, 1)
	case !ozetGizliMi("saat"):
		yaz(mdc, 196, sat(0), time.Now().Format("15:04"), soluk, 0)
	}
	{ // ⏺ düğmesi
		renk := rgb(200, 60, 60)
		if kayitta {
			renk = kirmizi
		}
		f, _, _ := pCreateSolidBrush.Call(renk)
		eskiF, _, _ := pSelectObject.Call(mdc, f)
		eskiK, _, _ := pSelectObject.Call(mdc, func() uintptr { p, _, _ := pGetStockObject.Call(8 /* NULL_PEN */); return p }())
		r := 6
		pEllipse.Call(mdc, uintptr(olc(kayitX-r)), uintptr(olc(kayitY-r)), uintptr(olc(kayitX+r)), uintptr(olc(kayitY+r)))
		pSelectObject.Call(mdc, eskiK)
		pSelectObject.Call(mdc, eskiF)
		pDeleteObject.Call(f)
	}
	yaz(mdc, carkX, sat(0)-2, "⚙", soluk, 2)

	if !b.tamam {
		yaz(mdc, kolon1, sat(1), "Kontrol çipi okunuyor…", soluk, 0)
	} else {
		for i, kod := range ozetGorunenler() {
			s := sat(i + 1)
			switch kod {
			case "fps":
				yaz(mdc, kolon1, s, "FPS", soluk, 0)
				if b.fpsVar {
					yaz(mdc, kolon2, s, fmt.Sprintf("%d", int(math.Round(b.fps.fps))), yesil, 1)
					yaz(mdc, kolon3, s, fmt.Sprintf("%.1f ms · %%1 %d", b.fps.ms, int(math.Round(b.fps.dusuk))), beyaz, 0)
				} else {
					yaz(mdc, kolon2, s, "oyun bekleniyor", soluk, 0)
				}
			case "cpu":
				ek := ""
				if b.cpuGHz > 0 {
					ek += fmt.Sprintf(" · %.1f GHz", b.cpuGHz)
				}
				if b.cpuW >= 0 {
					ek += fmt.Sprintf(" · %d W", int(math.Round(b.cpuW)))
				}
				yaz(mdc, kolon1, s, "CPU", soluk, 0)
				yaz(mdc, kolon2, s, fmt.Sprintf("%d °C", b.cpuC), isiRenk(b.cpuC), 1)
				yaz(mdc, kolon3-20, s, fmt.Sprintf("%%%d%s", int(math.Round(b.cpuY)), ek), beyaz, 0)
			case "gpu":
				yaz(mdc, kolon1, s, "GPU", soluk, 0)
				yaz(mdc, kolon2, s, fmt.Sprintf("%d °C", b.gpuC), isiRenk(b.gpuC), 1)
				yaz(mdc, kolon3-20, s, fmt.Sprintf("%%%d · %d W", int(math.Round(b.gpuY)), int(math.Round(b.gpuW))), beyaz, 0)
			case "vram":
				yaz(mdc, kolon1, s, "VRAM", soluk, 0)
				yaz(mdc, kolon2, s, fmt.Sprintf("%.1f / %.0f GB", b.vramKul/1024, b.vramTop/1024), beyaz, 0)
			case "ram":
				yaz(mdc, kolon1, s, "RAM", soluk, 0)
				yaz(mdc, kolon2, s, fmt.Sprintf("%.1f / %.0f GB", b.ramKul, b.ramTop), beyaz, 0)
			case "fan":
				yaz(mdc, kolon1, s, "Fan", soluk, 0)
				yaz(mdc, kolon2, s, fmt.Sprintf("%d / %d RPM", b.fan1, b.fan2), beyaz, 0)
			case "sinir":
				yaz(mdc, kolon1, s, "Sınır", soluk, 0)
				yaz(mdc, kolon2, s, b.sinir, beyaz, 0)
			case "pil":
				m := fmt.Sprintf("%%%d", b.pil)
				if b.prizde {
					m += " · prizde"
				}
				yaz(mdc, kolon1, s, "Pil", soluk, 0)
				yaz(mdc, kolon2, s, m, beyaz, 0)
			}
		}
	}
	pBitBlt.Call(hdc, 0, 0, uintptr(w), uintptr(y), mdc, 0, 0, 0x00CC0020) // SRCCOPY
	pSelectObject.Call(mdc, eski)
	pDeleteObject.Call(bmp)
	pDeleteDC.Call(mdc)
	pEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps[0])))
}

// Fare özet ekranının neresinde: 1 ⏺, 2 ⚙, 0 başka yer (sürükleme)
func ozetDugme(hwnd uintptr, ekranX, ekranY int32) int {
	n := struct{ X, Y int32 }{ekranX, ekranY}
	pScreenToClient.Call(hwnd, uintptr(unsafe.Pointer(&n)))
	if n.Y < olc(ozetUstBos) || n.Y > olc(ozetUstBos+ozetSatir) {
		return 0
	}
	switch {
	case n.X >= olc(kayitX-10) && n.X < olc(kayitX+9):
		return 1
	case n.X >= olc(carkX-2) && n.X < olc(ozetGen):
		return 2
	}
	return 0
}

func ozetMenu(hwnd uintptr) {
	m, _, _ := pCreatePopupMenu.Call()
	for _, x := range []struct {
		id uintptr
		t  string
	}{{1, "Slayer Control Center'ı aç"}, {2, "Özet ekranını gizle"}, {3, "FPS"}} {
		p, _ := syscall.UTF16PtrFromString(x.t)
		bayrak := uintptr(0)
		if x.id == 3 {
			ayarMu.Lock()
			if ayar.OzetFPS {
				bayrak = mfIsaretli
			}
			ayarMu.Unlock()
		}
		pAppendMenuW.Call(m, bayrak, x.id, uintptr(unsafe.Pointer(p)))
	}
	var n struct{ X, Y int32 }
	pGetCursorPos.Call(uintptr(unsafe.Pointer(&n)))
	pSetForegroundWnd.Call(hwnd)
	sec, _, _ := pTrackPopupMenu.Call(m, tpmReturn, uintptr(n.X), uintptr(n.Y), 0, hwnd, 0)
	pDestroyMenu.Call(m)
	switch sec {
	case 1:
		go pencereGoster()
	case 2:
		go ozetAyarla(false)
	case 3:
		ayarMu.Lock()
		ac := !ayar.OzetFPS
		ayarMu.Unlock()
		go ozetFPSAyarla(ac)
	}
}

func ozetKonumKaydet(hwnd uintptr) {
	var r [4]int32
	pGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&r)))
	ayarMu.Lock()
	ayar.OzetX, ayar.OzetY, ayar.OzetKonum = int(r[0]), int(r[1]), true
	ayarKaydet()
	ayarMu.Unlock()
}

// Ayarı değiştir ve pencereyi aç/kapat
func ozetAyarla(ac bool) {
	ayarMu.Lock()
	ayar.Ozet = ac
	ayarKaydet()
	ayarMu.Unlock()
	ozetGoster(ac)
}

func ozetGoster(ac bool) {
	if ozetKomut == 0 {
		return
	}
	g := uintptr(0)
	if ac {
		g = 1
	}
	pPostMessageW.Call(ozetKomut, wmOzetGoster, g, 0)
}

func ozetAcikMi() bool {
	ayarMu.Lock()
	defer ayarMu.Unlock()
	return ayar.Ozet
}

// Özet iş parçacığında: pencereyi oluştur / yok et
func ozetGosterIc(ac bool, hInst uintptr, sinif, ad *uint16) {
	ozetMu.Lock()
	h := ozetHwnd
	ozetMu.Unlock()
	if ac && h == 0 {
		ayarMu.Lock()
		x, y, var_ := ayar.OzetX, ayar.OzetY, ayar.OzetKonum
		ayarMu.Unlock()
		if !var_ {
			x, y = 40, 40
		}
		// WS_EX_TOPMOST | WS_EX_TOOLWINDOW (görev çubuğunda görünmesin) | WS_EX_LAYERED | WS_EX_NOACTIVATE
		h, _, _ = pCreateWindowExW.Call(0x8|0x80|0x80000|0x08000000, uintptr(unsafe.Pointer(sinif)), uintptr(unsafe.Pointer(ad)), 0x80000000 /* WS_POPUP */, uintptr(int32(x)), uintptr(int32(y)), 10, 10, 0, 0, hInst, 0)
		if h == 0 {
			return
		}
		if pGetDpiForWindow.Find() == nil {
			if d, _, _ := pGetDpiForWindow.Call(h); d > 0 {
				ozetDpi = d
			}
		}
		ozetFontKur()
		pSetLayeredAttr.Call(h, 0, 222, 2) // LWA_ALPHA: yarı saydam
		ozetBoyutla(h)
		pShowWindow.Call(h, 4) // SW_SHOWNOACTIVATE
		ozetMu.Lock()
		ozetHwnd = h
		ozetMu.Unlock()
		olay("özet ekranı açıldı")
	} else if !ac && h != 0 {
		olay("özet ekranı kapandı")
		ozetMu.Lock()
		ozetHwnd = 0
		ozetMu.Unlock()
		pDestroyWindow.Call(h)
	}
}

// Pencere iş parçacığı: mesajları bekler (boşta işlemciyi hiç uyandırmaz)
func ozetDongusu() {
	runtime.LockOSThread()
	hInst, _, _ := pGetModuleHandleW.Call(0)
	sinif, _ := syscall.UTF16PtrFromString("SlayerOzet")
	ad, _ := syscall.UTF16PtrFromString("Slayer Özet")
	wc := wndClassEx{LpszClassName: sinif, HInstance: hInst, HIcon: trayNid.HIcon, HIconSm: trayNid.HIcon}
	wc.CbSize = uint32(unsafe.Sizeof(wc))
	wc.HCursor, _, _ = pLoadCursor.Call(0, 32512 /* IDC_ARROW */)
	wc.LpfnWndProc = syscall.NewCallback(func(hwnd, msg, wp, lp uintptr) uintptr {
		switch msg {
		case 0x000F: // WM_PAINT
			ozetCiz(hwnd)
			return 0
		case 0x0014: // WM_ERASEBKGND: titreme olmasın
			return 1
		case 0x0084: // WM_NCHITTEST: düğmeler dışında her yerinden tutup sürükle
			if ozetDugme(hwnd, int32(int16(lp&0xFFFF)), int32(int16((lp>>16)&0xFFFF))) != 0 {
				return 1 // HTCLIENT
			}
			return 2 // HTCAPTION
		case 0x0202: // WM_LBUTTONUP: ⏺ ya da ⚙
			var n struct{ X, Y int32 }
			pGetCursorPos.Call(uintptr(unsafe.Pointer(&n)))
			switch ozetDugme(hwnd, n.X, n.Y) {
			case 1:
				if k, _ := kayitAktif(); k { // Slayer'ın kendi (eski) kaydı sürüyorsa onu bitir
					go kayitDurdurVeGoster()
				} else if !ptKayitDegistir() { // Performans Testi yoksa eski kayıt
					go kayitBaslat()
				}
				pInvalidateRect.Call(hwnd, 0, 0)
			case 2:
				ozetAyarMenusu(hwnd)
			}
			return 0
		case 0x00A5: // WM_NCRBUTTONUP: sağ tık menüsü
			ozetMenu(hwnd)
			return 0
		case 0x00A3: // WM_NCLBUTTONDBLCLK: çift tık → ana pencere
			go pencereGoster()
			return 0
		case 0x0232: // WM_EXITSIZEMOVE: yeri hatırla
			ozetKonumKaydet(hwnd)
			return 0
		case 0x02E0: // WM_DPICHANGED: başka ölçekli ekrana geçti
			ozetDpi = wp & 0xFFFF
			ozetFontKur()
			ozetBoyutla(hwnd)
			pInvalidateRect.Call(hwnd, 0, 0)
			return 0
		case wmOzetYenile:
			ozetBoyutla(hwnd)
			pInvalidateRect.Call(hwnd, 0, 0)
			return 0
		}
		r, _, _ := pDefWindowProcW.Call(hwnd, msg, wp, lp)
		return r
	})
	pRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))

	// Komut penceresi (görünmez): göster/gizle istekleri buraya gelir
	ks, _ := syscall.UTF16PtrFromString("SlayerOzetKomut")
	kwc := wndClassEx{LpszClassName: ks, HInstance: hInst}
	kwc.CbSize = uint32(unsafe.Sizeof(kwc))
	kwc.LpfnWndProc = syscall.NewCallback(func(hwnd, msg, wp, lp uintptr) uintptr {
		if msg == wmOzetGoster {
			ozetGosterIc(wp == 1, hInst, sinif, ad)
			return 0
		}
		r, _, _ := pDefWindowProcW.Call(hwnd, msg, wp, lp)
		return r
	})
	pRegisterClassExW.Call(uintptr(unsafe.Pointer(&kwc)))
	ozetKomut, _, _ = pCreateWindowExW.Call(0, uintptr(unsafe.Pointer(ks)), 0, 0, 0, 0, 0, 0, ^uintptr(2) /* HWND_MESSAGE */, 0, hInst, 0)

	go ozetVeriDongusu()
	if ozetAcikMi() {
		ozetGosterIc(true, hInst, sinif, ad)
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

// Netlik: ekran ölçeğini kendimiz uygulayalım (yoksa Windows özet ekranını bulanık büyütür)
func dpiFarkinda() {
	if pSetProcessDpiAwareCt.Find() == nil {
		pSetProcessDpiAwareCt.Call(uintptr(^uintptr(3))) // DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 (-4)
	}
}

// FPS satırını aç/kapat (FPS ölçümü de onunla açılır/kapanır)
func ozetFPSAyarla(ac bool) {
	ayarMu.Lock()
	ayar.OzetFPS = ac
	ayarKaydet()
	ayarMu.Unlock()
	ozetMu.Lock()
	h := ozetHwnd
	ozetMu.Unlock()
	if h != 0 {
		pPostMessageW.Call(h, wmOzetYenile, 0, 0)
	}
	taze()
}

// Pil yüzdesi, prizde mi, pil var mı
func pilDurumu() (int, bool, bool) {
	d := gucDurumu()
	yuzde := int(d.PilYuzde)
	return yuzde, d.ACLine == 1, yuzde <= 100 && d.Pil&128 == 0
}

func ozetGizliMi(kod string) bool {
	ayarMu.Lock()
	defer ayarMu.Unlock()
	return ayar.OzetGizli[kod]
}

// Görünen satırlar (başlık ve saat hariç, sırasıyla)
func ozetGorunenler() []string {
	ayarMu.Lock()
	defer ayarMu.Unlock()
	var l []string
	for _, s := range ozetSatirlari {
		switch {
		case s.kod == "saat":
		case s.kod == "fps":
			if ayar.OzetFPS {
				l = append(l, s.kod)
			}
		case !ayar.OzetGizli[s.kod]:
			l = append(l, s.kod)
		}
	}
	return l
}

// ⚙ menüsü: hangi satırlar görünsün
func ozetAyarMenusu(hwnd uintptr) {
	m, _, _ := pCreatePopupMenu.Call()
	ayarMu.Lock()
	for i, s := range ozetSatirlari {
		acik := !ayar.OzetGizli[s.kod]
		if s.kod == "fps" {
			acik = ayar.OzetFPS
		}
		bayrak := uintptr(0)
		if acik {
			bayrak = mfIsaretli
		}
		p, _ := syscall.UTF16PtrFromString(s.ad)
		pAppendMenuW.Call(m, bayrak, uintptr(i+1), uintptr(unsafe.Pointer(p)))
	}
	ayarMu.Unlock()
	pAppendMenuW.Call(m, mfAyrac, 0, 0)
	p, _ := syscall.UTF16PtrFromString("Özet ekranını gizle")
	pAppendMenuW.Call(m, 0, 10, uintptr(unsafe.Pointer(p)))
	var n struct{ X, Y int32 }
	pGetCursorPos.Call(uintptr(unsafe.Pointer(&n)))
	pSetForegroundWnd.Call(hwnd)
	sec, _, _ := pTrackPopupMenu.Call(m, tpmReturn, uintptr(n.X), uintptr(n.Y), 0, hwnd, 0)
	pDestroyMenu.Call(m)
	switch {
	case sec == 10:
		go ozetAyarla(false)
	case sec >= 1 && int(sec) <= len(ozetSatirlari):
		kod := ozetSatirlari[sec-1].kod
		if kod == "fps" {
			ayarMu.Lock()
			ac := !ayar.OzetFPS
			ayarMu.Unlock()
			go ozetFPSAyarla(ac)
			return
		}
		ayarMu.Lock()
		if ayar.OzetGizli == nil {
			ayar.OzetGizli = map[string]bool{}
		}
		if ayar.OzetGizli[kod] {
			delete(ayar.OzetGizli, kod)
		} else {
			ayar.OzetGizli[kod] = true
		}
		ayarKaydet()
		ayarMu.Unlock()
		ozetBoyutla(hwnd)
		pInvalidateRect.Call(hwnd, 0, 0)
	}
}

// ⏺ ikinci kez: kaydı bitir, rapor çıktıysa ana pencereyi aç (arayüz yeni raporu kendiliğinden gösterir)
func kayitDurdurVeGoster() {
	if id := kayitBitir(); id != "" {
		taze()
		pencereGoster()
	}
}
