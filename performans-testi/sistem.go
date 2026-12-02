//go:build windows

// 🧾 Sistem bilgisi: kayıt başlamadan önce bir kez okunur (ağır işler oyun sırasında yapılmasın diye).
// İşlemci, RAM modülleri ve yuvaları, anakart/BIOS, diskler ve sağlıkları, son 30 günün donanım hata kayıtları,
// sürücüler, sorunlu aygıtlar, güç planındaki gizli işlemci ayarları, mikrokod, HAGS, Oyun Modu (sistem.ps1);
// ayrıca monitör, NVIDIA kartın güç sınırı/PCIe/Resizable BAR, oyunun diski ve oyun içi grafik ayarları.
package main

import (
	_ "embed"
	"encoding/json"
	"math"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

//go:embed sistem.ps1
var sistemBetigi string

var (
	sistemMu    sync.Mutex
	sistem      = map[string]any{}    // sistemTopla ve oyunDiskiBul doldurur; kayıt bitince kopyalanır
	sistemHazir = make(chan struct{}) // sistemTopla bitince kapanır
	diskBakildi = map[string]bool{}   // oyun diski bir kez sorgulanır (harf başına)
)

func powershellKomut(betik string) *exec.Cmd {
	c := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", betik)
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: gizliPencere | 0x4000 /* BELOW_NORMAL_PRIORITY_CLASS */}
	return c
}

// Ağır sistem okumaları: program açılınca bir kez (kayıttan önce bitmesi beklenir)
func sistemTopla() {
	s := map[string]any{}
	// RAM bant genişliği: önce (PowerShell işlemciyi meşgul etmeden), tek/çift kanal doğrulaması için
	cok, tek := ramBantOlc()
	s["ramBant"] = map[string]any{"okumaGBs": math.Round(cok*10) / 10, "tekCekirdekGBs": math.Round(tek*10) / 10, "cekirdek": runtime.NumCPU()}
	c := powershellKomut(sistemBetigi)
	sonuc := make(chan []byte, 1)
	go func() {
		b, _ := c.Output()
		sonuc <- b
	}()
	select {
	case b := <-sonuc:
		json.Unmarshal([]byte(strings.TrimSpace(string(b))), &s)
	case <-time.After(60 * time.Second):
		if c.Process != nil {
			c.Process.Kill()
		}
	}
	s["monitorHz"] = monitorHz()
	s["ekranGen"], s["ekranYuk"] = ekranCozunurluk()
	nvOnce.Do(func() { nvmlHazirla() })
	if nv.hazir {
		s["gpu"] = nv.ad
		s["nvidiaSurucu"] = nv.surucu
		g := gpuOku()
		s["pcieMax"] = map[string]int{"nesil": g.nesilMax, "genislik": g.genMax}
		s["gpuGucSiniri"] = g.gucSinir
		s["gpuGucVarsayilan"] = g.gucVarsayilan
		s["gpuSaatMax"] = g.saatMax
		s["bar1MB"] = nvBAR1()
		s["vramMB"] = g.vramTop
	}
	sistemMu.Lock()
	for k, v := range sistem { // oyunDiskiBul'un önceden yazdıkları kalsın
		if _, var_ := s[k]; !var_ {
			s[k] = v
		}
	}
	sistem = s
	sistemMu.Unlock()
	close(sistemHazir)
}

// Ana ekranın çözünürlüğü (gerçek piksel); okunamazsa 0
func ekranCozunurluk() (int, int) {
	dm := new([220]byte) // DEVMODEW
	*(*uint16)(unsafe.Pointer(&dm[68])) = 220
	if r, _, _ := pEnumDisplaySettingsW.Call(0, ^uintptr(0) /* ENUM_CURRENT_SETTINGS */, uintptr(unsafe.Pointer(&dm[0]))); r == 0 {
		return 0, 0
	}
	return int(*(*uint32)(unsafe.Pointer(&dm[172]))), int(*(*uint32)(unsafe.Pointer(&dm[176])))
}

// Ana monitörün yenileme hızı (Hz)
func monitorHz() int {
	dm := new([220]byte)
	*(*uint16)(unsafe.Pointer(&dm[68])) = 220
	if r, _, _ := pEnumDisplaySettingsW.Call(0, ^uintptr(0), uintptr(unsafe.Pointer(&dm[0]))); r == 0 {
		return 0
	}
	return int(*(*uint32)(unsafe.Pointer(&dm[184]))) // dmDisplayFrequency
}

// Oyunun kurulu olduğu disk (tür: SSD/HDD, bağlantı: NVMe/SATA/USB, boş alan) ve oyun içi ayarlar
func oyunDiskiBul(oyunYolu string) {
	if len(oyunYolu) < 2 || oyunYolu[1] != ':' {
		return
	}
	harf := strings.ToUpper(oyunYolu[:1])
	sistemMu.Lock()
	if diskBakildi[harf] {
		sistemMu.Unlock()
		return
	}
	diskBakildi[harf] = true
	sistemMu.Unlock()
	betik := "$ErrorActionPreference='SilentlyContinue';[Console]::OutputEncoding=[Text.Encoding]::UTF8\n$d=Get-Partition -DriveLetter " + harf +
		`|Get-Disk;$p=Get-PhysicalDisk|Where-Object{$_.DeviceId -eq "$($d.Number)"}` + "\n$v=Get-Volume -DriveLetter " + harf +
		"\n[ordered]@{harf='" + harf +
		`';ad=$p.FriendlyName;tur="$($p.MediaType)";baglanti="$($p.BusType)";bosGB=[math]::Round($v.SizeRemaining/1GB);gb=[math]::Round($v.Size/1GB)}|ConvertTo-Json -Compress`
	b, err := powershellKomut(betik).Output()
	if err != nil {
		return
	}
	d := map[string]any{}
	if json.Unmarshal([]byte(strings.TrimSpace(string(b))), &d) == nil {
		sistemMu.Lock()
		sistem["oyunYolu"] = oyunYolu
		sistem["oyunDiski"] = d
		sistemMu.Unlock()
	}
	if a := oyunAyarlari(oyunYolu); len(a) > 0 {
		sistemMu.Lock()
		sistem["oyunAyar"] = a
		sistemMu.Unlock()
	}
}
