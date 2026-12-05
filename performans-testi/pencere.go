//go:build windows

// 🖥️ Küçük pencere: her zaman üstte, yarı saydam, sürüklenebilir. Canlı FPS, işlemci (en yoğun çekirdek / oyunun
// iş parçacığı), ekran kartı, VRAM, RAM ve kaydın durumu. ⏺ düğmesi ya da Ctrl+Shift+R kaydı başlatır/bitirir.
// Sağ tık: Raporlar klasörünü aç / Kapat.
package main

import (
	"fmt"
	"math"
	"runtime"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"
)

const (
	pGen, pSatir, pUst = 330, 24, 12
	satirSay           = 7 // başlık, FPS, CPU, GPU, VRAM, RAM, durum
	dugmeX, dugmeY     = 306, pUst + 12
	wmYenile           = 0x8000 + 1
	wmDegistir         = 0x8000 + 2 // Slayer'ın ⏺ düğmesi
	kisayolID          = 1
)

var (
	anaHwnd       uintptr
	acilistaKayit bool    // --kayit ile açıldı
	dpi           uintptr = 96
	font          [2]uintptr

	canli    ornek // ekranda gösterilen son ölçüm
	canliFPS bool
	canliMu  = make(chan struct{}, 1)
)

func kilit()                  { canliMu <- struct{}{} }
func birak()                  { <-canliMu }
func olc(v int) int32         { return int32(v * int(dpi) / 96) }
func rgb(r, g, b int) uintptr { return uintptr(r | g<<8 | b<<16) }

func pencereYenile() {
	if anaHwnd != 0 {
		pInvalidateRect.Call(anaHwnd, 0, 0)
	}
}

func fontKur() {
	for _, f := range font {
		if f != 0 {
			pDeleteObject.Call(f)
		}
	}
	for i, k := range []uintptr{400, 700} {
		font[i], _, _ = pCreateFontW.Call(uintptr(uint32(-olc(15))), 0, 0, 0, k, 0, 0, 0, 1, 0, 0, 5, 0, uintptr(unsafe.Pointer(u16("Segoe UI"))))
	}
}

func boyutla(h uintptr) {
	w, y := olc(pGen), olc(pUst*2+pSatir*satirSay)
	pSetWindowPos.Call(h, ^uintptr(0) /* TOPMOST */, 0, 0, uintptr(w), uintptr(y), 0x0002|0x0010)
	rgn, _, _ := pCreateRoundRectRgn.Call(0, 0, uintptr(w+1), uintptr(y+1), uintptr(olc(16)), uintptr(olc(16)))
	pSetWindowRgn.Call(h, rgn, 1)
}

func yaz(dc uintptr, x, y int, m string, renk uintptr, kalin bool) {
	f := font[0]
	if kalin {
		f = font[1]
	}
	pSelectObject.Call(dc, f)
	pSetTextColor.Call(dc, renk)
	u, _ := syscall.UTF16FromString(m)
	pTextOutW.Call(dc, uintptr(olc(x)), uintptr(olc(y)), uintptr(unsafe.Pointer(&u[0])), uintptr(len(u)-1))
}

