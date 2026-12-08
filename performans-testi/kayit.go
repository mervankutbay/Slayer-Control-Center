//go:build windows

// ⏺ Kayıt: Ctrl+Shift+R (ya da ⏺) ile başlar. Önce sistem bilgisi okunur ("Hazırlanıyor"), 3 sn geri sayılır,
// sonra her saniye bir örnek alınır. Bitince analiz edilir: bulgular, puan, beklenen FPS, öneriler ve sistem puanı;
// Raporlar klasörüne .json (bana gönderilecek) ve .html (tarayıcıda açılan) olarak yazılır.
package main

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	_ "embed"
)

//go:embed rapor.html
var raporSablonu string

// Saniyelik örnek. JSON'da alan adlarıyla yazılır (rapor sayfası bu adları okur).
type ornek struct {
	T                                          int64
	FPS, MS, Dusuk, MaxMS                      float64
	CPU, Cekirdek, Thread, MHz, CPUW           float64
	GPU, GPUC, GPUW, GPUMHz, GPUFan            float64
	VRAM, VRAMTop, RAM, RAMTop                 float64
	Commit, CommitTop, Sayfa, Perf, DPC, Kesme float64
	Disk, DiskMS                               float64
	Pilde                                      bool
	Kisma                                      uint64
	PCIeNesil, PCIeGen                         int
	CPUC, Sinir, IsiHedef, Tavan               int // Slayer açıksa: işlemci °C, ısı sınırının hız sınırı (MHz), ısı hedefi (°C), profil hız tavanı (MHz)
	Oyun                                       string
}

type bulgu struct {
	Kod      string `json:"kod"`
	Seviye   string `json:"seviye"`
	Baslik   string `json:"baslik"`
	Aciklama string `json:"aciklama"`
}

type kategori struct {
	Ad   string `json:"ad"`
	Puan int    `json:"puan"`
}

type surec struct {
	Ad  string  `json:"ad"`
	Pay float64 `json:"pay"`
}

type oneri struct {
	Oncelik string   `json:"oncelik"`
	Baslik  string   `json:"baslik"`
	Adimlar []string `json:"adimlar"`
	Etki    string   `json:"etki"`
	agirlik int
}

type beklenti struct {
	Oyun       string  `json:"oyun"`
	Cozunurluk string  `json:"cozunurluk"`
	Ayar       string  `json:"ayar"`
	Alt        float64 `json:"alt"`
	Ust        float64 `json:"ust"`
	Olculen    float64 `json:"olculen"`
	Durum      string  `json:"durum"`
	Baslik     string  `json:"baslik"`
	Aciklama   string  `json:"aciklama"`
	Sinirlayan string  `json:"sinirlayan"`
}

type rapor struct {
	ID          string         `json:"id"`
	Baslangic   string         `json:"baslangic"`
	Sure        int            `json:"sure"`
	Oyun        string         `json:"oyun"`
	FPSOrt      float64        `json:"fpsOrt"`
	FPSMin      float64        `json:"fpsMin"`
	Dusuk       float64        `json:"dusuk"`
	Takilma     int            `json:"takilma"`
	GPUOrt      float64        `json:"gpuOrt"`
	ThreadOrt   float64        `json:"threadOrt"`
	GPUCMax     float64        `json:"gpuCMax"`
	Surecler    []surec        `json:"surecler"`
	KendiYuk    float64        `json:"kendiYuk"`
	Puan        int            `json:"puan"`
	Not         string         `json:"not"`
	Kategoriler []kategori     `json:"kategoriler"`
	Oneriler    []oneri        `json:"oneriler"`
	Beklenti    *beklenti      `json:"beklenti"`
	Sistem2     *sistemPuani   `json:"sistemPuani"`
	Sistem      map[string]any `json:"sistem"`
	Bulgular    []bulgu        `json:"bulgular"`
	Ornekler    []ornek        `json:"ornekler"`
}

// ---------- Pencerede kısa süre görünen bildirim ----------
var bil struct {
	sync.Mutex
	metin string
	son   time.Time
}

func bildir(m string) {
	bil.Lock()
	bil.metin, bil.son = m, time.Now().Add(6*time.Second)
	bil.Unlock()
}

func bildirimAl() string {
	bil.Lock()
	defer bil.Unlock()
	if time.Now().After(bil.son) {
		return ""
	}
	return bil.metin
}

func raporKlasoru() string {
	exe, _ := os.Executable()
	d := filepath.Join(filepath.Dir(exe), "Raporlar")
	os.MkdirAll(d, 0o755)
	return d
}

// Bu programın süreç adı (küçük harf, .exe'siz): exe yeniden adlandırılsa da kendi yükü ölçülsün
var kendiAd = func() string {
	exe, _ := os.Executable()
	return strings.ToLower(strings.TrimSuffix(filepath.Base(exe), filepath.Ext(exe)))
}()

// ---------- Kayıt durumu ----------
var kyt struct {
	sync.Mutex
	aktif, basladi bool
	bas            time.Time // örnekler bu andan sonra toplanır (başlarken 24 saat ileride)
	ornek          []ornek
	surecTop       map[string]float64 // program → toplam pay
	surecSay       int
}

// Kayıt açık mı ve başlangıçtan beri geçen süre
func kayitAktif() (bool, time.Duration) {
	kyt.Lock()
	defer kyt.Unlock()
	return kyt.aktif, time.Since(kyt.bas)
}

// Kayıt açıldı ama örnek toplanmaya başlanmadı (sistem bilgisi bekleniyor / geri sayım)
func kayitHazirlaniyor() bool {
	kyt.Lock()
	defer kyt.Unlock()
	return kyt.aktif && !kyt.basladi
}

func kayitBaslat() {
	kyt.Lock()
	kyt.aktif, kyt.basladi = true, false
	kyt.bas = time.Now().Add(24 * time.Hour)
	kyt.ornek, kyt.surecTop, kyt.surecSay = nil, map[string]float64{}, 0
	kyt.Unlock()
	// Ses yok (orijinaldeki tam sesli Beep kaldırıldı): kaydın başladığını pencere ve Slayer özeti gösteriyor
	go func() {
		// Sistem bilgisi (açılışta okunmaya başlandı) bitsin; en fazla 75 sn bekle
		select {
		case <-sistemHazir:
		case <-time.After(75 * time.Second):
		}
		if pid := oyunPid.Load(); pid != 0 {
			oyunDiskiBul(surecYolu(pid))
		}
		kyt.Lock()
		if kyt.aktif && !kyt.basladi {
			kyt.bas, kyt.basladi = time.Now().Add(3*time.Second), true
		}
		kyt.Unlock()
	}()
}

func kayitEkle(o ornek) {
	kyt.Lock()
	defer kyt.Unlock()
	if !kyt.aktif || !kyt.basladi || time.Now().Before(kyt.bas) {
		return
	}
	o.T = int64(time.Since(kyt.bas).Seconds())
	if len(kyt.ornek) < 14400 { // en fazla 4 saat
		kyt.ornek = append(kyt.ornek, o)
	}
}

func kayitSurecEkle(m map[string]float64) {
	kyt.Lock()
	defer kyt.Unlock()
	if !kyt.aktif || m == nil || time.Now().Before(kyt.bas) {
		return
	}
	for k, v := range m {
		kyt.surecTop[k] += v
	}
	kyt.surecSay++
}

// Kaydı bitir ve raporu yaz; .html raporun yolunu döndürür (rapor çıkmadıysa "")
func kayitBitir() string {
	kyt.Lock()
	o, bas := kyt.ornek, kyt.bas
	pay := map[string]float64{}
	for k, v := range kyt.surecTop {
		if kyt.surecSay > 0 {
			pay[k] = v / float64(kyt.surecSay)
		}
	}
	kyt.aktif, kyt.basladi = false, false
	kyt.ornek, kyt.surecTop, kyt.surecSay = nil, nil, 0
	kyt.Unlock()
	// Son 3 sn: oyundan çıkıp kaydı durdurma anı
	for len(o) > 0 && o[len(o)-1].T > int64(time.Since(bas).Seconds())-3 {
		o = o[:len(o)-1]
	}
	// İlk 3 sn: kaydı başlatırken (⏺'e tıklayınca oyun odağı kaybeder) kareler bozulur
	for len(o) > 0 && o[0].T < 3 {
		o = o[1:]
	}
	if len(o) < 10 {
		bildir("Kayıt çok kısa, rapor çıkmadı (en az 2-3 dk oyna)")
		return ""
	}
	sistemMu.Lock()
	s := make(map[string]any, len(sistem))
	for k, v := range sistem {
		s[k] = v
	}
	sistemMu.Unlock()
	r := analiz(o, bas, s, pay)
	b, _ := json.Marshal(r)
	d := raporKlasoru()
	ad := r.ID
	if r.Oyun != "" {
		ad = r.ID + "-" + strings.Map(func(c rune) rune { // dosya adında olamayacak karakterler
			if strings.ContainsRune(`\/:*?"<>|`, c) {
				return '_'
			}
			return c
		}, r.Oyun)
	}
	os.WriteFile(filepath.Join(d, ad+".json"), b, 0o644)
	yol := filepath.Join(d, ad+".html")
	os.WriteFile(yol, []byte(strings.Replace(raporSablonu, "/*VERI*/null", string(b), 1)), 0o644)
	return yol
}

// ---------- Yardımcılar ----------
func ort(l []float64) float64 {
	if len(l) == 0 {
		return 0
	}
	t := 0.0
	for _, v := range l {
		t += v
	}
	return t / float64(len(l))
}

func yuzdelik(l []float64, p float64) float64 {
	if len(l) == 0 {
		return 0
	}
	c := append([]float64(nil), l...)
	sort.Float64s(c)
	return c[int(math.Min(float64(len(c)-1), math.Max(0, p*float64(len(c)-1))))]
}

func oran(l []float64, f func(float64) bool) float64 {
	if len(l) == 0 {
		return 0
	}
	n := 0
	for _, v := range l {
		if f(v) {
			n++
		}
	}
	return float64(n) / float64(len(l))
}

func sayi(v any) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case int:
		return float64(x)
	}
	return 0
}

func dizi(v any) string {
	d, _ := v.(string)
	return d
}

func liste(v any) []map[string]any {
	var l []map[string]any
	switch x := v.(type) {
	case []any:
		for _, e := range x {
			if m, ok := e.(map[string]any); ok {
				l = append(l, m)
			}
		}
	case map[string]any: // PowerShell tek öğeli diziyi bazen nesne olarak verir
		l = append(l, x)
	}
	return l
}

// RAM yuvasının kanal harfi (A, B...): "DIMM_A2", "ChannelB-DIMM1", "Controller1-ChannelA"... Bilinmiyorsa "".
var (
	kanalDeseni      = regexp.MustCompile(`(?i)(?:channel\s*|dimm[\s_-]*|^|[^a-z])([a-d])[\s_-]*\d?\s*$|channel\s*([a-d])`)
	denetleyiciDesen = regexp.MustCompile(`(?i)controller\s*(\d)`)
)

