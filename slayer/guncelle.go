//go:build windows

package main

// Kendi kendini güncelleme. GitHub deposundaki küçük bir bilgi dosyasını (guncelleme/slayer.json)
// 6 saatte bir okur; daha yeni sürüm varsa exe'yi arka planda indirir, SHA-256 ile doğrular ve
// "Güncelle" denince: çalışan exe'nin adını .eski.exe yapar (Windows çalışan exe'nin adının
// değişmesine izin verir), yenisini yerine koyar, yenisini başlatır ve kapanır.
// Yeni sürüm açılınca eski dosyayı siler. Ağ trafiği: denetim başına ~300 bayt; exe sadece yeni sürümde.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

const (
	surumNo     = 20261225
	surumAd     = "10 Aralık 2026 · 12"
	guncelBilgi = "https://raw.githubusercontent.com/mervankutbay/Slayer-Control-Center/main/guncelleme/slayer.json"
	// GitHub API önbelleksiz (yayından hemen sonra görünür); saatte 60 istek sınırı var, aşılırsa raw'a düşer
	guncelAPI = "https://api.github.com/repos/mervankutbay/Slayer-Control-Center/contents/guncelleme/slayer.json"
)

type surumBilgisi struct {
	Surum  int           `json:"surum"`
	Ad     string        `json:"ad"`
	URL    string        `json:"url"`
	SHA256 string        `json:"sha256"`
	Boyut  int64         `json:"boyut"`
	Notlar string        `json:"notlar"`
	PT     *surumBilgisi `json:"pt,omitempty"` // Performans Testi'nin güncel exe'si (⏺ kaydını o yapıyor)
}

var (
	gnMu      sync.Mutex
	gnYeni    *surumBilgisi // indirilmiş ve doğrulanmış yeni sürüm
	gnHata    string
	gnDenetim time.Time
	gnMesgul  bool
)

func exeYolu() string {
	e, _ := os.Executable()
	return e
}

func yeniExeYolu() string { return strings.TrimSuffix(exeYolu(), ".exe") + ".yeni.exe" }
func eskiExeYolu() string { return strings.TrimSuffix(exeYolu(), ".exe") + ".eski.exe" }

var gnIstemci = &http.Client{Timeout: 2 * time.Minute}

func guncellemeDenetle() error {
	gnMu.Lock()
	if gnMesgul {
		gnMu.Unlock()
		return errors.New("denetim sürüyor")
	}
	gnMesgul = true
	gnMu.Unlock()
	defer func() {
		gnMu.Lock()
		gnMesgul, gnDenetim = false, time.Now()
		gnMu.Unlock()
	}()
	hata := func(err error) error {
		gnMu.Lock()
		gnHata = err.Error()
		gnMu.Unlock()
		return err
	}
	al := func(url string, api bool) (*http.Response, error) {
		istek, _ := http.NewRequest("GET", url, nil)
		istek.Header.Set("Cache-Control", "no-cache")
		istek.Header.Set("User-Agent", "SlayerControlCenter")
		if api {
			istek.Header.Set("Accept", "application/vnd.github.raw")
		}
		return (&http.Client{Timeout: 20 * time.Second}).Do(istek)
	}
	c, err := al(guncelAPI, true)
	if err != nil || c.StatusCode != 200 {
		if c != nil {
			c.Body.Close()
		}
		c, err = al(guncelBilgi+fmt.Sprintf("?t=%d", time.Now().Unix()/600), false)
	}
	if err != nil {
		return hata(errors.New("bağlantı yok"))
	}
	defer c.Body.Close()
	if c.StatusCode != 200 {
		return hata(fmt.Errorf("sunucu %d", c.StatusCode))
	}
	var s surumBilgisi
	if err := json.NewDecoder(io.LimitReader(c.Body, 64<<10)).Decode(&s); err != nil || s.URL == "" || len(s.SHA256) != 64 {
		return hata(errors.New("sürüm bilgisi okunamadı"))
	}
	gnMu.Lock()
	gnHata = ""
	zaten := gnYeni != nil && gnYeni.Surum == s.Surum
	gnMu.Unlock()
	if s.PT != nil {
		ptGuncelle(*s.PT) // sessizce: kullanıcıya sormadan, kayıt sürmüyorken
	}
	if s.Surum <= surumNo || zaten {
		return nil
	}
	// indir → doğrula
	yol := yeniExeYolu()
	if varolan, err := os.ReadFile(yol); err == nil && dogrula(varolan, s) == nil {
		gnMu.Lock()
		gnYeni = &s
		gnMu.Unlock()
		return nil
	}
	r, err := gnIstemci.Get(s.URL)
	if err != nil {
		return hata(errors.New("indirilemedi"))
	}
	defer r.Body.Close()
	if r.StatusCode != 200 {
		return hata(fmt.Errorf("indirme %d", r.StatusCode))
	}
	b, err := io.ReadAll(io.LimitReader(r.Body, 64<<20))
	if err != nil {
		return hata(errors.New("indirme yarıda kaldı"))
	}
	if err := dogrula(b, s); err != nil {
		return hata(err)
	}
	if err := os.WriteFile(yol, b, 0o755); err != nil {
		return hata(errors.New("dosya yazılamadı"))
	}
	gnMu.Lock()
	gnYeni = &s
	gnMu.Unlock()
	return nil
}