func ciz(hwnd uintptr) {
	var ps [72]byte
	hdc, _, _ := pBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps[0])))
	w, y := olc(pGen), olc(pUst*2+pSatir*satirSay)
	mdc, _, _ := pCreateCompatibleDC.Call(hdc)
	bmp, _, _ := pCreateCompatibleBitmap.Call(hdc, uintptr(w), uintptr(y))
	eski, _, _ := pSelectObject.Call(mdc, bmp)
	doldur := func(r [4]int32, renk uintptr) {
		f, _, _ := pCreateSolidBrush.Call(renk)
		pFillRect.Call(mdc, uintptr(unsafe.Pointer(&r)), f)
		pDeleteObject.Call(f)
	}
	doldur([4]int32{0, 0, w, y}, rgb(17, 18, 21))
	doldur([4]int32{0, olc(14), olc(3), y - olc(14)}, rgb(90, 169, 255)) // solda mavi şerit
	pSetBkMode.Call(mdc, 1)
	soluk, beyaz, mavi, yesil, kirmizi, sari := rgb(141, 143, 153), rgb(236, 236, 240), rgb(90, 169, 255), rgb(74, 222, 128), rgb(255, 93, 93), rgb(255, 176, 112)
	sat := func(i int) int { return pUst + i*pSatir }
	kilit()
	c, fv := canli, canliFPS
	birak()
	hazirlik := kayitHazirlaniyor()
	aktif, sure := kayitAktif()

	yaz(mdc, 16, sat(0), "Performans Testi", mavi, true)
	{ // ⏺ düğmesi
		renk := rgb(200, 60, 60)
		if aktif {
			renk = kirmizi
		}
		f, _, _ := pCreateSolidBrush.Call(renk)
		eF, _, _ := pSelectObject.Call(mdc, f)
		kalem, _, _ := pGetStockObject.Call(8)
		eK, _, _ := pSelectObject.Call(mdc, kalem)
		pEllipse.Call(mdc, uintptr(olc(dugmeX-7)), uintptr(olc(dugmeY-7)), uintptr(olc(dugmeX+7)), uintptr(olc(dugmeY+7)))
		pSelectObject.Call(mdc, eK)
		pSelectObject.Call(mdc, eF)
		pDeleteObject.Call(f)
	}
	// FPS
	yaz(mdc, 16, sat(1), "FPS", soluk, false)
	if fv {
		yaz(mdc, 70, sat(1), fmt.Sprintf("%d", int(math.Round(c.FPS))), yesil, true)
		yaz(mdc, 118, sat(1), fmt.Sprintf("%.1f ms · %%1 düşük %d", c.MS, int(math.Round(c.Dusuk))), beyaz, false)
	} else {
		yaz(mdc, 70, sat(1), "–", soluk, true)
		yaz(mdc, 118, sat(1), "oyun bekleniyor", soluk, false)
	}
	// İşlemci
	yaz(mdc, 16, sat(2), "CPU", soluk, false)
	yaz(mdc, 70, sat(2), fmt.Sprintf("%%%d", int(math.Round(c.CPU))), beyaz, true)
	if c.Thread >= 0 && fv {
		yaz(mdc, 118, sat(2), fmt.Sprintf("oyun iş parçacığı %%%d", int(math.Round(c.Thread))), beyaz, false)
	} else {
		yaz(mdc, 118, sat(2), fmt.Sprintf("en yoğun çekirdek %%%d", int(math.Round(c.Cekirdek))), beyaz, false)
	}
	// Ekran kartı
	yaz(mdc, 16, sat(3), "GPU", soluk, false)
	switch {
	case c.GPU >= 0 && c.GPUC > 0:
		yaz(mdc, 70, sat(3), fmt.Sprintf("%%%d", int(math.Round(c.GPU))), beyaz, true)
		yaz(mdc, 118, sat(3), fmt.Sprintf("%d °C · %d W", int(c.GPUC), int(math.Round(c.GPUW))), beyaz, false)
	case c.GPU >= 0:
		yaz(mdc, 70, sat(3), fmt.Sprintf("%%%d", int(math.Round(c.GPU))), beyaz, true)
		yaz(mdc, 118, sat(3), "sıcaklık okunamıyor", soluk, false)
	default:
		yaz(mdc, 70, sat(3), "–", soluk, true)
		yaz(mdc, 118, sat(3), "ekran kartı okunamadı", soluk, false)
	}
	yaz(mdc, 16, sat(4), "VRAM", soluk, false)
	if c.VRAMTop > 0 {
		yaz(mdc, 70, sat(4), fmt.Sprintf("%.1f / %.0f GB", c.VRAM/1024, c.VRAMTop/1024), beyaz, false)
	}
	yaz(mdc, 16, sat(5), "RAM", soluk, false)
	yaz(mdc, 70, sat(5), fmt.Sprintf("%.1f / %.0f GB", c.RAM, c.RAMTop), beyaz, false)
	// Durum satırı
	switch {
	case bildirimAl() != "":
		yaz(mdc, 16, sat(6), bildirimAl(), sari, false)
	case hazirlik:
		yaz(mdc, 16, sat(6), "Hazırlanıyor (sistem bilgisi okunuyor)…", sari, false)
	case aktif && sure < 0:
		yaz(mdc, 16, sat(6), fmt.Sprintf("Kayıt %d sn sonra başlıyor…", max(1, int(math.Ceil(-sure.Seconds())))), sari, true)
	case aktif:
		s := int(sure.Seconds())
		yaz(mdc, 16, sat(6), fmt.Sprintf("KAYIT %d:%02d  ·  durdur: Ctrl+Shift+R", s/60, s%60), kirmizi, true)
	default:
		yaz(mdc, 16, sat(6), "⏺ ya da Ctrl+Shift+R: kaydı başlat", soluk, false)
	}
	pBitBlt.Call(hdc, 0, 0, uintptr(w), uintptr(y), mdc, 0, 0, 0x00CC0020)
	pSelectObject.Call(mdc, eski)
	pDeleteObject.Call(bmp)
	pDeleteDC.Call(mdc)
	pEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps[0])))
}