func kanalHarfi(yuva, banka string) string {
	// Bazı anakartlar denetleyiciyi de yazar ("Controller1-ChannelA"): kanal adının önüne eklenir
	ctrl := ""
	for _, s := range []string{yuva, banka} {
		if m := denetleyiciDesen.FindStringSubmatch(s); m != nil {
			ctrl = m[1]
			break
		}
	}
	for _, s := range []string{yuva, banka} {
		if m := kanalDeseni.FindStringSubmatch(strings.TrimSpace(s)); m != nil {
			for _, x := range m[1:] {
				if x != "" {
					return ctrl + strings.ToUpper(x)
				}
			}
		}
	}
	return ctrl
}

// Modülün üretildiği hız (MT/s), parça numarasından. Bilinmiyorsa 0.
var (
	hizDeseni = regexp.MustCompile(`(?:^|[^0-9])(4[89]00|5[0-9]00|6[0-9]00|7[0-9]00|8[0-4]00|2[1-9]33|2[4-9]00|3[0-9]00|3[0-9]33|4[0-6]00)(?:[^0-9]|$)`)
	kingston  = regexp.MustCompile(`^KF[45](\d{2})C`) // KF560C36... → 6000
	crucial   = regexp.MustCompile(`^CT\d+G(\d{2})C`) // CT16G56C46... → 5600
)

func modelHizi(model string) float64 {
	m := strings.ToUpper(strings.TrimSpace(model))
	if x := kingston.FindStringSubmatch(m); x != nil {
		v, _ := strconv.Atoi(x[1])
		return float64(v) * 100
	}
	if x := crucial.FindStringSubmatch(m); x != nil {
		v, _ := strconv.Atoi(x[1])
		return float64(v) * 100
	}
	if x := hizDeseni.FindStringSubmatch(m); x != nil {
		v, _ := strconv.Atoi(x[1])
		if v%100 == 33 { // 3733 → 3733 MT/s
			return float64(v)
		}
		return float64(v)
	}
	return 0
}

// Intel 13./14. nesil masaüstü i7/i9 (voltaj hatası; 0x12B mikrokodu şart)
var intelDesen = regexp.MustCompile(`I[79]-1[34]\d{3}([A-Z]*)`)

func intelKararsizRisk(cpu string) bool {
	m := intelDesen.FindStringSubmatch(strings.ToUpper(cpu))
	return m != nil && !strings.ContainsAny(m[1], "HUP") // H/HX/U/P: dizüstü, etkilenmiyor
}

var dizustuDesen = regexp.MustCompile(`\d{4,5}(HX|HS|H|U|P)\b|RYZEN.*\d{4}(HS|H|U)\b`)

func dizustuCPU(cpu string) bool { return dizustuDesen.MatchString(strings.ToUpper(cpu)) }

// Program adlarının tanınır hali
// Oyunların yanında çalışan ve kapatılamayan süreçler: arka plan programı olarak raporlanmaz
var oyunYardimcisi = map[string]bool{
	"leagueclient": true, "leagueclientux": true, "leagueclientuxrender": true, "riotclientservices": true, "riotclientux": true,
	"riotclientuxrender": true, "riotclientcrashhandler": true, "vgc": true, "vgtray": true,
	"easyanticheat": true, "easyanticheat_eos": true, "beservice": true, "battleye": true, "faceitclient": true, "faceitservice": true,
	"steam": true, "steamwebhelper": true, "epicgameslauncher": true, "epicwebhelper": true, "eadesktop": true, "eabackgroundservice": true,
	"battle.net": true, "agent": true, "ubisoftconnect": true, "upc": true,
}

var programAdlari = map[string]string{
	"chrome": "Chrome", "msedge": "Edge", "firefox": "Firefox", "opera": "Opera", "discord": "Discord", "obs64": "OBS",
	"medal": "Medal", "overwolf": "Overwolf", "outplayed": "Outplayed", "icue": "Corsair iCUE",
	"armourycrate.service": "Armoury Crate", "lightingservice": "ASUS Aura", "nzxt cam": "NZXT CAM",
	"steamwebhelper": "Steam tarayıcısı", "msmpeng": "Windows Defender taraması", "searchindexer": "Windows arama dizini",
	"onedrive": "OneDrive", "wallpaper64": "Wallpaper Engine", "wallpaper32": "Wallpaper Engine", "rtss": "RivaTuner",
	"msiafterburner": "MSI Afterburner", "nvcontainer": "NVIDIA kaplaması", "gamebar": "Xbox Game Bar",
	"tiworker": "Windows Update", "musnotification": "Windows Update", "spotify": "Spotify",
}

// Sorunlu aygıt kodlarının anlamı (Aygıt Yöneticisi)
func aygitKodu(k int) string {
	if a, ok := aciklama[k]; ok {
		return a
	}
	return "bilinmeyen sorun"
}

var aciklama = map[int]string{1: "yanlış yapılandırılmış", 3: "sürücü bozuk", 10: "başlatılamıyor", 12: "kaynak yetersiz", 14: "yeniden başlatma gerekli",
	18: "yeniden kurulmalı", 19: "kayıt defteri hatası", 21: "kaldırılıyor", 24: "yok ya da çalışmıyor", 28: "sürücü kurulu değil",
	31: "sürücü yüklenemedi", 32: "sürücü devre dışı", 37: "sürücü başlatılamadı", 39: "sürücü bozuk ya da eksik", 22: "devre dışı bırakılmış", 43: "aygıt hata bildirdi", 45: "bağlı değil", 51: "başka bir aygıtı bekliyor (genelde eksik yonga seti sürücüsü)", 52: "imzasız sürücü"}

