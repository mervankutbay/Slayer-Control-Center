//go:build windows

package main

// Kendi kendine ayar bulan profil (otomatik ayar):
// Maç içinde FPS sınırda (G-Sync/FPS kilidi) kalıyorsa işlemcinin en yüksek hızını yavaşça indirir,
// FPS kilidi işlemci yüzünden bozulunca hemen geri çıkar. Sorun çıkan hızları öğrenir ve
// zamanla sorunsuz en düşük hıza oturur. Hız, Windows güç ayarıyla anında değişir (ThrottleStop yeniden
// başlatılmaz, takılma olmaz); profildeki ThrottleStop watt'ı üst sınır olarak kalır.

import (
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	otoBaslangic  = 4500             // ilk tavan (MHz)
	otoSorunAdim  = 300              // sorun görünce bu kadar çık
	otoInisAdim   = 100              // sakin geçince bu kadar in
	otoHizliAdim  = 200              // henüz hiç sorun yokken (öğrenme başı) iniş
	otoSakin      = 5 * time.Minute  // bu kadar sorunsuz geçince in
	otoHizliSakin = 2 * time.Minute  //
	otoOturma     = 30 * time.Minute // tabanın hemen üstünde bu kadar sorunsuz: buldu
	otoPencere    = 45               // son 90 sn (2 sn'lik ölçüm)
	otoFarkEsik   = 0.15             // FPS'in kilidin altında kaldığı süre oranı, yüksek hızdakinden bu kadar fazlaysa: sorun
	otoTemelSn    = 180              // yüksek hızda en az bu kadar ölçüm olmadan inmeye başlamaz
	otoGpuDolu    = 85.0             // ekran kartı bundan doluysa düşüş işlemciden değil
)

type otoKova struct {
	Dk     float64 `json:"dk"`     // maç içinde bu hızda geçen dakika
	Sorun  int     `json:"sorun"`  // bu hızda görülen sorun sayısı
	TopW   float64 `json:"topW"`   // işlemci gücü toplamı (ortalama için /n)
	TopC   float64 `json:"topC"`   // işlemci sıcaklığı toplamı
	N      int     `json:"n"`      //
	SonSor string  `json:"sonSor"` // son sorun zamanı
	Sn     float64 `json:"sn"`     // maç içi saniye (ölçülen)
	DipSn  float64 `json:"dipSn"`  // bunun FPS'in kilidin altında kaldığı (ekran kartı boşken) kısmı
}

type otoDurum struct {
	Mhz     int              `json:"mhz"`               // şu anki tavan
	Kovalar map[int]*otoKova `json:"kovalar"`           // hız → istatistik
	Kilit   float64          `json:"kilit"`             // öğrenilen FPS kilidi (ör. 172)
	Sakin   float64          `json:"sakinSn"`           // bu tavanda son sorundan beri maç içi süre (sn)
	Buldu   int              `json:"buldu,omitempty"`   // oturduğu hız (0 = öğreniyor)
	BulduW  float64          `json:"bulduW,omitempty"`  // o hızdaki ortalama işlemci gücü
	BulduC  float64          `json:"bulduC,omitempty"`  // o hızdaki ortalama sıcaklık
	MacDk   float64          `json:"macDk"`             // toplam öğrenme süresi (maç içi dk)
	SonOlay string           `json:"sonOlay,omitempty"` // arayüz için son olay
}

// Arka plan yükü sınıfı: oyun dışındaki tüm işlemlerin işlemci süresi (ms/sn; 1000 = bir çekirdek dolu).
// Her sınıf kendi hızını ayrı öğrenir: yalnız LoL ile Dudescord'da 5 kişiyle sesli LoL farklı hız isteyebilir.
// Eşikler ilk tahmin; gerçek oturumlarla ayarlanacak (durumda "arkaMs" gösterilir).
const (
	arkaOrtaMs  = 1500.0
	arkaYogunMs = 3000.0
	arkaGecis   = 60 * time.Second // sınıf bu kadar sürmeden değişmez (anlık sıçramalar saymaz)
)

