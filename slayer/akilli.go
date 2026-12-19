//go:build windows

package main

// Akıllı güç: iki kalibrasyon, iki sabit watt. Maç içinde watt DEĞİŞMEZ (kalibrasyon maçı hariç).
//  1. Temiz kalibrasyon: arkada sadece oyun açıkken. Maç boyunca ThrottleStop watt'ı adım adım denenir
//     (her adım 2,5 dk; ilk 20 sn sayılmaz). Her adımda FPS kilidinde kalma oranı, %1 düşük FPS, güç ve sıcaklık
//     ölçülür; FPS'i en iyi adımla aynı tutan en düşük watt (+2 W pay) "sadece oyun" watt'ı olur ve profile kaydedilir.
//  2. Yan uygulamalı kalibrasyon: yan programlar (ör. Dudescord, Discord, Chrome) açıkken. Temiz watt'tan başlayıp
//     +2/+4/+6 W denenir; temiz kalibrasyondaki FPS'i tutan en düşük watt "yan uygulamalarla" watt'ı olur.
//     O maçta açık olan yan programlar kaydedilir.
//  3. Normal maçlar (profilde Akıllı güç açıkken): maç başlarken o yan programlardan biri açıksa maç boyunca
//     yan watt'ı, değilse profilin (temiz) watt'ı kullanılır. Maç bitince profilin watt'ına dönülür.

