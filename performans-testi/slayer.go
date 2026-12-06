//go:build windows

// 🔗 Slayer Control Center bağlantısı (aynı bilgisayarda açıksa):
//   - Kayıt sırasında işlemci sıcaklığını ve ısı sınırının uyguladığı hız sınırını Slayer'dan okur
//     (Windows işlemci sıcaklığını sürücüsüz vermiyor; Slayer kontrol çipinden okuyor). Sadece 127.0.0.1.
//   - Slayer'ın özet ekranındaki ⏺ düğmesi bu programın kaydını başlatıp bitirebilsin diye bir Windows olayı
//     ("PerformansTesti-Degistir") bekler; kayıt sürerken "PerformansTesti-Kayitta" adlı bir işaret tutar.
//
// Slayer kapalıysa hiçbir şey yapmaz (10 sn'de bir dosyaya bakar, ağ isteği atmaz).
package main

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unsafe"
)

var (
	slayerAnahtar string
	slayerDene    time.Time // anahtar yokken / bağlantı kopunca bir sonraki deneme
	slayerIstemci = &http.Client{Timeout: 400 * time.Millisecond}
)

// İşlemci °C, ısı sınırının hız sınırı (MHz, 0 = kısmıyor), ısı hedefi (°C, 0 = kapalı), oyun profilinin sabit
// hız tavanı (MHz, 0 = yok). Okunamazsa ok=false.
func slayerIsi() (cpuC, sinirMHz, hedef, tavan int, ok bool) {
	if slayerAnahtar == "" {
		if time.Now().Before(slayerDene) {
			return
		}
		slayerDene = time.Now().Add(10 * time.Second)
		b, err := os.ReadFile(filepath.Join(os.Getenv("LOCALAPPDATA"), "SlayerControlCenter", "oturum"))
		if err != nil {
			return
		}
		slayerAnahtar = strings.TrimSpace(string(b))
		if slayerAnahtar == "" {
			return
		}
	}
	istek, _ := http.NewRequest("GET", "http://127.0.0.1:47391/api/isi", nil)
	istek.Header.Set("x-anahtar", slayerAnahtar)
	yanit, err := slayerIstemci.Do(istek)
	if err != nil {
		slayerAnahtar, slayerDene = "", time.Now().Add(10*time.Second) // Slayer kapalı ya da yeniden açıldı
		return
	}
	defer yanit.Body.Close()
	if yanit.StatusCode != 200 {
		slayerAnahtar, slayerDene = "", time.Now().Add(10*time.Second)
		return
	}
	var v struct {
		CPUC     int `json:"cpuC"`
		SinirMHz int `json:"sinirMHz"`
		Hedef    int `json:"hedef"`
		Tavan    int `json:"tavan"`
	}
	if json.NewDecoder(yanit.Body).Decode(&v) != nil || v.CPUC <= 0 {
		return
	}
	return v.CPUC, v.SinirMHz, v.Hedef, v.Tavan, true
}

// ---------- Slayer'ın ⏺ düğmesi ----------
const (
	olayAdi       = "PerformansTesti-Degistir"
	kayitIsaretAd = "PerformansTesti-Kayitta"
)

var kayitIsaretH uintptr

// Kayıt sürüyor işareti (Slayer'ın özet ekranı "KAYIT" yazsın)
func kayitIsareti(acik bool) {
	if acik && kayitIsaretH == 0 {
		kayitIsaretH, _, _ = pCreateMutexW.Call(0, 0, uintptr(unsafe.Pointer(u16(kayitIsaretAd))))
	} else if !acik && kayitIsaretH != 0 {
		pCloseHandle.Call(kayitIsaretH)
		kayitIsaretH = 0
	}
}

// Slayer olayı tetikleyince kaydı başlat/bitir (pencere iş parçacığında)
func olayBekle() {
	h, _, _ := pCreateEventW.Call(0, 0 /* otomatik sıfırlanır */, 0, uintptr(unsafe.Pointer(u16(olayAdi))))
	if h == 0 {
		return
	}
	for {
		if r, _, _ := pWaitForSingleObject.Call(h, 0xFFFFFFFF); r != 0 {
			return
		}
		for anaHwnd == 0 {
			time.Sleep(200 * time.Millisecond)
		}
		pPostMessageW.Call(anaHwnd, wmDegistir, 0, 0)
	}
}

// İkinci kopya "--kayit" ile açıldıysa: çalışan kopyaya "kaydı değiştir" de
func calisanaKayitDe() bool {
	h, _, _ := pOpenEventW.Call(0x0002 /* EVENT_MODIFY_STATE */, 0, uintptr(unsafe.Pointer(u16(olayAdi))))
	if h == 0 {
		return false
	}
	pSetEvent.Call(h)
	pCloseHandle.Call(h)
	return true
}
