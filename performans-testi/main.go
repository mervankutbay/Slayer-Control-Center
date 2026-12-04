//go:build windows

// Performans Testi: oyun sırasında FPS'in neden düştüğünü (işlemci, ekran kartı, RAM, disk, sürücü, ayar) bulmak için
// kayıt alan küçük program. Slayer Control Center'ın kayıt/rapor kısmından türetildi; bir arkadaşın masaüstü
// bilgisayarı (R5 7600 + RTX 5070 Ti, tek 16 GB RAM) için yazıldı ama her bilgisayarda çalışır.
//
// Kurulmaz, hiçbir ayarı değiştirmez, internete bir şey göndermez. Ctrl+Shift+R ile kayıt başlar/biter,
// rapor programın yanındaki Raporlar klasörüne .json + .html olarak yazılır ve tarayıcıda açılır.
//
// Derleme: GOOS=windows GOARCH=amd64 go build -ldflags="-H windowsgui -s -w" -o PerformansTesti.exe
package main

import (
	"os"
	"strings"
	"syscall"
	"unsafe"
)

func main() {
	// FPS ölçümü (ETW) yönetici izni ister
	if r, _, _ := pIsUserAnAdmin.Call(); r == 0 {
		exe, _ := os.Executable()
		param := strings.Join(os.Args[1:], " ")
		r, _, _ := pShellExecuteW.Call(0, uintptr(unsafe.Pointer(u16("runas"))), uintptr(unsafe.Pointer(u16(exe))), uintptr(unsafe.Pointer(u16(param))), 0, 1)
		if r <= 32 { // kullanıcı "Hayır" dedi
			mesaj("FPS'i ölçebilmek için yönetici izni gerekiyor. Tekrar açıp 'Evet' de.")
		}
		return
	}
	kayitIste := len(os.Args) > 1 && os.Args[1] == "--kayit" // Slayer'ın ⏺ düğmesi: açılınca kaydı başlat
	// Tek kopya
	if _, _, e := pCreateMutexW.Call(0, 0, uintptr(unsafe.Pointer(u16("PerformansTesti-Tek")))); e == syscall.Errno(183) /* ERROR_ALREADY_EXISTS */ {
		if kayitIste && calisanaKayitDe() {
			return
		}
		mesaj("Performans Testi zaten açık.")
		return
	}
	go olayBekle()
	acilistaKayit = kayitIste
	if pSetProcessDpiAwareCt.Find() == nil {
		pSetProcessDpiAwareCt.Call(^uintptr(3)) // PER_MONITOR_AWARE_V2: yazılar bulanık olmasın
	}
	// Ölçüm aracı oyundan işlemci çalmasın
	h, _, _ := pGetCurrentProcess.Call()
	pSetPriorityClass.Call(h, 0x4000 /* BELOW_NORMAL_PRIORITY_CLASS */)
	go sistemTopla() // ağır sistem okumaları: kayıt başlamadan bitmiş olsun
	pencereDongusu()
	// Kayıt sürerken kapatıldıysa (sağ tık → Kapat) kaydı boşa gitmesin: raporu yazıp aç
	if aktif, _ := kayitAktif(); aktif {
		if yol := kayitBitir(); yol != "" {
			ac(yol)
		}
	}
	fpsDurdur()
}
