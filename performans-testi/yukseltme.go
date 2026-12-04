//go:build windows

// 🛠️ Sistem puanı ve yükseltme önerileri: parçaların (işlemci, ekran kartı, RAM, depolama, çözünürlük uyumu)
// ayrı puanları, en zayıf parça, işlemci/ekran kartı dengesi ve fiyat/performansa göre sıralı yükseltmeler.
// Kazançlar bu oyunun karşılaştırma tablosundan kaba tahmindir; fiyat verilmez.
package main

import (
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
)

type bilesen struct {
	Ad       string `json:"ad"`
	Parca    string `json:"parca"`
	Puan     int    `json:"puan"`
	Aciklama string `json:"aciklama"`
	Zayif    bool   `json:"zayif"`
}

type yukseltme struct {
	Baslik  string  `json:"baslik"`
	Neden   string  `json:"neden"`
	Kazanc  string  `json:"kazanc"`
	Etki    int     `json:"etki"`   // 0-100
	EtkiAd  string  `json:"etkiAd"` // Çok büyük, Büyük, Orta, Küçük
	Maliyet string  `json:"maliyet"`
	fp      float64 // fiyat/performans: sıralama için
}

type sistemPuani struct {
	Puan         int         `json:"puan"`
	Ozet         string      `json:"ozet"`
	Platform     string      `json:"platform"`
	Bilesenler   []bilesen   `json:"bilesenler"`
	Yukseltmeler []yukseltme `json:"yukseltmeler"`
}

// Sınıfa göre parça puanları
var (
	cpuSinifPuani = map[int]int{1: 25, 2: 45, 3: 65, 4: 82, 5: 97}
	gpuSinifPuani = map[int]int{1: 25, 2: 45, 3: 62, 4: 78, 5: 90, 6: 100}
)

// İşlemcinin platformu, aynı anakarta takılabilecek en iyi oyun işlemcisi ("" = yok) ve onun sınıfı; dizüstü mü
func platformBul(cpu string) (string, string, int, bool) {
	a := strings.ToUpper(cpu)
	m := func(d string) bool { return regexp.MustCompile(d).MatchString(a) }
	switch {
	case m(`\d{4,5}(HX|HS|H|U|P)\b`) || m(`RYZEN.*\d{4}(HX|HS|H|U)\b`) || m(`ULTRA [579] \d{3}(HX|H|U|V)\b`) || m(`RYZEN (AI|Z[12])`):
		return "Dizüstü", "", 0, true
	case m(`RYZEN.*\b[789]\d{3}`):
		return "AMD AM5", "Ryzen 7 9800X3D (oyunlarda en hızlısı) ya da daha uygun Ryzen 7 7800X3D", 5, false
	case m(`RYZEN.*\b[1-5]\d{3}`):
		return "AMD AM4", "Ryzen 7 5700X3D / 5800X3D (BIOS güncellemesiyle aynı anakarta takılır)", 4, false
	case m(`I[3579]-1[234]\d{3}`):
		return "Intel LGA1700", "Core i5-14600K / i7-14700K (önce 0x12B mikrokodlu BIOS şart)", 4, false
	case m(`ULTRA [579] 2\d{2}`):
		return "Intel LGA1851", "Core Ultra 7 265K", 4, false
	case m(`I[3579]-1[01]\d{3}`) || m(`I[3579]-[89]\d{3}`):
		return "Intel LGA1200/1151 (eski)", "", 0, false
	}
	return "Eski platform", "", 0, false
}

func etkiAdi(e int) string {
	switch {
	case e >= 75:
		return "Çok büyük"
	case e >= 50:
		return "Büyük"
	case e >= 25:
		return "Orta"
	}
	return "Küçük"
}

