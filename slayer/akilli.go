//go:build windows

package main

// Akıllı güç (oyun profilinde "Akıllı güç" açıkken):
//  1. Kalibrasyon maçı: istenince bir sonraki maç boyunca ThrottleStop watt'ı adım adım değiştirilir
//     (her adım 2,5 dk; ilk 20 sn sayılmaz). Her adımda FPS kilidinde kalma oranı, %1 düşük FPS, gerçek güç
//     ve sıcaklık ölçülür; FPS'i en iyi adımla aynı tutan en düşük watt (+2 W pay) seçilir. O anki arka plan
//     yükü (oyun dışı programların işlemci süresi, hangi programlar açık) kalibrasyonla birlikte saklanır.
//  2. Normal maçlar: maç yüklenirken (lobide son 1 dk) arka plan ölçülür; en yakın kalibrasyonun watt'ına,
//     arka plan kalibrasyondakinden ne kadar ağırsa o kadar (her ek çekirdek ≈ 4 W, tahmin) eklenir ve yükleme
//     ekranında uygulanır (ThrottleStop yeniden başlarken maç henüz başlamamış olur). Maç bitince profilin watt'ına döner.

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
	Tarih    string           `json:"tarih"`
	ArkaMs   float64          `json:"arkaMs"`
	Arka     []string         `json:"arka"`
	Kilit    float64          `json:"kilit"`
	Adimlar  []akilliAdimOzet `json:"adimlar"`
	SecilenW int              `json:"secilenW"`
}

