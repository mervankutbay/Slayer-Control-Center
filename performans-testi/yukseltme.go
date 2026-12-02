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
	Puan     int    `json:"puan"`
	Zayif    bool   `json:"zayif,omitempty"`
	Parca    string `json:"parca,omitempty"`
	Aciklama string `json:"aciklama,omitempty"`
}

type yukseltme struct {
	Baslik  string `json:"baslik"`
	Neden   string `json:"neden"`
	Kazanc  string `json:"kazanc"`
	Etki    int    `json:"etki"`   // 0-100
	EtkiAd  string `json:"etkiAd"` // Çok büyük, Büyük, Orta, Küçük
	Maliyet string `json:"maliyet"`
}

type sistemPuani struct {
	Puan         int         `json:"puan"`
	Ozet         string      `json:"ozet"`
	Platform     string      `json:"platform,omitempty"`
	Bilesenler   []bilesen   `json:"bilesenler"`
	Yukseltmeler []yukseltme `json:"yukseltmeler"`
}

// İşlemcinin platformu ve aynı anakarta takılabilecek en iyi oyun işlemcisi ("" = yok)
func platformBul(cpu string) (string, string) {
	a := strings.ToUpper(cpu)
	m := func(d string) bool { return regexp.MustCompile(d).MatchString(a) }
	switch {
	case m(`\d{4,5}(HX|HS|H|U|P)\b`) || m(`RYZEN.*\d{4}(HS|H|U)\b`) || m(`ULTRA [579] \d{3}(H|U|V)\b`):
		return "Dizüstü", ""
	case m(`RYZEN.*\b[79]\d{3}`):
		if strings.Contains(a, "X3D") {
			return "AMD AM5", ""
		}
		return "AMD AM5", "Ryzen 7 9800X3D (oyunlarda en hızlısı) ya da daha uygun Ryzen 7 7800X3D"
	case m(`RYZEN.*\b[1-5]\d{3}`):
		if strings.Contains(a, "X3D") {
			return "AMD AM4", ""
		}
		return "AMD AM4", "Ryzen 7 5700X3D / 5800X3D (BIOS güncellemesiyle aynı anakarta takılır)"
	case m(`I[3579]-1[234]\d{3}`):
		if m(`I[79]-14\d{3}`) {
			return "Intel LGA1700", ""
		}
		return "Intel LGA1700", "Core i5-14600K / i7-14700K (önce 0x12B mikrokodlu BIOS şart)"
	case m(`ULTRA [579] 2\d{2}`):
		if m(`ULTRA [79] 2\d{2}`) {
			return "Intel LGA1851", ""
		}
		return "Intel LGA1851", "Core Ultra 7 265K"
	case m(`I[3579]-1[01]\d{3}`) || m(`I[3579]-[89]\d{3}`):
		return "Intel LGA1200/1151 (eski)", ""
	}
	return "Eski platform", ""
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

var gpuOnerileri = []string{"RTX 5060 / RX 9060 XT", "RTX 5060 Ti 16 GB / RTX 5070 / RX 9070", "RTX 5070 Ti / RX 9070 XT", "RTX 5080", "RTX 5090"}

func sistemPuanla(r *rapor, s map[string]any) *sistemPuani {
	gpuAd := dizi(s["gpu"])
	if gpuAd == "" {
		for _, g := range liste(s["ekranKartlari"]) {
			a := strings.ToUpper(dizi(g["ad"]))
			if strings.Contains(a, "MICROSOFT") || strings.Contains(a, "UHD") || strings.Contains(a, "IRIS") || strings.Contains(a, "RADEON(TM) GRAPHICS") {
				continue // tümleşik grafik
			}
			gpuAd = dizi(g["ad"])
		}
	}
	cpuAd := ""
	if c, ok := s["cpu"].(map[string]any); ok {
		cpuAd = dizi(c["ad"])
	}
	if cpuAd == "" && gpuAd == "" {
		return &sistemPuani{Ozet: "Parçalar okunamadığı için sistem puanı çıkarılamadı."}
	}
	sp := &sistemPuani{}
	platform, cpuOneri := platformBul(cpuAd)
	sp.Platform = platform
	sinifPuan := []int{30, 45, 60, 75, 88, 100}
	cs, gs := cpuSinifi(cpuAd), gpuSinifi(gpuAd)
	laptop := strings.Contains(strings.ToUpper(gpuAd), "LAPTOP")
	cpuP, gpuP := sinifPuan[cs], sinifPuan[gs]
	sp.Bilesenler = append(sp.Bilesenler, bilesen{Ad: "İşlemci", Puan: cpuP, Parca: kisalt(cpuAd), Aciklama: platform})
	sp.Bilesenler = append(sp.Bilesenler, bilesen{Ad: "Ekran kartı", Puan: gpuP, Parca: kisalt(gpuAd)})

	// RAM
	ram := liste(s["ram"])
	topGB, hiz := 0.0, 0.0
	for _, m := range ram {
		topGB += sayi(m["gb"])
		if a := sayi(m["ayarli"]); a > 0 && (hiz == 0 || a < hiz) {
			hiz = a
		}
	}
	tekKanal := len(ram) == 1 || bulguVar(r, "ram_ayni_kanal")
	ramP := 100
	ramParca := fmt.Sprintf("%.0f GB, %d modül, %.0f MT/s", topGB, len(ram), hiz)
	if tekKanal {
		ramP -= 40
		ramParca += ", tek kanal"
	}
	switch {
	case topGB > 0 && topGB < 15:
		ramP -= 30
	case topGB > 0 && topGB < 31:
		ramP -= 5
	}
	ddr5 := hiz >= 4000
	if (ddr5 && hiz < 5200) || (!ddr5 && hiz > 0 && hiz < 3000) {
		ramP -= 10
		ramParca += ", yavaş"
	}
	if len(ram) > 0 {
		sp.Bilesenler = append(sp.Bilesenler, bilesen{Ad: "RAM", Puan: max(10, ramP), Parca: ramParca})
	}

	// Depolama (oyunun diski)
	depP, depParca := 70, "bilinmiyor"
	if d, ok := s["oyunDiski"].(map[string]any); ok {
		tur, bag := strings.ToUpper(dizi(d["tur"])), strings.ToUpper(dizi(d["baglanti"]))
		depParca = strings.Join([]string{dizi(d["ad"]), dizi(d["tur"]), dizi(d["baglanti"])}, " · ")
		switch {
		case tur == "HDD" || tur == "3":
			depP = 35
		case bag == "USB" || bag == "7":
			depP = 50
		case bag == "NVME" || bag == "17":
			depP = 100
		default:
			depP = 85
		}
	}
	sp.Bilesenler = append(sp.Bilesenler, bilesen{Ad: "Depolama", Puan: depP, Parca: depParca})

	// Çözünürlük uyumu: ekran kartı bu çözünürlüğü taşıyor mu
	gen, yuk := sayi(s["ekranGen"]), sayi(s["ekranYuk"])
	if a, ok := s["oyunAyar"].(map[string]any); ok && sayi(a["gen"]) > 0 {
		gen, yuk = sayi(a["gen"]), sayi(a["yuk"])
	}
	if gen <= 0 {
		gen, yuk = 1920, 1080
	}
	piksel := gen * yuk / 2073600 // 1080p'nin katı
	gerek := 1.0                  // bu çözünürlük için rahat sınıf
	switch {
	case piksel > 3:
		gerek = 4
	case piksel > 1.5:
		gerek = 3
	case piksel > 1.1:
		gerek = 2
	}
	cozP, cozAc := 100, "ekran kartı bu çözünürlüğü rahat taşır"
	switch fark := float64(gs) - gerek; {
	case fark < -1:
		cozP, cozAc = 45, "bu çözünürlük bu ekran kartına çok ağır"
	case fark < 0:
		cozP, cozAc = 65, "bu çözünürlük bu ekran kartına ağır"
	case fark < 1:
		cozP, cozAc = 80, "sınırda, ağır oyunlarda DLSS/FSR gerekir"
	}
	cozParca := fmt.Sprintf("%.0f×%.0f", gen, yuk)
	if hz := sayi(s["monitorHz"]); hz > 0 {
		cozParca += fmt.Sprintf(" · %.0f Hz", hz)
	}
	sp.Bilesenler = append(sp.Bilesenler, bilesen{Ad: "Çözünürlük uyumu", Puan: cozP, Parca: cozParca, Aciklama: cozAc})

	// Genel puan ve en zayıf parça
	en := 0
	t := 0
	for i, b := range sp.Bilesenler {
		t += b.Puan
		if b.Puan < sp.Bilesenler[en].Puan {
			en = i
		}
	}
	sp.Bilesenler[en].Zayif = true
	sp.Puan = int(math.Round(0.7*float64(t)/float64(len(sp.Bilesenler)) + 0.3*float64(sp.Bilesenler[en].Puan)))
	denge := "İşlemci ve ekran kartı birbirine uygun."
	switch {
	case gpuP-cpuP >= 25:
		denge = "Ekran kartı işlemciden belirgin güçlü: işlemci ekran kartını tam besleyemez, özellikle yüksek FPS'li oyunlarda."
	case cpuP-gpuP >= 25:
		denge = "İşlemci ekran kartından belirgin güçlü: ekran kartı zayıf kalmış."
	}
	z := sp.Bilesenler[en]
	switch {
	case bulguVar(r, "cpu_darbogaz"):
		sp.Ozet = fmt.Sprintf("Bu oyunda sınırlayan işlemci: ekran kartı ortalama %%%.0f yükte bekliyor. (Donanım sıralamasında en düşük puanlı parça: %s, %d/100.)", r.GPUOrt, z.Ad, z.Puan)
	case bulguVar(r, "gpu_dolu"):
		sp.Ozet = fmt.Sprintf("Bu oyunda sınırlayan ekran kartı (%%92+ yükte). (Donanım sıralamasında en düşük puanlı parça: %s, %d/100.)", z.Ad, z.Puan)
	default:
		sp.Ozet = fmt.Sprintf("Donanım sıralamasında en düşük puanlı parça: %s (%d/100). %s", z.Ad, z.Puan, denge)
	}

	// ---- Yükseltmeler ----
	ov, oyunVar := oyunlar[strings.ToLower(r.Oyun)]
	oyunAdi := r.Oyun
	if oyunVar {
		oyunAdi = ov.Ad
	}
	kazanc := func(oran float64) string {
		if r.FPSOrt <= 0 || oran <= 1 {
			return ""
		}
		return fmt.Sprintf("%s'de tahmini ortalama FPS ~%.0f → ~%.0f (+%%%.0f)", oyunAdi, r.FPSOrt, r.FPSOrt*oran, (oran-1)*100)
	}
	maliyetAgirlik := map[string]float64{"Ücretsiz": 0.5, "Düşük": 1, "Orta": 2, "Yüksek": 3}
	ekle := func(baslik, neden, kaz string, etki int, maliyet string) {
		sp.Yukseltmeler = append(sp.Yukseltmeler, yukseltme{baslik, neden, kaz, etki, etkiAdi(etki), maliyet})
	}
	cpuSinirli := bulguVar(r, "cpu_darbogaz") || (!bulguVar(r, "gpu_dolu") && cs < gs && oyunVar && ov.CPU[cs] < gpuFPS(ov, gs))
	gpuSinirli := bulguVar(r, "gpu_dolu")
	if tekKanal && len(ram) > 0 {
		k := kazanc(1.15)
		if k == "" {
			k = "işlemcinin sınırladığı oyunlarda genelde +%10-25 FPS"
		}
		ekle(fmt.Sprintf("Aynı modelden 1× %.0f GB RAM ekle (çift kanal)", sayi(ram[0]["gb"])), "RAM tek kanal çalışıyor: işlemciye giden veri yolu yarı kapasitede ("+ramParca+").", k+"; %1 düşük ve takılmalarda daha da büyük iyileşme", 80, "Düşük")
	}
	if topGB > 0 && topGB < 15 {
		ekle("RAM'i 2× 16 GB (32 GB) yap", fmt.Sprintf("%.0f GB günümüz oyunları için az.", topGB), "takılmalar ve yükleme gecikmeleri belirgin azalır", 55, "Düşük")
	}
	if depP <= 50 {
		ekle("Oyunu 1 TB NVMe SSD'ye taşı", "Oyun "+depParca+" üzerinde.", "yükleme süreleri birkaç kat kısalır, harita/doku yükleme takılmaları gider", 55, "Düşük")
	}
	if cpuSinirli && !laptop {
		if cpuOneri != "" {
			k := kazanc(1.25)
			if k == "" {
				k = "işlemcinin sınırladığı oyunlarda genelde +%20-40 FPS"
			}
			ekle("İşlemciyi yükselt: "+cpuOneri, fmt.Sprintf("Bu oyunda FPS'i işlemci sınırlıyor; %s platformunda aynı anakarta takılabilecek daha hızlı işlemci var.", platform), k, 60, "Orta")
		} else if cs < 5 {
			k := kazanc(1.4)
			if k == "" {
				k = "işlemcinin sınırladığı oyunlarda büyük kazanç"
			}
			ekle("Platform yükselt: Ryzen 7 7800X3D/9800X3D + B650 anakart + 2×16 GB DDR5", "Mevcut platformda daha hızlı işlemci seçeneği yok; işlemci bu oyunda FPS'i sınırlıyor.", k, 70, "Yüksek")
		}
	}
	if gpuSinirli && !laptop && gs < 5 {
		k := kazanc(1.35)
		if k == "" {
			k = "ekran kartının sınırladığı oyunlarda genelde +%30-60 FPS"
		}
		ekle("Ekran kartını yükselt: "+gpuOnerileri[min(gs, 4)], "Bu oyunda / çözünürlükte FPS'i ekran kartı sınırlıyor.", k+". Güç kaynağının yeni karta yettiğini kontrol et.", 65, "Yüksek")
	}
	if gpuSinirli && cozP <= 80 {
		ekle("Oyunlarda DLSS / FSR 'Kalite' modunu aç", "Bu çözünürlük bu ekran kartına ağır.", "görüntü kalitesinden çok az kaybederek genelde +%30-50 FPS", 55, "Ücretsiz")
	}
	if hz := sayi(s["monitorHz"]); hz > 0 && hz < 120 && r.FPSOrt > 130 {
		ekle("144-180 Hz monitöre geç", fmt.Sprintf("Sistem %.0f FPS üretiyor ama monitör %.0f Hz: ekranda görünmüyor.", r.FPSOrt, hz), "görünen akıcılık 2-3 kat artar (FPS değişmez, görüntü değişir)", 55, "Orta")
	}
	sort.SliceStable(sp.Yukseltmeler, func(i, j int) bool {
		a, b := sp.Yukseltmeler[i], sp.Yukseltmeler[j]
		return float64(a.Etki)/maliyetAgirlik[a.Maliyet] > float64(b.Etki)/maliyetAgirlik[b.Maliyet]
	})
	if len(sp.Yukseltmeler) == 0 {
		sp.Ozet += " Bu oyun için şu an anlamlı bir yükseltme gerekmiyor."
	}
	return sp
}
