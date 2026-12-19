//go:build windows

// 📊 Performans Testi bağlantısı: oyun kaydı ve analizi tek yerde (Performans Testi) dursun diye
//   - Özet ekranındaki ⏺ düğmesi Performans Testi'nin kaydını başlatır/bitirir (açık değilse "--kayit" ile açar).
//     Performans Testi bulunamazsa Slayer'ın kendi (eski) kaydı çalışır.
//   - Performans Testi kayıt sırasında işlemci sıcaklığını ve ısı sınırını /api/isi'den okur.
//   - Performans Testi raporları "Oyun kayıtları" listesinde görünür, tıklayınca tam rapor açılır.
package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

var (
	pOpenEventW  = kernel32.NewProc("OpenEventW")
	pSetEvent    = kernel32.NewProc("SetEvent")
	pOpenMutexW  = kernel32.NewProc("OpenMutexW")
	ptKayitBas   time.Time // Performans Testi kaydının başladığını gördüğümüz an (özet ekranındaki süre için)
	ptKayitMu    sync.Mutex
	isiMu        sync.Mutex
	isiOnbellek  map[string]any
	isiOnbellekZ time.Time
)

func u16p(s string) *uint16 { p, _ := syscall.UTF16PtrFromString(s); return p }

// Performans Testi'nin yeri: çalışıyorsa onun yolu, değilse bilinen yerler
func ptYolu() string {
	ev := os.Getenv("USERPROFILE")
	exe, _ := os.Executable()
	for _, y := range []string{
		filepath.Join(ev, "Desktop", "Performans Testi", "PerformansTesti.exe"),
		filepath.Join(ev, "OneDrive", "Desktop", "Performans Testi", "PerformansTesti.exe"),
		filepath.Join(ev, "OneDrive", "Masaüstü", "Performans Testi", "PerformansTesti.exe"),
		filepath.Join(filepath.Dir(exe), "Performans Testi", "PerformansTesti.exe"),
	} {
		if _, err := os.Stat(y); err == nil {
			return y
		}
	}
	return ""
}

// Performans Testi şu an kayıt alıyor mu (kayıt sürerken adlı bir işaret tutar)
func ptKayitta() bool {
	h, _, _ := pOpenMutexW.Call(0x00100000 /* SYNCHRONIZE */, 0, uintptr(unsafe.Pointer(u16p("PerformansTesti-Kayitta"))))
	ptKayitMu.Lock()
	defer ptKayitMu.Unlock()
	if h == 0 {
		ptKayitBas = time.Time{}
		return false
	}
	pCloseHandle.Call(h)
	if ptKayitBas.IsZero() {
		ptKayitBas = time.Now()
	}
	return true
}

func ptKayitSuresi() time.Duration {
	ptKayitMu.Lock()
	defer ptKayitMu.Unlock()
	if ptKayitBas.IsZero() {
		return 0
	}
	return time.Since(ptKayitBas)
}

// ⏺: Performans Testi'ne "kaydı başlat/bitir" de; kapalıysa kayıtla aç. Bulunamazsa false (eski kayıt çalışsın).
func ptKayitDegistir() bool {
	if h, _, _ := pOpenEventW.Call(0x0002 /* EVENT_MODIFY_STATE */, 0, uintptr(unsafe.Pointer(u16p("PerformansTesti-Degistir")))); h != 0 {
		pSetEvent.Call(h)
		pCloseHandle.Call(h)
		return true
	}
	y := ptYolu()
	if y == "" {
		return false
	}
	c := exec.Command(y, "--kayit") // Slayer yönetici olarak çalıştığı için izin sormadan açılır
	c.Dir = filepath.Dir(y)
	if c.Start() != nil {
		return false
	}
	go c.Wait()
	return true
}

