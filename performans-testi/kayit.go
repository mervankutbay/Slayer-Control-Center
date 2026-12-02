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

// Saniyelik örnek. JSON'da alan adlarıyla yazılır (rapor sayfası T, FPS, GPU, Thread, Oyun okur).
type ornek struct {
	T                     int64   // kayıt başından saniye
	FPS, MS, Dusuk, MaxMS float64 // MS: ortalama kare süresi; MaxMS: o saniyedeki en uzun kare
	CPU, Cekirdek, Thread float64 // toplam %, en dolu çekirdek %, oyunun en yoğun iş parçacığı (bir çekirdeğin %'si)
	GHz, EnHizliGHz       float64
	Perf, EnHizliPerf     float64 // anma hızına göre % (100 üstü = turbo)
	CPUW                  float64
	GPU, GPUC, GPUW       float64
	GPUSaat, GPUFan       float64
	IsiFreni, GucFreni    bool
	PCIeNesil, PCIeGen    int
	VRAM, VRAMTop         float64 // MB
	RAM, RAMTop, Commit   float64 // GB, GB, %
	SayfaGiris            float64 // sn'de diskten okunan sayfa
	DPC                   float64 // sürücü kesmeleri %
	DiskMesgul, DiskOkuma float64 // %, ms
	Prizde                bool
	Oyun                  string
}

type bulgu struct {
	Kod      string `json:"kod"`
	Seviye   string `json:"seviye"` // sorun, uyari, bilgi, iyi
	Baslik   string `json:"baslik"`
	Aciklama string `json:"aciklama"`
}

type kategori struct {
	Ad   string `json:"ad"`
	Puan int    `json:"puan"`
}

type oneri struct {
	Baslik  string   `json:"baslik"`
	Oncelik string   `json:"oncelik"` // Yüksek, Orta, Düşük
	Adimlar []string `json:"adimlar"`
	Etki    string   `json:"etki"`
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
	KendiYuk    float64        `json:"kendiYuk"`
	Puan        int            `json:"puan"`
	Not         string         `json:"not"`
	Kategoriler []kategori     `json:"kategoriler"`
	Oneriler    []oneri        `json:"oneriler"`
	Beklenti    *beklenti      `json:"beklenti,omitempty"`
	Sistem2     *sistemPuani   `json:"sistemPuani,omitempty"`
	Bulgular    []bulgu        `json:"bulgular"`
	Surecler    []surec        `json:"surecler"`
	Sistem      map[string]any `json:"sistem"`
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
	bil.metin, bil.son = m, time.Now().Add(8*time.Second)
	bil.Unlock()
	pencereYenile()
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

// ---------- Kayıt durumu ----------
const (
	kBos = iota
	kHazirlaniyor
	kGeriSayim
	kKayit
)

var kyt struct {
	sync.Mutex
	durum    int
	bas      time.Time // geri sayımda: kaydın başlayacağı an
	nesil    int       // iptal edilen hazırlık geç dönerse karışmasın
	sistem   map[string]any
	ornek    []ornek
	surecTop map[string]float64 // program → toplam pay×ölçüm
	surecSay int
	kendi    []float64
	oyunYolu map[string]string // oyun adı → exe yolu
}

func kayitAktif() (bool, time.Duration) {
	kyt.Lock()
	defer kyt.Unlock()
	return kyt.durum == kKayit, time.Since(kyt.bas)
}

// Hazırlık/geri sayım durumu ve kalan sn
func kayitHazirlaniyor() (int, int) {
	kyt.Lock()
	defer kyt.Unlock()
	return kyt.durum, int(math.Ceil(time.Until(kyt.bas).Seconds()))
}

func kayitBaslat() {
	kyt.Lock()
	kyt.durum, kyt.nesil = kHazirlaniyor, kyt.nesil+1
	n := kyt.nesil
	kyt.Unlock()
	pBeep.Call(880, 120)
	pencereYenile()
	go func() {
		s := sistemTopla() // ağır okumalar kayıttan önce
		kyt.Lock()
		if kyt.nesil != n || kyt.durum != kHazirlaniyor {
			kyt.Unlock()
			return
		}
		kyt.sistem, kyt.durum, kyt.bas = s, kGeriSayim, time.Now().Add(3*time.Second)
		kyt.Unlock()
		pencereYenile()
		time.Sleep(3 * time.Second)
		kyt.Lock()
		if kyt.nesil == n && kyt.durum == kGeriSayim {
			kyt.durum, kyt.bas = kKayit, time.Now()
			kyt.ornek, kyt.surecTop, kyt.surecSay, kyt.kendi = nil, map[string]float64{}, 0, nil
			kyt.oyunYolu = map[string]string{}
		}
		kyt.Unlock()
		pBeep.Call(1320, 150)
		pencereYenile()
	}()
}

func kayitEkle(o ornek, oyunPid uint32) {
	kyt.Lock()
	defer kyt.Unlock()
	if kyt.durum != kKayit {
		return
	}
	o.T = int64(time.Since(kyt.bas) / time.Second)
	if o.Oyun != "" && kyt.oyunYolu[o.Oyun] == "" && oyunPid != 0 {
		kyt.oyunYolu[o.Oyun] = surecYolu(oyunPid)
	}
	if len(kyt.ornek) < 14400 { // en fazla 4 saat
		kyt.ornek = append(kyt.ornek, o)
	}
}

func kayitSurecEkle(l []surec, kendi float64) {
	kyt.Lock()
	defer kyt.Unlock()
	if kyt.durum != kKayit {
		return
	}
	kyt.surecSay++
	for _, s := range l {
		kyt.surecTop[s.Ad] += s.Pay
	}
	if kendi >= 0 {
		kyt.kendi = append(kyt.kendi, kendi)
	}
}

// Kaydı bitir ve raporu yaz; .html raporun yolunu döndürür (rapor çıkmadıysa "")
func kayitBitir() string {
	kyt.Lock()
	o, s, bas := kyt.ornek, kyt.sistem, kyt.bas
	sTop, sSay, kendi, yollar := kyt.surecTop, kyt.surecSay, kyt.kendi, kyt.oyunYolu
	kyt.durum, kyt.ornek = kBos, nil
	kyt.Unlock()
	pBeep.Call(660, 200)
	fpsSay := 0
	for _, x := range o {
		if x.FPS > 0 {
			fpsSay++
		}
	}
	if len(o) < 60 && fpsSay < 60 {
		bildir("Kayıt çok kısa, rapor çıkmadı (en az 2-3 dk oyna)")
		return ""
	}
	bildir("Rapor hazırlanıyor…")
	{
		r := analiz(o, bas, s, sTop, sSay, kendi, yollar)
		temiz := func(a string) string { // dosya adında olamayacak karakterler
			return strings.Map(func(c rune) rune {
				if strings.ContainsRune(`\/:*?"<>|`, c) {
					return '-'
				}
				return c
			}, a)
		}
		ad := r.ID
		if r.Oyun != "" {
			ad = temiz(r.Oyun) + "-" + r.ID
		}
		b, _ := json.Marshal(r)
		d := raporKlasoru()
		os.WriteFile(filepath.Join(d, ad+".json"), b, 0o644)
		html := strings.Replace(raporSablonu, "/*VERI*/null", string(b), 1)
		yol := filepath.Join(d, ad+".html")
		if err := os.WriteFile(yol, []byte(html), 0o644); err != nil {
			bildir("Rapor yazılamadı: " + err.Error())
			return ""
		}
		bildir("Rapor hazır: Raporlar\\" + ad + ".html")
		return yol
	}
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
	case json.Number:
		f, _ := x.Float64()
		return f
	case string:
		f, _ := strconv.ParseFloat(x, 64)
		return f
	}
	return 0
}

