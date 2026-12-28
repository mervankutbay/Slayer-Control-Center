//go:build windows

// Oyunda ölçüm: fareyi ham okur (oyuna hiçbir şey göndermez, sadece okur).
//  1. Tur ölçümü: F8 → sayım başlar, oyunda tam bir tur dön, F8 → bitti. Bir tur kaç sayım: o ayarın gerçek hızı.
//  2. LoL imleç ölçümü: LoL öndeyken fare sayımı ile imlecin ekrandaki hareketi birlikte okunur → piksel/sayım.
package main

import (
	"math"
	"runtime"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

var olc struct {
	sync.Mutex
	// tur ölçümü
	hazir   bool    // F8 bekleniyor
	sayiyor bool    // sayım sürüyor
	sayX    int64   // bu turdaki yatay sayım
	turlar  []int64 // biten turlar (mutlak sayım)
	sonF8   time.Time
	// LoL imleç ölçümü
	lolAcik        bool
	lSay, lPx      float64 // pencere birikimi
	lSxy, lSxx     float64 // regresyon: piksel = k·sayım
	lOrnek         int
	lOranlar       []float64 // 100 ms'lik pencerelerdeki oranlar (ivme var mı)
	lPenBas        time.Time
	lSonX          int32
	ekranG, ekranY int32
	sonOnde        string
	sonOndeZ       time.Time
}

func olcumBaslat() {
	go func() {
		runtime.LockOSThread()
		hInst, _, _ := pGetModuleHandleW.Call(0)
		sinif, _ := syscall.UTF16PtrFromString("HassasiyetOlcum")
		wc := wndClassEx{LpszClassName: sinif, HInstance: hInst}
		wc.CbSize = uint32(unsafe.Sizeof(wc))
		wc.LpfnWndProc = syscall.NewCallback(olcumProc)
		pRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
		hwnd, _, _ := pCreateWindowExW.Call(0, uintptr(unsafe.Pointer(sinif)), 0, 0x80000000 /* WS_POPUP */, 0, 0, 0, 0, 0, 0, hInst, 0)
		// ham fare: pencere arkadayken de (RIDEV_INPUTSINK)
		rid := struct {
			Sayfa, Kullanim uint16
			Bayrak          uint32
			Hedef           uintptr
		}{1, 2, 0x00000100, hwnd}
		pRegisterRawInput.Call(uintptr(unsafe.Pointer(&rid)), 1, unsafe.Sizeof(rid))
		olcHwnd = hwnd
		g, _, _ := pGetSystemMetrics.Call(0)
		y, _, _ := pGetSystemMetrics.Call(1)
		olc.ekranG, olc.ekranY = int32(g), int32(y)
		var msg [48]byte
		for {
			r, _, _ := pGetMessageW.Call(uintptr(unsafe.Pointer(&msg[0])), 0, 0, 0)
			if int32(r) <= 0 {
				return
			}
			pDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg[0])))
		}
	}()
}

var (
	olcHwnd           uintptr
	pPostMessageW     = user32.NewProc("PostMessageW")
	pUnregisterHotKey = user32.NewProc("UnregisterHotKey")
)

const wmF8 = 0x8000 + 5 // F8'i sadece tur ölçümü sırasında tut (başka programlardan çalmasın)

func olcumProc(hwnd, msg, wp, lp uintptr) uintptr {
	switch msg {
	case wmF8:
		if wp == 1 {
			pRegisterHotKey.Call(hwnd, 1, 0x4000 /* MOD_NOREPEAT */, 0x77 /* F8 */)
		} else {
			pUnregisterHotKey.Call(hwnd, 1)
		}
		return 0
	case 0x0312: // WM_HOTKEY (F8)
		f8()
		return 0
	case 0x00FF: // WM_INPUT
		var b [64]byte
		n := uint32(len(b))
		pGetRawInputData.Call(lp, 0x10000003, uintptr(unsafe.Pointer(&b[0])), uintptr(unsafe.Pointer(&n)), 24)
		if *(*uint32)(unsafe.Pointer(&b[0])) == 0 && n >= 48 { // RIM_TYPEMOUSE
			bayrak := *(*uint16)(unsafe.Pointer(&b[24]))
			if bayrak&1 == 0 { // göreli hareket (mutlak: tablet/uzak masaüstü, sayılmaz)
				dx := *(*int32)(unsafe.Pointer(&b[24+12]))
				dy := *(*int32)(unsafe.Pointer(&b[24+16]))
				fareHareket(int64(dx))
				akisEkle(dx, dy)
			}
		}
	}
	r, _, _ := pDefWindowProcW.Call(hwnd, msg, wp, lp)
	return r
}