// darbogaz: bu oyunda ölçülen darboğaz ("işlemci", "ekran kartı" ya da ""); tekKanal: RAM tek kanalda
func sistemPuanla(r *rapor, s map[string]any, darbogaz string, tekKanal bool) {
	sp := &sistemPuani{}
	r.Sistem2 = sp
	gpuAd, _ := s["gpu"].(string)
	cpuAd := ""
	if c, ok := s["cpu"].(map[string]any); ok {
		cpuAd, _ = c["ad"].(string)
	}
	if gpuAd == "" {
		if l, ok := s["ekranKartlari"].([]any); ok {
			for _, x := range l {
				g := x.(map[string]any)
				ad, _ := g["ad"].(string)
				if strings.Contains(strings.ToUpper(ad), "UHD") || strings.Contains(strings.ToUpper(ad), "IRIS") ||
					strings.Contains(strings.ToUpper(ad), "RADEON(TM) GRAPHICS") || strings.Contains(ad, "Microsoft") {
					continue // tümleşik grafik
				}
				gpuAd = ad
			}
		}
	}
	if cpuAd == "" || gpuAd == "" {
		sp.Ozet = "Parçalar okunamadığı için sistem puanı çıkarılamadı."
		return
	}
	cs, gs := cpuSinifi(cpuAd), gpuSinifi(gpuAd)
	anakart, _ := s["anakart"].(string)
	_ = anakart
	platform, enIyi, enIyiSinif, dizustu := platformBul(cpuAd)
	sp.Platform = platform
	laptopGPU := strings.Contains(strings.ToUpper(gpuAd), "LAPTOP")

	// RAM
	gb, hiz, ramAd := 0.0, 0.0, ""
	modul := 0
	if l, ok := s["ram"].([]any); ok {
		modul = len(l)
		for _, x := range l {
			m, _ := x.(map[string]any)
			gb += sayi(m["gb"])
			hiz = sayi(m["ayarli"])
			u, _ := m["uretici"].(string)
			md, _ := m["model"].(string)
			ramAd = strings.TrimSpace(u + " " + md)
		}
	}
	ramPuan := 35
	switch {
	case gb >= 60:
		ramPuan = 100
	case gb >= 30:
		ramPuan = 92
	case gb >= 15:
		ramPuan = 75
	}
	ramAciklama := fmt.Sprintf("%.0f GB, %d modül, %.0f MT/s", gb, modul, hiz)
	if tekKanal {
		ramAciklama += ", tek kanal"
		ramPuan -= 30
	}
	if hiz > 0 && (hiz < 3000 || (hiz >= 4000 && hiz < 5200)) {
		ramAciklama += ", yavaş"
		ramPuan -= 10
	}

	// Depolama (oyunun diski)
	diskAd, diskPuan := "oyunun diski belirlenemedi (oyun açıkken kayıt al)", 80
	d, ok := s["oyunDiski"].(map[string]any)
	if l, var_ := s["diskler"].([]any); !ok && var_ && len(l) == 1 {
		// tek disk varsa oyun da onun üzerinde
		d, ok = l[0].(map[string]any)
	}
	if ok {
		t, _ := d["tur"].(string)
		bg, _ := d["baglanti"].(string)
		tur, bag := strings.ToUpper(t), strings.ToUpper(bg)
		ad, _ := d["ad"].(string)
		diskAd = ad + " · " + t + " · " + bg
		switch {
		case tur == "HDD":
			diskPuan = 20
		case bag == "NVME":
			diskPuan = 95
		case bag == "USB":
			diskPuan = 45
		default:
			diskPuan = 75
		}
	}

	// Çözünürlük uyumu: çözünürlüğün istediği ekran kartı sınıfı
	gen, yuk := sayi(s["ekranGen"]), sayi(s["ekranYuk"])
	if a, ok := s["oyunAyar"].(map[string]any); ok && sayi(a["gen"]) > 0 {
		gen, yuk = sayi(a["gen"]), sayi(a["yuk"])
	}
	if gen <= 0 {
		gen, yuk = 1920, 1080
	}
	pikselOran := gen * yuk / 2073600
	taban := 1
	switch {
	case pikselOran > 3: // 4K: 5080 rahat, 5070 Ti/4080 sınırda, 5070 DLSS ile
		taban = 4
	case pikselOran > 1.5: // 1440p: 5070/4070 rahat
		taban = 2
	}
	istenen := taban + 1
	cozPuan := map[bool]int{true: 100, false: 0}[gs >= istenen]
	if gs < istenen {
		switch gs {
		case taban:
			cozPuan = 75
		case taban - 1:
			cozPuan = 45
		default:
			cozPuan = 25
		}
	}
	monHz := sayi(s["monitorHz"])
	cozAd := fmt.Sprintf("%.0f×%.0f", gen, yuk)
	if monHz > 0 {
		cozAd += fmt.Sprintf(" · %.0f Hz", monHz)
	}

	// İşlemci ve ekran kartı: oyun ölçüldüyse bu oyundaki gerçek duruma göre (yetti mi, sınırladı mı),
	// ölçülmediyse genel donanım sıralamasına göre (masaüstü ölçeği)
	cpuPuan, gpuPuan := cpuSinifPuani[cs], gpuSinifPuani[gs]
	cpuAciklama, gpuAciklama := platform+" · genel sıralama (oyun ölçülmedi)", "genel sıralama (oyun ölçülmedi)"
	if laptopGPU || strings.Contains(strings.ToUpper(gpuAd), "MOBILE") {
		gpuAciklama = "dizüstü sürüm · " + gpuAciklama
	}
	oyunAdi := r.Oyun // exe adı yerine bilinen oyun adı (TslGame → PUBG)
	if v, ok := oyunlar[strings.ToLower(r.Oyun)]; ok {
		oyunAdi = v.ad
	}
	oyunOlculdu := r.FPSOrt > 0 && r.Oyun != ""
	hedef := 60.0 // akıcı sayılan FPS: monitörün Hz'i (en fazla 240)
	if monHz := sayi(s["monitorHz"]); monHz > 0 {
		hedef = min(monHz, 240)
	}
	sinirda := darbogaz == "sınır"
	// sinifP: parçanın genel sınıf puanı. Sınırlayan güçlü bir parçaysa (ör. 4080 4K'da 70 FPS) düşük FPS
	// parçanın zayıflığından değil oyunun/ayarın ağırlığından: puan sınıfının %70'inin altına inmez.
	oyunPuani := func(sinirlayan bool, sinifP int) int {
		switch {
		case sinirlayan:
			return int(math.Round(max(0.25*100, min(1, r.FPSOrt/hedef)*100, 0.7*float64(sinifP))))
		case sinirda || r.FPSOrt >= hedef*0.9:
			return 100
		}
		return 90 // sınırlayan o değil ama FPS hedefin altında (başka bir şey tutuyor)
	}
	genelNot := func(p int) string { return fmt.Sprintf(" · genel sıralamada %d/100 (masaüstü ölçeği)", p) }
	if oyunOlculdu {
		cpuPuan = oyunPuani(darbogaz == "işlemci", cpuSinifPuani[cs])
		cpuAciklama = fmt.Sprintf("%s: oyunun ana iş parçacığı ort. %%%.0f", oyunAdi, r.ThreadOrt)
		switch {
		case darbogaz == "işlemci":
			cpuAciklama += ", bu oyunda FPS'i işlemci sınırlıyor"
		case cpuPuan == 100:
			cpuAciklama += ", bu oyun için yeterli"
		}
		cpuAciklama += genelNot(cpuSinifPuani[cs])
	}
	if oyunOlculdu && r.GPUOrt > 0 {
		gpuPuan = oyunPuani(darbogaz == "ekran kartı", gpuSinifPuani[gs])
		gpuAciklama = fmt.Sprintf("%s: ort. %%%.0f yükte", oyunAdi, r.GPUOrt)
		switch {
		case darbogaz == "ekran kartı":
			gpuAciklama += ", bu oyunda FPS'i ekran kartı sınırlıyor"
		case gpuPuan == 100:
			gpuAciklama += ", bu oyun için fazlasıyla yeterli"
		}
		gpuAciklama += genelNot(gpuSinifPuani[gs])
	}
	b := []bilesen{
		{Ad: "İşlemci", Parca: kisalt(cpuAd), Puan: cpuPuan, Aciklama: cpuAciklama},
		{Ad: "Ekran kartı", Parca: kisalt(gpuAd), Puan: gpuPuan, Aciklama: gpuAciklama},
		{Ad: "RAM", Parca: ramAd, Puan: max(ramPuan, 10), Aciklama: ramAciklama},
		{Ad: "Depolama", Puan: diskPuan, Aciklama: diskAd},
		{Ad: "Çözünürlük uyumu", Parca: cozAd, Puan: cozPuan},
	}
	sp.Bilesenler = b
	switch cozPuan {
	case 25:
		b[4].Aciklama = "bu çözünürlük bu ekran kartına çok ağır"
	case 45:
		b[4].Aciklama = "bu çözünürlük bu ekran kartına ağır"
	case 75:
		b[4].Aciklama = "sınırda, ağır oyunlarda DLSS/FSR gerekir"
	default:
		b[4].Aciklama = "ekran kartı bu çözünürlüğü rahat taşır"
	}
	zayif := 0
	for i, x := range b {
		if b[zayif].Puan > x.Puan {
			zayif = i
		}
	}
	b[zayif].Zayif = true
	agirlik := [5]float64{0.3, 0.3, 0.2, 0.1, 0.1}
	top := 0.0
	for i, x := range b {
		top += float64(x.Puan) * agirlik[i]
	}
	sp.Puan = int(math.Round(top))

	fark := gs - cs
	denge := "İşlemci ve ekran kartı birbirine uygun."
	switch {
	case fark >= 2:
		denge = "Ekran kartı işlemciden belirgin güçlü: işlemci ekran kartını tam besleyemez, özellikle yüksek FPS'li oyunlarda."
	case fark <= -2 && dizustu:
		denge = "Ekran kartı işlemcinin gerisinde kalıyor; dizüstülerde bu yaygındır (dizüstü kartlar masaüstü sürümlerinden daha düşük güçte çalışır)."
	case fark <= -2:
		denge = "İşlemci ekran kartından belirgin güçlü: ekran kartı zayıf kalmış."
	}
	sp.Ozet = fmt.Sprintf("Donanım sıralamasında en düşük puanlı parça: %s (%d/100). %s", b[zayif].Ad, b[zayif].Puan, denge)
	if oyunOlculdu {
		zayifNot := ""
		if b[zayif].Puan < 100 {
			zayifNot = fmt.Sprintf(" En düşük puanlı parça: %s (%d/100).", b[zayif].Ad, b[zayif].Puan)
		}
		switch {
		case darbogaz == "ekran kartı":
			sp.Ozet = fmt.Sprintf("%s ortalama %.0f FPS (monitör %.0f Hz): bu oyunda FPS'i ekran kartı sınırlıyor (%%92+ yükte).%s", oyunAdi, r.FPSOrt, hedef, zayifNot)
		case darbogaz == "işlemci":
			sp.Ozet = fmt.Sprintf("%s ortalama %.0f FPS (monitör %.0f Hz): bu oyunda FPS'i işlemci sınırlıyor; ekran kartı ortalama %%%.0f yükte bekliyor.%s", oyunAdi, r.FPSOrt, hedef, r.GPUOrt, zayifNot)
		case sinirda:
			sp.Ozet = fmt.Sprintf("%s FPS sınırına takılı (%.0f): işlemci de ekran kartı da bu oyun için yetiyor.%s", oyunAdi, r.FPSOrt, zayifNot)
		case darbogaz == "" && r.FPSOrt >= hedef*0.9:
			sp.Ozet = fmt.Sprintf("%s ortalama %.0f FPS: donanım bu oyunda monitörün %.0f Hz'ini karşılıyor.%s", oyunAdi, r.FPSOrt, hedef, zayifNot)
		case darbogaz == "":
			sp.Ozet = fmt.Sprintf("%s ortalama %.0f FPS (monitör %.0f Hz): belirgin tek bir darboğaz yok.%s", oyunAdi, r.FPSOrt, hedef, zayifNot)
		}
	}
	if oyunOlculdu {
		// yukarıda ölçüme göre yazıldı
	} else if darbogaz == "işlemci" && fark <= 1 {
		sp.Ozet = fmt.Sprintf("Bu oyunda sınırlayan işlemci: ekran kartı ortalama %%%.0f yükte bekliyor. (Donanım sıralamasında en düşük puanlı parça: %s, %d/100.)", r.GPUOrt, b[zayif].Ad, b[zayif].Puan)
	} else if darbogaz == "ekran kartı" && fark >= -1 {
		sp.Ozet = fmt.Sprintf("Bu oyunda sınırlayan ekran kartı (%%92+ yükte). (Donanım sıralamasında en düşük puanlı parça: %s, %d/100.)", b[zayif].Ad, b[zayif].Puan)
	}

	// Yükseltmeler: bu oyunun tablosundan kaba FPS kazancı
	v, ok := oyunlar[strings.ToLower(r.Oyun)]
	pk := 1 / math.Pow(pikselOran, 0.8)
	ramCarpan := 1.0
	if tekKanal {
		ramCarpan = 0.85
	}
	fps := func(c, g int, ram float64) float64 {
		if !ok {
			return 0
		}
		return min(v.cpu[c-1]*ram, v.gpu[g-1]*pk)
	}
	mevcut := fps(cs, gs, ramCarpan)
	cpuSinirli := darbogaz == "işlemci" || (darbogaz == "" && ok && v.cpu[cs-1]*ramCarpan < v.gpu[gs-1]*pk)
	gpuSinirli := darbogaz == "ekran kartı" || (darbogaz == "" && ok && v.cpu[cs-1]*ramCarpan > v.gpu[gs-1]*pk)
	kazanc := func(yeni float64, yedek string) (int, string) {
		if !ok || mevcut <= 0 {
			return -1, yedek
		}
		o := yeni/mevcut - 1
		return int(math.Round(o * 100)), fmt.Sprintf("%s'de tahmini ortalama FPS ~%.0f → ~%.0f (+%%%.0f)", v.ad, mevcut, yeni, o*100)
	}
	maliyetKatsayi := map[string]float64{"Ücretsiz": 0.5, "Düşük": 1, "Orta": 2, "Yüksek": 3.2}
	ekle := func(baslik, neden, kaz string, etki int, maliyet string) {
		etki = max(0, min(100, etki))
		sp.Yukseltmeler = append(sp.Yukseltmeler, yukseltme{baslik, neden, kaz, etki, etkiAdi(etki), maliyet, float64(etki) / maliyetKatsayi[maliyet]})
	}

	if tekKanal && modul == 1 && int(sayi(s["yuvaSayisi"])) != 1 {
		k, metin := kazanc(fps(cs, gs, 1), "işlemcinin sınırladığı oyunlarda genelde +%10-25 FPS")
		etki := 40
		if cpuSinirli {
			etki = max(k, 0)*2 + 55
		}
		ekle(fmt.Sprintf("Aynı modelden 1× %.0f GB RAM ekle (çift kanal)", gb),
			"RAM tek kanal çalışıyor: işlemciye giden veri yolu yarı kapasitede ("+ramAd+").",
			metin+"; %1 düşük ve takılmalarda daha da büyük iyileşme", etki, "Düşük")
	}
	if gb > 0 && gb < 15 {
		ekle("RAM'i 2× 16 GB (32 GB) yap", fmt.Sprintf("%.0f GB günümüz oyunları için az.", gb), "takılmalar ve yükleme gecikmeleri belirgin azalır", 70, "Düşük")
	}
	if diskPuan <= 45 {
		ekle("Oyunu 1 TB NVMe SSD'ye taşı", "Oyun "+diskAd+" üzerinde.", "yükleme süreleri birkaç kat kısalır, harita/doku yükleme takılmaları gider", 60, "Düşük")
	}
	if cpuSinirli && !dizustu {
		if enIyiSinif > cs {
			k, metin := kazanc(fps(enIyiSinif, gs, 1), "işlemcinin sınırladığı oyunlarda genelde +%20-40 FPS")
			etki := 60
			if k >= 0 {
				etki = k * 2
			}
			ekle("İşlemciyi yükselt: "+enIyi, fmt.Sprintf("Bu oyunda FPS'i işlemci sınırlıyor; %s platformunda aynı anakarta takılabilecek daha hızlı işlemci var.", platform), metin, etki, "Orta")
		} else if enIyi == "" && cs <= 3 {
			k, metin := kazanc(fps(5, gs, 1), "işlemcinin sınırladığı oyunlarda büyük kazanç")
			etki := 70
			if k >= 0 {
				etki = k * 2
			}
			ekle("Platform yükselt: Ryzen 7 7800X3D/9800X3D + B650 anakart + 2×16 GB DDR5", "Mevcut platformda daha hızlı işlemci seçeneği yok; işlemci bu oyunda FPS'i sınırlıyor.", metin, etki, "Yüksek")
		}
	}
	if gpuSinirli && !laptopGPU && gs < 6 {
		hedef := gs + 1
		if cs-gs >= 2 {
			hedef = gs + 2
		}
		hedef = min(hedef, 6)
		k, metin := kazanc(fps(cs, hedef, ramCarpan), "ekran kartının sınırladığı oyunlarda genelde +%30-60 FPS")
		oneriler := map[int]string{2: "RTX 5060 / RX 9060 XT", 3: "RTX 5060 Ti 16 GB / RTX 5070 / RX 9070", 4: "RTX 5070 Ti / RX 9070 XT", 5: "RTX 5080", 6: "RTX 5090"}
		etki := 60
		if k >= 0 {
			etki = k * 2
		}
		ekle("Ekran kartını yükselt: "+oneriler[hedef], "Bu oyunda / çözünürlükte FPS'i ekran kartı sınırlıyor.", metin+". Güç kaynağının yeni karta yettiğini kontrol et.", etki, "Yüksek")
	}
	if cozPuan <= 45 {
		ekle("Oyunlarda DLSS / FSR 'Kalite' modunu aç", "Bu çözünürlük bu ekran kartına ağır.", "görüntü kalitesinden çok az kaybederek genelde +%30-50 FPS", 70, "Ücretsiz")
	}
	if monHz > 0 && monHz < 120 && r.FPSOrt > 130 {
		ekle("144-180 Hz monitöre geç", fmt.Sprintf("Sistem %.0f FPS üretiyor ama monitör %.0f Hz: ekranda görünmüyor.", r.FPSOrt, monHz), "görünen akıcılık 2-3 kat artar (FPS değişmez, görüntü değişir)", 65, "Orta")
	}
	sort.SliceStable(sp.Yukseltmeler, func(i, j int) bool { return sp.Yukseltmeler[i].fp > sp.Yukseltmeler[j].fp })
	if len(sp.Yukseltmeler) == 0 {
		if r.Oyun != "" {
			sp.Ozet += " Bu oyun için şu an anlamlı bir yükseltme gerekmiyor."
		} else {
			sp.Ozet += " (Oyun ölçülmedi: işlemci ve ekran kartı genel sıralamaya göre puanlandı; oyuna göre değerlendirme için oyunun içinde kayıt al.)"
		}
	}
}
