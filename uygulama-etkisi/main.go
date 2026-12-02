//go:build windows

// Uygulama Etkisi: bir uygulama (varsayılan Dudescord) öndeyken, arkadayken ve kapalıyken
// işlemcinin ne yaptığını saniye saniye ölçer, sonunda grafikli bir rapor yazar.
package main

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

var (
	pdh                    = syscall.NewLazyDLL("pdh.dll")
	pPdhOpenQueryW         = pdh.NewProc("PdhOpenQueryW")
	pPdhAddEnglishCounterW = pdh.NewProc("PdhAddEnglishCounterW")
	pPdhCollectQueryData   = pdh.NewProc("PdhCollectQueryData")
	pPdhGetFormatted       = pdh.NewProc("PdhGetFormattedCounterValue")
	pPdhGetFormattedArray  = pdh.NewProc("PdhGetFormattedCounterArrayW")

	user32                    = syscall.NewLazyDLL("user32.dll")
	pGetForegroundWindow      = user32.NewProc("GetForegroundWindow")
	pGetWindowTextW           = user32.NewProc("GetWindowTextW")
	pGetWindowThreadProcessId = user32.NewProc("GetWindowThreadProcessId")
	pEnumWindows              = user32.NewProc("EnumWindows")
	pIsWindowVisible          = user32.NewProc("IsWindowVisible")

	kernel32                    = syscall.NewLazyDLL("kernel32.dll")
	pOpenProcess                = kernel32.NewProc("OpenProcess")
	pCloseHandle                = kernel32.NewProc("CloseHandle")
	pQueryFullProcessImageNameW = kernel32.NewProc("QueryFullProcessImageNameW")
	pGetProcessTimes            = kernel32.NewProc("GetProcessTimes")
	pCreateToolhelp32Snapshot   = kernel32.NewProc("CreateToolhelp32Snapshot")
	pProcess32FirstW            = kernel32.NewProc("Process32FirstW")
	pProcess32NextW             = kernel32.NewProc("Process32NextW")
	pGetCurrentProcess          = kernel32.NewProc("GetCurrentProcess")
	pSetPriorityClass           = kernel32.NewProc("SetPriorityClass")
)

type pdhDeger struct {
	Durum uint32
	_     uint32
	Deger float64
}

// ---------- PDH ----------
var sorgu, hYuk, hPerf, hTaban, hGuc uintptr

func pdhKur() {
	pPdhOpenQueryW.Call(0, 0, uintptr(unsafe.Pointer(&sorgu)))
	ekle := func(yol string, h *uintptr) {
		p, _ := syscall.UTF16PtrFromString(yol)
		if r, _, _ := pPdhAddEnglishCounterW.Call(sorgu, uintptr(unsafe.Pointer(p)), 0, uintptr(unsafe.Pointer(h))); r != 0 {
			*h = 0
		}
	}
	ekle(`\Processor(_Total)\% Processor Time`, &hYuk)
	ekle(`\Processor Information(_Total)\% Processor Performance`, &hPerf)
	ekle(`\Processor Information(_Total)\Processor Frequency`, &hTaban)
	ekle(`\Energy Meter(*)\Power`, &hGuc)
	pPdhCollectQueryData.Call(sorgu)
}

func tekDeger(h uintptr) float64 {
	if h == 0 {
		return -1
	}
	var d pdhDeger
	if r, _, _ := pPdhGetFormatted.Call(h, 0x200, 0, uintptr(unsafe.Pointer(&d))); r != 0 {
		return -1
	}
	return d.Deger
}