import (
	"math"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

var akilliSira = []int{35, 25, 45, 20, 30, 40} // karışık sıra: maç ilerledikçe artan yük tek yöne yığılmasın

// yan uygulamalı kalibrasyonun adımları: temiz watt ve üstü (karışık sıra)
func yanSira(taban int) []int {
	l := []int{taban + 2, taban, taban + 6, taban + 4}
	for i := range l {
		l[i] = min(l[i], 60)
	}
	return l
}

const (
	akilliAdimSure  = 150 * time.Second
	akilliYerles    = 20 * time.Second // watt değişince (ThrottleStop yeniden açılırken) sayılmayan süre
	akilliCekirdekW = 4.0              // arka planda her ek 1000 ms/sn (bir çekirdek) için eklenen watt (tahmin)
	akilliPay       = 2                // seçilen watt'a güvenlik payı
)

type akilliAdimOzet struct {
	W        int     `json:"w"`
	Sn       float64 `json:"sn"`
	KilitYzd float64 `json:"kilitYzd"` // FPS'in kilidin %95'inde ya da üstünde kaldığı süre (%)
	Dusuk1   float64 `json:"dusuk1"`   // %1 düşük FPS (10 sn'lik pencerelerin ortancası)
	OrtW     float64 `json:"ortW"`     // ölçülen işlemci gücü
	OrtC     float64 `json:"ortC"`     // ölçülen işlemci sıcaklığı
}

type akilliKalib struct {
	Tur      string           `json:"tur,omitempty"`     // temiz / yan ("" = eski, temiz sayılır)
	Ham      []string         `json:"ham,omitempty"`     // açık yan programların süreç adları
	Yeterli  *bool            `json:"yeterli,omitempty"` // yan: denenen watt'lardan biri temiz FPS'i tuttu mu
	Tarih    string           `json:"tarih"`
	ArkaMs   float64          `json:"arkaMs"`
	Arka     []string         `json:"arka"`
	Kilit    float64          `json:"kilit"`
	Adimlar  []akilliAdimOzet `json:"adimlar"`
	SecilenW int              `json:"secilenW"`
}

type akilliDurum struct {
	Kalibre        bool          `json:"kalibre,omitempty"`  // eski sürüm (okunur, "temiz"e çevrilir)
	KalibTur       string        `json:"kalibTur,omitempty"` // sonraki maç kalibrasyon maçı: temiz / yan
	Kalibrasyonlar []akilliKalib `json:"kalibrasyonlar,omitempty"`
	TemizW         int           `json:"temizW,omitempty"` // sadece oyun açıkken yeten watt
	YanW           int           `json:"yanW,omitempty"`   // yan programlar açıkken yeten watt
	YanUyg         []string      `json:"yanUyg,omitempty"` // o yan programlar (görünen ad)
	YanHam         []string      `json:"yanHam,omitempty"` // süreç adları (maç başında bunlara bakılır)
	SonW           int           `json:"sonW,omitempty"`
	SonArkaMs      float64       `json:"sonArkaMs,omitempty"`
	SonArka        []string      `json:"sonArka,omitempty"`
	SonOlay        string        `json:"sonOlay,omitempty"`
}

// canlı (kaydedilmeyen) durum
var (
	oaMu      sync.Mutex
	otoFpsBiz bool // kalibrasyon FPS ölçüyor: özet döngüsü ETW'yi kapatmasın
	akCanli   struct {
		exe      string
		kalibre  bool
		tur      string
		sira     []int
		ham      []string
		adim     int
		adimBas  time.Time
		arkaMs   float64
		arka     []string
		olcum    [][]float64 // adım → fps örnekleri
		dusuk    [][]float64
		guc, isi [][]float64
		ozet     []akilliAdimOzet
	}
)

func otoMacAdi(exe string) string {
	e := strings.TrimSuffix(strings.ToLower(exe), ".exe")
	if e == "leagueclient" {
		return "league of legends"
	}
	return e
}

func akilliDurumu(exe string) *akilliDurum { // ayarMu tutulurken
	if ayar.AkilliGuc == nil {
		ayar.AkilliGuc = map[string]*akilliDurum{}
	}
	d := ayar.AkilliGuc[exe]
	if d == nil {
		d = &akilliDurum{}
		ayar.AkilliGuc[exe] = d
	}
	if d.Kalibre { // eski sürümden
		d.Kalibre, d.KalibTur = false, "temiz"
	}
	if d.TemizW == 0 {
		for i := len(d.Kalibrasyonlar) - 1; i >= 0; i-- {
			if k := d.Kalibrasyonlar[i]; k.Tur == "" || k.Tur == "temiz" {
				d.TemizW = k.SecilenW
				break
			}
		}
	}
	return d
}

// en son temiz kalibrasyon (yan kalibrasyonun FPS referansı)
func sonTemiz(d *akilliDurum) *akilliKalib {
	for i := len(d.Kalibrasyonlar) - 1; i >= 0; i-- {
		if k := &d.Kalibrasyonlar[i]; k.Tur == "" || k.Tur == "temiz" {
			return k
		}
	}
	return nil
}

// çalışan işlemlerin adları (küçük harf, .exe'siz)
func surecAdlari() map[string]bool {
	m := map[string]bool{}
	h, _, _ := pCreateToolhelp32.Call(2, 0)
	if h == ^uintptr(0) {
		return m
	}
	defer pCloseHandle.Call(h)
	var e processEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	for r, _, _ := pProcess32FirstW.Call(h, uintptr(unsafe.Pointer(&e))); r != 0; r, _, _ = pProcess32NextW.Call(h, uintptr(unsafe.Pointer(&e))) {
		m[strings.TrimSuffix(strings.ToLower(syscall.UTF16ToString(e.ExeFile[:])), ".exe")] = true
	}
	return m
}

// Arka planda sayılmayan: oyunun istemcisi/hile koruması, Windows'un kendisi ve Slayer
var arkaSayilmaz = map[string]bool{
	"system": true, "svchost": true, "services": true, "lsass": true, "csrss": true, "dwm": true, "registry": true,
	"wininit": true, "winlogon": true, "smss": true, "msmpeng": true, "mpdefendercoreservice": true, "searchindexer": true,
	"nvdisplay.container": true, "nvcontainer": true, "slayercontrolcenter": true, "powershell": true, "msedgewebview2": true,
	"explorer": true, "shellexperiencehost": true, "startmenuexperiencehost": true, "textinputhost": true, "ctfmon": true,
	"runtimebroker": true, "sihost": true, "taskhostw": true, "fontdrvhost": true, "conhost": true, "wmiprvse": true,
	"spoolsv": true, "audiodg": false,
}

var arkaGuzelAd = map[string]string{
	"chrome": "Chrome", "msedge": "Edge", "firefox": "Firefox", "opera": "Opera", "brave": "Brave", "discord": "Discord",
	"obs64": "OBS", "spotify": "Spotify", "audiodg": "Ses/sesli sohbet", "claude": "Claude", "steam": "Steam",
	"medal": "Medal", "nvidia overlay": "NVIDIA katmanı", "whatsapp": "WhatsApp", "telegram": "Telegram",
}

// oyun dışı yük: toplam ms/sn (Windows ve oyun yardımcıları hariç tüm işlemler) ve belirgin programlar
func arkaOlc(once map[uint32]surecAnlik, gecen float64, macAdi string) (float64, []string, []string, map[uint32]surecAnlik) {
	simdi := surecCPUlari()
	if once == nil || gecen <= 0 {
		return 0, nil, nil, simdi
	}
	top := 0.0
	adlar := map[string]float64{}
	for pid, x := range simdi {
		o, ok := once[pid]
		a := strings.TrimSuffix(strings.ToLower(x.ad), ".exe")
		if !ok || o.ad != x.ad || x.cpu < o.cpu || a == macAdi || oyunYardimcisi[a] {
			continue
		}
		ms := float64(x.cpu-o.cpu) / 1e4 / gecen
		if a != "system" && a != "svchost" && a != "msmpeng" { // Windows'un kendi taban yükü sınıfı oynatmasın
			top += ms
		}
		if !arkaSayilmaz[a] {
			adlar[a] += ms
		}
	}
	var l, ham []string
	for a, ms := range adlar {
		if ms >= 40 {
			ad := arkaGuzelAd[a]
			if ad == "" {
				ad = a
			}
			l = append(l, ad)
			if a != "audiodg" {
				ham = append(ham, a)
			}
		}
	}
	sort.Strings(l)
	sort.Strings(ham)
	return top, l, ham, simdi
}

func ortanca(v []float64) float64 {
	if len(v) == 0 {
		return 0
	}
	s := append([]float64(nil), v...)
	sort.Float64s(s)
	return s[len(s)/2]
}

func ortalama(v []float64) float64 {
	if len(v) == 0 {
		return 0
	}
	t := 0.0
	for _, x := range v {
		t += x
	}
	return t / float64(len(v))
}

// normal maçta kullanılacak watt: kalibrasyondaki yan programlardan biri açıksa yan watt'ı, değilse 0 (profilinki)
func akilliMacW(d *akilliDurum, acik map[string]bool) (int, []string) {
	if d.YanW <= 0 {
		return 0, nil
	}
	var bulunan []string
	for _, h := range d.YanHam {
		if acik[h] {
			ad := arkaGuzelAd[h]
			if ad == "" {
				ad = h
			}
			bulunan = append(bulunan, ad)
		}
	}
	if len(bulunan) == 0 {
		return 0, nil
	}
	return d.YanW, bulunan
}

func akilliTS(w int, kaldir bool) {
	if w > 0 {
		tsProfilUygula(w, kaldir)
	}
}

func akilliIzle() {
	var lobiAd, lobiHam []string // maç öncesi görev çubuğunda açık olan uygulamalar
	oyundaydi := false
	var disZ time.Time
	tik := 0
	for {
		time.Sleep(2 * time.Second)
		tik++
		oaMu.Lock()
		suren := akCanli.exe // kalibrasyon ya da yan watt'ı bu maçta uygulanmış: maç bitene kadar izle
		oaMu.Unlock()
		ayarMu.Lock()
		var p *OyunProfili
		if profAktif != nil {
			d := ayar.AkilliGuc[strings.ToLower(profAktif.Exe)]
			if profAktif.OtoAyar || (d != nil && (d.KalibTur != "" || d.Kalibre)) || suren == strings.ToLower(profAktif.Exe) {
				c := *profAktif
				p = &c
			}
		}
		ayarMu.Unlock()
		if p == nil {
			if oyundaydi || akCanli.exe != "" {
				akilliMacBitti(nil)
			}
			oyundaydi, lobiAd, lobiHam = false, nil, nil
			continue
		}
		exe := strings.ToLower(p.Exe)
		mac := otoMacAdi(exe)
		oyunda := surecAdlari()[mac]
		// açık uygulamalar (görev çubuğu): 10 sn'de bir; maç öncesi son görülen hali kalibrasyona yazılır
		if tik%5 == 0 || !oyunda && lobiHam == nil {
			ham, adlar := acikUygulamalar(mac)
			if !oyunda {
				lobiAd, lobiHam = adlar, append([]string{}, ham...)
			}
			ayarMu.Lock()
			akilliDurumu(exe).SonArka = adlar
			ayarMu.Unlock()
		}
		switch {
		case oyunda && !oyundaydi:
			oyundaydi, disZ = true, time.Time{}
			if lobiHam == nil { // profil oyunla birlikte açıldı (ayrı istemci/lobi yok): şimdi bak
				ham, adlar := acikUygulamalar(mac)
				lobiAd, lobiHam = adlar, append([]string{}, ham...)
			}
			simdi := time.Now().Format("15:04")
			ayarMu.Lock()
			d := akilliDurumu(exe)
			tur := d.KalibTur
			var sira []int
			switch {
			case tur == "yan" && d.TemizW <= 0:
				tur, d.KalibTur = "temiz", "temiz" // önce temiz watt lazım
				fallthrough
			case tur == "temiz" && len(lobiHam) > 0:
				tur = ""
				d.SonOlay = simdi + " temiz kalibrasyon için sadece oyun açık olmalı (açık: " + strings.Join(lobiAd, ", ") + "); sonraki oyuna kaldı"
			case tur == "temiz":
				sira = akilliSira
				d.SonOlay = simdi + " temiz kalibrasyon başladı (sadece oyun açık)"
			case tur == "yan" && len(lobiHam) == 0:
				tur = ""
				d.SonOlay = simdi + " oyundan başka açık uygulama yoktu; yan kalibrasyon sonraki oyuna kaldı"
			case tur == "yan":
				sira = yanSira(d.TemizW)
				d.SonOlay = simdi + " yan uygulamalı kalibrasyon başladı (" + strings.Join(lobiAd, ", ") + ")"
			}
			macW, bulunan := 0, []string(nil)
			if tur == "" && p.OtoAyar {
				acik := map[string]bool{}
				for _, h := range lobiHam {
					acik[h] = true
				}
				macW, bulunan = akilliMacW(d, acik)
				if macW > 0 {
					d.SonOlay = simdi + " oyun: " + itoa(macW) + " W (" + strings.Join(bulunan, ", ") + " açık)"
				} else if p.TsW > 0 {
					d.SonOlay = simdi + " oyun: " + itoa(p.TsW) + " W (sadece oyun)"
				}
			}
			ayarKaydet()
			ayarMu.Unlock()
			if tur != "" {
				oaMu.Lock()
				akCanli.exe, akCanli.kalibre, akCanli.tur, akCanli.sira, akCanli.adim = exe, true, tur, sira, 0
				akCanli.arka, akCanli.ham, akCanli.arkaMs = lobiAd, lobiHam, 0
				n := len(sira)
				akCanli.olcum, akCanli.dusuk, akCanli.guc, akCanli.isi = make([][]float64, n), make([][]float64, n), make([][]float64, n), make([][]float64, n)
				akCanli.ozet = nil
				otoFpsBiz = true
				oaMu.Unlock()
				if !fpsAcikMi() {
					fpsBaslat()
				}
				akilliTS(sira[0], p.TsSonra == "kaldir")
				oaMu.Lock()
				akCanli.adimBas = time.Now()
				oaMu.Unlock()
			} else if macW > 0 && macW != p.TsW { // tek sefer, maç başında; maç boyunca sabit
				oaMu.Lock()
				akCanli.exe, akCanli.kalibre = exe, false
				oaMu.Unlock()
				akilliTS(macW, p.TsSonra == "kaldir")
			}
		case !oyunda && oyundaydi:
			if disZ.IsZero() {
				disZ = time.Now()
			}
			if time.Since(disZ) >= 10*time.Second { // kısa kesinti değil: maç bitti
				oyundaydi = false
				akilliMacBitti(p)
			}
		case oyunda:
			disZ = time.Time{}
			akilliKalibAdim(p)
		}
	}
}

// kalibrasyon maçında 2 sn'de bir
func akilliKalibAdim(p *OyunProfili) {
	oaMu.Lock()
	if !akCanli.kalibre {
		oaMu.Unlock()
		return
	}
	if !fpsAcikMi() {
		oaMu.Unlock()
		fpsBaslat()
		oaMu.Lock()
	}
	i, sira := akCanli.adim, akCanli.sira
	gecen := time.Since(akCanli.adimBas)
	oaMu.Unlock()
	if gecen >= akilliYerles {
		if r, ok := fpsOlc(); ok && strings.ToLower(r.ad) == otoMacAdi(p.Exe) && r.fps > 20 {
			g := cpuGucW()
			c, cOk := sonDurumCPUIsi()
			oaMu.Lock()
			akCanli.olcum[i] = append(akCanli.olcum[i], r.fps)
			if r.dusuk > 0 {
				akCanli.dusuk[i] = append(akCanli.dusuk[i], r.dusuk)
			}
			if g > 0 {
				akCanli.guc[i] = append(akCanli.guc[i], g)
			}
			if cOk {
				akCanli.isi[i] = append(akCanli.isi[i], c)
			}
			oaMu.Unlock()
		}
	}
	if gecen < akilliAdimSure {
		return
	}
	oaMu.Lock()
	akCanli.adim++
	bitti := akCanli.adim >= len(sira)
	sonraki := 0
	if !bitti {
		sonraki = sira[akCanli.adim]
	}
	tur := akCanli.tur
	oaMu.Unlock()
	if bitti {
		if w := akilliKalibBitir(); w > 0 {
			akilliTS(w, p.TsSonra == "kaldir") // maçın kalanı bulunan watt'la
		}
		return
	}
	ayarMu.Lock()
	ad := "temiz"
	if tur == "yan" {
		ad = "yan uygulamalı"
	}
	akilliDurumu(strings.ToLower(p.Exe)).SonOlay = time.Now().Format("15:04") + " " + ad + " kalibrasyon: adım " + itoa(i+2) + "/" + itoa(len(sira)) + " (" + itoa(sonraki) + " W)"
	ayarMu.Unlock()
	akilliTS(sonraki, p.TsSonra == "kaldir")
	oaMu.Lock()
	akCanli.adimBas = time.Now()
	oaMu.Unlock()
}

// kalibrasyonu değerlendir ve kaydet (yeterli veri yoksa 0)
func akilliKalibBitir() int {
	oaMu.Lock()
	c := akCanli
	akCanli.kalibre, otoFpsBiz = false, false
	oaMu.Unlock()
	ayarMu.Lock()
	d := akilliDurumu(c.exe)
	ref := sonTemiz(d)
	var refK, refD, refKilit float64
	if c.tur == "yan" && ref != nil {
		refKilit = ref.Kilit
		for _, a := range ref.Adimlar {
			refK, refD = math.Max(refK, a.KilitYzd), math.Max(refD, a.Dusuk1)
		}
	}
	ayarMu.Unlock()

	var hepsi []float64
	for _, l := range c.olcum {
		hepsi = append(hepsi, l...)
	}
	enAz, enAzAdim := 90, 3
	if c.tur == "yan" {
		enAz, enAzAdim = 60, 2
	}
	if len(hepsi) < enAz {
		return 0
	}
	s := append([]float64(nil), hepsi...)
	sort.Float64s(s)
	kilit := s[len(s)*9/10]
	if refKilit > 0 { // yan: kilit temiz kalibrasyondaki FPS (kendi örnekleri hepsi düşükse yanıltmasın)
		kilit = refKilit
	}
	var adimlar []akilliAdimOzet
	for i, l := range c.olcum {
		if len(l)*2 < 60 { // en az 1 dk ölçüm
			continue
		}
		k := 0
		for _, f := range l {
			if f >= kilit*0.95 {
				k++
			}
		}
		adimlar = append(adimlar, akilliAdimOzet{W: c.sira[i], Sn: float64(len(l) * 2), KilitYzd: math.Round(1000*float64(k)/float64(len(l))) / 10,
			Dusuk1: math.Round(ortanca(c.dusuk[i])), OrtW: math.Round(ortalama(c.guc[i])*10) / 10, OrtC: math.Round(ortalama(c.isi[i])*10) / 10})
	}
	if len(adimlar) < enAzAdim {
		return 0
	}
	sort.Slice(adimlar, func(i, j int) bool { return adimlar[i].W < adimlar[j].W })
	k := akilliKalib{Tur: c.tur, Tarih: time.Now().Format("2006-01-02 15:04"), Arka: c.arka, Kilit: math.Round(kilit), Adimlar: adimlar}
	secilen := 0
	if c.tur == "yan" {
		for _, a := range adimlar { // temiz kalibrasyondaki FPS'i tutan en düşük watt (pay eklenmez: adımlar zaten 2 W aralıklı)
			if a.KilitYzd >= refK-3 && a.Dusuk1 >= refD*0.85 {
				secilen = a.W
				break
			}
		}
		yeter := secilen > 0
		if !yeter { // hiçbiri tutmadı: denenen en yükseğin 2 W üstü
			secilen = min(adimlar[len(adimlar)-1].W+2, 65)
		}
		k.Yeterli, k.Ham = &yeter, c.ham
	} else {
		enK, enD := 0.0, 0.0
		for _, a := range adimlar {
			enK, enD = math.Max(enK, a.KilitYzd), math.Max(enD, a.Dusuk1)
		}
		for _, a := range adimlar {
			if a.KilitYzd >= enK-3 && a.Dusuk1 >= enD*0.85 && (secilen == 0 || a.W < secilen) {
				secilen = a.W
			}
		}
		secilen += akilliPay
	}
	k.SecilenW = secilen
	ayarMu.Lock()
	d = akilliDurumu(c.exe)
	d.KalibTur = ""
	d.Kalibrasyonlar = append(d.Kalibrasyonlar, k)
	if len(d.Kalibrasyonlar) > 8 {
		d.Kalibrasyonlar = d.Kalibrasyonlar[len(d.Kalibrasyonlar)-8:]
	}
	simdi := time.Now().Format("15:04")
	if c.tur == "yan" {
		d.YanW, d.YanUyg, d.YanHam = max(secilen, d.TemizW), c.arka, c.ham
		d.SonOlay = simdi + " yan uygulamalı kalibrasyon bitti: " + itoa(d.YanW) + " W"
	} else {
		d.TemizW = secilen
		// sadece oyun watt'ı profile kaydedilir
		for i := range ayar.Profiller {
			if strings.EqualFold(ayar.Profiller[i].Exe, c.exe) {
				ayar.Profiller[i].TsW = secilen
			}
		}
		if profAktif != nil && strings.EqualFold(profAktif.Exe, c.exe) {
			profAktif.TsW = secilen
		}
		if d.YanW > 0 && d.YanW < secilen {
			d.YanW = secilen
		}
		d.SonOlay = simdi + " temiz kalibrasyon bitti: " + itoa(secilen) + " W (profile kaydedildi)"
	}
	d.SonW = secilen
	ayarKaydet()
	ayarMu.Unlock()
	return secilen
}

// maç bitti (p nil: profil kapandı)
func akilliMacBitti(p *OyunProfili) {
	oaMu.Lock()
	kal, exe, tur := akCanli.kalibre, akCanli.exe, akCanli.tur
	akCanli.exe = ""
	oaMu.Unlock()
	if kal {
		if akilliKalibBitir() == 0 {
			ayarMu.Lock()
			d := akilliDurumu(exe)
			d.KalibTur = tur // yarım kaldı: sonraki maçta yeniden
			d.SonOlay = time.Now().Format("15:04") + " kalibrasyon yarım kaldı (oyun kısa sürdü), sonraki oyunda tekrar"
			ayarKaydet()
			ayarMu.Unlock()
		}
	}
	oaMu.Lock()
	otoFpsBiz = false
	oaMu.Unlock()
	if p != nil && exe != "" {
		ayarMu.Lock()
		w := p.TsW
		if profAktif != nil && strings.EqualFold(profAktif.Exe, p.Exe) {
			w = profAktif.TsW // kalibrasyon profili güncellemiş olabilir
		}
		ayarMu.Unlock()
		if w > 0 { // lobide profilin kendi watt'ı
			tsProfilUygula(w, p.TsSonra == "kaldir")
		}
	}
}

func akilliIslem(exe, islem string) {
	exe = strings.ToLower(exe)
	ayarMu.Lock()
	d := akilliDurumu(exe)
	simdi := time.Now().Format("15:04")
	switch islem {
	case "kalibre", "temiz":
		d.KalibTur = "temiz"
		d.SonOlay = simdi + " sonraki oyunda temiz kalibrasyon (sadece oyun açık olsun)"
	case "yan":
		if d.TemizW > 0 {
			d.KalibTur = "yan"
			d.SonOlay = simdi + " sonraki oyunda yan uygulamalı kalibrasyon (yan uygulamaları açık tut)"
		}
	case "iptal":
		d.KalibTur = ""
		d.SonOlay = ""
	case "yanSil":
		d.YanW, d.YanUyg, d.YanHam = 0, nil, nil
	case "sifirla":
		delete(ayar.AkilliGuc, exe)
	}
	ayarKaydet()
	ayarMu.Unlock()
	if islem == "iptal" {
		oaMu.Lock()
		if akCanli.exe == exe {
			akCanli.kalibre, otoFpsBiz = false, false
		}
		oaMu.Unlock()
	}
}

func akilliOzet() map[string]any {
	oaMu.Lock()
	canli := map[string]any{"exe": akCanli.exe, "kalibre": akCanli.kalibre, "tur": akCanli.tur, "adim": akCanli.adim + 1, "adimSayisi": len(akCanli.sira)}
	if akCanli.kalibre && akCanli.adim < len(akCanli.sira) {
		canli["w"] = akCanli.sira[akCanli.adim]
	}
	oaMu.Unlock()
	ayarMu.Lock()
	defer ayarMu.Unlock()
	_, simdiAcik := acikUygulamalar("")
	m := map[string]any{"canli": canli, "acik": simdiAcik}
	for exe := range ayar.AkilliGuc {
		d := akilliDurumu(exe)
		var temiz, yan *akilliKalib
		for i := range d.Kalibrasyonlar {
			if k := &d.Kalibrasyonlar[i]; k.Tur == "yan" {
				yan = k
			} else {
				temiz = k
			}
		}
		m[exe] = map[string]any{"kalibTur": d.KalibTur, "temizW": d.TemizW, "yanW": d.YanW, "yanUyg": d.YanUyg,
			"temiz": temiz, "yan": yan, "arka": d.SonArka, "sonOlay": d.SonOlay}
	}
	return m
}

// özet ekranı/pencere açıkken alınan son durumdaki işlemci sıcaklığı (≤3 sn eski)
func sonDurumCPUIsi() (float64, bool) {
	olcumMu.Lock()
	d, z := sonDurum, sonDurumZ
	olcumMu.Unlock()
	if d == nil || time.Since(z) > 3*time.Second {
		return 0, false
	}
	ec, _ := d["ec"].(map[string]any)
	c := float64(ecSayi(ec, "cpuIsi"))
	return c, c > 0
}

// oyunun kendi istemcisi / hile koruması (arka plan yüküne sayılmaz)
var oyunYardimcisi = map[string]bool{
	"leagueclient": true, "leagueclientux": true, "leagueclientuxrender": true, "riotclientservices": true, "riotclientux": true,
	"riotclientuxrender": true, "riotclientcrashhandler": true, "vgc": true, "vgtray": true,
	"easyanticheat": true, "easyanticheat_eos": true, "beservice": true, "battleye": true, "faceitclient": true, "faceitservice": true,
	"steam": true, "steamwebhelper": true, "epicgameslauncher": true, "epicwebhelper": true, "eadesktop": true, "eabackgroundservice": true,
	"battle.net": true, "agent": true, "ubisoftconnect": true, "upc": true,
}