// ⏺ / Ctrl+Shift+R: boşta başlat, hazırlıkta iptal et, kayıttayken bitir
func kayitDegistir() {
	if kayitHazirlaniyor() {
		kyt.Lock()
		kyt.aktif, kyt.basladi = false, false
		kyt.Unlock()
		kayitIsareti(false)
		go pMessageBeep.Call(0x40)
		bildir("Kayıt iptal edildi")
		pencereYenile()
		return
	}
	if aktif, _ := kayitAktif(); aktif {
		go func() {
			yol := kayitBitir()
			kayitIsareti(false)
			if yol != "" {
				ac(yol)
			}
			pencereYenile()
		}()
	} else {
		kayitBaslat()
		kayitIsareti(true)
	}
	pencereYenile()
}

func dugmede(hwnd uintptr, x, y int32) bool {
	n := struct{ X, Y int32 }{x, y}
	pScreenToClient.Call(hwnd, uintptr(unsafe.Pointer(&n)))
	return n.Y >= olc(pUst) && n.Y < olc(pUst+pSatir) && n.X >= olc(dugmeX-12) && n.X < olc(dugmeX+12)
}

func menu(hwnd uintptr) {
	m, _, _ := pCreatePopupMenu.Call()
	pAppendMenuW.Call(m, 0, 1, uintptr(unsafe.Pointer(u16("Raporlar klasörünü aç"))))
	pAppendMenuW.Call(m, 0x800, 0, 0)
	pAppendMenuW.Call(m, 0, 2, uintptr(unsafe.Pointer(u16("Kapat"))))
	var n struct{ X, Y int32 }
	pGetCursorPos.Call(uintptr(unsafe.Pointer(&n)))
	pSetForegroundWindow.Call(hwnd)
	sec, _, _ := pTrackPopupMenu.Call(m, 0x0100|0x0002, uintptr(n.X), uintptr(n.Y), 0, hwnd, 0)
	pDestroyMenu.Call(m)
	switch sec {
	case 1:
		ac(raporKlasoru())
	case 2:
		pPostQuitMessage.Call(0)
	}
}

// Saniyelik ölçüm döngüsü
var oyunPid atomic.Uint32 // FPS'i ölçülen oyunun süreci (kayıt başlarken oyunun diski için)

func veriDongusu() {
	if err := fpsBaslat(); err != nil {
		mesaj("FPS ölçümü başlatılamadı (" + err.Error() + "). Diğer değerler yine de kaydedilir.")
	}
	cpuToplam()
	surecTara()
	var sonPid uint32
	for i := 1; ; i++ {
		time.Sleep(time.Second)
		o := ornek{Thread: -1, CPUW: -1, GPU: -1, GPUFan: -1, Sayfa: -1}
		o.CPU = cpuToplam()
		o.Cekirdek, o.Perf, o.DPC, o.Kesme, o.Disk, o.DiskMS, o.MHz, o.CPUW, o.Sayfa = pdhOku()
		o.Pilde = !prizde()
		if c, s, h, ok := slayerIsi(); ok { // Slayer açıksa işlemci sıcaklığı ve ısı sınırı
			o.CPUC, o.Sinir, o.IsiHedef = c, s, h
		}
		if i%5 == 0 { // arka plan programları: 5 sn'de bir
			kayitSurecEkle(surecTara())
		}
		o.RAM, o.RAMTop, o.Commit, o.CommitTop = ramOku()
		g := gpuOku()
		if !g.var_ {
			o.GPU = gpuYukuWindows()
		}
		if g.var_ {
			o.GPU, o.GPUC, o.GPUW, o.GPUMHz = g.kullanim, g.isi, g.guc, g.saat
			o.VRAM, o.VRAMTop, o.Kisma, o.PCIeNesil, o.PCIeGen = g.vramKul, g.vramTop, g.kisma, g.nesil, g.genislik
			o.GPUFan = g.fan
		}
		fpsBaslat() // oturum kopmuşsa yeniden aç (açıksa hiçbir şey yapmaz)
		f, fv := fpsOlc()
		if fv {
			o.FPS, o.MS, o.Dusuk, o.MaxMS, o.Oyun = f.fps, f.ms, f.dusuk, f.maxMs, f.ad
			o.Thread = enYogunThread(f.pid)
			oyunPid.Store(f.pid)
			if aktif, _ := kayitAktif(); f.pid != sonPid && !aktif {
				go oyunDiskiBul(surecYolu(f.pid))
				sonPid = f.pid
			}
		} else {
			o.Thread = enYogunThread(0)
		}
		kayitEkle(o)
		kilit()
		canli, canliFPS = o, fv
		birak()
		pencereYenile()
	}
}