type akilliDurum struct {
	Kalibre        bool          `json:"kalibre,omitempty"` // sonraki maç kalibrasyon maçı
	Kalibrasyonlar []akilliKalib `json:"kalibrasyonlar,omitempty"`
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
	return d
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
func arkaOlc(once map[uint32]surecAnlik, gecen float64, macAdi string) (float64, []string, map[uint32]surecAnlik) {
	simdi := surecCPUlari()
	if once == nil || gecen <= 0 {
		return 0, nil, simdi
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
	var l []string
	for a, ms := range adlar {
		if ms >= 40 {
			ad := arkaGuzelAd[a]
			if ad == "" {
				ad = a
			}
			l = append(l, ad)
		}
	}
	sort.Strings(l)
	return top, l, simdi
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

// arka plan yüküne göre maç watt'ı
func akilliHedefW(d *akilliDurum, arkaMs float64) (int, *akilliKalib) {
	if len(d.Kalibrasyonlar) == 0 {
		return 0, nil
	}
	var en *akilliKalib
	for i := range d.Kalibrasyonlar {
		k := &d.Kalibrasyonlar[i]
		if en == nil || math.Abs(k.ArkaMs-arkaMs) < math.Abs(en.ArkaMs-arkaMs) {
			en = k
		}
	}
	w := en.SecilenW + int(math.Round((arkaMs-en.ArkaMs)/1000*akilliCekirdekW))
	return max(en.SecilenW-3, min(w, 65)), en
}

func akilliSinif(d *akilliDurum, arkaMs float64) string {
	if len(d.Kalibrasyonlar) == 0 {
		return ""
	}
	_, k := akilliHedefW(d, arkaMs)
	switch f := arkaMs - k.ArkaMs; {
	case f >= 1500:
		return "ağır"
	case f >= 500:
		return "orta"
	}
	return "hafif"
}

func akilliTS(w int, kaldir bool) {
	if w > 0 {
		tsProfilUygula(w, kaldir)
	}
}

func akilliIzle() {
	var arkaOnce map[uint32]surecAnlik
	var arkaZ time.Time
	var lobi []float64 // son 1 dk arka plan (maç öncesi)
	var lobiAd []string
	oyundaydi := false
	var disZ time.Time
	tik := 0
	for {
		time.Sleep(2 * time.Second)
		tik++
		ayarMu.Lock()
		var p *OyunProfili
		if profAktif != nil && profAktif.OtoAyar {
			c := *profAktif
			p = &c
		}
		ayarMu.Unlock()
		if p == nil {
			if oyundaydi || akCanli.exe != "" {
				akilliMacBitti(nil)
			}
			oyundaydi, lobi, arkaOnce = false, nil, nil
			continue
		}
		exe := strings.ToLower(p.Exe)
		mac := otoMacAdi(exe)
		oyunda := surecAdlari()[mac]
		// arka plan ölçümü: 10 sn'de bir
		if tik%5 == 0 || arkaOnce == nil {
			ms, adlar, yeni := arkaOlc(arkaOnce, time.Since(arkaZ).Seconds(), mac)
			if arkaOnce != nil {
				if !oyunda {
					lobi = append(lobi, ms)
					if len(lobi) > 6 {
						lobi = lobi[1:]
					}
					lobiAd = adlar
				}
				ayarMu.Lock()
				d := akilliDurumu(exe)
				d.SonArkaMs, d.SonArka = ms, adlar
				ayarMu.Unlock()
			}
			arkaOnce, arkaZ = yeni, time.Now()
		}
		switch {
		case oyunda && !oyundaydi:
			oyundaydi, disZ = true, time.Time{}
			arkaMs := ortalama(lobi)
			ayarMu.Lock()
			d := akilliDurumu(exe)
			kal := d.Kalibre
			hedef, _ := akilliHedefW(d, arkaMs)
			sinif := akilliSinif(d, arkaMs)
			if kal {
				d.SonOlay = time.Now().Format("15:04") + " kalibrasyon maçı başladı"
			} else if hedef > 0 {
				d.SonW = hedef
				d.SonOlay = time.Now().Format("15:04") + " maç: " + itoa(hedef) + " W (" + sinif + ", arka plan " + itoa(int(arkaMs)) + " ms/sn)"
			}
			ayarKaydet()
			ayarMu.Unlock()
			if kal {
				oaMu.Lock()
				akCanli.exe, akCanli.kalibre, akCanli.adim, akCanli.arkaMs, akCanli.arka = exe, true, 0, arkaMs, lobiAd
				n := len(akilliSira)
				akCanli.olcum, akCanli.dusuk, akCanli.guc, akCanli.isi = make([][]float64, n), make([][]float64, n), make([][]float64, n), make([][]float64, n)
				akCanli.ozet = nil
				otoFpsBiz = true
				oaMu.Unlock()
				if !fpsAcikMi() {
					fpsBaslat()
				}
				akilliTS(akilliSira[0], p.TsSonra == "kaldir")
				oaMu.Lock()
				akCanli.adimBas = time.Now()
				oaMu.Unlock()
			} else if hedef > 0 {
				oaMu.Lock()
				akCanli.exe, akCanli.kalibre = exe, false
				oaMu.Unlock()
				akilliTS(hedef, p.TsSonra == "kaldir")
			}
		case !oyunda && oyundaydi:
			if disZ.IsZero() {
				disZ = time.Now()
			}
			if time.Since(disZ) >= 10*time.Second { // kısa kesinti değil: maç bitti
				oyundaydi = false
				akilliMacBitti(p)
				lobi = nil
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
	i := akCanli.adim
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
	// sonraki adım
	oaMu.Lock()
	akCanli.adim++
	bitti := akCanli.adim >= len(akilliSira)
	sonraki := 0
	if !bitti {
		sonraki = akilliSira[akCanli.adim]
	}
	oaMu.Unlock()
	if bitti {
		w := akilliKalibBitir()
		akilliTS(w, p.TsSonra == "kaldir") // maçın kalanı seçilen watt'la
		return
	}
	ayarMu.Lock()
	akilliDurumu(strings.ToLower(p.Exe)).SonOlay = time.Now().Format("15:04") + " kalibrasyon: adım " + itoa(akCanli.adim+1) + "/" + itoa(len(akilliSira)) + " (" + itoa(sonraki) + " W)"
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
	var hepsi []float64
	for _, l := range c.olcum {
		hepsi = append(hepsi, l...)
	}
	if len(hepsi) < 90 {
		return 0
	}
	s := append([]float64(nil), hepsi...)
	sort.Float64s(s)
	kilit := s[len(s)*9/10]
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
		adimlar = append(adimlar, akilliAdimOzet{W: akilliSira[i], Sn: float64(len(l) * 2), KilitYzd: math.Round(1000*float64(k)/float64(len(l))) / 10,
			Dusuk1: math.Round(ortanca(c.dusuk[i])), OrtW: math.Round(ortalama(c.guc[i])*10) / 10, OrtC: math.Round(ortalama(c.isi[i])*10) / 10})
	}
	if len(adimlar) < 3 {
		return 0
	}
	enK, enD := 0.0, 0.0
	for _, a := range adimlar {
		enK, enD = math.Max(enK, a.KilitYzd), math.Max(enD, a.Dusuk1)
	}
	secilen := 0
	for _, a := range adimlar {
		if a.KilitYzd >= enK-3 && a.Dusuk1 >= enD*0.85 && (secilen == 0 || a.W < secilen) {
			secilen = a.W
		}
	}
	secilen += akilliPay
	sort.Slice(adimlar, func(i, j int) bool { return adimlar[i].W < adimlar[j].W })
	ayarMu.Lock()
	d := akilliDurumu(c.exe)
	d.Kalibre = false
	d.Kalibrasyonlar = append(d.Kalibrasyonlar, akilliKalib{Tarih: time.Now().Format("2006-01-02 15:04"), ArkaMs: math.Round(c.arkaMs), Arka: c.arka, Kilit: math.Round(kilit), Adimlar: adimlar, SecilenW: secilen})
	if len(d.Kalibrasyonlar) > 6 {
		d.Kalibrasyonlar = d.Kalibrasyonlar[len(d.Kalibrasyonlar)-6:]
	}
	d.SonW = secilen
	d.SonOlay = time.Now().Format("15:04") + " kalibrasyon bitti: " + itoa(secilen) + " W"
	ayarKaydet()
	ayarMu.Unlock()
	return secilen
}

// maç bitti (p nil: profil kapandı)
func akilliMacBitti(p *OyunProfili) {
	oaMu.Lock()
	kal, exe := akCanli.kalibre, akCanli.exe
	akCanli.exe = ""
	oaMu.Unlock()
	if kal {
		if akilliKalibBitir() == 0 {
			ayarMu.Lock()
			akilliDurumu(exe).SonOlay = time.Now().Format("15:04") + " kalibrasyon yarım kaldı (en az 3 adım lazım), sonraki maçta tekrar"
			ayarKaydet()
			ayarMu.Unlock()
		}
	}
	oaMu.Lock()
	otoFpsBiz = false
	oaMu.Unlock()
	if p != nil && exe != "" && p.TsW > 0 { // lobide profilin kendi watt'ı
		tsProfilUygula(p.TsW, p.TsSonra == "kaldir")
	}
}

func akilliIslem(exe, islem string) {
	exe = strings.ToLower(exe)
	ayarMu.Lock()
	d := akilliDurumu(exe)
	switch islem {
	case "kalibre":
		d.Kalibre = true
		d.SonOlay = time.Now().Format("15:04") + " sonraki maç kalibrasyon maçı"
	case "iptal":
		d.Kalibre = false
		d.SonOlay = ""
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
	canli := map[string]any{"exe": akCanli.exe, "kalibre": akCanli.kalibre, "adim": akCanli.adim + 1, "adimSayisi": len(akilliSira)}
	if akCanli.kalibre && akCanli.adim < len(akilliSira) {
		canli["w"] = akilliSira[akCanli.adim]
	}
	oaMu.Unlock()
	ayarMu.Lock()
	defer ayarMu.Unlock()
	m := map[string]any{"canli": canli}
	for exe, d := range ayar.AkilliGuc {
		hedef, _ := akilliHedefW(d, d.SonArkaMs)
		m[exe] = map[string]any{"kalibre": d.Kalibre, "kalibrasyonlar": d.Kalibrasyonlar, "sonW": d.SonW, "arkaMs": d.SonArkaMs,
			"arka": d.SonArka, "sonOlay": d.SonOlay, "simdiW": hedef, "sinif": akilliSinif(d, d.SonArkaMs)}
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