var arkaAd = map[string]string{"sakin": "arka plan sakin", "orta": "arka plan orta", "yogun": "arka plan yoğun"}

func arkaSinif(ms float64) string {
	switch {
	case ms >= arkaYogunMs:
		return "yogun"
	case ms >= arkaOrtaMs:
		return "orta"
	}
	return "sakin"
}

var (
	oaArkaMs    float64 // son ölçülen arka plan yükü
	oaSinif     string  // şu an geçerli sınıf
	oaMu        sync.Mutex
	otoTavanMHz int // isiSinirlayici'nin uyguladığı (0 = yok)
	otoFpsBiz   bool
)

// Profil exe'si → maç exe'si (LoL'de profil istemciyle açılır, maç "League of Legends.exe")
func otoMacAdi(exe string) string {
	e := strings.TrimSuffix(strings.ToLower(exe), ".exe")
	if e == "leagueclient" {
		return "league of legends"
	}
	return e
}

func otoTavan() int {
	oaMu.Lock()
	defer oaMu.Unlock()
	return otoTavanMHz
}

// sorunlu sayılan en yüksek hız: 2+ sorun görülmüş kovalar (tek sorun tesadüf olabilir)
func (d *otoDurum) taban() int {
	t := 0
	for m, k := range d.Kovalar {
		if k.Sorun >= 2 && m > t {
			t = m
		}
	}
	return t
}

// LoL'de FPS hızdan bağımsız da ara ara düşer (motor, ölüm ekranı, yükleme). Bu yüzden düşüş tek başına
// sorun değil: o hızdaki düşüş oranı, daha yüksek hızlardaki "normal" düşüş oranından belirgin fazlaysa sorundur.
func (d *otoDurum) temelOran(mhz int) (float64, bool) {
	esik := min(mhz+otoSorunAdim, otoBaslangic)
	var sn, dip float64
	for m, k := range d.Kovalar {
		if m >= esik {
			sn += k.Sn
			dip += k.DipSn
		}
	}
	if sn < otoTemelSn {
		return 0, false
	}
	return dip / sn, true
}

func (d *otoDurum) kova(m int) *otoKova {
	if d.Kovalar == nil {
		d.Kovalar = map[int]*otoKova{}
	}
	k := d.Kovalar[m]
	if k == nil {
		k = &otoKova{}
		d.Kovalar[m] = k
	}
	return k
}

