//go:build windows

// 🧾 Sistem bilgisi: kayıt başlamadan önce bir kez okunur (ağır işler oyun sırasında yapılmasın diye).
// İşlemci, RAM modülleri ve yuvaları, anakart/BIOS, diskler ve sağlıkları, son 30 günün donanım hata kayıtları,
// sürücüler, sorunlu aygıtlar, güç planındaki gizli işlemci ayarları, mikrokod, HAGS, Oyun Modu (sistem.ps1);
// ayrıca monitör, NVIDIA kartın güç sınırı/PCIe/Resizable BAR, oyunun diski ve oyun içi grafik ayarları.
package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"os/exec"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

//go:embed sistem.ps1
var sistemBetigi string

func powershell(ctx context.Context, betik string) []byte {
	c := exec.CommandContext(ctx, "powershell", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", betik)
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: gizliPencere}
	b, _ := c.Output()
	return b
}

func sistemTopla() map[string]any {
	ctx, iptal := context.WithTimeout(context.Background(), 60*time.Second)
	defer iptal()
	s := map[string]any{}
	if b := powershell(ctx, sistemBetigi); len(b) > 0 {
		json.Unmarshal(b, &s)
	}
	s["monitorHz"] = float64(monitorHz())
	g, y := ekranCozunurluk()
	s["ekranGen"], s["ekranYuk"] = float64(g), float64(y)
	if gpu := gpuOku(); gpu.var_ {
		s["gpu"] = gpu.ad
		s["nvidiaSurucu"] = nv.surucu
		s["pcieMax"] = map[string]any{"nesil": gpu.nesilMax, "genislik": gpu.genMax}
		s["gpuGucSiniri"] = gpu.gucSinir
		s["gpuGucVarsayilan"] = gpu.gucVarsayilan
		s["gpuSaatMax"] = gpu.saatMax
		s["bar1MB"] = nvBAR1()
		s["vramMB"] = gpu.vramTop
	}
	return s
}

// Ana ekranın çözünürlüğü (gerçek piksel)
func ekranCozunurluk() (int, int) {
	var dm [220]byte // DEVMODEW
	*(*uint16)(unsafe.Pointer(&dm[68])) = 220
	if r, _, _ := pEnumDisplaySettingsW.Call(0, ^uintptr(0) /* ENUM_CURRENT_SETTINGS */, uintptr(unsafe.Pointer(&dm[0]))); r == 0 {
		g, _, _ := pGetSystemMetrics.Call(0)
		y, _, _ := pGetSystemMetrics.Call(1)
		return int(g), int(y)
	}
	return int(*(*uint32)(unsafe.Pointer(&dm[172]))), int(*(*uint32)(unsafe.Pointer(&dm[176])))
}

// Ana monitörün yenileme hızı (Hz)
func monitorHz() int {
	var dm [220]byte
	*(*uint16)(unsafe.Pointer(&dm[68])) = 220
	if r, _, _ := pEnumDisplaySettingsW.Call(0, ^uintptr(0), uintptr(unsafe.Pointer(&dm[0]))); r == 0 {
		return 0
	}
	return int(*(*uint32)(unsafe.Pointer(&dm[184]))) // dmDisplayFrequency
}

// Oyunun kurulu olduğu disk (tür: SSD/HDD, bağlantı: NVMe/SATA/USB, boş alan) ve oyun içi ayarlar
func oyunDiskiBul(s map[string]any, oyunYolu string) {
	if oyunYolu == "" {
		return
	}
	s["oyunYolu"] = oyunYolu
	if len(oyunYolu) > 2 && oyunYolu[1] == ':' {
		harf := strings.ToUpper(oyunYolu[:1])
		if harf[0] >= 'A' && harf[0] <= 'Z' {
			betik := "$ErrorActionPreference='SilentlyContinue';[Console]::OutputEncoding=[Text.Encoding]::UTF8\n$d=Get-Partition -DriveLetter " + harf +
				`|Get-Disk;$p=Get-PhysicalDisk|Where-Object{$_.DeviceId -eq "$($d.Number)"}` + "\n$v=Get-Volume -DriveLetter " + harf +
				"\n[ordered]@{harf='" + harf +
				`';ad=$p.FriendlyName;tur="$($p.MediaType)";baglanti="$($p.BusType)";bosGB=[math]::Round($v.SizeRemaining/1GB);gb=[math]::Round($v.Size/1GB)}|ConvertTo-Json -Compress`
			ctx, iptal := context.WithTimeout(context.Background(), 30*time.Second)
			var d map[string]any
			if json.Unmarshal(powershell(ctx, betik), &d) == nil && d != nil {
				s["oyunDiski"] = d
			}
			iptal()
		}
	}
	if a := oyunAyarlari(oyunYolu); len(a) > 0 {
		s["oyunAyar"] = a
	}
}