func pencereDongusu() {
	runtime.LockOSThread()
	hInst, _, _ := pGetModuleHandleW.Call(0)
	ikon, _, _ := pLoadImageW.Call(hInst, 1, 1, 0, 0, 0x40)
	imlec, _, _ := pLoadCursorW.Call(0, 32512)
	sinif := u16("PerformansTesti")
	wc := wndClassEx{LpszClassName: sinif, HInstance: hInst, HIcon: ikon, HIconSm: ikon, HCursor: imlec}
	wc.CbSize = uint32(unsafe.Sizeof(wc))
	wc.LpfnWndProc = syscall.NewCallback(func(hwnd, msg, wp, lp uintptr) uintptr {
		switch msg {
		case 0x000F: // WM_PAINT
			ciz(hwnd)
			return 0
		case 0x0014: // WM_ERASEBKGND
			return 1
		case 0x0084: // WM_NCHITTEST: düğme dışında her yerinden sürükle
			if dugmede(hwnd, int32(int16(lp&0xFFFF)), int32(int16(lp>>16&0xFFFF))) {
				return 1
			}
			return 2
		case 0x0202: // WM_LBUTTONUP
			var n struct{ X, Y int32 }
			pGetCursorPos.Call(uintptr(unsafe.Pointer(&n)))
			if dugmede(hwnd, n.X, n.Y) {
				kayitDegistir()
			}
			return 0
		case 0x00A5, 0x0205: // sağ tık
			menu(hwnd)
			return 0
		case 0x0312: // WM_HOTKEY: Ctrl+Shift+R
			if wp == kisayolID {
				kayitDegistir()
			}
			return 0
		case wmYenile:
			pInvalidateRect.Call(hwnd, 0, 0)
			return 0
		case wmDegistir:
			kayitDegistir()
			return 0
		case 0x02E0: // WM_DPICHANGED
			dpi = wp & 0xFFFF
			fontKur()
			boyutla(hwnd)
			return 0
		case 0x0010: // WM_CLOSE
			pPostQuitMessage.Call(0)
			return 0
		}
		r, _, _ := pDefWindowProcW.Call(hwnd, msg, wp, lp)
		return r
	})
	pRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	// Üstte, görev çubuğunda simgesi olan (kapatılabilsin), yarı saydam, odak çalmayan pencere
	h, _, _ := pCreateWindowExW.Call(0x8|0x80000|0x08000000, uintptr(unsafe.Pointer(sinif)), uintptr(unsafe.Pointer(u16("Performans Testi"))), 0x80000000|0x00080000 /* POPUP | SYSMENU */, 40, 40, 10, 10, 0, 0, hInst, 0)
	if h == 0 {
		mesaj("Pencere açılamadı.")
		return
	}
	anaHwnd = h
	if d, _, _ := pGetDpiForWindow.Call(h); d > 0 {
		dpi = d
	}
	fontKur()
	pSetLayeredAttr.Call(h, 0, 235, 2)
	boyutla(h)
	pShowWindow.Call(h, 4)
	// Ctrl+Shift+R (tekrarlamasız)
	if r, _, _ := pRegisterHotKey.Call(h, kisayolID, 0x0002|0x0004|0x4000, 'R'); r == 0 {
		bildir("Ctrl+Shift+R kısayolu başka bir program tarafından kullanılıyor. Kaydı pencerenin sağ üstündeki ⏺ düğmesiyle başlatabilirsin.")
	}
	go veriDongusu()
	if acilistaKayit {
		pPostMessageW.Call(h, wmDegistir, 0, 0)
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