func otoAyarIzle() {
	var pencere []bool // son 60 sn: kilidin altında mı (işlemci kaynaklı)
	var fpsGecmis []float64
	var sonKayit time.Time
	aktifExe := ""
	var arkaOnce map[uint32]surecAnlik
	var arkaZ time.Time
	sinif, adaySinif := "sakin", ""
	var adayZ time.Time
	tik := 0
	// Maç başı (yükleme) ve sonu (Nexus patlaması, bitiş ekranı) FPS'i hızdan bağımsız düşürür:
	// maçın ilk 90 sn'si sayılmaz; sorun sonrası 60 sn içinde maç biterse o sorun geri alınır.
	var macBas, disZ time.Time // disZ: maç dışı görülmeye başladığı an (anlık kaçırmalar maçı bitirmesin)
	type bekleyenSorun struct {
		anahtar   string
		eski, yen int
		z         time.Time
	}
	var bekleyen *bekleyenSorun
	for {
		time.Sleep(2 * time.Second)
		ayarMu.Lock()
		var p *OyunProfili
		if profAktif != nil && profAktif.OtoAyar {
			c := *profAktif
			p = &c
		}
		ayarMu.Unlock()
		if p == nil {
			if aktifExe != "" { // oyun bitti / otomatik ayar kapatıldı
				otoBitir()
				aktifExe, pencere, fpsGecmis = "", nil, nil
				arkaOnce, sinif, adaySinif = nil, "sakin", ""
			}
			continue
		}
		exe := strings.ToLower(p.Exe)
		if aktifExe != exe {
			aktifExe, pencere, fpsGecmis = exe, nil, nil
		}
		// FPS ölçümü (ETW) bu süre boyunca açık kalsın; özet döngüsü otoFpsBiz'i görünce kapatmaz
		oaMu.Lock()
		otoFpsBiz = true
		oaMu.Unlock()
		if !fpsAcikMi() {
			fpsBaslat()
		}
		r, ok := fpsOlc()
		macta := ok && strings.ToLower(r.ad) == otoMacAdi(exe) && r.fps > 20
		// ölçümler kilitten önce (gpu()/durum başka kilitler alıyor: sıra karışmasın)
		var gpuKul, guc, isi float64
		isiVar := false
		if macta {
			if tik++; tik%5 == 0 || arkaOnce == nil { // 10 sn'de bir: oyun dışı işlemlerin işlemci süresi
				simdiS := surecCPUlari()
				if arkaOnce != nil {
					gecen := time.Since(arkaZ).Seconds()
					top := 0.0
					for pid, x := range simdiS {
						o, ok := arkaOnce[pid]
						a := strings.TrimSuffix(strings.ToLower(x.ad), ".exe")
						if !ok || o.ad != x.ad || x.cpu < o.cpu || a == otoMacAdi(exe) || oyunYardimcisi[a] { // oyunun kendisi ve istemcisi/hile koruması arka plan sayılmaz
							continue
						}
						top += float64(x.cpu-o.cpu) / 1e4 / gecen
					}
					yeni := arkaSinif(top)
					oaMu.Lock()
					oaArkaMs = top
					oaMu.Unlock()
					switch {
					case yeni == sinif:
						adaySinif = ""
					case yeni != adaySinif:
						adaySinif, adayZ = yeni, time.Now()
					case time.Since(adayZ) >= arkaGecis:
						sinif, adaySinif, pencere = yeni, "", nil
					}
				}
				arkaOnce, arkaZ = simdiS, time.Now()
			}
			gpuKul = sayiAl(gpu()["kullanim"])
			guc = cpuGucW()
			isi, isiVar = sonDurumCPUIsi()
		}
		ayarMu.Lock()
		if ayar.OtoAyar == nil {
			ayar.OtoAyar = map[string]*otoDurum{}
		}
		anahtar := exe + "|" + sinif
		d := ayar.OtoAyar[anahtar]
		if d == nil {
			bas := otoBaslangic
			// yeni sınıf: sakin sınıfın öğrendiği hızın biraz üstünden başla
			if sk := ayar.OtoAyar[exe+"|sakin"]; sk != nil && sinif != "sakin" {
				bas = min(enYuksekMHz, max(sk.Mhz, sk.Buldu)+otoSorunAdim)
			}
			d = &otoDurum{Mhz: bas}
			ayar.OtoAyar[anahtar] = d
		}
		oaMu.Lock()
		oaSinif = sinif
		oaMu.Unlock()
		if macta {
			disZ = time.Time{}
		} else if disZ.IsZero() {
			disZ = time.Now()
		}
		if !macta && time.Since(disZ) < 15*time.Second && !macBas.IsZero() { // kısa kesinti (alt-tab, ölçüm boşluğu): maç sürüyor say, bu ölçümü atla
			ayarMu.Unlock()
			continue
		}
		if !macta { // lobi/istemci/ölüm ekranı yükleme: tavan uygulanmaz, sayılmaz
			if bekleyen != nil && time.Since(bekleyen.z) < 60*time.Second { // maç bitişinin düşüşüydü: geri al
				if bd := ayar.OtoAyar[bekleyen.anahtar]; bd != nil && bd.Mhz == bekleyen.yen {
					if bk := bd.Kovalar[bekleyen.eski]; bk != nil && bk.Sorun > 0 {
						bk.Sorun--
					}
					bd.Mhz = bekleyen.eski
					bd.SonOlay = time.Now().Format("15:04") + " maç sonu düşüşü sayılmadı (" + itoa(bekleyen.eski) + " MHz'e döndü)"
					ayarKaydet()
				}
			}
			bekleyen, macBas, pencere = nil, time.Time{}, nil
			ayarMu.Unlock()
			oaMu.Lock()
			otoTavanMHz = 0
			oaMu.Unlock()
			continue
		}
		if macBas.IsZero() {
			macBas = time.Now()
		}
		if bekleyen != nil && time.Since(bekleyen.z) >= 60*time.Second {
			bekleyen = nil // maç sürdü: sorun gerçek
		}
		if time.Since(macBas) < 90*time.Second { // yükleme sonrası ilk dakika sayılmaz, tavan uygulanır
			tavan := d.Mhz
			ayarMu.Unlock()
			oaMu.Lock()
			otoTavanMHz = tavan
			oaMu.Unlock()
			continue
		}
		// FPS kilidi: maç içi FPS'lerin 90. yüzdeliği (G-Sync/FPS sınırında ~172)
		fpsGecmis = append(fpsGecmis, r.fps)
		if len(fpsGecmis) > 900 {
			fpsGecmis = fpsGecmis[len(fpsGecmis)-900:]
		}
		if len(fpsGecmis) >= 30 {
			s := append([]float64(nil), fpsGecmis...)
			sort.Float64s(s)
			d.Kilit = s[len(s)*9/10]
		}
		kotu := d.Kilit > 0 && r.fps < d.Kilit*0.95 && gpuKul < otoGpuDolu
		pencere = append(pencere, kotu)
		if len(pencere) > otoPencere {
			pencere = pencere[1:]
		}
		k := d.kova(d.Mhz)
		k.Sn += 2
		if kotu {
			k.DipSn += 2
		}
		k.Dk += 2.0 / 60
		d.MacDk += 2.0 / 60
		if guc > 0 && isiVar { // güç ve sıcaklık birlikte sayılır (biri yoksa ortalamayı bozmasın)
			k.TopW += guc
			k.TopC += isi
			k.N++
		}
		say := 0
		for _, x := range pencere {
			if x {
				say++
			}
		}
		simdi := time.Now()
		temel, hazir := d.temelOran(d.Mhz)
		oran := float64(say) / float64(max(len(pencere), 1))
		if hazir && len(pencere) >= otoPencere && oran >= temel+otoFarkEsik && oran >= 0.2 {
			// sorun: hemen çık, bu hızı not et
			k.Sorun++
			k.SonSor = simdi.Format("2006-01-02 15:04")
			eski := d.Mhz
			d.Mhz = min(enYuksekMHz, d.Mhz+otoSorunAdim)
			d.Sakin = 0
			if d.Buldu > 0 && eski <= d.Buldu && d.kova(d.Buldu).Sorun >= 2 { // oturduğu hızda sorun tekrarlıyor: yeniden öğren
				d.Buldu = 0
			}
			d.SonOlay = simdi.Format("15:04") + " FPS düştü: " + itoa(eski) + " → " + itoa(d.Mhz) + " MHz"
			pencere = nil
			bekleyen = &bekleyenSorun{anahtar, eski, d.Mhz, simdi}
		} else {
			d.Sakin += 2
			hicSorunYok := d.taban() == 0 && !herhangiSorun(d)
			bekle := otoSakin
			adim := otoInisAdim
			if hicSorunYok {
				bekle, adim = otoHizliSakin, otoHizliAdim
			}
			hedef := d.Mhz - adim
			yasak := d.taban()
			if hazir && (d.Buldu == 0 || hedef >= d.Buldu) && time.Duration(d.Sakin)*time.Second >= bekle && hedef > yasak && hedef >= enDusukMHz { // bulduysa bulduğu hızın altına inmez, sorundan sonra ona döner
				d.Mhz = hedef
				d.Sakin = 0
				pencere = nil // yeni hızın düşüş oranı kendi ölçümüyle değerlendirilsin
				d.SonOlay = simdi.Format("15:04") + " sorunsuz: " + itoa(d.Mhz+adim) + " → " + itoa(d.Mhz) + " MHz"
			}
			// oturma: bir altı yasak (2+ sorun) ve burada 30 dk sorunsuz
			if d.Buldu == 0 && yasak > 0 && d.Mhz-otoInisAdim <= yasak && time.Duration(d.Sakin)*time.Second >= otoOturma {
				d.Buldu = d.Mhz
				kb := d.kova(d.Mhz)
				if kb.N > 0 {
					d.BulduW = kb.TopW / float64(kb.N)
					d.BulduC = kb.TopC / float64(kb.N)
				}
				d.SonOlay = simdi.Format("15:04") + " buldu: " + itoa(d.Mhz) + " MHz"
			}
		}
		tavan := d.Mhz
		if time.Since(sonKayit) > time.Minute {
			ayarKaydet()
			sonKayit = simdi
		}
		ayarMu.Unlock()
		oaMu.Lock()
		otoTavanMHz = tavan
		oaMu.Unlock()
	}
}