func dizi(v any) string {
	if v == nil {
		return ""
	}
	return strings.TrimSpace(fmt.Sprint(v))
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
	for _, s := range []string{yuva, banka} {
		if m := kanalDeseni.FindStringSubmatch(s); m != nil {
			if m[1] != "" {
				return strings.ToUpper(m[1])
			}
			return strings.ToUpper(m[2])
		}
	}
	// Bazı anakartlar kanalı "Controller0/Controller1" diye yazar
	for _, s := range []string{yuva, banka} {
		if m := denetleyiciDesen.FindStringSubmatch(s); m != nil {
			return string(rune('A' + m[1][0] - '0'))
		}
	}
	return ""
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
var programAdlari = map[string]string{
	"dwm": "Windows masaüstü (dwm)", "obs64": "OBS", "msmpeng": "Windows Defender taraması", "firefox": "Firefox", "chrome": "Chrome",
	"msedge": "Edge", "msedgewebview2": "Edge (uygulama içi)", "discord": "Discord", "spotify": "Spotify", "opera": "Opera", "brave": "Brave",
	"medal": "Medal", "teams": "Teams", "ms-teams": "Teams", "whatsapp": "WhatsApp", "telegram": "Telegram", "overwolf": "Overwolf",
	"outplayed": "Outplayed", "nzxt cam": "NZXT CAM", "onedrive": "OneDrive", "tiworker": "Windows Update", "musnotification": "Windows Update",
	"wuauclt": "Windows Update", "searchindexer": "Windows arama dizini", "armourycrate.service": "Armoury Crate", "gamebar": "Xbox Game Bar",
	"lightingservice": "ASUS Aura", "icue": "Corsair iCUE", "msiafterburner": "MSI Afterburner", "rtss": "RivaTuner", "nvcontainer": "NVIDIA kaplaması",
	"nvidia overlay": "NVIDIA kaplaması", "wallpaper32": "Wallpaper Engine", "wallpaper64": "Wallpaper Engine", "steamwebhelper": "Steam tarayıcısı",
	"explorer": "Dosya Gezgini", "textinputhost": "Windows yazı girişi", "searchhost": "Windows arama",
}

func programAdi(a string) string {
	if v, ok := programAdlari[strings.ToLower(a)]; ok {
		return v
	}
	return a
}

// Sorunlu aygıt kodlarının anlamı (Aygıt Yöneticisi)
var aygitKodlari = map[int]string{
	1: "sürücü kurulu değil", 3: "sürücü bozuk", 10: "sürücü başlatılamadı", 12: "kaynak yetersiz", 14: "yeniden başlatma gerekli",
	18: "sürücü kurulu değil", 19: "kayıt defteri hatası", 21: "kaldırılıyor", 22: "sürücü devre dışı", 24: "sürücü bozuk ya da eksik",
	28: "sürücü kurulu değil", 31: "sürücü yüklenemedi", 39: "sürücü bozuk ya da eksik", 43: "aygıt hata bildirdi", 45: "takılı değil",
}

// ---------- Analiz ----------
func analiz(hepsi []ornek, bas time.Time, s map[string]any, surecTop map[string]float64, surecSay int, kendi []float64, yollar map[string]string) rapor {
	if s == nil {
		s = map[string]any{}
	}
	r := rapor{ID: bas.Format("20060102-150405"), Baslangic: bas.Format("02.01.2006 15:04"), Sistem: s}
	if len(hepsi) > 0 {
		r.Sure = int(hepsi[len(hepsi)-1].T) + 1
	}
	ekle := func(kod, sv, bas, ac string, a ...any) {
		r.Bulgular = append(r.Bulgular, bulgu{kod, sv, bas, fmt.Sprintf(ac, a...)})
	}

	// Oyun: en çok kare basan
	say := map[string]int{}
	for _, x := range hepsi {
		if x.FPS > 0 && x.Oyun != "" {
			say[x.Oyun]++
		}
	}
	for ad, n := range say {
		if n > say[r.Oyun] {
			r.Oyun = ad
		}
	}
	oyunDiskiBul(s, yollar[r.Oyun])
	var o []ornek // oyunun kare bastığı saniyeler
	for _, x := range hepsi {
		if x.FPS > 0 && x.Oyun == r.Oyun {
			o = append(o, x)
		}
	}
	r.Ornekler = hepsi
	al := func(l []ornek, f func(ornek) float64) []float64 {
		v := make([]float64, 0, len(l))
		for _, x := range l {
			v = append(v, f(x))
		}
		return v
	}
	fps, ms := al(o, func(x ornek) float64 { return x.FPS }), al(o, func(x ornek) float64 { return x.MS })
	var dusuk, gpu, thread []float64
	for _, x := range o {
		if x.Dusuk > 0 {
			dusuk = append(dusuk, x.Dusuk)
		}
		if x.GPU >= 0 {
			gpu = append(gpu, x.GPU)
		}
		if x.Thread >= 0 {
			thread = append(thread, x.Thread)
		}
	}
	gpuVar := len(gpu) > len(o)/2
	r.FPSOrt, r.FPSMin, r.Dusuk = ort(fps), yuzdelik(fps, 0), yuzdelik(dusuk, 0.5)
	r.GPUOrt, r.ThreadOrt = ort(gpu), ort(thread)
	for _, x := range hepsi {
		r.GPUCMax = math.Max(r.GPUCMax, x.GPUC)
	}
	r.KendiYuk = ort(kendi)
	cpuAd := ""
	if c, ok := s["cpu"].(map[string]any); ok {
		cpuAd = dizi(c["ad"])
	}
	gpuAd := dizi(s["gpu"])
	if gpuAd == "" {
		for _, g := range liste(s["ekranKartlari"]) {
			if a := dizi(g["ad"]); !strings.Contains(strings.ToUpper(a), "MICROSOFT") {
				gpuAd = a
			}
		}
	}
	amd := strings.Contains(strings.ToUpper(cpuAd), "AMD")
	monHz := sayi(s["monitorHz"])

	// ===== Sistem (kayıttan önce okunan) =====
	// RAM modülleri
	ram := liste(s["ram"])
	tekKanal := false
	if len(ram) > 0 {
		top, yuvalar := 0.0, []string{}
		for _, m := range ram {
			top += sayi(m["gb"])
			yuvalar = append(yuvalar, fmt.Sprintf("%v: %v GB", dizi(m["yuva"]), sayi(m["gb"])))
		}
		if len(ram) == 1 {
			tekKanal = true
			m := ram[0]
			ekle("ram_tek_kanal", "sorun", "RAM tek modül = tek kanal", "Bilgisayarda tek RAM modülü takılı (%s). İşlemci RAM'e tek yoldan ulaşıyor, bant genişliği yarıya iniyor. Oyunlarda en çok %%1 düşük FPS'i ve takılmaları bozar: ortalama FPS iyi görünse de oyun dalgalı hisseder. Çözüm: aynı modelden ikinci modül alıp anakartın önerdiği yuvalara (genelde A2 + B2, işlemciden uzaktaki 2. ve 4. yuva) takmak.",
				fmt.Sprintf("%v GB %s %s", sayi(m["gb"]), dizi(m["uretici"]), dizi(m["model"])))
		} else {
			ekle("ram_duzen", "bilgi", fmt.Sprintf("RAM: %d modül, %.0f GB", len(ram), top), "Takılı yuvalar: %s.", strings.Join(yuvalar, ", "))
			kanallar := map[string]bool{}
			bilinen := true
			for _, m := range ram {
				k := kanalHarfi(dizi(m["yuva"]), dizi(m["banka"]))
				if k == "" {
					bilinen = false
				}
				kanallar[k] = true
			}
			if bilinen && len(ram) == 2 && len(kanallar) == 1 {
				tekKanal = true
				ekle("ram_ayni_kanal", "sorun", "İki RAM aynı kanalda görünüyor", "Yuva adlarına göre iki modül de aynı kanalda (%s): bu durumda çift kanal çalışmaz. Anakart kılavuzundaki yuvalara (genelde A2 + B2) tak.", strings.Join(yuvalar, ", "))
			}
			for _, m := range ram[1:] {
				if dizi(m["model"]) != dizi(ram[0]["model"]) || sayi(m["gb"]) != sayi(ram[0]["gb"]) {
					ekle("ram_karisik", "uyari", "Farklı RAM modülleri karışık", "Takılı modüller aynı model/boyut değil. Bu, XMP/EXPO'nun kararsız çalışmasına ya da RAM'in düşük hıza inmesine yol açabilir. Mümkünse aynı set kullanılmalı.")
					break
				}
			}
		}
		ayarli, hiz := sayi(ram[0]["ayarli"]), sayi(ram[0]["hiz"])
		if mh := modelHizi(dizi(ram[0]["model"])); mh > hiz {
			hiz = mh
		}
		if ayarli > 0 && hiz > 0 && ayarli < hiz*0.95 {
			ekle("ram_yavas", "uyari", "RAM kendi hızında çalışmıyor", "Modüller %.0f MT/s için üretilmiş ama %.0f MT/s'de çalışıyor. BIOS'ta XMP (Intel) / EXPO (AMD) profili açılmalı; AMD Ryzen 7000/9000'de 6000 MT/s'e kadar sorunsuz çalışır.", hiz, ayarli)
		} else if ayarli > 0 {
			ekle("ram_hiz", "bilgi", fmt.Sprintf("RAM hızı %.0f MT/s", ayarli), "Modüllerin desteklediği hızda çalışıyor.")
		}
		if top < 15 {
			ekle("ram_az", "uyari", fmt.Sprintf("Toplam RAM %.0f GB", top), "Günümüz oyunları için 16 GB alt sınır; 8 GB'ta takılmalar ve doku gecikmeleri normaldir.")
		}
	}
	// Monitör
	if monHz > 0 && monHz < 100 && r.FPSOrt > monHz+20 {
		ekle("monitor_hz", "uyari", fmt.Sprintf("Monitör %.0f Hz'de çalışıyor", monHz), "Oyun ortalama %.0f FPS veriyor ama ana monitör %.0f Hz'de: ekranda saniyede en fazla %.0f kare görünür. Monitör daha yüksek Hz destekliyorsa Ayarlar → Ekran → Gelişmiş ekran → Yenileme hızı'ndan en yükseğe al (kablo da desteklemeli; DisplayPort en iyisi).", r.FPSOrt, monHz, monHz)
	}
	// Güç planı
	if gp := dizi(s["gucPlani"]); strings.Contains(strings.ToLower(gp), "tasarruf") || strings.Contains(strings.ToLower(gp), "saver") {
		ekle("guc_plani", "uyari", "Güç planı: "+gp, "Güç tasarrufu planı işlemciyi yavaşlatır. Denetim Masası → Güç Seçenekleri'nden Dengeli ya da Yüksek performans seç.")
	}
	if cg, cb := sayi(s["cGB"]), sayi(s["cBosGB"]); cg > 0 && (cb < 15 || cb < cg*0.1) {
		ekle("c_dolu", "uyari", fmt.Sprintf("C: diskinde %.0f GB boş", cb), "Windows sanal bellek ve gölgelendirici önbelleği için C: diskini kullanır; dolu disk takılma yapar. En az 30-50 GB boş bırak.")
	}
	// Diskler
	for _, d := range liste(s["diskler"]) {
		ad := dizi(d["ad"])
		if sg := dizi(d["saglik"]); sg != "" && sg != "Healthy" {
			ekle("disk_saglik", "sorun", "Disk sağlık uyarısı: "+ad, "Windows bu diskin durumunu '%s' olarak bildiriyor. Önemli dosyaların yedeğini al; disk arızalanıyor olabilir ve takılmaların sebebi bu olabilir.", sg)
		}
		if y := sayi(d["yipranma"]); y >= 80 {
			ekle("disk_yipranma", "uyari", fmt.Sprintf("SSD ömrünün %%%.0f'i kullanılmış: %s", y, ad), "SSD yıprandıkça yazma hızı düşer ve arıza riski artar. Yedek al, değiştirmeyi düşün.")
		}
		if i := sayi(d["isi"]); i >= 70 {
			ekle("disk_isi", "uyari", fmt.Sprintf("SSD sıcak: %s (%.0f °C)", ad, i), "NVMe SSD'ler 70-80 °C'de kendini yavaşlatır. Anakartın SSD soğutucusunu (heatsink) tak, kasa hava akışını kontrol et.")
		}
		if h := sayi(d["okumaHatasi"]); h > 0 {
			ekle("disk_hata", "sorun", "Diskte düzeltilemeyen okuma hatası: "+ad, "Disk %.0f kez okuyamadığı veri bildirmiş. Disk arızalanıyor olabilir: hemen yedek al.", h)
		}
	}
	// Donanım hata kayıtları (30 gün)
	wc, wp, wb, wt := sayi(s["wheaCpu"]), sayi(s["wheaPcie"]), sayi(s["wheaBellek"]), sayi(s["whea"])
	if wc > 0 {
		ekle("whea_cpu", "sorun", fmt.Sprintf("İşlemci/bellek denetleyicisi hatası (%.0f kez, 30 gün)", wc), "Windows işlemcinin kendi bildirdiği donanım hatası (makine denetimi) kaydetmiş. Genelde kararsız RAM hız profili (EXPO/XMP), hız aşırtma, düşük voltaj ayarı ya da yetersiz/eskiyen BIOS; nadiren arızalı işlemci. Önce EXPO/XMP'yi bir alt hızla dene ve BIOS'u güncelle.")
	}
	if wp > 0 {
		ekle("whea_pcie", "uyari", fmt.Sprintf("PCIe bağlantı hatası (%.0f kez, 30 gün)", wp), "Ekran kartı ya da NVMe SSD ile anakart arasındaki bağlantıda hata kaydedilmiş. Kartın yuvaya tam oturmaması, riser kablo ya da yuvadaki toz/sorun olabilir.")
	}
	if wb > 0 {
		ekle("whea_bellek", "sorun", fmt.Sprintf("RAM hatası kaydı (%.0f kez, 30 gün)", wb), "Windows bellekte hata düzeltildiğini kaydetmiş: RAM kararsız ya da arızalı olabilir. EXPO/XMP'yi kapatıp Windows Bellek Tanılama (mdsched) ile test et.")
	}
	if diger := wt - wc - wp - wb; diger > 0 {
		ekle("whea", "uyari", fmt.Sprintf("Son 30 günde %.0f donanım hatası kaydı", diger), "Windows donanım hatası (WHEA) kaydetmiş. Genelde kararsız RAM hız profili (EXPO/XMP), hız aşırtma ya da düşük voltaj ayarı yüzünden olur.")
	}
	if n := sayi(s["tdr"]) + sayi(s["nvHata"]); n > 0 {
		ekle("gpu_surucu_cokme", "sorun", fmt.Sprintf("Ekran kartı sürücüsü %.0f kez hata verdi (30 gün)", n), "Windows ekran kartının yanıt vermeyi kesip yeniden başlatıldığını (siyah ekran, oyunun donup kapanması) ya da NVIDIA sürücüsünün hata verdiğini kaydetmiş. Sebep genelde ekran kartı hız aşırtması, güç kablosu/güç kaynağı, aşırı ısınma ya da bozuk sürücü kurulumu; tekrar ederse kart arızası.")
	}
	if mk := sayi(s["mikrokod"]); intelKararsizRisk(cpuAd) && mk > 0 && mk < 0x12B {
		ekle("intel_mikrokod", "sorun", fmt.Sprintf("Intel 13./14. nesil: BIOS güncellemesi şart (mikrokod 0x%X)", int(mk)), "Bu işlemci ailesinde (masaüstü i7/i9) eski mikrokodla zamanla kalıcı hasar veren bilinen bir voltaj hatası var; belirtisi oyunlarda rastgele çökme ve 'video belleği yetersiz' hataları. Intel'in 0x12B ve sonrası mikrokodunu içeren son BIOS'u hemen yükle. Çökme zaten başladıysa Intel'in uzatılmış garantisi kapsamında değişim mümkün.")
	}
	if n := sayi(s["anikapanma"]); n >= 2 {
		ekle("ani_kapanma", "uyari", fmt.Sprintf("Son 30 günde %.0f beklenmedik kapanma", n), "Bilgisayar kapatılmadan kapanmış/yeniden başlamış. Güç kaynağı, aşırı ısınma ya da kararsız RAM/hız aşırtma ayarı olabilir (elle kapatma da sayılır).")
	}
	// Oyunun diski
	if d, ok := s["oyunDiski"].(map[string]any); ok {
		harf := dizi(d["harf"])
		if b, g := sayi(d["bosGB"]), sayi(d["gb"]); g > 0 && (b < 20 || b < g*0.1) {
			ekle("oyun_disk_dolu", "uyari", fmt.Sprintf("Oyunun diski dolu (%s: %.0f GB boş)", harf, b), "SSD'ler dolunca belirgin yavaşlar (özellikle QLC SSD'ler); oyun yüklerken takılma yapabilir. En az %%10-15 boş alan bırak.")
		}
		tur, bag := strings.ToUpper(dizi(d["tur"])), strings.ToUpper(dizi(d["baglanti"]))
		switch {
		case tur == "HDD" || tur == "3":
			ekle("oyun_hdd", "sorun", "Oyun HDD (mekanik disk) üzerinde", "Oyun %s: sürücüsünde, %s (HDD). Harita/doku yüklenirken takılmaların ana sebebi olabilir. Oyunu SSD'ye taşı.", harf, dizi(d["ad"]))
		case bag == "USB" || bag == "7":
			ekle("oyun_usb", "uyari", "Oyun USB diskte", "Oyun %s: sürücüsünde, USB ile bağlı bir diskte (%s). Yükleme takılmaları yapabilir; dahili SSD'ye taşı.", harf, dizi(d["ad"]))
		}
	}
	// BIOS
	if bt, err := time.Parse("2006-01-02", dizi(s["biosTarih"])); err == nil {
		am5 := amd && regexp.MustCompile(`RYZEN.*\b[79]\d{3}`).MatchString(strings.ToUpper(cpuAd))
		switch {
		case amd && bt.Before(time.Date(2023, 6, 1, 0, 0, 0, 0, time.UTC)):
			ekle("bios_eski", "sorun", "BIOS çok eski ("+dizi(s["biosTarih"])+")", "AMD sistemlerde 2023 ortasından önceki BIOS'larda birkaç dakikada bir kısa donmaya yol açan fTPM hatası ve DDR5/EXPO kararsızlıkları var. Anakart üreticisinin sitesinden son BIOS'u yükle (AM5'te bellek uyumu ve performans da iyileşiyor).")
		case am5 && bt.Before(time.Date(2024, 6, 1, 0, 0, 0, 0, time.UTC)):
			ekle("bios_eski", "uyari", "BIOS eski ("+dizi(s["biosTarih"])+")", "AM5 anakartlarda BIOS güncellemeleri (AGESA) RAM uyumunu, EXPO kararlılığını ve işlemci davranışını belirgin iyileştiriyor. Üreticinin sitesinden son sürümü yüklemek önerilir.")
		case time.Since(bt) > 3*365*24*time.Hour:
			ekle("bios_eski", "bilgi", "BIOS eski ("+dizi(s["biosTarih"])+")", "BIOS 3 yıldan eski. Kararlılık ve uyumluluk için güncellemek iyi olur.")
		}
	}
	// Resizable BAR
	if b1, vr := sayi(s["bar1MB"]), sayi(s["vramMB"]); b1 > 0 && b1 < 1024 && vr > 2048 {
		ekle("rebar", "uyari", "Resizable BAR kapalı", "İşlemci ekran kartı belleğine 256 MB'lık pencereden erişiyor. RTX 30/40/50 serisinde birçok oyunda birkaç %% FPS kaybettirir. BIOS'ta 'Above 4G Decoding' ve 'Re-Size BAR Support' açılmalı (AMD'de bazen 'Smart Access Memory' adıyla). CSM kapalı olmalı.")
	}
	// Güç planındaki gizli işlemci ayarları ([prizde, pilde])
	ikili := func(a string) []float64 {
		var l []float64
		if x, ok := s[a].([]any); ok {
			for _, v := range x {
				l = append(l, sayi(v))
			}
		}
		return l
	}
	if p, e := ikili("islemciDurumu"), ikili("islemciDurumuE"); len(p) == 2 && (p[0] < 100 || p[1] < 100 || (len(e) == 2 && (e[0] < 100 || e[1] < 100))) {
		ekle("islemci_durumu", "sorun", fmt.Sprintf("Windows işlemciyi kısıyor (en yüksek işlemci durumu %%%.0f)", math.Min(p[0], p[1])), "Güç planında 'en yüksek işlemci durumu' %%100'ün altında. Bu, işlemcinin turbosunu kapatır: ısı ne olursa olsun işlemci tam hızına çıkamaz ve oyunlarda FPS ile %%1 düşük belirgin düşer.")
	}
	if t := ikili("turboModu"); len(t) == 2 && t[0] == 0 {
		ekle("turbo_kapali", "sorun", "İşlemci turbo modu kapalı (güç planı)", "Güç planının gizli 'işlemci performans artırma modu' ayarı 'Devre dışı'. İşlemci taban hızının üstüne çıkamaz.")
	}
	if m := ikili("mhzSiniri"); len(m) == 2 && m[0] > 0 {
		ekle("mhz_siniri", "uyari", fmt.Sprintf("Güç planında işlemci hızı %.0f MHz ile sınırlı", m[0]), "Bir program (ısı sınırlayıcı, ayar aracı) Windows'un gizli 'en yüksek işlemci hızı' ayarını kısmış ve bırakmış olabilir.")
	}
	// Sorunlu aygıtlar
	if l := liste(s["sorunluAygitlar"]); len(l) > 0 {
		var a []string
		for _, x := range l {
			k := int(sayi(x["kod"]))
			a = append(a, fmt.Sprintf("%s (kod %.0f: %s)", dizi(x["ad"]), sayi(x["kod"]), aygitKodlari[k]))
		}
		ekle("sorunlu_aygit", "sorun", fmt.Sprintf("Aygıt Yöneticisi'nde %d sorunlu aygıt", len(l)), "Sürücüsü olmayan ya da hata veren aygıtlar: %s.", strings.Join(a, "; "))
	}
	// Sürücüler
	if sl := liste(s["suruculer"]); len(sl) > 0 {
		yonga, eskiler := false, []string{}
		for _, d := range sl {
			ad, sag := dizi(d["ad"]), strings.ToUpper(dizi(d["saglayici"]))
			t, err := time.Parse("2006-01-02", dizi(d["tarih"]))
			if strings.HasPrefix(strings.ToUpper(ad), "AMD") && strings.Contains(sag, "ADVANCED MICRO") && dizi(d["sinif"]) != "DISPLAY" {
				yonga = true
			}
			if err != nil || strings.Contains(sag, "MICROSOFT") {
				continue
			}
			yil := time.Since(t).Hours() / 24 / 365
			if dizi(d["sinif"]) == "DISPLAY" && (strings.Contains(sag, "NVIDIA") || strings.Contains(sag, "ADVANCED MICRO")) {
				if yil > 1 {
					ekle("surucu_gpu_eski", "uyari", fmt.Sprintf("Ekran kartı sürücüsü eski (%s)", dizi(d["tarih"])), "%s sürücüsü %.0f yıldan eski. Yeni oyunlarda performans ve kararlılık düzeltmeleri sürücüyle gelir: NVIDIA Uygulaması / AMD Adrenalin'den güncelle.", ad, math.Floor(yil))
				}
				continue
			}
			if yil > 4 {
				eskiler = append(eskiler, fmt.Sprintf("%s (%s)", ad, dizi(d["tarih"])))
			}
		}
		if amd && !yonga {
			ekle("amd_yonga_yok", "uyari", "AMD yonga seti sürücüsü kurulu görünmüyor", "Ryzen işlemcilerde yonga seti sürücüsü güç yönetimini ve çekirdeklerin doğru kullanılmasını sağlar; eksikse FPS dalgalanması ve gecikme görülebilir.")
		}
		if len(eskiler) > 0 {
			if len(eskiler) > 6 {
				eskiler = append(eskiler[:6], fmt.Sprintf("ve %d tane daha", len(eskiler)-6))
			}
			ekle("surucu_eski", "bilgi", "Bazı sürücüler 4 yıldan eski", "%s. Anakart/dizüstü üreticisinin sitesinde daha yenisi varsa güncellemek iyi olur (özellikle ağ ve ses).", strings.Join(eskiler, ", "))
		}
	}
	if h, ok := s["hags"].(bool); ok && !h && regexp.MustCompile(`RTX ?[45]0\d0`).MatchString(strings.ToUpper(gpuAd)) {
		ekle("hags", "bilgi", "Donanım hızlandırmalı GPU zamanlaması kapalı", "RTX 40/50 serisinde açık olması önerilir (Ayarlar → Ekran → Grafik → Varsayılan grafik ayarları). Etkisi küçük.")
	}
	if m, ok := s["oyunModu"].(bool); ok && !m {
		ekle("oyun_modu", "bilgi", "Windows Oyun Modu kapalı", "Ayarlar → Oyun → Oyun Modu'nu açmak arka plan işlerini oyun sırasında kısar.")
	}

	// ===== Kayıt boyunca =====
	pilSn := 0
	for _, x := range hepsi {
		if !x.Prizde {
			pilSn++
		}
	}
	if pilSn > 0 {
		ekle("pil", "uyari", "Kayıt sırasında pilde çalıştı", "%d saniye prize takılı değildi: dizüstüler pilde işlemci ve ekran kartını ciddi şekilde kısar.", pilSn)
	}
	if r.KendiYuk > 0 {
		ekle("kendi_yuk", "bilgi", fmt.Sprintf("Bu programın kendi yükü: tüm işlemcinin %%%.2f'si", r.KendiYuk), "Kayıt boyunca ölçüm programının kullandığı işlemci payı. Ağır okumalar (sistem, sürücü, disk bilgisi) kayıt başlamadan önce yapıldı; kayıt sırasında sadece hafif saniyelik ölçümler alındı.")
	}
	// Arka plan programları (ortalama pay)
	if surecSay > 0 {
		birlesik := map[string]float64{}
		for ad, t := range surecTop {
			if strings.EqualFold(ad, "performanstesti") || strings.EqualFold(ad, r.Oyun) || strings.EqualFold(ad, "system") || strings.EqualFold(ad, "Registry") {
				continue
			}
			birlesik[programAdi(ad)] += t / float64(surecSay)
		}
		for ad, p := range birlesik {
			if p >= 0.3 {
				r.Surecler = append(r.Surecler, surec{ad, p})
			}
		}
		sort.Slice(r.Surecler, func(i, j int) bool { return r.Surecler[i].Pay > r.Surecler[j].Pay })
		if len(r.Surecler) > 8 {
			r.Surecler = r.Surecler[:8]
		}
		var agir, hafif []string
		for _, p := range r.Surecler {
			if p.Pay >= 5 {
				agir = append(agir, fmt.Sprintf("%s (%%%.1f)", p.Ad, p.Pay))
			} else if p.Pay >= 1 && len(hafif) < 5 {
				hafif = append(hafif, fmt.Sprintf("%s %%%.0f", p.Ad, p.Pay))
			}
		}
		if len(agir) > 0 {
			ekle("arka_plan", "uyari", "Arka planda işlemci yiyen program var", "Oyun sırasında şunlar işlemcinin önemli bir kısmını kullandı: %s. Oyun öncesi kapatmak FPS'i ve %%1 düşük değerini doğrudan iyileştirir.", strings.Join(agir, ", "))
		} else if len(hafif) > 0 {
			ekle("arka_plan_hafif", "bilgi", "Arka planda açık programlar", "Hafif yük: %s. Sorun değil ama takılma varsa önce bunlar kapatılarak denenebilir.", strings.Join(hafif, ", "))
		}
	}
	if len(fps) < 10 {
		ekle("fps_yok", "uyari", "FPS ölçülemedi", "Kayıt boyunca bir oyunun kare bastığı görülmedi. Oyun Vulkan/OpenGL ile çalışıyor olabilir ya da kayıt oyun dışında alındı.")
		return r
	}
	// NVIDIA kart çalışmıyor (monitör anakarta takılı / oyun tümleşik grafikte)
	if ga := strings.ToUpper(gpuAd); gpuVar && (strings.Contains(ga, "NVIDIA") || strings.Contains(ga, "RTX") || strings.Contains(ga, "GTX")) {
		if r.GPUOrt < 15 && r.FPSOrt > 20 {
			ekle("igpu", "sorun", "Oyun NVIDIA ekran kartında çalışmıyor gibi", "Oyun ekrana kare basıyor ama NVIDIA kartın yükü ortalama %%%.0f. Monitör kablosu anakarttaki (işlemcinin) çıkışa takılı olabilir: kablo ekran kartının üzerindeki çıkışa takılmalı. Ya da Windows Ayarlar → Ekran → Grafik'ten oyun için 'Yüksek performans' seçilmeli.", r.GPUOrt)
		}
	}

	// ===== Darboğaz =====
	tepe := yuzdelik(fps, 0.95)
	sinirli := oran(fps, func(f float64) bool { return f >= tepe-3 }) > 0.6 && tepe > 30
	if sinirli {
		ekle("fps_sinirli", "iyi", "FPS sınırında sabit", "FPS zamanın %%%.0f'inde %.0f civarında sabit kaldı: oyunun ya da sürücünün FPS sınırına takılı. Donanım daha fazlasını verebiliyor; darboğaz yok.", 100*oran(fps, func(f float64) bool { return f >= tepe-3 }), tepe)
		switch {
		case monHz > 0 && tepe < monHz-5:
			ekle("fps_sinir_dusuk", "uyari", fmt.Sprintf("FPS sınırı (%.0f) monitörün Hz'inden (%.0f) düşük", tepe, monHz), "Monitör saniyede %.0f kare gösterebiliyor ama oyun %.0f'de sınırlı: ekran potansiyelinin altında akıyor.", monHz, tepe)
		case monHz > 0 && math.Abs(tepe-monHz) <= 5:
			ekle("vsync", "bilgi", "FPS monitörün Hz'ine kilitli", "FPS tam %.0f'de (monitör %.0f Hz): V-Sync açık ya da sınır monitöre eşit. Rekabetçi oyunlarda V-Sync kapalı + daha yüksek sınır daha az gecikme verir.", tepe, monHz)
		}
	}
	tabanMHz := 0.0
	if c, ok := s["cpu"].(map[string]any); ok {
		tabanMHz = sayi(c["tabanMHz"])
	}
	cpuTum := oran(al(o, func(x ornek) float64 { return x.CPU }), func(c float64) bool { return c > 90 })
	if cpuTum > 0.2 {
		ekle("cpu_tum_dolu", "sorun", "İşlemcinin bütün çekirdekleri dolu", "Zamanın %%%.0f'inde toplam işlemci yükü %%90'ın üstündeydi. Ya arka planda ağır bir şey çalışıyor (aşağıdaki program listesine bak) ya da oyun bu işlemci için ağır.", 100*cpuTum)
	}
	gpuDolu := oran(gpu, func(g float64) bool { return g >= 92 })
	// İşlemciyi bekleyen saniyeler: ekran kartı %85 altında ve oyunun iş parçacığı/en dolu çekirdek dolu
	var bekle, cekirdek, ghzBekle []float64
	beklemeSay := 0
	for _, x := range o {
		if x.GPU < 0 {
			continue
		}
		if x.GPU < 85 && (x.Thread >= 70 || x.Cekirdek >= 80) {
			beklemeSay++
			bekle = append(bekle, x.GPU)
			cekirdek = append(cekirdek, x.Cekirdek)
			if x.EnHizliGHz > 0 {
				ghzBekle = append(ghzBekle, x.EnHizliGHz)
			}
		}
	}
	beklemeOran := 0.0
	if len(gpu) > 0 {
		beklemeOran = float64(beklemeSay) / float64(len(gpu))
	}
	tekKanalNot := ""
	if tekKanal {
		tekKanalNot = " Tek kanal RAM işlemcinin verebileceği FPS'i doğrudan düşürür; bu farkın en olası sebebi o."
	}
	switch {
	case sinirli:
	case !gpuVar:
		if r.ThreadOrt > 85 {
			ekle("cpu_sinirda", "uyari", "İşlemci sınırda olabilir", "Oyunun ana iş parçacığı çoğu zaman bir çekirdeği doldurdu (ortalama %%%.0f). Ekran kartı yükü okunamadığı için kesin darboğaz kararı verilemiyor.", r.ThreadOrt)
		} else {
			ekle("gpu_okunamadi", "bilgi", "Ekran kartı yükü okunamadı", "Darboğaz analizi işlemci verileriyle sınırlı kaldı.")
		}
	case gpuDolu > 0.6:
		ekle("gpu_dolu", "iyi", "Ekran kartı tam güçte (normal olan bu)", "Ekran kartı zamanın %%%.0f'inde %%92'nin üstünde çalıştı: FPS'i ekran kartı belirliyor, işlemci ve RAM onu besleyebiliyor. Daha fazla FPS için grafik ayarlarını düşürmek gerekir.", 100*gpuDolu)
	case beklemeOran > 0.3:
		ghz := ""
		if g := ort(ghzBekle); g > 0 {
			ghz = fmt.Sprintf(" Bu sırada en hızlı çekirdek ~%.1f GHz'de çalıştı.", g)
			if dizustuCPU(cpuAd) && g < 4.2 {
				ghz += " Bu, dizüstü işlemcinin turbo hızının belirgin altında: güç modu (Dengeli/sessiz), ısı sınırlayıcı ya da düşük güç sınırı işlemciyi kısıyor olabilir. Yüksek performans modunda, sınırlayıcılar kapalıyken tekrar ölçmek farkı gösterir."
			}
		}
		ekle("cpu_darbogaz", "sorun", "İşlemci darboğazı", "Zamanın %%%.0f'inde ekran kartı boşta bekledi (ortalama %%%.0f) ve oyunun ana iş parçacığı bir çekirdeği doldurdu (ortalama %%%.0f, en yoğun çekirdek ortalama %%%.0f). Kareleri işlemci yetiştiremiyor; toplam işlemci yükü düşük görünse de oyunlar tek çekirdeğe yaslanır.%s",
			100*beklemeOran, ort(bekle), r.ThreadOrt, ort(cekirdek), ghz+tekKanalNot)
	case r.GPUOrt < 85 && r.ThreadOrt < 70:
		not := ""
		if tekKanal {
			not = "Tek kanal RAM burada da etkili olabilir: işlemci veri beklerken ne çekirdek ne ekran kartı dolu görünür."
		}
		ekle("belirsiz", "uyari", "Ne işlemci ne ekran kartı dolu", "Ekran kartı ortalama %%%.0f, oyunun en yoğun iş parçacığı ortalama %%%.0f, ama FPS sabit değil. %s", r.GPUOrt, r.ThreadOrt, not)
	default:
		ekle("karisik", "bilgi", "Karışık yük", "FPS bazen işlemciye bazen ekran kartına bağlı; belirgin tek bir darboğaz yok.")
	}
	// İşlemci yük altında yavaşlıyor / turbo yok
	var yuk []ornek
	for _, x := range hepsi {
		if x.Cekirdek >= 75 && x.EnHizliPerf > 0 {
			yuk = append(yuk, x)
		}
	}
	if len(yuk) >= 20 {
		yavas := oran(al(yuk, func(x ornek) float64 { return x.EnHizliPerf }), func(p float64) bool { return p < 80 })
		enY := yuzdelik(al(yuk, func(x ornek) float64 { return x.EnHizliPerf }), 1)
		switch {
		case yavas > 0.5:
			not := "Intel'de genelde ısınma, düşük güç sınırı (PL1/PL2) ya da bir sınırlayıcı program (ThrottleStop, ısı sınırlayıcı); soğutucunun oturduğunu ve BIOS'taki güç sınırlarını kontrol et."
			if amd {
				not = "AMD'de genelde ısınma (soğutucu oturmamış/termal macun, Ryzen 7000 95 °C'de kendini kısar) ya da BIOS'ta Eco Mode / düşük PPT güç sınırı açık. BIOS'ta PBO'yu 'Auto' bırak, Eco Mode kapalı olsun."
			}
			ekle("cpu_yavas", "sorun", "İşlemci yük altında yavaşlıyor", "Zamanın %%%.0f'inde en hızlı çekirdek bile anma hızının %%80'inin altına düştü. %s", 100*yavas, not)
		case enY <= 100 && tabanMHz > 0:
			ekle("turbo_yok", "uyari", "İşlemci turbo hızına hiç çıkmadı", "Yük altındayken bile işlemci anma (taban) hızının üstüne çıkmadı (en yüksek %%%.0f). Güç planında 'en yüksek işlemci durumu' %%100'ün altında, BIOS'ta turbo/boost kapalı ya da bir sınırlayıcı program (ThrottleStop, ısı sınırlayıcı) açık olabilir.", enY)
		}
	}

	// ===== Akıcılık =====
	if r.Dusuk > 0 && r.FPSOrt > 0 {
		switch {
		case r.Dusuk < 0.5*r.FPSOrt:
			ekle("dusuk_cok", "sorun", "%1 düşük FPS çok düşük", "Ortalama %.0f FPS ama %%1 düşük %.0f: oyun ara ara belirgin şekilde yavaşlıyor (dalgalı his buradan gelir).", r.FPSOrt, r.Dusuk)
		case r.Dusuk < 0.7*r.FPSOrt:
			ekle("dusuk_biraz", "uyari", "%1 düşük FPS biraz düşük", "Ortalama %.0f FPS, %%1 düşük %.0f. Hafif dalgalanma var.", r.FPSOrt, r.Dusuk)
		}
	}
	medMS := yuzdelik(ms, 0.5)
	esik := math.Max(50, 3*medMS)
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
		if x.SayfaGiris > 300 && x.RAMTop > 0 && x.RAM/x.RAMTop > 0.85 {
			n = append(n, "RAM yetmedi, diskten okudu")
		} else if x.SayfaGiris > 300 {
			n = append(n, "oyun diskten veri yükledi")
		}
		if x.DiskMesgul >= 90 {
			n = append(n, "disk tam meşguldü")
		}
		if x.DiskOkuma > 50 {
			n = append(n, "disk geç yanıt verdi")
		}
		if x.DPC > 10 {
			n = append(n, "sürücü kesmesi (DPC)")
		}
		if i > 0 && x.CPU-o[i-1].CPU > 25 {
			n = append(n, "işlemcide ani yük")
		}
		if x.VRAMTop > 0 && x.VRAM/x.VRAMTop > 0.95 {
			n = append(n, "ekran kartı belleği doldu")
		}
		if x.IsiFreni || x.GucFreni {
			n = append(n, "ekran kartı ısı/güç yüzünden yavaşladı")
		}
		if len(n) == 0 {
			n = append(n, "belirgin neden yok (gölgelendirici derleme/oyunun kendisi olabilir)")
		}
		for _, a := range n {
			nedenSay[a]++
		}
	}
	if r.Takilma == 0 {
		ekle("takilma_yok", "iyi", "Takılma yok", "Kayıt boyunca belirgin bir takılma (uzun kare) görülmedi.")
	} else {
		var nl []string
		for a, c := range nedenSay {
			nl = append(nl, fmt.Sprintf("%s: %d", a, c))
		}
		sort.Strings(nl)
		sv := "uyari"
		if r.Takilma > 5 {
			sv = "sorun"
		}
		ekle("takilma", sv, fmt.Sprintf("%d takılma", r.Takilma), "Bir karenin %.0f ms'den uzun sürdüğü anlar (normal kare %.1f ms). Zamanlar: %s. O anlarda görülenler: %s.", esik, medMS, strings.Join(zamanlar, ", "), strings.Join(nl, "; "))
	}
	mikro := oran(al(o, func(x ornek) float64 {
		if x.MS <= 0 {
			return 0
		}
		return x.MaxMS / x.MS
	}), func(k float64) bool { return k > 2.5 })
	if mikro > 0.25 && !sinirli {
		ekle("mikro", "uyari", "Kare süreleri düzensiz (mikro takılma)", "Saniyelerin %%%.0f'inde en uzun kare ortalamanın 2,5 katından uzundu: FPS sayısı iyi görünse de görüntü 'akıcı değil' hissettirir. Genelde FPS sınırı koymak (monitör Hz'inin biraz altına) ve arka plan programlarını kapatmak düzeltir.", 100*mikro)
	}

	// ===== RAM kullanımı =====
	ramMax, commitMax, sayfaSn := 0.0, 0.0, 0
	for _, x := range hepsi {
		if x.RAMTop > 0 {
			ramMax = math.Max(ramMax, x.RAM/x.RAMTop)
		}
		commitMax = math.Max(commitMax, x.Commit)
		if x.SayfaGiris > 300 {
			sayfaSn++
		}
	}
	switch {
	case ramMax > 0.9 && sayfaSn >= 5:
		ekle("ram_yetmiyor", "sorun", "RAM yetmiyor", "RAM en fazla %%%.0f doldu; %d saniyede Windows eksik veriyi diskten okumak zorunda kaldı. Oyun dışındaki programları (tarayıcı, Discord vb.) kapat; kalıcı çözüm daha fazla RAM.", 100*ramMax, sayfaSn)
	case ramMax > 0.85:
		ekle("ram_sinirda", "uyari", "RAM sınırda", "RAM en fazla %%%.0f doldu. Şimdilik yetiyor ama arka planda tarayıcı vb. açıksa takılma yapabilir.", 100*ramMax)
	case ramMax > 0:
		ekle("ram_yeterli", "iyi", "RAM miktarı yeterli", "RAM en fazla %%%.0f doldu.", 100*ramMax)
	}
	if commitMax > 90 {
		ekle("commit", "uyari", "Sanal bellek sınırda", "Windows'un toplam bellek sınırının (RAM + sayfa dosyası) %%%.0f'i kullanıldı. Sayfa dosyası elle küçültülmüşse 'Sistem tarafından yönetilen' yap; yoksa oyun çökebilir.", commitMax)
	}

	// ===== Ekran kartı =====
	if gpuVar && r.GPUCMax > 0 {
		isiOran := oran(al(hepsi, func(x ornek) float64 {
			if x.IsiFreni {
				return 1
			}
			return 0
		}), func(v float64) bool { return v > 0 })
		gucOran := oran(al(o, func(x ornek) float64 {
			if x.GucFreni && x.GPU >= 60 {
				return 1
			}
			return 0
		}), func(v float64) bool { return v > 0 })
		switch {
		case isiOran > 0.05:
			ekle("gpu_isi", "sorun", "Ekran kartı ısıdan yavaşladı", "Zamanın %%%.0f'inde ekran kartı ısı yüzünden saatini düşürdü (en yüksek %.0f °C). Kasa hava akışını ve kart fanlarını kontrol et.", 100*isiOran, r.GPUCMax)
		case r.GPUCMax >= 83:
			ekle("gpu_sicak", "uyari", "Ekran kartı sıcak", "Ekran kartı %.0f °C'ye çıktı.", r.GPUCMax)
		default:
			ekle("gpu_isi_iyi", "iyi", "Ekran kartı sıcaklığı iyi", "En yüksek %.0f °C.", r.GPUCMax)
		}
		if gucOran > 0.05 {
			ekle("gpu_guc_freni", "sorun", "Ekran kartı donanımsal yavaşlama", "Zamanın %%%.0f'inde ekran kartı donanım/güç freni yüzünden yavaşladı: genelde güç kablosu (12V konnektör tam oturmamış) ya da güç kaynağı yetersiz.", 100*gucOran)
		}
		vramMax := 0.0
		fanSorun := 0
		for _, x := range hepsi {
			if x.VRAMTop > 0 {
				vramMax = math.Max(vramMax, x.VRAM/x.VRAMTop)
			}
			if x.GPUC > 80 && x.GPUFan >= 0 && x.GPUFan < 25 {
				fanSorun++
			}
		}
		if vramMax > 0.95 {
			ekle("vram_dolu", "uyari", "Ekran kartı belleği doldu", "VRAM %%%.0f doldu: doku kalitesini bir kademe düşür.", 100*vramMax)
		}
		if fanSorun >= 10 {
			ekle("gpu_fan", "sorun", "Ekran kartı fanları yeterince dönmüyor", "Kart 80 °C'nin üstündeyken fanları %%25'in altında çalıştı. Fan arızası, fan kablosunun çıkması ya da yanlış ayarlanmış fan eğrisi olabilir. Kasayı açıp oyun sırasında fanların dönüp dönmediğine bak.")
		}
		laptop := strings.Contains(strings.ToUpper(gpuAd), "LAPTOP")
		if sv, gv := sayi(s["gpuGucSiniri"]), sayi(s["gpuGucVarsayilan"]); !laptop && sv > 0 && gv > 0 && sv < gv*0.9 {
			ekle("gpu_guc_dusuk", "uyari", fmt.Sprintf("Ekran kartının güç sınırı düşürülmüş (%.0f W / normali %.0f W)", sv, gv), "MSI Afterburner gibi bir programla ya da NVIDIA uygulamasıyla güç sınırı azaltılmış. Bilerek yapılmadıysa sıfırla; kart tam performans veremez.")
		}
		if smax := sayi(s["gpuSaatMax"]); smax > 0 {
			var dolu []ornek
			for _, x := range o {
				if x.GPU >= 90 && x.GPUSaat > 0 {
					dolu = append(dolu, x)
				}
			}
			if len(dolu) >= 30 && oran(al(dolu, func(x ornek) float64 { return x.GPUSaat }), func(v float64) bool { return v < 0.6*smax }) > 0.5 {
				ekle("gpu_saat_dusuk", "uyari", "Ekran kartı tam yükte düşük saatte kalıyor", "Ekran kartı %%90+ yükteyken saati en yüksek değerinin (%.0f MHz) %%60'ının altında kaldı. Güç sınırı düşürülmüş, kart sessiz/eco BIOS modunda ya da güç kaynağı yetersiz olabilir.", smax)
			}
		}
		// PCIe: yük altındaki en iyi bağlantı (boşta kart kendini yavaşlatır, o normal)
		nesil, genislik := 0, 0
		for _, x := range o {
			if x.GPU >= 60 {
				nesil, genislik = max(nesil, x.PCIeNesil), max(genislik, x.PCIeGen)
			}
		}
		if pm, ok := s["pcieMax"].(map[string]any); ok && nesil > 0 {
			if gm := int(sayi(pm["genislik"])); genislik > 0 && gm > 0 && genislik < gm && !laptop {
				ekle("pcie_genislik", "uyari", fmt.Sprintf("Ekran kartı x%d hızında bağlı", genislik), "Kart x%d destekliyor ama yük altında x%d çalıştı. Kartın en üstteki uzun yuvaya tam oturduğunu, yükseltici (riser) kablo varsa onu kontrol et.", gm, genislik)
			}
			if nm := int(sayi(pm["nesil"])); nm > 0 && nesil < nm && nesil < 4 {
				ekle("pcie_nesil", "uyari", fmt.Sprintf("PCIe %d. nesil hızında", nesil), "Kart PCIe %d destekliyor ama %d'de çalıştı. BIOS'ta PCIe hızı elle düşürülmüş ya da riser kablo yavaş olabilir.", nm, nesil)
			}
		}
	}

	// ===== Disk ve sürücü gecikmesi =====
	var mesgul, dpc []float64
	yavasSn, okMax := 0, 0.0
	for _, x := range hepsi {
		if x.DiskMesgul >= 0 {
			mesgul = append(mesgul, x.DiskMesgul)
		}
		if x.DPC >= 0 {
			dpc = append(dpc, x.DPC)
		}
		if x.DiskOkuma > 50 {
			yavasSn++
		}
		okMax = math.Max(okMax, x.DiskOkuma)
	}
	if ort(mesgul) > 60 {
		ekle("disk_mesgul", "uyari", "Diskler sürekli meşgul", "Oyun sırasında diskler ortalama %%%.0f meşguldü. Arka planda güncelleme/indirme/antivirüs taraması olabilir ya da disk yavaş.", ort(mesgul))
	}
	if yavasSn >= 3 {
		ekle("disk_yavas", "uyari", "Disk geç yanıt veriyor", "Oyun sırasında disk okuma isteklerine zaman zaman %.0f ms'ye varan sürede cevap verdi (%d saniye 50 ms'yi aştı). Sağlıklı bir SSD'de bu birkaç ms'dir. SSD dolu, ısınmış, yıpranmış ya da arka planda yoğun yazma oluyor olabilir.", okMax, yavasSn)
	}
	if ort(dpc) > 5 {
		ekle("dpc", "sorun", "Sürücü gecikmesi (DPC) yüksek", "İşlemci zamanının ortalama %%%.1f'ini (en kötü anlarda %%%.0f) sürücü kesmeleri aldı. Normalde %%1-2 olur. Genelde ağ/Wi-Fi, ses ya da USB sürücüsü kaynaklıdır: yonga seti ve ağ sürücülerini güncelle, LatencyMon ile hangi sürücü olduğu bulunabilir.", ort(dpc), yuzdelik(dpc, 1))
	}

	// ===== Puan, beklenti, öneriler, sistem puanı =====
	puanla(&r)
	r.Beklenti = beklentiHesapla(&r, s)
	r.Sistem2 = sistemPuanla(&r, s)
	return r
}