// İşlemci paketi gücü (W): Energy Meter'da adı _PKG ile biten örnek
func paketGucu() float64 {
	if hGuc == 0 {
		return -1
	}
	var boy, adet uint32
	pPdhGetFormattedArray.Call(hGuc, 0x200, uintptr(unsafe.Pointer(&boy)), uintptr(unsafe.Pointer(&adet)), 0)
	if boy == 0 {
		return -1
	}
	tampon := make([]byte, boy)
	if r, _, _ := pPdhGetFormattedArray.Call(hGuc, 0x200, uintptr(unsafe.Pointer(&boy)), uintptr(unsafe.Pointer(&adet)), uintptr(unsafe.Pointer(&tampon[0]))); r != 0 {
		return -1
	}
	type oge struct {
		Ad    *uint16
		Durum uint32
		_     uint32
		Deger float64
	}
	for i := 0; i < int(adet); i++ {
		o := (*oge)(unsafe.Pointer(&tampon[i*int(unsafe.Sizeof(oge{}))]))
		ad := strings.ToUpper(syscall.UTF16ToString((*[256]uint16)(unsafe.Pointer(o.Ad))[:]))
		if strings.HasSuffix(ad, "_PKG") {
			return o.Deger / 1000 // mW → W
		}
	}
	return -1
}

// ---------- pencereler ----------
func pencereBasligi(h uintptr) string {
	var b [512]uint16
	n, _, _ := pGetWindowTextW.Call(h, uintptr(unsafe.Pointer(&b[0])), 512)
	return syscall.UTF16ToString(b[:n])
}

func pencereSureci(h uintptr) string {
	var pid uint32
	pGetWindowThreadProcessId.Call(h, uintptr(unsafe.Pointer(&pid)))
	return surecAdi(pid)
}

func surecAdi(pid uint32) string {
	hp, _, _ := pOpenProcess.Call(0x1000, 0, uintptr(pid))
	if hp == 0 {
		return ""
	}
	defer pCloseHandle.Call(hp)
	var b [520]uint16
	n := uint32(len(b))
	if r, _, _ := pQueryFullProcessImageNameW.Call(hp, 0, uintptr(unsafe.Pointer(&b[0])), uintptr(unsafe.Pointer(&n))); r == 0 {
		return ""
	}
	return filepath.Base(syscall.UTF16ToString(b[:n]))
}

var (
	arananKucuk string
	bulundu     bool
	enumCb      = syscall.NewCallback(func(h, _ uintptr) uintptr {
		if v, _, _ := pIsWindowVisible.Call(h); v != 0 && strings.Contains(strings.ToLower(pencereBasligi(h)), arananKucuk) {
			bulundu = true
			return 0
		}
		return 1
	})
)

func uygulamaAcikMi() bool {
	bulundu = false
	pEnumWindows.Call(enumCb, 0)
	return bulundu
}

// ---------- süreç işlemci süreleri ----------
type surecGir struct { // PROCESSENTRY32W (64 bit düzeni)
	Boy, Kullanim, Pid uint32
	_                  uint32
	Yigin              uintptr
	ModulID, Izlek     uint32
	Ebeveyn            uint32
	Oncelik            int32
	Bayrak             uint32
	Ad                 [260]uint16
}

func surecSureleri() map[string]float64 { // exe adı → toplam işlemci süresi (sn)
	sonuc := map[string]float64{}
	s, _, _ := pCreateToolhelp32Snapshot.Call(2, 0)
	if s == 0 || s == ^uintptr(0) {
		return sonuc
	}
	defer pCloseHandle.Call(s)
	var g surecGir
	g.Boy = uint32(unsafe.Sizeof(g))
	for r, _, _ := pProcess32FirstW.Call(s, uintptr(unsafe.Pointer(&g))); r != 0; r, _, _ = pProcess32NextW.Call(s, uintptr(unsafe.Pointer(&g))) {
		hp, _, _ := pOpenProcess.Call(0x1000, 0, uintptr(g.Pid))
		if hp == 0 {
			continue
		}
		var c, e, k, u int64
		if r2, _, _ := pGetProcessTimes.Call(hp, uintptr(unsafe.Pointer(&c)), uintptr(unsafe.Pointer(&e)), uintptr(unsafe.Pointer(&k)), uintptr(unsafe.Pointer(&u))); r2 != 0 {
			sonuc[strings.ToLower(syscall.UTF16ToString(g.Ad[:]))] += float64(k+u) / 1e7
		}
		pCloseHandle.Call(hp)
	}
	return sonuc
}