func herhangiSorun(d *otoDurum) bool {
	for _, k := range d.Kovalar {
		if k.Sorun > 0 {
			return true
		}
	}
	return false
}

func otoBitir() {
	oaMu.Lock()
	otoTavanMHz = 0
	biz := otoFpsBiz
	otoFpsBiz = false
	oaMu.Unlock()
	ayarMu.Lock()
	ozetFps := ayar.OzetFPS
	ayarKaydet()
	ayarMu.Unlock()
	if biz && !ozetFps {
		fpsDurdur()
	}
}

// "Bu maç kötüydü": şu anki hızı sorunlu say, hemen çık
func otoKotu(exe string) {
	ayarMu.Lock()
	defer ayarMu.Unlock()
	oaMu.Lock()
	sn := oaSinif
	oaMu.Unlock()
	if sn == "" {
		sn = "sakin"
	}
	d := ayar.OtoAyar[strings.ToLower(exe)+"|"+sn]
	if d == nil {
		return
	}
	k := d.kova(d.Mhz)
	k.Sorun += 2 // elle bildirilen: kesin sorunlu
	k.SonSor = time.Now().Format("2006-01-02 15:04")
	eski := d.Mhz
	d.Mhz = min(enYuksekMHz, d.Mhz+otoSorunAdim)
	d.Sakin, d.Buldu = 0, 0
	d.SonOlay = time.Now().Format("15:04") + " sen bildirdin: " + itoa(eski) + " → " + itoa(d.Mhz) + " MHz"
	ayarKaydet()
	oaMu.Lock()
	if otoTavanMHz > 0 {
		otoTavanMHz = d.Mhz
	}
	oaMu.Unlock()
}