// /api/isi: Performans Testi'nin kayıt sırasında saniyede bir okuduğu işlemci sıcaklığı ve ısı sınırı.
// Isı sınırı açıksa zaten ölçülmüş değeri verir (ek iş yok); kapalıysa en fazla 2 sn'de bir okur.
func isiAnlik() map[string]any {
	s := sinirBilgi()
	if c, _ := s["cpuC"].(int); c > 0 {
		return map[string]any{"ok": true, "cpuC": c, "sinirMHz": s["sinirMHz"], "hedef": s["hedef"], "tavan": s["tavan"]}
	}
	isiMu.Lock()
	defer isiMu.Unlock()
	if time.Since(isiOnbellekZ) < 2*time.Second && isiOnbellek != nil {
		return isiOnbellek
	}
	isiOnbellekZ = time.Now()
	isiOnbellek = map[string]any{"ok": false}
	if r, err := yard.sor("isi"); err == nil {
		if ok, _ := r["ok"].(bool); ok {
			isiOnbellek = map[string]any{"ok": true, "cpuC": int(sayiAl(r["cpu"])), "sinirMHz": 0, "hedef": 0, "tavan": profilTavan()}
		}
	}
	return isiOnbellek
}

// ---------- Performans Testi raporları ----------
type ptRaporOzet struct {
	ID        string  `json:"id"`
	Baslangic string  `json:"baslangic"`
	Sure      int     `json:"sure"`
	Oyun      string  `json:"oyun"`
	FPSOrt    float64 `json:"fpsOrt"`
	Dusuk     float64 `json:"dusuk"`
	Takilma   int     `json:"takilma"`
	Puan      int     `json:"puan"`
	Not       string  `json:"not"`
	Bulgular  []bulgu `json:"bulgular"`
	Beklenti  *struct {
		Oyun string `json:"oyun"`
	} `json:"beklenti,omitempty"`
	Kaynak string `json:"kaynak"`
	Dosya  string `json:"dosya"`
}

func ptRaporKlasoru() string {
	if y := ptYolu(); y != "" {
		return filepath.Join(filepath.Dir(y), "Raporlar")
	}
	return ""
}

func ptRaporlari() []ptRaporOzet {
	d := ptRaporKlasoru()
	if d == "" {
		return nil
	}
	m, _ := filepath.Glob(filepath.Join(d, "*.json"))
	sort.Sort(sort.Reverse(sort.StringSlice(m)))
	var l []ptRaporOzet
	for _, y := range m {
		b, err := os.ReadFile(y)
		if err != nil {
			continue
		}
		var r ptRaporOzet
		if json.Unmarshal(b, &r) != nil {
			continue
		}
		r.Kaynak, r.Dosya = "pt", strings.TrimSuffix(filepath.Base(y), ".json")
		if r.Beklenti != nil && r.Beklenti.Oyun != "" && r.Oyun != "" {
			r.Oyun = r.Beklenti.Oyun // TslGame → PUBG
		}
		if r.Oyun == "" {
			r.Oyun = "Boşta test"
		}
		r.Beklenti = nil
		l = append(l, r)
		if len(l) >= 30 {
			break
		}
	}
	return l
}

// Performans Testi raporunu (HTML) varsayılan tarayıcıda aç
func ptRaporAc(dosya string) bool {
	if dosya == "" || strings.ContainsAny(dosya, `\/:`) || strings.Contains(dosya, "..") {
		return false
	}
	y := filepath.Join(ptRaporKlasoru(), dosya+".html")
	if _, err := os.Stat(y); err != nil {
		return false
	}
	pShellExecuteW.Call(0, uintptr(unsafe.Pointer(u16p("open"))), uintptr(unsafe.Pointer(u16p(y))), 0, 0, 1)
	return true
}

// En yeni Performans Testi raporunun adı: klasörün değişme zamanı aynıysa yeniden taramayız (durum her 1-2 sn'de sorulur)
var (
	ptSonMu    sync.Mutex
	ptSonZaman time.Time
	ptSonAd    string
)

func ptSonRapor() string {
	d := ptRaporKlasoru()
	if d == "" {
		return ""
	}
	st, err := os.Stat(d)
	if err != nil {
		return ""
	}
	ptSonMu.Lock()
	defer ptSonMu.Unlock()
	if st.ModTime().Equal(ptSonZaman) {
		return ptSonAd
	}
	m, _ := filepath.Glob(filepath.Join(d, "*.json"))
	sort.Strings(m)
	ad := ""
	if len(m) > 0 {
		ad = strings.TrimSuffix(filepath.Base(m[len(m)-1]), ".json")
	}
	ptSonZaman, ptSonAd = st.ModTime(), ad
	return ad
}