func f8() {
	olc.Lock()
	defer olc.Unlock()
	if time.Since(olc.sonF8) < 300*time.Millisecond {
		return
	}
	olc.sonF8 = time.Now()
	switch {
	case olc.sayiyor:
		olc.sayiyor = false
		if olc.sayX != 0 {
			olc.turlar = append(olc.turlar, int64(math.Abs(float64(olc.sayX))))
		}
		pMessageBeep.Call(0x40) // bitti
	case olc.hazir:
		olc.sayiyor, olc.sayX = true, 0
		pMessageBeep.Call(0) // başladı
	}
}

func fareHareket(dx int64) {
	olc.Lock()
	defer olc.Unlock()
	if olc.sayiyor {
		olc.sayX += dx
	}
	if !olc.lolAcik {
		return
	}
	simdi := time.Now()
	if simdi.Sub(olc.sonOndeZ) > 500*time.Millisecond { // öndeki pencere: yarım saniyede bir bak
		olc.sonOnde, olc.sonOndeZ = ondekiSurec(), simdi
	}
	x, _ := imlecKonumu()
	if olc.sonOnde != "league of legends.exe" {
		olc.lSonX, olc.lSay, olc.lPx, olc.lPenBas = x, 0, 0, simdi
		return
	}
	if olc.lPenBas.IsZero() {
		olc.lPenBas, olc.lSonX = simdi, x
	}
	olc.lSay += float64(dx)
	olc.lPx += float64(x - olc.lSonX)
	olc.lSonX = x
	// kenara dayandıysa (imleç durur) pencereyi at
	if x <= 2 || x >= olc.ekranG-3 {
		olc.lSay, olc.lPx, olc.lPenBas = 0, 0, simdi
		return
	}
	if simdi.Sub(olc.lPenBas) >= 100*time.Millisecond {
		if math.Abs(olc.lSay) >= 40 {
			olc.lSxy += olc.lPx * olc.lSay
			olc.lSxx += olc.lSay * olc.lSay
			olc.lOrnek++
			olc.lOranlar = append(olc.lOranlar, olc.lPx/olc.lSay)
			if len(olc.lOranlar) > 400 {
				olc.lOranlar = olc.lOranlar[1:]
			}
		}
		olc.lSay, olc.lPx, olc.lPenBas = 0, 0, simdi
	}
}

// API için durum
func olcumDurumu() map[string]any {
	olc.Lock()
	defer olc.Unlock()
	d := map[string]any{"hazir": olc.hazir, "sayiyor": olc.sayiyor, "anlik": olc.sayX, "turlar": olc.turlar}
	if olc.lolAcik {
		l := map[string]any{"ornek": olc.lOrnek}
		if olc.lSxx > 0 {
			l["pxSayim"] = olc.lSxy / olc.lSxx
		}
		if len(olc.lOranlar) >= 10 { // hızlı/yavaş harekette oran değişiyorsa ivme var
			l["sapma"] = sapma(olc.lOranlar)
		}
		d["lol"] = l
	}
	return d
}

func sapma(l []float64) float64 {
	var o float64
	for _, x := range l {
		o += x
	}
	o /= float64(len(l))
	var v float64
	for _, x := range l {
		v += (x - o) * (x - o)
	}
	if o == 0 {
		return 0
	}
	return math.Sqrt(v/float64(len(l))) / math.Abs(o)
}

func olcumIslem(islem string) {
	olc.Lock()
	defer olc.Unlock()
	switch islem {
	case "turHazir":
		olc.hazir, olc.sayiyor, olc.turlar = true, false, nil
		pPostMessageW.Call(olcHwnd, wmF8, 1, 0)
	case "turBitir":
		olc.hazir, olc.sayiyor = false, false
		pPostMessageW.Call(olcHwnd, wmF8, 0, 0)
	case "lolBasla":
		olc.lolAcik, olc.lSxy, olc.lSxx, olc.lOrnek, olc.lOranlar = true, 0, 0, 0, nil
	case "lolBitir":
		olc.lolAcik = false
	}
}