func otoSifirla(exe string) {
	ayarMu.Lock()
	for k := range ayar.OtoAyar {
		if k == strings.ToLower(exe) || strings.HasPrefix(k, strings.ToLower(exe)+"|") {
			delete(ayar.OtoAyar, k)
		}
	}
	ayarKaydet()
	ayarMu.Unlock()
}

// arayüz için özet: exe → {siniflar: {sakin: {...}, ...}, sinif, arkaMs}
func otoOzet() map[string]any {
	oaMu.Lock()
	sn, arka := oaSinif, oaArkaMs
	oaMu.Unlock()
	ayarMu.Lock()
	defer ayarMu.Unlock()
	m := map[string]any{}
	for anahtar, d := range ayar.OtoAyar {
		exe, sinif, ok := strings.Cut(anahtar, "|")
		if !ok {
			continue
		}
		sorunlu := 0
		for _, k := range d.Kovalar {
			sorunlu += k.Sorun
		}
		kb := d.Kovalar[d.Mhz]
		w := 0.0
		if kb != nil && kb.N > 0 {
			w = kb.TopW / float64(kb.N)
		}
		e, _ := m[exe].(map[string]any)
		if e == nil {
			e = map[string]any{"siniflar": map[string]any{}, "sinif": sn, "arkaMs": arka}
			m[exe] = e
		}
		e["siniflar"].(map[string]any)[sinif] = map[string]any{"ad": arkaAd[sinif], "mhz": d.Mhz, "buldu": d.Buldu, "bulduW": d.BulduW, "bulduC": d.BulduC, "w": w,
			"macDk": d.MacDk, "sorun": sorunlu, "taban": d.taban(), "kilit": d.Kilit, "sonOlay": d.SonOlay}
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
