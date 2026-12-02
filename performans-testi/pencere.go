//go:build windows

// 🖥️ Küçük pencere: her zaman üstte, yarı saydam, sürüklenebilir. Canlı FPS, işlemci (en yoğun çekirdek / oyunun
// iş parçacığı), ekran kartı, VRAM, RAM ve kaydın durumu. ⏺ düğmesi ya da Ctrl+Shift+R kaydı başlatır/bitirir.
// Sağ tık: Raporlar klasörünü aç / Kapat.
package main

import (
	"fmt"
	"math"
	"runtime"
	"syscall"
	"time"
	"unsafe"
)

const (
	pGen, pSatir, pUst = 330, 24, 12
	satirSay           = 7 // başlık, FPS, CPU, GPU, VRAM, RAM, durum
	dugmeX, dugmeY     = 306, pUst + 12
	wmYenile           = 0x8000 + 1
	kisayolID          = 1
)

var (
	anaHwnd uintptr
	dpi     uintptr = 96
	font    [2]uintptr

	canli struct { // ekranda gösterilen son ölçüm
		fps      fpsSonuc
		fpsVar   bool
		cpu      float64
		cekirdek float64
		thread   float64
		gpu      gpuOlcum
		gpuYuk   float64 // NVIDIA yoksa Windows sayacı
		vram     [2]float64
		ram      [2]float64
	}
	canliMu = make(chan struct{}, 1)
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
	c := canli
	birak()
	durum, kalan := kayitHazirlaniyor()

	yaz(mdc, 16, sat(0), "Performans Testi", mavi, true)
	{ // ⏺ düğmesi
		renk := rgb(200, 60, 60)
		if durum != kBos {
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
	if c.fpsVar {
		yaz(mdc, 70, sat(1), fmt.Sprintf("%d", int(math.Round(c.fps.fps))), yesil, true)
		yaz(mdc, 118, sat(1), fmt.Sprintf("%.1f ms · %%1 düşük %d", c.fps.ms, int(math.Round(c.fps.dusuk))), beyaz, false)
	} else {
		yaz(mdc, 70, sat(1), "–", soluk, true)
		yaz(mdc, 118, sat(1), "oyun bekleniyor", soluk, false)
	}
	// İşlemci
	yaz(mdc, 16, sat(2), "CPU", soluk, false)
	yaz(mdc, 70, sat(2), fmt.Sprintf("%%%d", int(math.Round(c.cpu))), beyaz, true)
	if c.thread >= 0 && c.fpsVar {
		yaz(mdc, 118, sat(2), fmt.Sprintf("oyun iş parçacığı %%%d", int(math.Round(c.thread))), beyaz, false)
	} else if c.cekirdek >= 0 {
		yaz(mdc, 118, sat(2), fmt.Sprintf("en yoğun çekirdek %%%d", int(math.Round(c.cekirdek))), beyaz, false)
	}
	// Ekran kartı
	yaz(mdc, 16, sat(3), "GPU", soluk, false)
	switch {
	case c.gpu.var_:
		yaz(mdc, 70, sat(3), fmt.Sprintf("%%%d", int(math.Round(c.gpu.kullanim))), beyaz, true)
		yaz(mdc, 118, sat(3), fmt.Sprintf("%d °C · %d W", int(c.gpu.isi), int(math.Round(c.gpu.guc))), beyaz, false)
	case c.gpuYuk >= 0:
		yaz(mdc, 70, sat(3), fmt.Sprintf("%%%d", int(math.Round(c.gpuYuk))), beyaz, true)
		yaz(mdc, 118, sat(3), "sıcaklık okunamıyor", soluk, false)
	default:
		yaz(mdc, 70, sat(3), "–", soluk, true)
		yaz(mdc, 118, sat(3), "ekran kartı okunamadı", soluk, false)
	}
	yaz(mdc, 16, sat(4), "VRAM", soluk, false)
	if c.vram[1] > 0 {
		yaz(mdc, 70, sat(4), fmt.Sprintf("%.1f / %.0f GB", c.vram[0]/1024, c.vram[1]/1024), beyaz, false)
	}
	yaz(mdc, 16, sat(5), "RAM", soluk, false)
	yaz(mdc, 70, sat(5), fmt.Sprintf("%.1f / %.0f GB", c.ram[0], c.ram[1]), beyaz, false)
	// Durum satırı
	aktif, sure := kayitAktif()
	switch {
	case bildirimAl() != "":
		yaz(mdc, 16, sat(6), bildirimAl(), sari, false)
	case durum == kHazirlaniyor:
		yaz(mdc, 16, sat(6), "Hazırlanıyor (sistem bilgisi okunuyor)…", sari, false)
	case durum == kGeriSayim:
		yaz(mdc, 16, sat(6), fmt.Sprintf("Kayıt %d sn sonra başlıyor…", max(1, kalan)), sari, true)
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
	durum, _ := kayitHazirlaniyor()
	switch durum {
	case kHazirlaniyor, kGeriSayim:
		kyt.Lock()
		kyt.durum, kyt.nesil = kBos, kyt.nesil+1
		kyt.Unlock()
		pBeep.Call(440, 150)
		bildir("Kayıt iptal edildi")
	case kKayit:
		go func() {
			if yol := kayitBitir(); yol != "" {
				ac(yol)
			}
		}()
	default:
		go kayitBaslat()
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
func veriDongusu() {
	if err := fpsBaslat(); err != nil {
		go mesaj("FPS ölçümü başlatılamadı (" + err.Error() + "). Diğer değerler yine de kaydedilir.")
	}
	cpuToplam()
	pdhOku()
	gpuYukuWindows()
	surecTara(0)
	sayac := 0
	for {
		time.Sleep(time.Second)
		sayac++
		fpsBaslat() // oturum kopmuşsa yeniden aç (açıksa hiçbir şey yapmaz)
		f, fv := fpsOlc()
		var pid uint32
		if fv {
			pid = f.pid
		}
		o := ornek{FPS: -0, Thread: -1, GPU: -1, GPUFan: -1, Prizde: prizde()}
		o.CPU = cpuToplam()
		p := pdhOku()
		o.Cekirdek, o.GHz, o.EnHizliGHz, o.Perf, o.EnHizliPerf, o.CPUW = p.enYogunCekirdek, p.ghz, p.enHizliGHz, p.perf, p.enHizliPerf, p.cpuW
		o.SayfaGiris, o.DiskMesgul, o.DiskOkuma = p.sayfaGiris, p.diskMesgul, p.diskOkumaMS
		if p.dpc >= 0 {
			o.DPC = p.dpc + max(0, p.kesme)
		} else {
			o.DPC = -1
		}
		o.Thread = enYogunThread(pid)
		g := gpuOku()
		gy := -1.0
		if g.var_ {
			o.GPU, o.GPUC, o.GPUW, o.GPUSaat, o.GPUFan = g.kullanim, g.isi, g.guc, g.saat, g.fan
			o.IsiFreni, o.GucFreni, o.PCIeNesil, o.PCIeGen = g.isiFreni, g.gucFreni, g.nesil, g.genislik
			o.VRAM, o.VRAMTop = g.vramKul, g.vramTop
		} else if gy = gpuYukuWindows(); gy >= 0 {
			o.GPU = gy
		}
		o.RAM, o.RAMTop, o.Commit = ramOku()
		if fv {
			o.FPS, o.MS, o.Dusuk, o.MaxMS, o.Oyun = f.fps, f.ms, f.dusuk, f.maxMs, f.ad
		}
		kayitEkle(o, pid)
		if sayac%5 == 0 { // arka plan programları: 5 sn'de bir (her saniye bütün süreçleri dolaşmak gereksiz yük)
			l, kendi := surecTara(pid)
			go kayitSurecEkle(l, kendi)
		}
		kilit()
		canli.fps, canli.fpsVar, canli.cpu, canli.cekirdek, canli.thread = f, fv, o.CPU, o.Cekirdek, o.Thread
		canli.gpu, canli.gpuYuk = g, gy
		canli.vram, canli.ram = [2]float64{o.VRAM, o.VRAMTop}, [2]float64{o.RAM, o.RAMTop}
		birak()
		if anaHwnd != 0 {
			pPostMessageW.Call(anaHwnd, wmYenile, 0, 0)
		}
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