// ---------- Analiz ----------
func analiz(hepsi []ornek, bas time.Time, s map[string]any, surecPay map[string]float64) rapor {
	r := &rapor{ID: bas.Format("20060102-150405"), Baslangic: bas.Format("02.01.2006 15:04"), Sure: int(hepsi[len(hepsi)-1].T) + 1, Sistem: s, Ornekler: hepsi}
	bul := func(kod, sv, baslik, ac string, a ...any) {
		r.Bulgular = append(r.Bulgular, bulgu{kod, sv, baslik, fmt.Sprintf(ac, a...)})
	}

	// Oyun: en çok kare basan
	say := map[string]int{}
	for _, x := range hepsi {
		if x.FPS > 0 {
			say[x.Oyun]++
		}
	}
	for ad, n := range say {
		if n > say[r.Oyun] {
			r.Oyun = ad
		}
	}
	var o []ornek // oyunun kare bastığı saniyeler
	for _, x := range hepsi {
		if x.FPS > 0 && x.Oyun == r.Oyun {
			o = append(o, x)
		}
	}
	al := func(f func(x ornek) float64) []float64 {
		l := make([]float64, 0, len(o))
		for _, x := range o {
			if v := f(x); v >= 0 {
				l = append(l, v)
			}
		}
		return l
	}
	oran := func(f func(x ornek) bool) float64 {
		n := 0
		for _, x := range o {
			if f(x) {
				n++
			}
		}
		return float64(n) / float64(len(o))
	}
	fps := al(func(x ornek) float64 { return x.FPS })
	ms := al(func(x ornek) float64 { return x.MS })
	dusuk := al(func(x ornek) float64 {
		if x.Dusuk > 0 {
			return x.Dusuk
		}
		return -1
	})
	gpu := al(func(x ornek) float64 { return x.GPU })
	thread := al(func(x ornek) float64 { return x.Thread })
	cekirdek := al(func(x ornek) float64 { return x.Cekirdek })
	r.FPSOrt, r.FPSMin, r.Dusuk = ort(fps), yuzdelik(fps, 0), yuzdelik(dusuk, 0.5)
	r.GPUOrt, r.ThreadOrt = ort(gpu), ort(thread)
	for _, x := range hepsi {
		r.GPUCMax = max(r.GPUCMax, x.GPUC)
	}
	gpuAd, _ := s["gpu"].(string)
	cpuAd := ""
	if c, ok := s["cpu"].(map[string]any); ok {
		cpuAd, _ = c["ad"].(string)
	}
	amd := strings.Contains(strings.ToUpper(cpuAd), "AMD")
	// Yük altında en hızlı çekirdeğin hızı (GHz): %90'lık dilimdeki performans × taban frekans
	// Yük altında en hızlı çekirdeğin hızı (GHz): anma hızına göre %'nin %90'lık dilimi × taban MHz
	enHizliGHz := func() float64 {
		c, _ := s["cpu"].(map[string]any)
		taban := sayi(c["tabanMHz"])
		if taban < 0 {
			taban = 0
		}
		return yuzdelik(al(func(x ornek) float64 { return x.Perf }), 0.9) * taban / 100 / 1000
	}

	// ===== Sistem (kayıttan önce okunan) =====
	// RAM modülleri
	tekKanal := false
	if ram, ok := s["ram"].([]any); ok && len(ram) > 0 {
		top, ayarli, hiz := 0.0, 0.0, 0.0
		var yuvalar []string
		modeller, boyutlar, kanallar := map[string]bool{}, map[float64]bool{}, map[string]int{}
		for _, x := range ram {
			m, _ := x.(map[string]any)
			top += sayi(m["gb"])
			ayarli = sayi(m["ayarli"])
			model, _ := m["model"].(string)
			hiz = max(hiz, sayi(m["hiz"]), modelHizi(model))
			yuvalar = append(yuvalar, fmt.Sprintf("%v: %v GB", m["yuva"], m["gb"]))
			modeller[strings.TrimSpace(model)] = true
			boyutlar[sayi(m["gb"])] = true
			yuva, _ := m["yuva"].(string)
			banka, _ := m["banka"].(string)
			kanallar[kanalHarfi(yuva, banka)]++
		}
		// Anakarttaki RAM yuvası sayısı (Windows'un bildirdiği; modül sayısından azsa güvenilmez)
		yuva := int(sayi(s["yuvaSayisi"]))
		if yuva < len(ram) {
			yuva = 0
		}
		// Lehimli LPDDR: kanal düzeni üretimde sabittir (çok kanallı), modül eklenip çıkarılamaz
		lehimli := false
		for _, x := range ram {
			m, _ := x.(map[string]any)
			switch int(sayi(m["tip"])) {
			case 27, 28, 29, 30, 35: // SMBIOS: LPDDR, LPDDR2, LPDDR3, LPDDR4, LPDDR5
				lehimli = true
			}
		}
		// Bant genişliği ölçümü (program açılırken): yuva adlarından bağımsız tek/çift kanal kararı
		bant := ""
		bantMetin := ""
		if rb, ok := s["ramBant"].(map[string]any); ok {
			cok, tekC := sayi(rb["okumaGBs"]), sayi(rb["tekCekirdekGBs"])
			bant = bantKanal(cok, tekC, ayarli, int(sayi(rb["cekirdek"])))
			if cok > 0 && ayarli > 0 {
				bantMetin = fmt.Sprintf(" Ölçülen RAM okuma hızı %.0f GB/sn (tek kanalın üst sınırı bu hızda %.0f GB/sn).", cok, ayarli*8/1000)
			}
		}
		switch {
		case lehimli:
			bul("ram_lehimli", "bilgi", fmt.Sprintf("RAM anakarta lehimli (LPDDR), %.0f GB", top), "Bu tür RAM üretimde çok kanallı bağlanır; kanal düzeni değiştirilemez ve modül eklenemez.")
		case len(ram) == 1 && bant == "cift":
			// Windows tek modül gösteriyor ama ölçüm çok kanallı: lehimli + modül karışımı ya da tek kayıtla bildirilen RAM
			bul("ram_duzen", "iyi", fmt.Sprintf("RAM: %.0f GB, çok kanallı çalışıyor", top), "Windows tek modül bildiriyor (%s) ama ölçülen hız tek kanalın üstünde: RAM çok kanallı çalışıyor.%s", strings.Join(yuvalar, ", "), bantMetin)
		case len(ram) == 1 && yuva == 1:
			bul("ram_tek_kanal_yuvasiz", "uyari", "RAM tek kanal (boş yuva yok)", "Tek RAM modülü takılı (%s) ve anakartta başka RAM yuvası görünmüyor. Tek kanal %%1 düşük FPS'i ve takılmaları bozar; bu cihazda çift kanala geçmek için modülü değiştirmek yetmez, ancak çift yuvalı bir cihazda mümkün.", strings.Join(yuvalar, ", "))
			tekKanal = true
		case len(ram) == 1:
			nereye := "anakart kılavuzunun 'iki modül' için gösterdiği yuvaya (masaüstü anakartların çoğunda A2 + B2)"
			if yuva == 2 {
				nereye = "boştaki diğer yuvaya (iki yuvalı kartlarda her yuva ayrı kanaldadır)"
			}
			bul("ram_tek_kanal", "sorun", "RAM tek modül = tek kanal", "Bilgisayarda tek RAM modülü takılı (%s). İşlemci RAM'e tek yoldan ulaşıyor, bant genişliği yarıya iniyor. Oyunlarda en çok %%1 düşük FPS'i ve takılmaları bozar: ortalama FPS iyi görünse de oyun dalgalı hisseder. Çözüm: aynı modelden ikinci modül alıp %s takmak.", strings.Join(yuvalar, ", "), nereye)
			tekKanal = true
		default:
			duzenNot := ""
			switch {
			case bant == "cift":
				duzenNot = " Ölçüm çok kanallı çalıştığını doğruluyor."
			case len(ram) == 2 && yuva == 2 && bant != "tek":
				duzenNot = " İki yuvanın ikisi de dolu: her yuva ayrı kanalda olduğu için çift kanal çalışıyor."
			case len(ram) == 2 && kanallar[""] > 0 && bant != "tek":
				duzenNot = " Yuva adlarından kanal düzeni anlaşılamıyor; iki modülün anakart kılavuzunun 'iki modül' için gösterdiği yuvalarda olduğunu kontrol et."
			}
			// Çift kanal doğrulandıysa olumlu (yeşil) göster
			duzenSv := "bilgi"
			if bant == "cift" || (len(ram) == 2 && bant != "tek" && (yuva == 2 || (kanallar[""] == 0 && len(kanallar) == 2))) {
				duzenSv = "iyi"
			}
			bul("ram_duzen", duzenSv, fmt.Sprintf("RAM: %d modül, %.0f GB", len(ram), top), "Takılı yuvalar: %s.%s%s", strings.Join(yuvalar, ", "), duzenNot, bantMetin)
			// İki yuvalı kartta (dizüstüler) iki modül varsa ikisi ayrı kanaldadır: yuva adlarına bakmaya gerek yok.
			// Daha çok yuvada yalnızca adlar kanalı açıkça söylüyorsa (DIMM_A1/A2, ChannelA...) karar verilir.
			adlarAyni := len(ram) == 2 && kanallar[""] == 0 && len(kanallar) == 1
			switch {
			case bant == "cift":
				// ölçüm kesin: adlar ne derse desin çok kanallı
			case bant == "tek" && (adlarAyni || (yuva != 2 && kanallar[""] > 0)):
				bul("ram_ayni_kanal", "sorun", "RAM tek kanal çalışıyor (ölçüldü)", "%d modül takılı (%s) ama ölçülen okuma hızı tek kanal seviyesinde: modüller aynı kanalda.%s Anakart kılavuzunun 'iki modül' için gösterdiği yuvalara (masaüstü anakartların çoğunda A2 + B2) tak.", len(ram), strings.Join(yuvalar, ", "), bantMetin)
				tekKanal = true
			case bant == "tek":
				// yuva adları/sayısı çift kanal diyor, ölçüm tek: arka plan yükü de düşürmüş olabilir
				bul("ram_bant_dusuk", "uyari", "RAM hızı tek kanal seviyesinde ölçüldü", "Yuvalara göre çift kanal olmalı (%s) ama ölçülen okuma hızı tek kanal seviyesinde.%s Program açılırken arka planda ağır bir iş varsa ölçüm düşük çıkabilir: oyun ve diğer programlar kapalıyken programı yeniden açıp tekrar kayıt al. Sonuç aynıysa modülleri çıkarıp yeniden tak ve BIOS'ta RAM ayarlarını kontrol et.", strings.Join(yuvalar, ", "), bantMetin)
			case len(ram) == 2 && yuva != 2 && adlarAyni:
				bul("ram_ayni_kanal", "sorun", "İki RAM aynı kanalda görünüyor", "Yuva adlarına göre iki modül de aynı kanalda (%s): bu durumda çift kanal çalışmaz. Anakart kılavuzunun 'iki modül' için gösterdiği yuvalara (masaüstü anakartların çoğunda A2 + B2) tak. Adlar BIOS'tan geldiği için nadiren yanlış olabilir; kılavuzla karşılaştır.", strings.Join(yuvalar, ", "))
				tekKanal = true
			}
			if len(modeller) > 1 || len(boyutlar) > 1 {
				bul("ram_karisik", "uyari", "Farklı RAM modülleri karışık", "Takılı modüller aynı model/boyut değil. Bu, XMP/EXPO'nun kararsız çalışmasına ya da RAM'in düşük hıza inmesine yol açabilir. Mümkünse aynı set kullanılmalı.")
			}
		}
		if ayarli > 0 && hiz > 0 && hiz-50 > ayarli {
			bul("ram_yavas", "uyari", "RAM kendi hızında çalışmıyor", "Modüller %.0f MT/s için üretilmiş ama %.0f MT/s'de çalışıyor. BIOS'ta XMP (Intel) / EXPO (AMD) profili açılmalı; AMD Ryzen 7000/9000'de 6000 MT/s'e kadar sorunsuz çalışır.", hiz, ayarli)
		} else if ayarli > 0 {
			bul("ram_hiz", "iyi", fmt.Sprintf("RAM hızı %.0f MT/s", ayarli), "Modüllerin desteklediği hızda çalışıyor.")
		}
		if top > 0 && top < 15 {
			bul("ram_az", "uyari", fmt.Sprintf("Toplam RAM %.0f GB", top), "Günümüz oyunları için 16 GB alt sınır; 8 GB'ta takılmalar ve doku gecikmeleri normaldir.")
		}
	}
	monHz := sayi(s["monitorHz"])
	// Monitör
	if monHz > 0 && monHz < 100 && r.FPSOrt > monHz+20 {
		bul("monitor_hz", "uyari", fmt.Sprintf("Monitör %.0f Hz'de çalışıyor", monHz), "Oyun ortalama %.0f FPS veriyor ama ana monitör %.0f Hz'de: ekranda saniyede en fazla %.0f kare görünür. Monitör daha yüksek Hz destekliyorsa Ayarlar → Ekran → Gelişmiş ekran → Yenileme hızı'ndan en yükseğe al (kablo da desteklemeli; DisplayPort en iyisi).", r.FPSOrt, monHz, monHz)
	}
	// Güç planı
	if gp := dizi(s["gucPlani"]); func(k string) bool { return strings.Contains(k, "tasarruf") || strings.Contains(k, "saver") }(strings.ToLower(gp)) {
		bul("guc_plani", "uyari", "Güç planı: "+gp, "Güç tasarrufu planı işlemciyi yavaşlatır. Denetim Masası → Güç Seçenekleri'nden Dengeli ya da Yüksek performans seç.")
	}
	if cb, cg := sayi(s["cBosGB"]), sayi(s["cGB"]); cg > 0 && (cb < 15 || cb/cg < 0.1) {
		bul("c_dolu", "uyari", fmt.Sprintf("C: diskinde %.0f GB boş", cb), "Windows sanal bellek ve gölgelendirici önbelleği için C: diskini kullanır; dolu disk takılma yapar. En az 30-50 GB boş bırak.")
	}
	// Diskler
	for _, d := range liste(s["diskler"]) {
		ad := dizi(d["ad"])
		if sg, _ := d["saglik"].(string); sg != "" && !strings.EqualFold(sg, "Healthy") {
			bul("disk_saglik", "sorun", "Disk sağlık uyarısı: "+ad, "Windows bu diskin durumunu '%s' olarak bildiriyor. Önemli dosyaların yedeğini al; disk arızalanıyor olabilir ve takılmaların sebebi bu olabilir.", sg)
		}
		if y := sayi(d["yipranma"]); y >= 80 {
			bul("disk_yipranma", "uyari", fmt.Sprintf("SSD ömrünün %%%.0f'i kullanılmış: %s", y, ad), "SSD yıprandıkça yazma hızı düşer ve arıza riski artar. Yedek al, değiştirmeyi düşün.")
		}
		if i := sayi(d["isi"]); i >= 70 {
			bul("disk_isi", "uyari", fmt.Sprintf("SSD sıcak: %s (%.0f °C)", ad, i), "NVMe SSD'ler 70-80 °C'de kendini yavaşlatır. Anakartın SSD soğutucusunu (heatsink) tak, kasa hava akışını kontrol et.")
		}
		if h := sayi(d["okumaHatasi"]); h > 0 {
			bul("disk_hata", "sorun", "Diskte düzeltilemeyen okuma hatası: "+ad, "Disk %.0f kez okuyamadığı veri bildirmiş. Disk arızalanıyor olabilir: hemen yedek al.", h)
		}
	}
	// Donanım hata kayıtları (30 gün)
	wc, wp, wb, wt := sayi(s["wheaCpu"]), sayi(s["wheaPcie"]), sayi(s["wheaBellek"]), sayi(s["whea"])
	if wc > 0 {
		// WHEA 18 = düzeltilemeyen makine denetimi hatası (çökme); 19/20 = donanımın düzelttiği hata
		_, ayrik := s["wheaCpuOlumcul"]
		ol := sayi(s["wheaCpuOlumcul"])
		switch {
		case !ayrik || ol > 0 || wc >= 5:
			bul("whea_cpu", "sorun", fmt.Sprintf("İşlemci/bellek denetleyicisi hatası (%.0f kez, 30 gün)", wc), "Windows işlemcinin kendi bildirdiği donanım hatası (makine denetimi) kaydetmiş. Genelde kararsız RAM hız profili (EXPO/XMP), hız aşırtma, düşük voltaj ayarı ya da yetersiz/eskiyen BIOS; nadiren arızalı işlemci. Önce EXPO/XMP'yi bir alt hızla dene ve BIOS'u güncelle.")
		default:
			bul("whea_cpu", "uyari", fmt.Sprintf("Az sayıda düzeltilmiş işlemci hatası (%.0f kez, 30 gün)", wc), "İşlemci birkaç küçük hatayı kendisi düzeltmiş, çökme olmamış. Tek tük olması çoğu zaman önemsiz; sayı artarsa ya da çökme başlarsa EXPO/XMP ve hız aşırtma ayarlarına bakılmalı.")
		}
	}
	if wp > 0 {
		// WHEA 17 = düzeltilmiş PCIe hatası: donanım kendisi düzeltti. Az sayıda olması (ASPM güç tasarrufu, NVMe/Wi-Fi) yaygın ve zararsız.
		if wp > 30 || sayi(s["tdr"]) > 0 || sayi(s["nvHata"]) > 0 {
			bul("whea_pcie", "uyari", fmt.Sprintf("Sık PCIe bağlantı hatası (%.0f kez, 30 gün)", wp), "Windows ekran kartı, NVMe SSD ya da başka bir PCIe aygıtıyla anakart arasında düzeltilmiş bağlantı hataları kaydetmiş. Bu sıklıkta (ya da ekran kartı sürücü hatalarıyla birlikte) kartın yuvaya tam oturmaması, riser kablo ya da yuvadaki toz olabilir.")
		} else {
			bul("whea_pcie", "bilgi", fmt.Sprintf("Az sayıda düzeltilmiş PCIe hatası (%.0f kez, 30 gün)", wp), "Donanım bu hataları kendisi düzeltmiş; bu kadar az olması yaygın ve zararsız (genelde PCIe güç tasarrufu, NVMe ya da Wi-Fi kartı). Oyunda siyah ekran ya da ekran kartı kopması yaşanmıyorsa bir şey yapmaya gerek yok.")
		}
	}
	if wb > 0 {
		sv := "sorun"
		if wb < 3 {
			sv = "uyari"
		}
		bul("whea_bellek", sv, fmt.Sprintf("RAM hatası kaydı (%.0f kez, 30 gün)", wb), "Windows bellekte hata düzeltildiğini kaydetmiş: RAM kararsız ya da arızalı olabilir. EXPO/XMP'yi kapatıp Windows Bellek Tanılama (mdsched) ile test et.")
	}
	if diger := wt - wc - wp - wb; diger > 0 && wc+wp+wb == 0 {
		sv := "uyari"
		if diger <= 2 {
			sv = "bilgi"
		}
		bul("whea", sv, fmt.Sprintf("Son 30 günde %.0f donanım hatası kaydı", diger), "Windows donanım hatası (WHEA) kaydetmiş. Genelde kararsız RAM hız profili (EXPO/XMP), hız aşırtma ya da düşük voltaj ayarı yüzünden olur.")
	}
	if n := sayi(s["tdr"]) + sayi(s["nvHata"]); n > 0 {
		sv := "sorun" // tek bir kayıt (oyun/uygulama kaynaklı olabilir) uyarı, tekrar ediyorsa sorun
		if n < 3 {
			sv = "uyari"
		}
		bul("gpu_surucu_cokme", sv, fmt.Sprintf("Ekran kartı sürücüsü %.0f kez hata verdi (30 gün)", n), "Windows ekran kartının yanıt vermeyi kesip yeniden başlatıldığını (siyah ekran, oyunun donup kapanması) ya da NVIDIA sürücüsünün hata verdiğini kaydetmiş. Sebep genelde ekran kartı hız aşırtması, güç kablosu/güç kaynağı, aşırı ısınma ya da bozuk sürücü kurulumu; tekrar ederse kart arızası.")
	}
	if mk := sayi(s["mikrokod"]); intelKararsizRisk(cpuAd) && mk > 0 && mk < 0x12B {
		bul("intel_mikrokod", "sorun", fmt.Sprintf("Intel 13./14. nesil: BIOS güncellemesi şart (mikrokod 0x%X)", int(mk)), "Bu işlemci ailesinde (masaüstü i7/i9) eski mikrokodla zamanla kalıcı hasar veren bilinen bir voltaj hatası var; belirtisi oyunlarda rastgele çökme ve 'video belleği yetersiz' hataları. Intel'in 0x12B ve sonrası mikrokodunu içeren son BIOS'u hemen yükle. Çökme zaten başladıysa Intel'in uzatılmış garantisi kapsamında değişim mümkün.")
	}
	if n := sayi(s["anikapanma"]); n >= 2 {
		if _, yeni := s["anikapanmaMavi"]; !yeni {
			bul("ani_kapanma", "uyari", fmt.Sprintf("Son 30 günde %.0f beklenmedik kapanma", n), "Bilgisayar kapatılmadan kapanmış/yeniden başlamış. Güç kaynağı, aşırı ısınma ya da kararsız RAM/hız aşırtma ayarı olabilir (elle kapatma da sayılır).")
		} else if mavi, tus := sayi(s["anikapanmaMavi"]), sayi(s["anikapanmaTus"]); mavi > 0 {
			bul("ani_kapanma", "uyari", fmt.Sprintf("Son 30 günde %.0f kez mavi ekranla çöktü", mavi), fmt.Sprintf("Toplam %.0f beklenmedik kapanmanın %.0f tanesi mavi ekran (sistem çökmesi). Genelde kararsız RAM hız profili (EXPO/XMP), hız aşırtma, sürücü ya da güç kaynağı. Elle kapatma: %.0f.", n, mavi, tus))
		} else {
			bul("ani_kapanma", "bilgi", fmt.Sprintf("Son 30 günde %.0f düzgün kapatılmamış açılış", n), fmt.Sprintf("Hiçbirinde mavi ekran (çökme) kaydı yok; %.0f tanesinde güç tuşuna basılı tutulmuş. Geri kalanlar elektrik kesintisi, prizden çekme ya da tam donma olabilir. Oyun oynarken kendiliğinden kapanmıyorsa sorun değil; kapanıyorsa güç kaynağı ve ısınmaya bakılmalı.", tus))
		}
	}
	// Oyunun diski
	if d, ok := s["oyunDiski"].(map[string]any); ok {
		harf := dizi(d["harf"])
		if b, g := sayi(d["bosGB"]), sayi(d["gb"]); g > 0 && harf != "C" && (b < 20 || b/g < 0.1) {
			bul("oyun_disk_dolu", "uyari", fmt.Sprintf("Oyunun diski dolu (%s: %.0f GB boş)", harf, b), "SSD'ler dolunca belirgin yavaşlar (özellikle QLC SSD'ler); oyun yüklerken takılma yapabilir. En az %%10-15 boş alan bırak.")
		}
		tur, bag := strings.ToUpper(dizi(d["tur"])), strings.ToUpper(dizi(d["baglanti"]))
		switch {
		case tur == "HDD":
			bul("oyun_hdd", "sorun", "Oyun HDD (mekanik disk) üzerinde", "Oyun %s: sürücüsünde, %s (HDD). Harita/doku yüklenirken takılmaların ana sebebi olabilir. Oyunu SSD'ye taşı.", harf, dizi(d["ad"]))
		case bag == "USB":
			bul("oyun_usb", "uyari", "Oyun USB diskte", "Oyun %s: sürücüsünde, USB ile bağlı bir diskte (%s). Yükleme takılmaları yapabilir; dahili SSD'ye taşı.", harf, dizi(d["ad"]))
		}
	}
	// BIOS
	if bt, _ := s["biosTarih"].(string); len(bt) == 10 {
		switch {
		case amd && bt < "2023-06-01":
			bul("bios_eski", "sorun", "BIOS çok eski ("+bt+")", "AMD sistemlerde 2023 ortasından önceki BIOS'larda birkaç dakikada bir kısa donmaya yol açan fTPM hatası ve DDR5/EXPO kararsızlıkları var. Anakart üreticisinin sitesinden son BIOS'u yükle (AM5'te bellek uyumu ve performans da iyileşiyor).")
		case amd && bt < "2024-06-01":
			bul("bios_eski", "uyari", "BIOS eski ("+bt+")", "AM5 anakartlarda BIOS güncellemeleri (AGESA) RAM uyumunu, EXPO kararlılığını ve işlemci davranışını belirgin iyileştiriyor. Üreticinin sitesinden son sürümü yüklemek önerilir.")
		case bt < time.Now().AddDate(-3, 0, 0).Format("2006-01-02"):
			bul("bios_eski", "bilgi", "BIOS eski ("+bt+")", "BIOS 3 yıldan eski. Kararlılık ve uyumluluk için güncellemek iyi olur.")
		}
	}
	// Resizable BAR
	gpuAdB := strings.ToUpper(dizi(s["gpu"]))
	rebarDestek := regexp.MustCompile(`RTX ?[345]\d{3}|RX ?[679]\d{3}|ARC`).MatchString(gpuAdB)
	if b1, vr := sayi(s["bar1MB"]), sayi(s["vramMB"]); b1 > 0 && b1 < 1024 && vr > 2048 && rebarDestek && strings.Contains(gpuAdB, "ARC") {
		bul("rebar", "sorun", "Resizable BAR kapalı (Intel Arc)", "Intel Arc kartlar Resizable BAR olmadan %%20-40 FPS kaybeder ve takılır. BIOS'ta 'Above 4G Decoding' ve 'Re-Size BAR Support' açılmalı, CSM kapalı olmalı.")
	} else if b1 > 0 && b1 < 1024 && vr > 2048 && rebarDestek {
		bul("rebar", "uyari", "Resizable BAR kapalı", "İşlemci ekran kartı belleğine 256 MB'lık pencereden erişiyor. RTX 30/40/50 serisinde birçok oyunda birkaç %% FPS kaybettirir. BIOS'ta 'Above 4G Decoding' ve 'Re-Size BAR Support' açılmalı (AMD'de bazen 'Smart Access Memory' adıyla). CSM kapalı olmalı.")
	}
	// Güç planındaki gizli işlemci ayarları (ilk değer: prizde; yoksa -1)
	ilk := func(a string) float64 {
		if l, ok := s[a].([]any); ok && len(l) > 0 {
			return sayi(l[0])
		}
		return -1
	}
	// Yük altında en hızlı çekirdeğin anma hızına göre %'si: 105'in üstü = turbo gerçekten çalışıyor
	var yukPerf []float64
	for _, x := range hepsi {
		if x.Perf >= 0 && (x.Thread >= 60 || x.CPU >= 40) {
			yukPerf = append(yukPerf, x.Perf)
		}
	}
	if len(yukPerf) < 10 { // oyun yoksa/yük azsa bütün saniyeler (boşta da en hızlı çekirdek turboya çıkar)
		yukPerf = yukPerf[:0]
		for _, x := range hepsi {
			if x.Perf >= 0 {
				yukPerf = append(yukPerf, x.Perf)
			}
		}
	}
	turboCalisti := len(yukPerf) >= 10 && yuzdelik(yukPerf, 0.95) > 105
	if p, e := ilk("islemciDurumu"), ilk("islemciDurumuE"); ((p >= 0 && p < 100) || (e >= 0 && e < 100)) && turboCalisti {
		// Intel hibrit işlemcilerde iki ayar var (performans ve verimlilik çekirdekleri); turbo ölçüldüyse kısıt yalnızca bir çekirdek grubunda
		bul("islemci_durumu_kismi", "bilgi", "En yüksek işlemci durumu %"+fmt.Sprint(int(min(p, e)))+" ama turbo çalışıyor", "Güç planında bir çekirdek grubunun 'en yüksek işlemci durumu' %%100'ün altında (genelde verimlilik çekirdekleri; ısı/pil için bilerek yapılmış olabilir). Kayıtta en hızlı çekirdek anma hızının %%%.0f'ine çıktı, yani turbo çalışıyor; oyun performansına etkisi küçük.", yuzdelik(yukPerf, 0.95))
	} else if p, e := ilk("islemciDurumu"), ilk("islemciDurumuE"); (p >= 0 && p < 100) || (e >= 0 && e < 100) {
		bul("islemci_durumu", "sorun", "Windows işlemciyi kısıyor (en yüksek işlemci durumu %"+fmt.Sprint(int(min(p, e)))+")", "Güç planında 'en yüksek işlemci durumu' %%100'ün altında. Bu, işlemcinin turbosunu kapatır: ısı ne olursa olsun işlemci tam hızına çıkamaz ve oyunlarda FPS ile %%1 düşük belirgin düşer.")
	}
	if ilk("turboModu") == 0 {
		bul("turbo_kapali", "sorun", "İşlemci turbo modu kapalı (güç planı)", "Güç planının gizli 'işlemci performans artırma modu' ayarı 'Devre dışı'. İşlemci taban hızının üstüne çıkamaz.")
	}
	slayerIsiSiniri, slayerTavan := 0, 0
	for _, x := range hepsi {
		slayerIsiSiniri = max(slayerIsiSiniri, x.IsiHedef)
		slayerTavan = max(slayerTavan, x.Tavan)
	}
	if slayerTavan > 0 {
		bul("hiz_tavani", "bilgi", fmt.Sprintf("Oyun profili işlemciyi %.1f GHz ile sınırladı", float64(slayerTavan)/1000), "Slayer Control Center'daki oyun profilinin sabit hız tavanı. İşlemcinin en yüksek hızı bilerek düşürüldü: biraz performans karşılığında daha düşük voltaj ve ısı. FPS'i işlemci sınırlıyorsa tavanı biraz yükseltmek FPS'i artırır.")
	}
	if m := ilk("mhzSiniri"); m > 0 && slayerTavan > 0 && slayerIsiSiniri == 0 {
		bul("mhz_siniri", "bilgi", fmt.Sprintf("İşlemci hızını Slayer'ın oyun profili sınırlıyor (%.0f MHz)", m), "Bu, oyun profilindeki sabit hız tavanı; bilerek konmuş, kalıntı değil.")
	} else if m > 0 && slayerIsiSiniri > 0 {
		// Slayer Control Center'ın ısı sınırı bu ayarla çalışır: sınır anlık, bilerek konmuş
		bul("mhz_siniri", "bilgi", fmt.Sprintf("İşlemci hızını Slayer'ın ısı sınırı ayarlıyor (o an %.0f MHz)", m), "Slayer Control Center'ın %d °C ısı sınırı, işlemci ısındıkça Windows'un 'en yüksek işlemci hızı' ayarını kısıp serbest bırakarak çalışır. Bu ayar bilerek konmuş, kalıntı değil. Etkisi aşağıdaki ısı sınırı bulgusunda.", slayerIsiSiniri)
	} else if m > 0 {
		bul("mhz_siniri", "uyari", fmt.Sprintf("Güç planında işlemci hızı %.0f MHz ile sınırlı", m), "Bir program (ısı sınırlayıcı, ayar aracı) Windows'un gizli 'en yüksek işlemci hızı' ayarını kısmış ve bırakmış olabilir.")
	}
	// Sorunlu aygıtlar
	if l, ok := s["sorunluAygitlar"].([]any); ok && len(l) > 0 {
		var a, adlar []string
		for _, x := range l {
			m, _ := x.(map[string]any)
			ad, _ := m["ad"].(string)
			adlar = append(adlar, ad)
			if ad == "" {
				ad = "adı bilinmeyen aygıt"
			}
			a = append(a, fmt.Sprintf("%s (kod %.0f: %s)", ad, sayi(m["kod"]), aygitKodu(int(sayi(m["kod"])))))
		}
		// Oyunu doğrudan etkileyen aygıt (ekran kartı, ses, ağ, disk) varsa sorun; yalnız yonga seti/yardımcı aygıtlarsa uyarı
		sv := "uyari"
		if regexp.MustCompile(`(?i)nvidia|radeon|geforce|\barc\b|display|ekran|audio|\bses\b|realtek|ethernet|wi-?fi|wireless|kablosuz|network|\bağ\b|nvme|sata|storage|depolama`).MatchString(strings.Join(adlar, "; ")) {
			sv = "sorun"
		}
		bul("sorunlu_aygit", sv, fmt.Sprintf("Aygıt Yöneticisi'nde %d sorunlu aygıt", len(l)), "Sürücüsü olmayan ya da hata veren aygıtlar: %s.", strings.Join(a, "; "))
	}
	// Sürücüler
	if sl, ok := s["suruculer"].([]any); ok && len(sl) > 0 {
		simdi := time.Now()
		yonga, eskiler := false, []string{}
		for _, x := range sl {
			d, _ := x.(map[string]any)
			ad, _ := d["ad"].(string)
			sg, _ := d["saglayici"].(string)
			sag := strings.ToUpper(sg)
			tarih, _ := d["tarih"].(string)
			sn, _ := d["sinif"].(string)
			sinif := strings.ToUpper(sn)
			if strings.HasPrefix(ad, "AMD") && strings.Contains(sag, "ADVANCED MICRO") && sinif != "DISPLAY" {
				yonga = true
			}
			t, err := time.Parse("2006-01-02", tarih)
			if err != nil || t.Year() < 2000 || strings.Contains(sag, "MICROSOFT") {
				continue
			}
			yil := simdi.Sub(t).Hours() / 24 / 365
			if sinif == "DISPLAY" && (strings.Contains(sag, "NVIDIA") || strings.Contains(sag, "ADVANCED MICRO")) && yil > 1 {
				bul("surucu_gpu_eski", "uyari", fmt.Sprintf("Ekran kartı sürücüsü eski (%s)", tarih), "%s sürücüsü %.0f yıldan eski. Yeni oyunlarda performans ve kararlılık düzeltmeleri sürücüyle gelir: NVIDIA Uygulaması / AMD Adrenalin'den güncelle.", ad, math.Floor(yil))
				continue
			}
			if sinif != "DISPLAY" && yil > 4 {
				eskiler = append(eskiler, fmt.Sprintf("%s (%s)", ad, tarih))
			}
		}
		if amd && !yonga {
			bul("amd_yonga_yok", "uyari", "AMD yonga seti sürücüsü kurulu görünmüyor", "Ryzen işlemcilerde yonga seti sürücüsü güç yönetimini ve çekirdeklerin doğru kullanılmasını sağlar; eksikse FPS dalgalanması ve gecikme görülebilir.")
		}
		if len(eskiler) > 0 {
			if len(eskiler) > 6 {
				eskiler = append(eskiler[:6], fmt.Sprintf("ve %d tane daha", len(eskiler)-6))
			}
			bul("surucu_eski", "bilgi", "Bazı sürücüler 4 yıldan eski", "%s. Anakart/dizüstü üreticisinin sitesinde daha yenisi varsa güncellemek iyi olur (özellikle ağ ve ses).", strings.Join(eskiler, ", "))
		}
	}
	if h, ok := s["hags"].(bool); ok && !h {
		bul("hags", "bilgi", "Donanım hızlandırmalı GPU zamanlaması kapalı", "RTX 40/50 serisinde açık olması önerilir (Ayarlar → Ekran → Grafik → Varsayılan grafik ayarları). Etkisi küçük.")
	}
	if m, ok := s["oyunModu"].(bool); ok && !m {
		bul("oyun_modu", "bilgi", "Windows Oyun Modu kapalı", "Ayarlar → Oyun → Oyun Modu'nu açmak arka plan işlerini oyun sırasında kısar.")
	}

	// ===== Kayıt boyunca =====
	pilSn := 0
	for _, x := range hepsi {
		if x.Pilde {
			pilSn++
		}
	}
	if pilSn > 0 {
		bul("pil", "uyari", "Kayıt sırasında pilde çalıştı", "%d saniye prize takılı değildi: dizüstüler pilde işlemci ve ekran kartını ciddi şekilde kısar.", pilSn)
	}
	r.KendiYuk = surecPay[kendiAd]
	bul("kendi_yuk", "bilgi", fmt.Sprintf("Bu programın kendi yükü: tüm işlemcinin %%%.2f'si", r.KendiYuk), "Kayıt boyunca ölçüm programının kullandığı işlemci payı. Ağır okumalar (sistem, sürücü, disk bilgisi) kayıt başlamadan önce yapıldı; kayıt sırasında sadece hafif saniyelik ölçümler alındı.")
	// Arka plan programları (ortalama pay)
	oyunAd := strings.ToLower(r.Oyun)
	for ad, p := range surecPay {
		if ad == oyunAd || ad == "performanstesti" || ad == kendiAd || ad == "system" || ad == "registry" || ad == "idle" || p < 0.3 {
			continue
		}
		r.Surecler = append(r.Surecler, surec{ad, p})
	}
	sort.Slice(r.Surecler, func(i, j int) bool { return r.Surecler[i].Pay > r.Surecler[j].Pay })
	if len(r.Surecler) > 8 {
		r.Surecler = r.Surecler[:8]
	}
	var agir, bilinen, oyunParcasi []string
	for _, p := range r.Surecler {
		if oyunYardimcisi[p.Ad] { // oyunun kendi istemcisi / hile koruması: kapatılamaz, arka plan sayılmaz
			if p.Pay >= 3 {
				oyunParcasi = append(oyunParcasi, fmt.Sprintf("%s %%%.0f", p.Ad, p.Pay))
			}
			continue
		}
		ad := programAdlari[p.Ad]
		if ad != "" {
			bilinen = append(bilinen, fmt.Sprintf("%s (%%%.1f)", ad, p.Pay))
		} else {
			ad = p.Ad
		}
		if p.Pay >= 5 {
			agir = append(agir, fmt.Sprintf("%s %%%.0f", ad, p.Pay))
		}
	}
	if len(oyunParcasi) > 0 {
		ipucu := "Bunlar oyunun kendi parçası (istemci, başlatıcı, hile koruması); kapatılamaz."
		if strings.Contains(strings.Join(oyunParcasi, " "), "leagueclient") {
			ipucu = "Bunlar LoL'ün kendi istemcisi; maç sırasında arka planda çalışmaya devam ediyor. İşlemcinin sınırladığı sistemlerde LoL istemcisinde Ayarlar → Genel → 'Oyun sırasında istemciyi kapat' açılırsa bu yük maç boyunca kalkar."
		}
		bul("oyun_yardimcisi", "bilgi", "Oyunun yardımcı programları işlemci kullanıyor", "Maç sırasında: %s. %s", strings.Join(oyunParcasi, ", "), ipucu)
	}
	if len(agir) > 0 {
		bul("arka_plan", "uyari", "Arka planda işlemci yiyen program var", "Oyun sırasında şunlar işlemcinin önemli bir kısmını kullandı: %s. Oyun öncesi kapatmak FPS'i ve %%1 düşük değerini doğrudan iyileştirir.", strings.Join(agir, ", "))
	} else if len(bilinen) > 0 {
		bul("arka_plan_hafif", "bilgi", "Arka planda açık programlar", "Hafif yük: %s. Sorun değil ama takılma varsa önce bunlar kapatılarak denenebilir.", strings.Join(bilinen, ", "))
	}
	// RAM kullanımı, sanal bellek, sürücü gecikmesi ve disk: oyun sırasında ve boşta test için ortak
	genelKontroller := func() {
		// ===== RAM kullanımı =====
		ramMax, commitMax, sayfaSn := 0.0, 0.0, 0
		for _, x := range hepsi {
			if x.RAMTop > 0 {
				ramMax = math.Max(ramMax, x.RAM/x.RAMTop)
			}
			if x.CommitTop > 0 {
				commitMax = math.Max(commitMax, x.Commit/x.CommitTop)
			}
			if x.Sayfa > 300 && x.RAMTop > 0 && x.RAM/x.RAMTop > 0.85 {
				sayfaSn++
			}
		}
		if ramMax > 0.9 || (ramMax > 0.85 && sayfaSn > len(hepsi)/20) {
			bul("ram_yetmiyor", "sorun", "RAM yetmiyor", "RAM en fazla %%%.0f doldu; %d saniyede Windows eksik veriyi diskten okumak zorunda kaldı. Oyun dışındaki programları (tarayıcı, Discord vb.) kapat; kalıcı çözüm daha fazla RAM.", 100*ramMax, sayfaSn)
		} else if ramMax > 0.8 {
			bul("ram_sinirda", "uyari", "RAM sınırda", "RAM en fazla %%%.0f doldu. Şimdilik yetiyor ama arka planda tarayıcı vb. açıksa takılma yapabilir.", 100*ramMax)
		} else {
			bul("ram_yeterli", "iyi", "RAM miktarı yeterli", "RAM en fazla %%%.0f doldu.", 100*ramMax)
		}
		if commitMax > 0.9 {
			bul("commit", "uyari", "Sanal bellek sınırda", "Windows'un toplam bellek sınırının (RAM + sayfa dosyası) %%%.0f'i kullanıldı. Sayfa dosyası elle küçültülmüşse 'Sistem tarafından yönetilen' yap; yoksa oyun çökebilir.", 100*commitMax)
		}

		// ===== Sürücü gecikmesi ve disk =====
		dpc := al(func(x ornek) float64 {
			if x.DPC < 0 {
				return -1
			}
			return math.Max(0, x.Kesme) + x.DPC
		})
		if ort(dpc) > 5 || yuzdelik(dpc, 0.95) > 15 {
			bul("dpc", "sorun", "Sürücü gecikmesi (DPC) yüksek", "İşlemci zamanının ortalama %%%.1f'ini (en kötü anlarda %%%.0f) sürücü kesmeleri aldı. Normalde %%1-2 olur. Genelde ağ/Wi-Fi, ses ya da USB sürücüsü kaynaklıdır: yonga seti ve ağ sürücülerini güncelle, LatencyMon ile hangi sürücü olduğu bulunabilir.", ort(dpc), yuzdelik(dpc, 0.95))
		}
		if dms := al(func(x ornek) float64 { return x.DiskMS }); len(dms) > 0 {
			uzun := 0
			for _, v := range dms {
				if v > 50 {
					uzun++
				}
			}
			if yuzdelik(dms, 0.95) > 30 || uzun > len(dms)/50 {
				bul("disk_yavas", "uyari", "Disk geç yanıt veriyor", "Oyun sırasında disk okuma isteklerine zaman zaman %.0f ms'ye varan sürede cevap verdi (%d saniye 50 ms'yi aştı). Sağlıklı bir SSD'de bu birkaç ms'dir. SSD dolu, ısınmış, yıpranmış ya da arka planda yoğun yazma oluyor olabilir.", yuzdelik(dms, 0.99), uzun)
			}
		}
		if d := al(func(x ornek) float64 { return x.Disk }); ort(d) > 60 {
			bul("disk_mesgul", "uyari", "Diskler sürekli meşgul", "Oyun sırasında diskler ortalama %%%.0f meşguldü. Arka planda güncelleme/indirme/antivirüs taraması olabilir ya da disk yavaş.", ort(d))
		}

	}
	if len(o) < 10 {
		// Boşta test: oyun ölçülmedi, sistemin boştaki durumu değerlendirilir
		bul("bosta", "bilgi", "Boşta test (oyun ölçülmedi)", "Kayıt sırasında kare basan bir oyun görülmedi; bu rapor sistemin boştaki durumunu gösterir: ayarlar, sürücüler, RAM, disk, arka plan yükü. Oyun performansı için oyunun içindeyken (maçta) kayıt al. Oyun açıkken FPS ölçülemediyse oyun Vulkan/OpenGL ile çalışıyor olabilir.")
		o = hepsi
		if c := ort(al(func(x ornek) float64 { return x.CPU })); c > 15 {
			bul("bosta_cpu", "uyari", fmt.Sprintf("Boştayken işlemci ortalama %%%.0f meşgul", c), "Hiçbir şey yapmazken toplam işlemci yükü genelde %%1-5'tir. Arka planda bir şey çalışıyor (aşağıdaki program listesine bak): Windows Update, antivirüs taraması, indirme, açık tarayıcı sekmeleri ya da istenmeyen bir program olabilir. Bu yük oyunda da FPS'ten yer.")
		}
		if g := ort(al(func(x ornek) float64 { return x.GPU })); g > 20 {
			bul("bosta_gpu", "uyari", fmt.Sprintf("Boştayken ekran kartı ortalama %%%.0f meşgul", g), "Oyun yokken ekran kartı yükü genelde %%0-10'dur. Arka planda video, canlı duvar kâğıdı (Wallpaper Engine), tarayıcıda oynayan bir şey ya da istenmeyen bir program (gizli kripto madenciliği) olabilir.")
		}
		genelKontroller()
		puanla(r, s)
		// Akıcılık oyun olmadan ölçülemez
		var kat []kategori
		for _, k := range r.Kategoriler {
			if k.Ad != "Akıcılık" {
				kat = append(kat, k)
			}
		}
		r.Kategoriler = kat
		sistemPuanla(r, s, "", tekKanal)
		return *r
	}
	// NVIDIA kart çalışmıyor (monitör anakarta takılı / oyun tümleşik grafikte)
	gpuBos := gpuAd != "" && r.GPUOrt < 5
	if gpuBos {
		bul("igpu", "sorun", "Oyun NVIDIA ekran kartında çalışmıyor gibi", "Oyun ekrana kare basıyor ama NVIDIA kartın yükü ortalama %%%.0f. Monitör kablosu anakarttaki (işlemcinin) çıkışa takılı olabilir: kablo ekran kartının üzerindeki çıkışa takılmalı. Ya da Windows Ayarlar → Ekran → Grafik'ten oyun için 'Yüksek performans' seçilmeli.", r.GPUOrt)
	}

	// ===== Darboğaz =====
	// FPS sınırı: en sık görülen FPS'in ±3 çevresi
	sayac := map[int]int{}
	for _, f := range fps {
		sayac[int(f)]++
	}
	enCok, tepe := 0, 0.0
	for v := range sayac {
		c := 0
		for d := -3; d <= 3; d++ {
			c += sayac[v+d]
		}
		if c > enCok || (c == enCok && float64(v) > tepe) {
			enCok, tepe = c, float64(v)
		}
	}
	var yakin []float64
	for _, f := range fps {
		if math.Abs(f-tepe) <= 3 {
			yakin = append(yakin, f)
		}
	}
	sinir := math.Round(yuzdelik(yakin, 0.9))
	sinirli := float64(enCok)/float64(len(fps)) > 0.6 && sinir > 30 && !gpuBos
	gpuVar := len(gpu) > len(o)/2
	gpuDolu := oran(func(x ornek) bool { return x.GPU >= 92 })
	cpuBekle := oran(func(x ornek) bool { return x.GPU >= 0 && x.GPU < 85 && (x.Thread >= 85 || x.Cekirdek >= 92) })
	cpuTum := oran(func(x ornek) bool { return x.CPU >= 90 })
	cpuYavas := oran(func(x ornek) bool { return x.Perf >= 0 && x.Perf < 80 && (x.CPU > 25 || x.Thread > 70) })
	if !gpuBos {
		switch {
		case sinirli && gpuDolu <= 0.6:
			bul("fps_sinirli", "iyi", "FPS sınırında sabit", "FPS zamanın %%%.0f'inde %.0f civarında sabit kaldı: oyunun ya da sürücünün FPS sınırına takılı. Donanım daha fazlasını verebiliyor; darboğaz yok.", 100*float64(enCok)/float64(len(fps)), sinir)
			if gs := monHz - monHz*monHz/3600; monHz > 0 && sinir < monHz && sinir >= gs-4 {
				// G-SYNC/FreeSync + Reflex/düşük gecikme: NVIDIA FPS'i Hz'in biraz altına kendisi kilitler (180 Hz → 171)
				bul("fps_sinir_gsync", "iyi", fmt.Sprintf("FPS %.0f'de, monitörün (%.0f Hz) hemen altında sınırlı", sinir, monHz), "G-SYNC/FreeSync açıkken en iyi ayar bu: FPS'in monitörün Hz'inin biraz altında kalması değişken yenilemeyi devrede tutar, gecikmeyi en aza indirir. NVIDIA Reflex ya da düşük gecikme modu bu sınırı kendisi koyar.")
			} else if monHz > 0 && monHz-5 > sinir {
				bul("fps_sinir_dusuk", "uyari", fmt.Sprintf("FPS sınırı (%.0f) monitörün Hz'inden (%.0f) düşük", sinir, monHz), "Monitör saniyede %.0f kare gösterebiliyor ama oyun %.0f'de sınırlı: ekran potansiyelinin altında akıyor.", monHz, sinir)
			} else if monHz > 0 && math.Abs(sinir-monHz) <= 3 {
				bul("vsync", "bilgi", "FPS monitörün Hz'ine kilitli", "FPS tam %.0f'de (monitör %.0f Hz): V-Sync açık ya da sınır monitöre eşit. Rekabetçi oyunlarda V-Sync kapalı + daha yüksek sınır daha az gecikme verir.", sinir, monHz)
			}
		case !gpuVar:
			if oran(func(x ornek) bool { return x.Thread >= 90 || x.Cekirdek >= 95 }) > 0.5 {
				bul("cpu_sinirda", "uyari", "İşlemci sınırda olabilir", "Oyunun ana iş parçacığı çoğu zaman bir çekirdeği doldurdu (ortalama %%%.0f). Ekran kartı yükü okunamadığı için kesin darboğaz kararı verilemiyor.", r.ThreadOrt)
			} else {
				bul("gpu_okunamadi", "bilgi", "Ekran kartı yükü okunamadı", "Darboğaz analizi işlemci verileriyle sınırlı kaldı.")
			}
		case gpuDolu > 0.6:
			bul("gpu_dolu", "iyi", "Ekran kartı tam güçte (normal olan bu)", "Ekran kartı zamanın %%%.0f'inde %%92'nin üstünde çalıştı: FPS'i ekran kartı belirliyor, işlemci ve RAM onu besleyebiliyor. Daha fazla FPS için grafik ayarlarını düşürmek gerekir.", 100*gpuDolu)
		case cpuTum > 0.3:
			bul("cpu_tum_dolu", "sorun", "İşlemcinin bütün çekirdekleri dolu", "Zamanın %%%.0f'inde toplam işlemci yükü %%90'ın üstündeydi. Ya arka planda ağır bir şey çalışıyor (aşağıdaki program listesine bak) ya da oyun bu işlemci için ağır.", 100*cpuTum)
		case cpuBekle > 0.4:
			not := ""
			if tekKanal {
				not = " Bu sistemde RAM tek kanal: işlemcinin RAM'den veri beklemesi de işlemci yükü gibi görünür, yani bu darboğazın önemli bir kısmı RAM'den geliyor olabilir."
			}
			if g := enHizliGHz(); g > 0 {
				not += fmt.Sprintf(" Bu sırada en hızlı çekirdek ~%.1f GHz'de çalıştı.", g)
				if dizustuCPU(cpuAd) && g < 4.2 {
					not += " Bu, dizüstü işlemcinin turbo hızının belirgin altında: güç modu (Dengeli/sessiz), ısı sınırlayıcı ya da düşük güç sınırı işlemciyi kısıyor olabilir. Yüksek performans modunda, sınırlayıcılar kapalıyken tekrar ölçmek farkı gösterir."
				}
			}
			if hz := sayi(s["monitorHz"]); hz > 0 && r.FPSOrt >= hz {
				// FPS zaten monitörün yenileme hızının üstünde: darboğaz var ama ekranda görülmez
				bul("cpu_darbogaz", "bilgi", "FPS'i işlemci sınırlıyor ama monitörün üstünde", "Ekran kartı ortalama %%%.0f yükte bekliyor, FPS'i oyunun ana iş parçacığı belirliyor (ortalama %%%.0f). Ama ortalama %.0f FPS zaten monitörünün %.0f Hz'inin üstünde, yani bu fark ekranda görünmez. İstersen FPS'i %.0f civarına kilitle: işlemci rahatlar, ısı düşer, %%1 düşük daha düzgün olur.%s", r.GPUOrt, r.ThreadOrt, r.FPSOrt, hz, hz, not)
			} else {
				bul("cpu_darbogaz", "sorun", "İşlemci darboğazı", "Zamanın %%%.0f'inde ekran kartı boşta bekledi (ortalama %%%.0f) ve oyunun ana iş parçacığı bir çekirdeği doldurdu (ortalama %%%.0f, en yoğun çekirdek ortalama %%%.0f). Kareleri işlemci yetiştiremiyor; toplam işlemci yükü düşük görünse de oyunlar tek çekirdeğe yaslanır.%s", 100*cpuBekle, r.GPUOrt, r.ThreadOrt, ort(cekirdek), not)
			}
		default:
			if oran(func(x ornek) bool { return x.GPU >= 0 && x.GPU < 75 }) > 0.5 {
				not := "Oyun içi FPS sınırı, V-Sync ya da arka planda çalışan programlar olabilir."
				if tekKanal {
					not = "Tek kanal RAM burada da etkili olabilir: işlemci veri beklerken ne çekirdek ne ekran kartı dolu görünür."
				}
				bul("belirsiz", "uyari", "Ne işlemci ne ekran kartı dolu", "Ekran kartı ortalama %%%.0f, oyunun en yoğun iş parçacığı ortalama %%%.0f, ama FPS sabit değil. %s", r.GPUOrt, r.ThreadOrt, not)
			} else {
				bul("karisik", "bilgi", "Karışık yük", "FPS bazen işlemciye bazen ekran kartına bağlı; belirgin tek bir darboğaz yok.")
			}
		}
	}
	if cpuYavas > 0.2 {
		not := "Genelde ısınma (soğutucu oturmamış, termal macun kurumuş, fan yavaş) ya da güç ayarı (BIOS'ta düşük güç sınırı, güç tasarrufu planı) belirtisi."
		if amd {
			not = "AMD'de genelde ısınma (soğutucu oturmamış/termal macun, Ryzen 7000 95 °C'de kendini kısar) ya da BIOS'ta Eco Mode / düşük PPT güç sınırı açık. BIOS'ta PBO'yu 'Auto' bırak, Eco Mode kapalı olsun."
		}
		bul("cpu_yavas", "sorun", "İşlemci yük altında yavaşlıyor", "Zamanın %%%.0f'inde en hızlı çekirdek bile anma hızının %%80'inin altına düştü. %s", 100*cpuYavas, not)
	}
	// İşlemci sıcaklığı ve ısı sınırı (Slayer Control Center açıksa ölçülür)
	{
		var isilar []float64
		kisti, hedef, enDusukSinir := 0, 0, 0
		for _, x := range o {
			if x.CPUC > 0 {
				isilar = append(isilar, float64(x.CPUC))
			}
			if x.IsiHedef > hedef {
				hedef = x.IsiHedef
			}
		}
		// Sınır açıkken Slayer serbest kaldığında da en yüksek değeri yazar; gerçekten kıstığı anlar onun belirgin altı
		enYuksekSinir := 0
		for _, x := range o {
			enYuksekSinir = max(enYuksekSinir, x.Sinir)
		}
		for _, x := range o {
			if x.Sinir > 0 && float64(x.Sinir) < 0.93*float64(enYuksekSinir) {
				kisti++
				if enDusukSinir == 0 || x.Sinir < enDusukSinir {
					enDusukSinir = x.Sinir
				}
			}
		}
		if len(isilar) >= 10 {
			cMax, cOrt := 0.0, ort(isilar)
			for _, c := range isilar {
				cMax = max(cMax, c)
			}
			hedefNot := ""
			if hedef > 0 {
				hedefNot = fmt.Sprintf(" (ısı sınırı %d °C)", hedef)
			}
			switch {
			case cMax >= 95:
				bul("cpu_isi", "sorun", fmt.Sprintf("İşlemci çok ısınıyor: en yüksek %.0f °C", cMax), "Ortalama %.0f °C%s. 95 °C'nin üstünde işlemci kendini korumak için hızını düşürür, ömrü de kısalır. Soğutucunun tozu, termal macun ve fanlar kontrol edilmeli; dizüstüyse altı açık, düz bir yüzeyde kullanılmalı.", cOrt, hedefNot)
			case cMax >= 90:
				bul("cpu_isi", "uyari", fmt.Sprintf("İşlemci sıcak: en yüksek %.0f °C", cMax), "Ortalama %.0f °C%s. Güvenli sınırın içinde ama sürekli 90'larda çalışmak gürültü ve ısı demek; ısı sınırı koymak ya da soğutmayı iyileştirmek işe yarar.", cOrt, hedefNot)
			default:
				bul("cpu_isi_iyi", "iyi", fmt.Sprintf("İşlemci sıcaklığı iyi: en yüksek %.0f °C", cMax), "Ortalama %.0f °C%s.", cOrt, hedefNot)
			}
			if oran := float64(kisti) / float64(len(o)); hedef > 0 && oran > 0.15 {
				fpsKaybi := false
				for _, b := range r.Bulgular {
					if b.Kod == "cpu_darbogaz" && b.Seviye == "sorun" {
						fpsKaybi = true
					}
				}
				// Kısılan anlarla serbest anların FPS'ini karşılaştır (FPS kilidinde bile kısılınca kilidin altına düşebilir)
				var kFPS, sFPS []float64
				for _, x := range o {
					if x.Sinir > 0 && float64(x.Sinir) < 0.93*float64(enYuksekSinir) {
						kFPS = append(kFPS, x.FPS)
					} else {
						sFPS = append(sFPS, x.FPS)
					}
				}
				fark := ""
				if len(kFPS) >= 10 && len(sFPS) >= 10 {
					ko, so := ort(kFPS), ort(sFPS)
					if so > 0 && (so-ko)/so > 0.03 {
						fpsKaybi = true
						fark = fmt.Sprintf(" Kısıldığı anlarda ortalama %.0f FPS, serbestken %.0f FPS.", ko, so)
					}
				}
				if fpsKaybi {
					bul("isi_sinir_kisti", "uyari", fmt.Sprintf("Isı sınırı işlemciyi kıstı, FPS'e yansıdı (zamanın %%%.0f'inde)", 100*oran), "%d °C ısı sınırı işlemciyi zamanın %%%.0f'inde yavaşlattı (en düşük %.1f GHz'e kadar) ve bu FPS'e yansıdı. Daha çok FPS istiyorsan ısı sınırını birkaç derece yükselt; serin kalması öncelikse böyle kalabilir.%s", hedef, 100*oran, float64(enDusukSinir)/1000, fark)
				} else {
					bul("isi_sinir_kisti", "bilgi", fmt.Sprintf("Isı sınırı zamanın %%%.0f'inde devredeydi", 100*oran), "%d °C ısı sınırı işlemciyi zaman zaman yavaşlattı (en düşük %.1f GHz), ama bu kayıtta FPS'i işlemci sınırlamadığı için oyuna etkisi yok.", hedef, float64(enDusukSinir)/1000)
				}
			}
		}
	}
	// %1 düşük: ortalamaya göre; FPS monitörün üstündeyse monitör Hz'ine göre (ekranda görülmeyen kareler dalgalanma sayılmaz)
	dusukRef := r.FPSOrt
	if hz := sayi(s["monitorHz"]); hz > 0 && hz < dusukRef {
		dusukRef = hz
	}
	if r.Dusuk > 0 && dusukRef*0.5 > r.Dusuk {
		bul("dusuk_cok", "sorun", "%1 düşük FPS çok düşük", "Ortalama %.0f FPS ama %%1 düşük %.0f: oyun ara ara belirgin şekilde yavaşlıyor (dalgalı his buradan gelir).", r.FPSOrt, r.Dusuk)
	} else if r.Dusuk > 0 && dusukRef*0.7 > r.Dusuk {
		bul("dusuk_biraz", "uyari", "%1 düşük FPS biraz düşük", "Ortalama %.0f FPS, %%1 düşük %.0f. Hafif dalgalanma var.", r.FPSOrt, r.Dusuk)
	}
	// ===== Takılmalar =====
	medMS := yuzdelik(ms, 0.5)
	esik := math.Max(40, 3*medMS)
	nedenSay := map[string]int{}
	var zamanlar []string
	for i, x := range o {
		if x.MaxMS < esik {
			continue
		}
		r.Takilma++
		if len(zamanlar) < 8 {
			zamanlar = append(zamanlar, fmt.Sprintf("%d:%02d", x.T/60, x.T%60))
		}
		var n []string
		if x.Sayfa > 300 && x.RAMTop > 0 && x.RAM/x.RAMTop > 0.85 {
			n = append(n, "RAM yetmedi, diskten okudu")
		} else if x.Sayfa > 300 {
			n = append(n, "oyun diskten veri yükledi")
		}
		if x.Disk > 90 {
			n = append(n, "disk tam meşguldü")
		}
		if x.DiskMS > 50 {
			n = append(n, "disk geç yanıt verdi")
		}
		if x.DPC+x.Kesme > 10 {
			n = append(n, "sürücü kesmesi (DPC)")
		}
		if x.VRAMTop > 0 && x.VRAM/x.VRAMTop > 0.95 {
			n = append(n, "ekran kartı belleği doldu")
		}
		if x.Kisma&0xe8 != 0 {
			n = append(n, "ekran kartı ısı/güç yüzünden yavaşladı")
		}
		if i > 0 && x.CPU-o[i-1].CPU > 25 {
			n = append(n, "işlemcide ani yük")
		}
		if len(n) == 0 {
			n = append(n, "belirgin neden yok (gölgelendirici derleme/oyunun kendisi olabilir)")
		}
		for _, a := range n {
			nedenSay[a]++
		}
	}
	if r.Takilma == 0 {
		bul("takilma_yok", "iyi", "Takılma yok", "Kayıt boyunca belirgin bir takılma (uzun kare) görülmedi.")
	} else {
		var nl []string
		for a, c := range nedenSay {
			nl = append(nl, fmt.Sprintf("%s: %d", a, c))
		}
		sort.Strings(nl)
		sv := "uyari"
		if float64(r.Takilma) > float64(len(o))/30 {
			sv = "sorun"
		}
		bul("takilma", sv, fmt.Sprintf("%d takılma", r.Takilma), "Bir karenin %.0f ms'den uzun sürdüğü anlar (normal kare %.1f ms). Zamanlar: %s. O anlarda görülenler: %s.", esik, medMS, strings.Join(zamanlar, ", "), strings.Join(nl, "; "))
	}
	if m := oran(func(x ornek) bool { return x.MS > 0 && x.MaxMS > 2.5*x.MS && x.MaxMS < esik }); m > 0.25 {
		bul("mikro", "uyari", "Kare süreleri düzensiz (mikro takılma)", "Saniyelerin %%%.0f'inde en uzun kare ortalamanın 2,5 katından uzundu: FPS sayısı iyi görünse de görüntü 'akıcı değil' hissettirir. Genelde FPS sınırı koymak (monitör Hz'inin biraz altına) ve arka plan programlarını kapatmak düzeltir.", 100*m)
	}

	genelKontroller()

	// ===== Ekran kartı =====
	isiOran := oran(func(x ornek) bool { return x.Kisma&0x60 != 0 })
	gucOran := oran(func(x ornek) bool { return x.Kisma&0x88 != 0 })
	if isiOran > 0.05 {
		bul("gpu_isi", "sorun", "Ekran kartı ısıdan yavaşladı", "Zamanın %%%.0f'inde ekran kartı ısı yüzünden saatini düşürdü (en yüksek %.0f °C). Kasa hava akışını ve kart fanlarını kontrol et.", 100*isiOran, r.GPUCMax)
	} else if r.GPUCMax >= 83 {
		bul("gpu_sicak", "uyari", "Ekran kartı sıcak", "Ekran kartı %.0f °C'ye çıktı.", r.GPUCMax)
	} else if r.GPUCMax > 0 {
		bul("gpu_isi_iyi", "iyi", "Ekran kartı sıcaklığı iyi", "En yüksek %.0f °C.", r.GPUCMax)
	}
	if gucOran > 0.05 {
		bul("gpu_guc_freni", "sorun", "Ekran kartı donanımsal yavaşlama", "Zamanın %%%.0f'inde ekran kartı donanım/güç freni yüzünden yavaşladı: genelde güç kablosu (12V konnektör tam oturmamış) ya da güç kaynağı yetersiz.", 100*gucOran)
	}
	vramMax := 0.0
	for _, x := range o {
		if x.VRAMTop > 0 {
			vramMax = math.Max(vramMax, x.VRAM/x.VRAMTop)
		}
	}
	if vramMax > 0.95 {
		bul("vram_dolu", "uyari", "Ekran kartı belleği doldu", "VRAM %%%.0f doldu: doku kalitesini bir kademe düşür.", 100*vramMax)
	}
	// PCIe: yük altındaki en iyi bağlantı
	if pm, ok := s["pcieMax"].(map[string]int); ok && pm["genislik"] > 0 {
		genislik, nesil := 0, 0
		for _, x := range o {
			if x.GPU >= 50 {
				genislik, nesil = max(genislik, x.PCIeGen), max(nesil, x.PCIeNesil)
			}
		}
		if genislik > 0 && pm["genislik"] > genislik && genislik >= 8 && nesil >= 4 {
			bul("pcie_genislik", "bilgi", fmt.Sprintf("Ekran kartı x%d hızında bağlı", genislik), "Kart x%d destekliyor ama x%d çalıştı. PCIe %d x%d hâlâ yeterince geniş: oyunlarda fark genelde %%1-3. Bilerek ikinci yuvaya takılmadıysa en üstteki uzun yuvaya alınabilir.", pm["genislik"], genislik, nesil, genislik)
		} else if genislik > 0 && pm["genislik"] > genislik {
			bul("pcie_genislik", "uyari", fmt.Sprintf("Ekran kartı x%d hızında bağlı", genislik), "Kart x%d destekliyor ama yük altında x%d çalıştı. Kartın en üstteki uzun yuvaya tam oturduğunu, yükseltici (riser) kablo varsa onu kontrol et.", pm["genislik"], genislik)
		}
		if nesil > 0 && pm["nesil"] > nesil+1 {
			bul("pcie_nesil", "uyari", fmt.Sprintf("PCIe %d. nesil hızında", nesil), "Kart PCIe %d destekliyor ama %d'de çalıştı. BIOS'ta PCIe hızı elle düşürülmüş ya da riser kablo yavaş olabilir.", pm["nesil"], nesil)
		}
	}
	// Turbo: yük altındaki en hızlı çekirdek anma hızını hiç geçmedi mi
	perfY := al(func(x ornek) float64 {
		if x.Thread >= 60 || x.CPU >= 40 {
			return x.Perf
		}
		return -1
	})
	if len(perfY) > len(o)/3 && yuzdelik(perfY, 0.95) < 100 && cpuYavas <= 0.2 {
		bul("turbo_yok", "uyari", "İşlemci turbo hızına hiç çıkmadı", "Yük altındayken bile işlemci anma (taban) hızının üstüne çıkmadı (en yüksek %%%.0f). Güç planında 'en yüksek işlemci durumu' %%100'ün altında, BIOS'ta turbo/boost kapalı ya da bir sınırlayıcı program (ThrottleStop, ısı sınırlayıcı) açık olabilir.", yuzdelik(perfY, 0.95))
	}
	if smax := sayi(s["gpuSaatMax"]); smax > 0 {
		if oran(func(x ornek) bool {
			return x.GPU >= 90 && x.GPUMHz > 0 && x.GPUMHz < 0.6*smax && x.Kisma&0xe8 == 0
		}) > 0.3 {
			bul("gpu_saat_dusuk", "uyari", "Ekran kartı tam yükte düşük saatte kalıyor", "Ekran kartı %%90+ yükteyken saati en yüksek değerinin (%.0f MHz) %%60'ının altında kaldı. Güç sınırı düşürülmüş, kart sessiz/eco BIOS modunda ya da güç kaynağı yetersiz olabilir.", smax)
		}
	}
	if sv, gv := sayi(s["gpuGucSiniri"]), sayi(s["gpuGucVarsayilan"]); sv > 0 && gv > 0 && sv < gv*0.85 {
		g, _ := s["gpu"].(string)
		if !strings.Contains(strings.ToUpper(g), "LAPTOP") {
			bul("gpu_guc_dusuk", "uyari", fmt.Sprintf("Ekran kartının güç sınırı düşürülmüş (%.0f W / normali %.0f W)", sv, gv), "MSI Afterburner gibi bir programla ya da NVIDIA uygulamasıyla güç sınırı azaltılmış. Bilerek yapılmadıysa sıfırla; kart tam performans veremez.")
		}
	}
	if oran(func(x ornek) bool { return x.GPUC >= 80 && x.GPUFan >= 0 && x.GPUFan < 25 }) > 0.1 {
		bul("gpu_fan", "sorun", "Ekran kartı fanları yeterince dönmüyor", "Kart 80 °C'nin üstündeyken fanları %%25'in altında çalıştı. Fan arızası, fan kablosunun çıkması ya da yanlış ayarlanmış fan eğrisi olabilir. Kasayı açıp oyun sırasında fanların dönüp dönmediğine bak.")
	}

	// ===== Darboğaz özeti, beklenti, sistem puanı, puan =====
	darbogaz := ""
	for _, b := range r.Bulgular {
		switch b.Kod {
		case "cpu_sinirda", "cpu_darbogaz", "cpu_tum_dolu":
			darbogaz = "işlemci"
		case "gpu_dolu":
			darbogaz = "ekran kartı"
		}
	}
	if darbogaz == "" && sinirli {
		darbogaz = "sınır"
	}
	beklentiHesapla(r, s, sinirli, sinir, monHz, tekKanal, darbogaz)
	sistemPuanla(r, s, darbogaz, tekKanal)
	puanla(r, s)
	return *r
}
