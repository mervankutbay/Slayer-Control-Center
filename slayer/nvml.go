//go:build windows

// 🟩 NVIDIA ekran kartı bilgisi: sürücünün kendi kütüphanesi (nvml.dll) ile.
// nvidia-smi'yi her seferinde ayrı program olarak çalıştırmaktan çok daha hafif. Yoksa main.go nvidia-smi'ye döner.
package main

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"unsafe"
)

var nvml struct {
	sync.Mutex
	denendi                               bool
	hazir                                 bool
	cihaz                                 uintptr
	ad                                    string
	sicaklik, kullanim, saat, guc, bellek *syscall.LazyProc
}

func nvmlHazirla() bool {
	if nvml.denendi {
		return nvml.hazir
	}
	nvml.denendi = true
	yol := filepath.Join(os.Getenv("WINDIR"), `\System32\nvml.dll`)
	if _, err := os.Stat(yol); err != nil {
		yol = `C:\Program Files\NVIDIA Corporation\NVSMI\nvml.dll`
		if _, err := os.Stat(yol); err != nil {
			return false
		}
	}
	d := syscall.NewLazyDLL(yol)
	baslat := d.NewProc("nvmlInit_v2")
	tut := d.NewProc("nvmlDeviceGetHandleByIndex_v2")
	adProc := d.NewProc("nvmlDeviceGetName")
	nvml.sicaklik = d.NewProc("nvmlDeviceGetTemperature")
	nvml.kullanim = d.NewProc("nvmlDeviceGetUtilizationRates")
	nvml.saat = d.NewProc("nvmlDeviceGetClockInfo")
	nvml.guc = d.NewProc("nvmlDeviceGetPowerUsage")
	nvml.bellek = d.NewProc("nvmlDeviceGetMemoryInfo")
	for _, p := range []*syscall.LazyProc{baslat, tut, adProc, nvml.sicaklik, nvml.kullanim, nvml.saat, nvml.guc, nvml.bellek} {
		if p.Find() != nil {
			return false
		}
	}
	if r, _, _ := baslat.Call(); r != 0 {
		return false
	}
	if r, _, _ := tut.Call(0, uintptr(unsafe.Pointer(&nvml.cihaz))); r != 0 {
		return false
	}
	buf := make([]byte, 96)
	if r, _, _ := adProc.Call(nvml.cihaz, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf))); r == 0 {
		nvml.ad = strings.TrimRight(string(buf), "\x00")
		if i := strings.IndexByte(nvml.ad, 0); i >= 0 {
			nvml.ad = nvml.ad[:i]
		}
	}
	nvml.hazir = true
	return true
}

// Ekran kartı ölçümleri; NVML yoksa nil
func nvmlOku() map[string]any {
	nvml.Lock()
	defer nvml.Unlock()
	if !nvmlHazirla() {
		return nil
	}
	var isi, gpuSaat, bellekSaat, mw uint32
	var kul struct{ GPU, Bellek uint32 }
	var mem struct{ Toplam, Bos, Kullanilan uint64 }
	if r, _, _ := nvml.sicaklik.Call(nvml.cihaz, 0 /* NVML_TEMPERATURE_GPU */, uintptr(unsafe.Pointer(&isi))); r != 0 {
		return nil // kart uykuda ya da okunamadı: nvidia-smi denesin
	}
	nvml.kullanim.Call(nvml.cihaz, uintptr(unsafe.Pointer(&kul)))
	nvml.saat.Call(nvml.cihaz, 0 /* GRAPHICS */, uintptr(unsafe.Pointer(&gpuSaat)))
	nvml.saat.Call(nvml.cihaz, 2 /* MEM */, uintptr(unsafe.Pointer(&bellekSaat)))
	nvml.guc.Call(nvml.cihaz, uintptr(unsafe.Pointer(&mw)))
	nvml.bellek.Call(nvml.cihaz, uintptr(unsafe.Pointer(&mem)))
	return map[string]any{"var": true, "kullanim": float64(kul.GPU), "isi": float64(isi), "saat": float64(gpuSaat), "vram": float64(bellekSaat),
		"guc": float64(mw) / 1000, "vramKul": float64(mem.Kullanilan) / (1 << 20), "vramTop": float64(mem.Toplam) / (1 << 20), "ad": nvml.ad, "kaynak": "nvml"}
}