// ---------- ölçüm ----------

func main() {
	pSetPriorityClass.Call(func() uintptr { h, _, _ := pGetCurrentProcess.Call(); return h }(), 0x4000) // düşük öncelik: ölçtüğünü etkilemesin
	fmt.Println("=== Uygulama Etkisi ===")
	fmt.Print("Hangi uygulamayı izleyelim? (pencere adından bir parça, boş bırakıp Enter = Dudescord): ")
	oku := bufio.NewReader(os.Stdin)
	satir, _ := oku.ReadString('\n')
	aranan = strings.TrimSpace(satir)
	if aranan == "" {
		aranan = "Dudescord"
	}
	arananKucuk = strings.ToLower(aranan)
	fmt.Printf("\nÖlçüm başladı. %s'u ön/arka/kapalı halde birer dakika kadar dene.\nBitirmek için bu pencerede Enter'a bas (rapor 30 sn'de bir de kaydediliyor).\n\n", aranan)

	pdhKur()
	cekirdek := sayCekirdek()
	onceki := surecSureleri()
	oncekiT := time.Now()
	durdur := make(chan struct{})
	go func() { oku.ReadString('\n'); close(durdur) }()
	sinyal := make(chan os.Signal, 1)
	signal.Notify(sinyal, os.Interrupt, syscall.SIGTERM)

	tik := time.NewTicker(time.Second)
	defer tik.Stop()
	sonKayit := time.Now()
	for n := 0; ; n++ {
		select {
		case <-durdur:
			bitir()
			return
		case <-sinyal:
			bitir()
			return
		case <-tik.C:
		}
		pPdhCollectQueryData.Call(sorgu)
		o := ornek{T: time.Now(), Yuk: tekDeger(hYuk), Guc: paketGucu(), cekirdek: cekirdek}
		if p, b := tekDeger(hPerf), tekDeger(hTaban); p > 0 && b > 0 {
			o.GHz = p * b / 100 / 1000
		}
		fg, _, _ := pGetForegroundWindow.Call()
		o.On = pencereSureci(fg)
		switch {
		case strings.Contains(strings.ToLower(pencereBasligi(fg)), arananKucuk):
			o.Durum = "önde"
		case uygulamaAcikMi():
			o.Durum = "arkada"
		default:
			o.Durum = "kapalı"
		}
		if n%2 == 1 { // süreçler 2 sn'de bir (snapshot biraz pahalı)
			simdi := surecSureleri()
			dt := time.Since(oncekiT).Seconds()
			o.Surec = map[string]float64{}
			for ad, s := range simdi {
				if f := s - onceki[ad]; f > 0 && dt > 0 {
					o.Surec[ad] = f / dt * 100
				}
			}
			onceki, oncekiT = simdi, time.Now()
		}
		mu.Lock()
		ornekler = append(ornekler, o)
		mu.Unlock()
		fmt.Printf("\r%-7s | işlemci %%%4.0f | %4.1f GHz | %5.1f W | önde: %-28s", o.Durum, o.Yuk, o.GHz, o.Guc, kisalt(o.On, 28))
		if time.Since(sonKayit) > 30*time.Second {
			raporYaz()
			sonKayit = time.Now()
		}
	}
}

func kisalt(s string, n int) string {
	if len([]rune(s)) > n {
		return string([]rune(s)[:n-1]) + "…"
	}
	return s
}

func sayCekirdek() int {
	n := 0
	if v := os.Getenv("NUMBER_OF_PROCESSORS"); v != "" {
		fmt.Sscan(v, &n)
	}
	if n <= 0 {
		n = 1
	}
	return n
}

func bitir() {
	yol := raporYaz()
	fmt.Printf("\n\nRapor yazıldı: %s\n", yol)
	exec.Command("cmd", "/c", "start", "", yol).Start()
	time.Sleep(1500 * time.Millisecond)
}
