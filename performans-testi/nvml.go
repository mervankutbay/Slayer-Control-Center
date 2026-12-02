//go:build windows

// 🟩 NVIDIA ekran kartı: sürücünün kendi kütüphanesi (nvml.dll). Yük, saat, sıcaklık, güç ve güç sınırı, fan,
// VRAM, kısılma sebepleri (ısı/güç freni), PCIe bağlantısı ve Resizable BAR penceresi.
package main

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"unsafe"
)

var nv struct {
	sync.Mutex
	denendi, hazir bool
	dll            *syscall.LazyDLL
	cihaz          uintptr
	ad, surucu     string
}

func nvmlHazirla() bool {
	if nv.denendi {
		return nv.hazir
	}
	nv.denendi = true
	yol := filepath.Join(os.Getenv("WINDIR"), `\System32\nvml.dll`)
	if _, err := os.Stat(yol); err != nil {
		yol = `C:\Program Files\NVIDIA Corporation\NVSMI\nvml.dll`
		if _, err := os.Stat(yol); err != nil {
			return false
		}
	}
	nv.dll = syscall.NewLazyDLL(yol)
	baslat := nv.dll.NewProc("nvmlInit_v2")
	if baslat.Find() != nil {
		return false
	}
	if r, _, _ := baslat.Call(); r != 0 {
		return false
	}
	tut := nv.dll.NewProc("nvmlDeviceGetHandleByIndex_v2")
	if tut.Find() != nil {
		return false
	}
	if r, _, _ := tut.Call(0, uintptr(unsafe.Pointer(&nv.cihaz))); r != 0 {
		return false
	}
	nv.ad = nvDizi("nvmlDeviceGetName", true)
	nv.surucu = nvDizi("nvmlSystemGetDriverVersion", false)
	nv.hazir = true
	return true
}

// Dize döndüren NVML çağrısı (cihazlı ya da sistem geneli)
func nvDizi(ad string, cihazli bool) string {
	p := nv.dll.NewProc(ad)
	if p.Find() != nil {
		return ""
	}
	buf := make([]byte, 96)
	var r uintptr
	if cihazli {
		r, _, _ = p.Call(nv.cihaz, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	} else {
		r, _, _ = p.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	}
	if r != 0 {
		return ""
	}
	s := string(buf)
	if i := strings.IndexByte(s, 0); i >= 0 {
		s = s[:i]
	}
	return s
}

// Tek uint32 döndüren cihaz çağrısı; ek: çağrının ilk değişkenleri (ör. saat türü). Okunamazsa ok=false.
func nvU32(ad string, ek ...uintptr) (uint32, bool) {
	p := nv.dll.NewProc(ad)
	if p.Find() != nil {
		return 0, false
	}
	var v uint32
	arg := append([]uintptr{nv.cihaz}, ek...)
	arg = append(arg, uintptr(unsafe.Pointer(&v)))
	if r, _, _ := p.Call(arg...); r != 0 {
		return 0, false
	}
	return v, true
}

type gpuOlcum struct {
	var_                              bool
	kullanim, isi, saat, saatMax      float64
	guc, gucSinir, gucVarsayilan      float64 // W
	vramKul, vramTop                  float64 // MB
	fan                               float64 // %, okunamazsa -1
	isiFreni, gucFreni                bool    // kısılma sebepleri
	nesil, genislik, nesilMax, genMax int     // PCIe
	ad                                string
}

// Kısılma sebepleri (nvmlClocksThrottleReasons)
const (
	kisitGucSiniri = 0x04 // SW Power Cap
	kisitDonanim   = 0x08 // HW Slowdown (güç freni / ısı)
	kisitYaziIsi   = 0x20 // SW Thermal
	kisitDonIsi    = 0x40 // HW Thermal
	kisitGucFreni  = 0x80 // HW Power Brake
)

func gpuOku() gpuOlcum {
	nv.Lock()
	defer nv.Unlock()
	g := gpuOlcum{fan: -1}
	if !nvmlHazirla() {
		return g
	}
	var kul struct{ GPU, Bellek uint32 }
	if r, _, _ := nv.dll.NewProc("nvmlDeviceGetUtilizationRates").Call(nv.cihaz, uintptr(unsafe.Pointer(&kul))); r != 0 {
		return g // kart uykuda ya da okunamadı
	}
	g.var_, g.ad, g.kullanim = true, nv.ad, float64(kul.GPU)
	if v, ok := nvU32("nvmlDeviceGetFanSpeed"); ok {
		g.fan = float64(v)
	}
	if v, ok := nvU32("nvmlDeviceGetMaxClockInfo", 0); ok {
		g.saatMax = float64(v)
	}
	if v, ok := nvU32("nvmlDeviceGetPowerManagementDefaultLimit"); ok {
		g.gucVarsayilan = float64(v) / 1000
	}
	if v, ok := nvU32("nvmlDeviceGetTemperature", 0); ok {
		g.isi = float64(v)
	}
	if v, ok := nvU32("nvmlDeviceGetClockInfo", 0); ok {
		g.saat = float64(v)
	}
	if v, ok := nvU32("nvmlDeviceGetPowerUsage"); ok {
		g.guc = float64(v) / 1000
	}
	if v, ok := nvU32("nvmlDeviceGetEnforcedPowerLimit"); ok {
		g.gucSinir = float64(v) / 1000
	}
	var mem struct{ Toplam, Bos, Kullanilan uint64 }
	if r, _, _ := nv.dll.NewProc("nvmlDeviceGetMemoryInfo").Call(nv.cihaz, uintptr(unsafe.Pointer(&mem))); r == 0 {
		g.vramKul, g.vramTop = float64(mem.Kullanilan)/(1<<20), float64(mem.Toplam)/(1<<20)
	}
	var kisit uint64
	if p := nv.dll.NewProc("nvmlDeviceGetCurrentClocksThrottleReasons"); p.Find() == nil {
		if r, _, _ := p.Call(nv.cihaz, uintptr(unsafe.Pointer(&kisit))); r == 0 {
			g.isiFreni = kisit&(kisitYaziIsi|kisitDonIsi) != 0
			g.gucFreni = kisit&(kisitGucFreni|kisitDonanim) != 0 && kisit&kisitDonIsi == 0
		}
	}
	if v, ok := nvU32("nvmlDeviceGetCurrPcieLinkGeneration"); ok {
		g.nesil = int(v)
	}
	if v, ok := nvU32("nvmlDeviceGetCurrPcieLinkWidth"); ok {
		g.genislik = int(v)
	}
	if v, ok := nvU32("nvmlDeviceGetMaxPcieLinkGeneration"); ok {
		g.nesilMax = int(v)
	}
	if v, ok := nvU32("nvmlDeviceGetMaxPcieLinkWidth"); ok {
		g.genMax = int(v)
	}
	return g
}

// Resizable BAR: işlemcinin ekran kartı belleğine eriştiği pencere (256 MB = kapalı). MB, okunamazsa 0.
func nvBAR1() float64 {
	nv.Lock()
	defer nv.Unlock()
	if !nvmlHazirla() {
		return 0
	}
	p := nv.dll.NewProc("nvmlDeviceGetBAR1MemoryInfo")
	if p.Find() != nil {
		return 0
	}
	var b struct{ Toplam, Bos, Kullanilan uint64 }
	if r, _, _ := p.Call(nv.cihaz, uintptr(unsafe.Pointer(&b))); r != 0 {
		return 0
	}
	return float64(b.Toplam) / (1 << 20)
}