func dogrula(b []byte, s surumBilgisi) error {
	if s.Boyut > 0 && int64(len(b)) != s.Boyut {
		return errors.New("indirilen dosyanın boyutu tutmuyor")
	}
	if len(b) < 2 || b[0] != 'M' || b[1] != 'Z' {
		return errors.New("indirilen dosya exe değil")
	}
	h := sha256.Sum256(b)
	if !strings.EqualFold(hex.EncodeToString(h[:]), s.SHA256) {
		return errors.New("indirilen dosya doğrulanamadı (SHA-256)")
	}
	return nil
}

// Yeni sürümü yerine koy, başlat, bu kopyayı kapat
func guncellemeKur() error {
	gnMu.Lock()
	y := gnYeni
	gnMu.Unlock()
	if y == nil {
		return errors.New("hazır güncelleme yok")
	}
	b, err := os.ReadFile(yeniExeYolu())
	if err != nil || dogrula(b, *y) != nil {
		gnMu.Lock()
		gnYeni = nil
		gnMu.Unlock()
		return errors.New("indirilen dosya bozulmuş, tekrar indirilecek")
	}
	exe, eski := exeYolu(), eskiExeYolu()
	os.Remove(eski)
	if err := os.Rename(exe, eski); err != nil {
		return errors.New("çalışan dosyanın adı değiştirilemedi: " + err.Error())
	}
	if err := os.Rename(yeniExeYolu(), exe); err != nil {
		os.Rename(eski, exe) // geri al
		return errors.New("yeni sürüm yerine konamadı: " + err.Error())
	}
	go func() {
		time.Sleep(300 * time.Millisecond)
		cikisHazirla()
		if err := exec.Command(exe, "--guncellendi").Start(); err != nil {
			// başlatılamadı: eskiye dön ki uygulama kaybolmasın
			os.Rename(exe, yeniExeYolu())
			os.Rename(eski, exe)
			exec.Command(exe).Start()
		}
		os.Exit(0)
	}()
	return nil
}

func guncellemeIzle() {
	// önceki güncellemeden kalan eski exe'yi temizle (kilit kalkana kadar birkaç kez dene)
	go func() {
		for i := 0; i < 10; i++ {
			if err := os.Remove(eskiExeYolu()); err == nil || os.IsNotExist(err) {
				return
			}
			time.Sleep(3 * time.Second)
		}
	}()
	time.Sleep(60 * time.Second)
	for {
		guncellemeDenetle()
		time.Sleep(6 * time.Hour)
	}
}

func guncellemeDurumu() map[string]any {
	gnMu.Lock()
	defer gnMu.Unlock()
	d := map[string]any{"surum": surumNo, "surumAd": surumAd, "mesgul": gnMesgul, "hata": gnHata}
	if !gnDenetim.IsZero() {
		d["denetim"] = gnDenetim.Format("15:04")
	}
	if gnYeni != nil {
		d["yeni"] = map[string]any{"surum": gnYeni.Surum, "ad": gnYeni.Ad, "notlar": gnYeni.Notlar}
	}
	return d
}

// Performans Testi'ni güncelle: yüklü exe'nin SHA-256'sı bilgi dosyasındakinden farklıysa yenisini indirir,
// doğrular ve yerine koyar (çalışıyorsa bile adı değiştirilebilir; yeni sürüm bir sonraki açılışta çalışır).
// Kayıt sürüyorsa dokunmaz, bir sonraki denetimde yapar.
var ptSonHata string

func ptGuncelle(s surumBilgisi) {
	yol := ptYolu()
	if yol == "" || len(s.SHA256) != 64 || s.URL == "" || ptKayitta() {
		return
	}
	eski := strings.TrimSuffix(yol, ".exe") + ".eski.exe"
	os.Remove(eski) // önceki güncellemeden kalan
	if b, err := os.ReadFile(yol); err == nil {
		h := sha256.Sum256(b)
		if strings.EqualFold(hex.EncodeToString(h[:]), s.SHA256) {
			return // zaten güncel
		}
	}
	r, err := gnIstemci.Get(s.URL)
	if err != nil {
		ptSonHata = "indirilemedi"
		return
	}
	defer r.Body.Close()
	if r.StatusCode != 200 {
		ptSonHata = fmt.Sprintf("indirme %d", r.StatusCode)
		return
	}
	b, err := io.ReadAll(io.LimitReader(r.Body, 64<<20))
	if err != nil || dogrula(b, s) != nil {
		ptSonHata = "doğrulanamadı"
		return
	}
	yeni := strings.TrimSuffix(yol, ".exe") + ".yeni.exe"
	if os.WriteFile(yeni, b, 0o755) != nil {
		return
	}
	if err := os.Rename(yol, eski); err != nil {
		os.Remove(yeni)
		return
	}
	if err := os.Rename(yeni, yol); err != nil {
		os.Rename(eski, yol)
		return
	}
	os.Remove(eski) // çalışıyorsa silinemez, bir sonraki sefere kalır
	ptSonHata = ""
}
