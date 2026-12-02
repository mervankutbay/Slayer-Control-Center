//go:build windows

// 🏁 Puan ve öneriler: bulgulardan kategori puanları (Akıcılık, İşlemci, Ekran kartı, RAM, Sistem) ve genel not;
// her sorun için adım adım "ne yapmalı" önerisi; bu oyunda bu sistemden beklenen FPS aralığı.
package main

import (
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
)

// ---------- Donanım sınıfları (beklenen FPS tablosu için) ----------
var (
	rx = func(s string) *regexp.Regexp { return regexp.MustCompile(s) }

	cpuX3D, cpuAM4X3D = rx(`X3D`), rx(`5[0-9]{3}X3D`)
	cpuYeni           = []*regexp.Regexp{rx(`RYZEN.*\b(7|9)[0-9]{3}`), rx(`I[3579]-1[34][0-9]{3}`), rx(`ULTRA [579] 2[0-9]{2}`)}
	cpuGiris          = rx(`I3-|I5-1[34]400|I5-1[34]500|1[34][0-9]{3}H\b|\bU\b|[0-9]U\b`)
	cpuOrta           = []*regexp.Regexp{rx(`RYZEN.*\b5[0-9]{3}`), rx(`I[3579]-12[0-9]{3}`), rx(`ULTRA [579] 1[0-9]{2}`)}
	cpuEski           = []*regexp.Regexp{rx(`RYZEN.*\b3[0-9]{3}`), rx(`I[3579]-1[01][0-9]{3}`)}
	gpuSiniflar       = []*regexp.Regexp{
		rx(`RTX ?(5090|4090)`),
		rx(`RTX ?(5080|4080)|RX ?7900 ?XTX`),
		rx(`RTX ?(5070 ?TI|4070 ?TI|3090)|RX ?(7900 ?XT|9070 ?XT)`),
		rx(`RTX ?(5070|4070|3080|3070 ?TI|5060 ?TI|4060 ?TI)|RX ?(7800|9070|6800|7700)`),
		rx(`RTX ?(5060|4060|3070|3060|2080|2070)|RX ?(7600|6700|6650|6600)`),
	}
)

func herhangi(l []*regexp.Regexp, s string) bool {
	for _, r := range l {
		if r.MatchString(s) {
			return true
		}
	}
	return false
}

// İşlemci sınıfı 0 (eski/zayıf) - 5 (X3D)
func cpuSinifi(ad string) int {
	a := strings.ToUpper(ad)
	switch {
	case cpuX3D.MatchString(a) && !cpuAM4X3D.MatchString(a):
		return 5
	case herhangi(cpuYeni, a):
		if cpuGiris.MatchString(a) {
			return 3
		}
		return 4
	case cpuAM4X3D.MatchString(a):
		return 4
	case herhangi(cpuOrta, a):
		if cpuGiris.MatchString(a) {
			return 2
		}
		return 3
	case herhangi(cpuEski, a):
		return 2
	}
	return 1
}

// Ekran kartı sınıfı 0 (zayıf/bilinmiyor) - 5 (RTX 5090/4090); dizüstü kartlar bir alt sınıf
func gpuSinifi(ad string) int {
	a := strings.ToUpper(ad)
	s := 0
	for i, r := range gpuSiniflar {
		if r.MatchString(a) {
			s = 5 - i
			break
		}
	}
	if s > 1 && (strings.Contains(a, "LAPTOP") || strings.Contains(a, "MOBILE")) {
		s--
	}
	return s
}

// Oyunlar: 1080p orta-yüksek ayarda ekran kartı sınıfına göre (1-5) ve işlemci sınıfına göre (0-5) kaba FPS
type oyunVeri struct {
	Ad  string
	GPU [5]float64
	CPU [6]float64
}

var oyunlar = func() map[string]oyunVeri {
	m := map[string]oyunVeri{}
	ekle := func(exe string, v oyunVeri) { m[exe] = v }
	ekle("league of legends", oyunVeri{"League of Legends", [5]float64{100, 150, 220, 280, 380}, [6]float64{200, 350, 500, 600, 650, 700}})
	ekle("valorant-win64-shipping", oyunVeri{"Valorant", [5]float64{150, 220, 320, 420, 550}, [6]float64{200, 350, 450, 550, 650, 700}})
	ekle("cs2", oyunVeri{"Counter-Strike 2", [5]float64{120, 180, 260, 350, 450}, [6]float64{120, 220, 320, 420, 500, 550}})
	ekle("fortniteclient-win64-shipping", oyunVeri{"Fortnite", [5]float64{100, 140, 190, 240, 300}, [6]float64{80, 140, 190, 240, 290, 330}})
	ekle("r5apex", oyunVeri{"Apex Legends", [5]float64{100, 140, 180, 220, 260}, [6]float64{90, 150, 200, 240, 280, 300}})
	ekle("r5apex_dx12", oyunVeri{"Apex Legends", [5]float64{100, 140, 180, 220, 260}, [6]float64{90, 150, 200, 240, 280, 300}})
	ekle("tslgame", oyunVeri{"PUBG", [5]float64{90, 120, 160, 200, 240}, [6]float64{120, 220, 300, 360, 420, 460}})
	ekle("overwatch", oyunVeri{"Overwatch 2", [5]float64{150, 220, 300, 380, 450}, [6]float64{140, 240, 320, 400, 500, 600}})
	ekle("rocketleague", oyunVeri{"Rocket League", [5]float64{200, 300, 400, 500, 600}, [6]float64{250, 400, 600, 700, 800, 900}})
	ekle("gta5", oyunVeri{"GTA V", [5]float64{70, 100, 130, 160, 180}, [6]float64{80, 120, 150, 170, 180, 185}})
	ekle("gta5_enhanced", oyunVeri{"GTA V", [5]float64{70, 100, 130, 160, 180}, [6]float64{70, 110, 140, 160, 175, 185}})
	ekle("cod", oyunVeri{"Call of Duty", [5]float64{90, 120, 160, 200, 240}, [6]float64{70, 110, 150, 190, 230, 260}})
	ekle("marvel-win64-shipping", oyunVeri{"Marvel Rivals", [5]float64{80, 110, 140, 170, 200}, [6]float64{60, 90, 120, 150, 180, 210}})
	ekle("dota2", oyunVeri{"Dota 2", [5]float64{100, 150, 200, 250, 300}, [6]float64{120, 200, 260, 300, 330, 350}})
	return m
}()

// Ekran kartı tablodan: 0. sınıf için 1. sınıfın %60'ı
func gpuFPS(v oyunVeri, s int) float64 {
	if s <= 0 {
		return v.GPU[0] * 0.6
	}
	return v.GPU[min(s, 5)-1]
}

type beklenti struct {
	Durum      string  `json:"durum"` // iyi, normal, sinirli, biraz_dusuk, dusuk, bilinmiyor
	Baslik     string  `json:"baslik"`
	Aciklama   string  `json:"aciklama"`
	Oyun       string  `json:"oyun,omitempty"`
	Cozunurluk string  `json:"cozunurluk,omitempty"`
	Ayar       string  `json:"ayar,omitempty"`
	Olculen    float64 `json:"olculen,omitempty"`
	Alt        float64 `json:"alt,omitempty"`
	Ust        float64 `json:"ust,omitempty"`
	Sinirlayan string  `json:"sinirlayan,omitempty"`
}

func bulguVar(r *rapor, kod string) bool {
	for _, b := range r.Bulgular {
		if b.Kod == kod {
			return true
		}
	}
	return false
}

// Ad kısaltma: "AMD Ryzen 5 7600 6-Core Processor" → "Ryzen 5 7600"
func kisalt(ad string) string {
	for _, x := range []string{"(R)", "(TM)", "NVIDIA GeForce ", "Intel ", "AMD ", " Processor", "Core ", " 6-Core", " 8-Core", " 12-Core", " 16-Core"} {
		ad = strings.ReplaceAll(ad, x, "")
	}
	for _, x := range []string{" CPU @", " w/"} {
		if i := strings.Index(ad, x); i > 0 {
			ad = ad[:i]
		}
	}
	return strings.Join(strings.Fields(ad), " ")
}

func yuvarla5(f float64) float64 { return math.Round(f/5) * 5 }

func beklentiHesapla(r *rapor, s map[string]any) *beklenti {
	v, ok := oyunlar[strings.ToLower(r.Oyun)]
	if !ok {
		if r.Oyun == "" {
			return nil
		}
		return &beklenti{Durum: "bilinmiyor", Baslik: "Bu oyun için hazır karşılaştırma yok", Aciklama: "Karşılaştırma tablosunda olmayan bir oyun. Değerlendirme yine de darboğaz ve akıcılık bulgularına göre yapıldı."}
	}
	gpuAd := dizi(s["gpu"])
	cpuAd := ""
	if c, ok := s["cpu"].(map[string]any); ok {
		cpuAd = dizi(c["ad"])
	}
	// Çözünürlük ve kalite: oyunun kendi ayarı, yoksa ekran
	gen, yuk := sayi(s["ekranGen"]), sayi(s["ekranYuk"])
	kalite, ayarAd := -1.0, ""
	if a, ok := s["oyunAyar"].(map[string]any); ok {
		if g := sayi(a["gen"]); g > 0 {
			gen, yuk = g, sayi(a["yuk"])
		}
		if _, ok := a["kalite"]; ok {
			kalite = sayi(a["kalite"])
		}
		if k := dizi(a["kaliteAd"]); k != "" {
			ayarAd = k + " grafik ayarları"
		}
	}
	if gen <= 0 || yuk <= 0 {
		gen, yuk = 1920, 1080
	}
	coz := fmt.Sprintf("%.0f×%.0f", gen, yuk)
	if kalite < 0 {
		ayarAd = "ayarlar okunamadı, orta ayar varsayıldı"
		kalite = 2
	}
	gs, cs := gpuSinifi(gpuAd), cpuSinifi(cpuAd)
	gFPS := gpuFPS(v, gs) * math.Pow(2073600/(gen*yuk), 0.8) // piksel sayısı arttıkça ekran kartı FPS'i düşer
	gFPS *= 1.35 - 0.25*math.Min(3, math.Max(0, kalite))     // düşük ayar 1.35×, en yüksek 0.6×
	cFPS := v.CPU[min(max(cs, 0), 5)]
	sinirlayan := "ekran kartı"
	if cFPS < gFPS {
		sinirlayan = "işlemci"
	}
	switch {
	case bulguVar(r, "cpu_darbogaz"):
		sinirlayan = "işlemci (ölçüldü)"
	case bulguVar(r, "gpu_dolu"):
		sinirlayan = "ekran kartı (ölçüldü)"
	case math.Abs(cFPS-gFPS) < 0.2*math.Min(cFPS, gFPS):
		sinirlayan = fmt.Sprintf("%s + %s", "işlemci", "ekran kartı")
	}
	bek := math.Min(cFPS, gFPS)
	b := &beklenti{Oyun: v.Ad, Cozunurluk: coz, Ayar: ayarAd, Olculen: math.Round(r.FPSOrt), Alt: yuvarla5(bek * 0.8), Ust: yuvarla5(bek * 1.2), Sinirlayan: sinirlayan}
	sistem := fmt.Sprintf("%s ile %s", kisalt(cpuAd), kisalt(gpuAd))
	ayarMetni := ayarAd
	not := " (Aralık kaba bir tahmindir; harita, yama ve sahneye göre değişir.)"
	monHz := sayi(s["monitorHz"])
	switch {
	case bulguVar(r, "fps_sinirli"):
		tepe := yuzdelik(func() []float64 {
			var l []float64
			for _, x := range r.Ornekler {
				if x.FPS > 0 && x.Oyun == r.Oyun {
					l = append(l, x.FPS)
				}
			}
			return l
		}(), 0.95)
		b.Durum = "sinirli"
		b.Baslik = fmt.Sprintf("FPS %.0f'de sınırlı; bu sistem yaklaşık %.0f-%.0f verebilir", tepe, b.Alt, b.Ust)
		b.Aciklama = fmt.Sprintf("%s ile %s, %s çözünürlükte (%s) genelde %.0f-%.0f FPS verir. FPS sınırı isteyerek konduysa sorun değil.", kisalt(cpuAd), kisalt(gpuAd), coz, ayarMetni, b.Alt, b.Ust)
		if monHz > 0 && tepe < monHz-5 {
			b.Aciklama += fmt.Sprintf(" Ama sınır monitörün %.0f Hz'inin altında: en azından %.0f'e çıkarmak görüntüyü akıcılaştırır.", monHz, monHz)
		}
	case r.FPSOrt >= b.Ust:
		b.Durum, b.Baslik = "iyi", "Bu sistem için beklenenden iyi"
		b.Aciklama = fmt.Sprintf("%s ile %s, %s çözünürlükte (%s) genelde %.0f-%.0f FPS verir; ölçülen ortalama %.0f.", kisalt(cpuAd), kisalt(gpuAd), coz, ayarMetni, b.Alt, b.Ust, r.FPSOrt)
	case r.FPSOrt >= b.Alt:
		b.Durum, b.Baslik = "normal", "Bu sistem için normal"
		b.Aciklama = fmt.Sprintf("%s ile %s, %s çözünürlükte (%s) genelde %.0f-%.0f FPS verir; ölçülen ortalama %.0f.", kisalt(cpuAd), kisalt(gpuAd), coz, ayarMetni, b.Alt, b.Ust, r.FPSOrt)
	case r.FPSOrt >= b.Alt*0.75:
		b.Durum, b.Baslik = "biraz_dusuk", "Bu sistem için biraz düşük"
		b.Aciklama = fmt.Sprintf("%s ile %s, %s çözünürlükte (%s) genelde %.0f-%.0f FPS verir; ölçülen ortalama %.0f, alt sınırın %%%.0f altında. Aşağıdaki önerileri uygulayınca beklenen aralığa yaklaşmalı.%s", kisalt(cpuAd), kisalt(gpuAd), coz, ayarMetni, b.Alt, b.Ust, r.FPSOrt, (1-r.FPSOrt/b.Alt)*100, not)
	default:
		b.Durum, b.Baslik = "dusuk", "Bu sistem için düşük"
		b.Aciklama = fmt.Sprintf("%s ile %s, %s çözünürlükte (%s) genelde %.0f-%.0f FPS verir; ölçülen ortalama %.0f, yani belirgin şekilde altında. Bir şey performansı tutuyor: önce aşağıdaki yüksek öncelikli önerilere bak.%s", kisalt(cpuAd), kisalt(gpuAd), coz, ayarMetni, b.Alt, b.Ust, r.FPSOrt, not)
	}
	_ = sistem
	return b
}

// ---------- Öneri tablosu ----------
// Her bulgu kodu: kategorisi, seviyeye göre ceza puanı ve "ne yapmalı" önerisi
type kural struct {
	kat   string
	ceza  map[string]int // seviye → puan kesintisi
	oneri func(r *rapor) *oneri
}

func sabitOneri(baslik string, adimlar []string, etki string) func(*rapor) *oneri {
	return func(*rapor) *oneri { return &oneri{Baslik: baslik, Adimlar: adimlar, Etki: etki} }
}

var kurallar = map[string]kural{}

func k(kod, kat string, ceza map[string]int, o func(*rapor) *oneri) {
	kurallar[kod] = kural{kat, ceza, o}
}

func init() {
	sorun30, sorun25, sorun20, sorun15 := map[string]int{"sorun": 30}, map[string]int{"sorun": 25}, map[string]int{"sorun": 20}, map[string]int{"sorun": 15}
	uyari10, uyari8, uyari5, uyari3 := map[string]int{"uyari": 10}, map[string]int{"uyari": 8}, map[string]int{"uyari": 5}, map[string]int{"uyari": 3}
	bilgi2 := map[string]int{"bilgi": 2}

	// RAM
	k("ram_tek_kanal", "RAM", sorun30, func(r *rapor) *oneri {
		al := "Takılı modülün aynısından ikinci bir modül al"
		if ram := liste(r.Sistem["ram"]); len(ram) > 0 {
			m := ram[0]
			al += ": " + fmt.Sprintf("%v %v (%v GB)", dizi(m["uretici"]), dizi(m["model"]), sayi(m["gb"])) + ". Farklı model alınacaksa aynı hız ve boyutta olsun."
		}
		return &oneri{Baslik: "İkinci RAM modülünü tak (çift kanal)", Adimlar: []string{al,
			"Bilgisayarı kapat, fişi çek. İki modülü anakart kılavuzundaki çift kanal yuvalarına tak (çoğu anakartta işlemciden uzaktaki 2. ve 4. yuva: A2 + B2).",
			"İlk açılış RAM eğitimi yüzünden 1-2 dakika siyah ekranda kalabilir, bekle. Sonra BIOS'ta EXPO/XMP'yi tekrar aç."},
			Etki: "En büyük kazanç. İşlemcinin sınırladığı oyunlarda genelde %10-25 daha fazla FPS; %1 düşük ve takılmalarda daha da büyük iyileşme."}
	})
	k("ram_ayni_kanal", "RAM", sorun25, sabitOneri("RAM'leri doğru yuvalara taşı", []string{
		"Anakart kılavuzunda 'iki modül takılacaksa' yazan yuvaları bul (genelde A2 + B2).",
		"Modülleri o yuvalara taşı, BIOS'ta EXPO/XMP'yi kontrol et."}, "Bant genişliği iki katına çıkar."))
	k("ram_karisik", "RAM", uyari5, sabitOneri("RAM'leri eşleşen setle değiştir", []string{
		"Farklı modüller birlikte en yavaşın hızına iner ve EXPO/XMP'de kararsız olabilir. İleride aynı model iki modüllü set tercih et."}, "Kararlılık ve EXPO/XMP hızına çıkabilme."))
	k("ram_yavas", "RAM", uyari10, sabitOneri("BIOS'ta EXPO / XMP'yi aç", []string{
		"Açılışta Del (ya da F2) ile BIOS'a gir.",
		"Memory / AI Tweaker / OC menüsünde EXPO (AMD) ya da XMP (Intel) profilini 'Profile 1' yap.",
		"Kaydet ve çık (F10). Açılış 1-2 dk sürebilir."}, "İşlemcinin sınırladığı oyunlarda %5-15 FPS."))
	k("ram_az", "RAM", uyari10, sabitOneri("RAM'i en az 16 GB yap", []string{
		"Günümüz oyunları için 16 GB alt sınır; 8 GB'ta takılmalar ve doku gecikmeleri normaldir."}, "Takılmalar azalır."))
	k("ram_yetmiyor", "RAM", sorun20, sabitOneri("Oyun sırasında RAM'i boşalt", []string{
		"Oyun öncesi tarayıcıyı, Discord'un video/yayın özelliklerini ve gereksiz programları kapat.",
		"Görev Yöneticisi → Başlangıç uygulamaları'ndan gereksizleri devre dışı bırak.",
		"Sorun sürerse RAM'i artır."}, "Takılma ve yükleme sorunlarını azaltır."))
	k("ram_sinirda", "RAM", uyari3, sabitOneri("Oyun sırasında RAM'i boşalt", []string{
		"Oyun öncesi tarayıcıyı, Discord'un video/yayın özelliklerini ve gereksiz programları kapat."}, "Takılmalar azalır."))
	k("commit", "RAM", uyari8, sabitOneri("Sayfa dosyasını sistem yönetsin", []string{
		"Sayfa dosyası elle küçültülmüşse 'Sistem tarafından yönetilen' yap; yoksa oyun çökebilir."}, "Çökme ve takılma riskini azaltır."))

	// Sistem
	k("monitor_hz", "Sistem", uyari8, sabitOneri("Monitörü en yüksek yenileme hızına al", []string{
		"Ayarlar → Sistem → Ekran → Gelişmiş ekran → Yenileme hızı → en yüksek değer.",
		"NVIDIA Uygulaması/Denetim Masası'nda da monitörün en yüksek Hz'i seçili olsun.",
		"Listede düşük değerler varsa kablo yetersiz olabilir: DisplayPort kablosu kullan ve ekran kartına tak."}, "Ekranda görünen akıcılık 2-3 kat artabilir."))
	k("guc_plani", "Sistem", uyari10, sabitOneri("Güç planını Dengeli / Yüksek performans yap", []string{
		"Denetim Masası → Güç Seçenekleri → Dengeli ya da Yüksek performans."}, "İşlemci tam hızına çıkar."))
	k("c_dolu", "Sistem", uyari5, sabitOneri("C: diskinde yer aç", []string{
		"Ayarlar → Sistem → Depolama → Geçici dosyalar'ı temizle; kullanılmayan oyunları başka diske taşı. En az 30-50 GB boş kalsın."}, "Takılmalar azalır."))
	k("oyun_hdd", "Sistem", sorun20, sabitOneri("Oyunu SSD'ye taşı", []string{
		"Steam/Epic/Riot başlatıcısındaki 'taşı' özelliğiyle ya da yeniden kurarak oyunu SSD'ye al."}, "Yükleme takılmaları büyük ölçüde gider."))
	k("oyun_usb", "Sistem", uyari10, sabitOneri("Oyunu dahili diske taşı", []string{
		"Oyunu bilgisayarın içindeki SSD'ye kur."}, "Yükleme anlarındaki takılmalar azalır."))
	k("pil", "Sistem", uyari10, sabitOneri("Prize takılıyken oyna", []string{
		"Şarj aletini tak; pilde Windows işlemci ve ekran kartını kısar."}, "Dizüstünde FPS genelde %30-50 artar."))
	k("bios_eski", "Sistem", map[string]int{"sorun": 15, "uyari": 5, "bilgi": 2}, sabitOneri("BIOS'u güncelle", []string{
		"Anakartın tam modelini bul (raporun Sistem sekmesinde yazıyor).",
		"Üreticinin sitesinden (ASUS/MSI/Gigabyte/ASRock) en son BIOS'u indir, kılavuzdaki USB ile güncelleme (Q-Flash / EZ Flash / M-Flash) adımlarını izle. Güncelleme sırasında elektrik kesilmemeli.",
		"Güncelleme sonrası BIOS ayarları sıfırlanır: EXPO/XMP'yi tekrar aç."}, "AMD'de fTPM donmalarını giderir, RAM uyumu ve kararlılık artar."))
	k("rebar", "Ekran kartı", uyari5, sabitOneri("Resizable BAR'ı aç", []string{
		"BIOS'ta 'Above 4G Decoding' → Enabled, 'Re-Size BAR Support' → Enabled (AMD'de 'Smart Access Memory'). CSM kapalı olmalı.",
		"NVIDIA Uygulaması/Denetim Masası → Sistem Bilgisi'nde 'Resizable BAR: Evet' görünmeli."}, "Birçok oyunda %0-10 FPS."))
	k("hags", "Sistem", bilgi2, sabitOneri("Donanım hızlandırmalı GPU zamanlamasını aç", []string{
		"Ayarlar → Sistem → Ekran → Grafik → Varsayılan grafik ayarlarını değiştir → aç, yeniden başlat."}, "Küçük; bazı oyunlarda gecikme azalır."))
	k("oyun_modu", "Sistem", bilgi2, sabitOneri("Windows Oyun Modu'nu aç", []string{
		"Ayarlar → Oyun → Oyun Modu → Açık."}, "Küçük; arka plan işleri oyunda kısılır."))
	k("arka_plan", "İşlemci", uyari8, sabitOneri("Oyun öncesi arka plan programlarını kapat", []string{
		"Raporun 'arka planda en çok işlemci kullananlar' listesindekileri oyun öncesi kapat (sağ alttaki simgelerden çık).",
		"Görev Yöneticisi → Başlangıç uygulamaları'ndan gereksizleri devre dışı bırak."}, "İşlemci yükü azalır, %1 düşük FPS iyileşir."))
	k("disk_mesgul", "Sistem", uyari5, sabitOneri("Oyun sırasında disk işlerini durdur", []string{
		"Steam/Epic indirmelerini, Windows Update'i ve antivirüs taramasını oyun dışına ertele."}, "Periyodik takılmalar gider."))
	k("dpc", "Sistem", sorun20, sabitOneri("Sürücüleri güncelle (DPC gecikmesi)", []string{
		"Anakart üreticisinin sitesinden yonga seti (chipset), ağ (LAN/Wi-Fi) ve ses sürücülerini güncelle.",
		"Sürmezse ücretsiz LatencyMon programıyla hangi sürücünün sorun çıkardığına bak."}, "Periyodik takılmalar gider."))

	// Ekran kartı
	k("igpu", "Ekran kartı", sorun30, sabitOneri("Monitör kablosunu ekran kartına tak", []string{
		"Kasanın arkasında monitör kablosu üstteki (anakart) çıkışa değil, aşağıdaki yatay ekran kartı çıkışlarına takılı olmalı.",
		"Ayarlar → Ekran → Grafik'ten oyun için 'Yüksek performans' seç."}, "Çok büyük: FPS kat kat artar."))
	k("gpu_isi", "Ekran kartı", sorun20, sabitOneri("Ekran kartının soğumasını düzelt", []string{
		"Kasa fanlarının yönünü kontrol et (önden giriş, arkadan/üstten çıkış).",
		"Kartın fanlarını ve soğutucusunu tozdan temizle; kasa yan kapağı açıkken fark var mı dene."}, "Kart ısıdan korunur, kısılma biter."))
	k("gpu_sicak", "Ekran kartı", uyari3, sabitOneri("Ekran kartının soğumasını düzelt", []string{
		"Kasa fanlarının yönünü kontrol et (önden giriş, arkadan/üstten çıkış).",
		"Kartın fanlarını ve soğutucusunu tozdan temizle; kasa yan kapağı açıkken fark var mı dene."}, "Kart ısıdan korunur, kısılma biter."))
	k("gpu_guc_freni", "Ekran kartı", sorun20, sabitOneri("Ekran kartının güç kablosunu kontrol et", []string{
		"12V-2x6 (16 pin) konnektörü sonuna kadar it, boşluk kalmasın; kablo konnektörün hemen dibinden bükülmesin.",
		"Ayrı 8 pin kablolar varsa her biri güç kaynağından ayrı kabloyla gelsin (çatallı tek kablo değil).",
		"Sürerse güç kaynağının gücünü ve kalitesini kontrol et."}, "Kart tam gücüne çıkar; ani düşüşler gider."))
	k("vram_dolu", "Ekran kartı", uyari8, sabitOneri("Doku kalitesini bir kademe düşür", []string{
		"Oyun grafik ayarlarında doku (texture) kalitesini bir kademe düşür."}, "Takılma ve siyah ekranlar azalır."))
	k("pcie_genislik", "Ekran kartı", uyari8, sabitOneri("Ekran kartını doğru yuvaya tam oturt", []string{
		"Kart en üstteki uzun (x16) yuvada olmalı ve tam oturmalı (yuvanın kilidi kapanmalı).",
		"Dikey montaj/riser kablo varsa onu çıkarıp doğrudan takarak dene."}, "Ekran kartı veri yolu tam hızına çıkar."))
	k("pcie_nesil", "Ekran kartı", uyari5, sabitOneri("BIOS'ta PCIe hızını Auto yap", []string{
		"BIOS'ta PCIe/PEG Link Speed ayarını 'Auto' ya da en yüksek nesle al.",
		"Riser kablo varsa çıkarıp doğrudan tak; BIOS'ta PCIe hızını 'Auto' yap."}, "Kart tam performansına döner."))
	k("gpu_surucu_cokme", "Ekran kartı", sorun20, sabitOneri("Ekran kartı çökmelerinin sebebini bul", []string{
		"Ekran kartında hız aşırtma (Afterburner vb.) varsa sıfırla.",
		"Sürücüyü DDU ile temizleyip NVIDIA'nın son sürücüsünü temiz kur.",
		"Güç kablosunu kontrol et (12V konnektör tam oturmalı); sürerse güç kaynağını, en son kartı test ettir."}, "Oyun içi donma/kapanma ve siyah ekranlar gider."))
	k("gpu_saat_dusuk", "Ekran kartı", uyari10, sabitOneri("Ekran kartının tam hızına çıkmasını sağla", []string{
		"Afterburner vb. programlardaki güç/saat ayarlarını sıfırla.",
		"Kartta BIOS anahtarı varsa 'Performance/OC' konumunda olsun; güç kablolarını kontrol et."}, "Ekran kartı kısılmadan tam hızda çalışır."))
	k("gpu_guc_dusuk", "Ekran kartı", uyari8, sabitOneri("Ekran kartının güç sınırını sıfırla", []string{
		"MSI Afterburner/EVGA Precision gibi programda Power Limit'i %100'e al ya da programı kaldır."}, "Ekran kartının sınırladığı oyunlarda belirgin FPS."))
	k("gpu_fan", "Ekran kartı", sorun20, sabitOneri("Ekran kartı fanlarını kontrol et", []string{
		"Kasayı açıp oyun sırasında fanların döndüğüne bak.",
		"Fan eğrisini değiştiren program varsa sıfırla; dönmeyen fan varsa kartı servise/garantiye gönder."}, "Kart ısıdan korunur, kısılma biter."))
	k("surucu_gpu_eski", "Ekran kartı", uyari5, sabitOneri("Ekran kartı sürücüsünü güncelle", []string{
		"NVIDIA Uygulaması (ya da AMD Adrenalin) → Sürücüler → güncelle; sorun yaşanıyorsa 'Temiz kurulum' seç."}, "Yeni oyunlarda performans ve kararlılık."))

	// İşlemci
	k("cpu_darbogaz", "İşlemci", sorun20, sabitOneri("İşlemci yükünü azalt", []string{
		"Oyun içinde işlemciye yük bindiren ayarları düşür (görüş mesafesi, kalabalık/fizik, gölge).",
		"Arka plan programlarını kapat; RAM çift kanal ve EXPO/XMP açık olsun (bunlar işlemcinin hızını doğrudan etkiler)."}, "İşlemci yükü azalır, %1 düşük FPS iyileşir."))
	k("cpu_tum_dolu", "İşlemci", sorun20, sabitOneri("İşlemciyi meşgul eden programı bul", []string{
		"Görev Yöneticisi'ni CPU'ya göre sırala; oyun dışında yük bindireni kapat ya da kaldır.",
		"Bilmediğin, sürekli yüksek işlemci kullanan bir program varsa virüs taraması yap."}, "İşlemci yükü azalır, %1 düşük FPS iyileşir."))
	k("cpu_yavas", "İşlemci", sorun20, sabitOneri("İşlemcinin soğutmasını ve güç ayarını kontrol et", []string{
		"Soğutucunun tam oturduğunu ve fanının döndüğünü kontrol et; termal macun yıllanmışsa yenile.",
		"BIOS'ta Eco Mode kapalı, güç sınırları (PPT/PL1/PL2) 'Auto' olsun.",
		"Sınırı koyan programı (ısı sınırlayıcı, ayar aracı) kapat."}, "İşlemci tam hızına çıkar; FPS ve %1 düşük artar."))
	k("turbo_yok", "İşlemci", uyari10, sabitOneri("İşlemcinin turbo hızını aç", []string{
		"Denetim Masası → Güç Seçenekleri → Plan ayarları → Gelişmiş → İşlemci güç yönetimi → En yüksek işlemci durumu: %100.",
		"BIOS'ta Turbo Boost (Intel) / Core Performance Boost (AMD) açık olsun; ThrottleStop gibi sınırlayıcılar kapalı olsun."}, "Tek çekirdek hızı %30-60 artar."))
	k("islemci_durumu", "İşlemci", sorun25, sabitOneri("Windows'un işlemci sınırını kaldır", []string{
		"Denetim Masası → Güç Seçenekleri → seçili planın yanında 'Plan ayarlarını değiştir' → 'Gelişmiş güç ayarlarını değiştir'.",
		"İşlemci güç yönetimi → En yüksek işlemci durumu → Pilde ve Prize takılı: %100 → Tamam.",
		"İşlemci daha çok güç çekeceği için sıcaklık artar; normaldir."}, "Turbo açılır: işlemcinin sınırladığı oyunlarda genelde +%15-30 FPS ve belirgin daha iyi %1 düşük (bir test sisteminde 172 → 211 FPS)."))
	k("turbo_kapali", "İşlemci", sorun25, sabitOneri("İşlemci turbo modunu aç", []string{
		"Yönetici Komut İstemi'nde: powercfg /setacvalueindex SCHEME_CURRENT SUB_PROCESSOR PERFBOOSTMODE 2 ve powercfg /setactive SCHEME_CURRENT"}, "Tek çekirdek hızı %30-60 artar."))
	k("mhz_siniri", "İşlemci", uyari10, sabitOneri("Gizli işlemci hız sınırını kaldır", []string{
		"Yönetici Komut İstemi'nde: powercfg /setacvalueindex SCHEME_CURRENT SUB_PROCESSOR PROCFREQMAX 0 ve powercfg /setactive SCHEME_CURRENT",
		"Sınırı koyan programı (ısı sınırlayıcı, ayar aracı) kapat."}, "İşlemci tam hızına çıkar."))
	k("intel_mikrokod", "İşlemci", sorun30, sabitOneri("BIOS'u hemen güncelle (Intel mikrokod düzeltmesi)", []string{
		"Anakart üreticisinin sitesinden Intel 0x12B (veya sonrası) mikrokodlu son BIOS'u yükle.",
		"Oyunlarda çökme zaten başladıysa Intel destekle iletişime geç (uzatılmış garanti)."}, "İşlemcinin kalıcı hasar görmesi önlenir."))
	k("amd_yonga_yok", "İşlemci", uyari8, sabitOneri("AMD yonga seti sürücüsünü kur", []string{
		"amd.com → Destek → Sürücüler → Yonga Setleri → anakartın yonga seti (ör. AM5 için B650/X670/A620) → indir ve kur."}, "Ryzen'de daha düzgün çekirdek yönetimi, daha az FPS dalgalanması."))
	k("cpu_sinirda", "İşlemci", uyari5, nil)
	k("whea_cpu", "İşlemci", sorun20, sabitOneri("İşlemci hatalarının sebebini bul", []string{
		"BIOS'ta EXPO/XMP açıksa bir alt hız profiliyle dene (ör. 6000 → 5600).",
		"Hız aşırtma, PBO/Curve Optimizer ya da undervolt ayarı varsa varsayılana döndür.",
		"BIOS'u güncelle. Varsayılan ayarlarda da hata sürüyorsa işlemci garantiye."}, "Ani çökme ve donmalar gider, işlemci korunur."))

	// Disk ve donanım kararlılığı
	k("disk_yavas", "Sistem", uyari8, sabitOneri("Diskin yavaşlama sebebini gider", []string{
		"Oyunun diskinde en az %10-15 boş alan bırak.",
		"Oyun sırasında indirme, güncelleme ve antivirüs taramasını durdur.",
		"Raporun Sistem sekmesinde diskin sıcaklığına ve yıpranmasına bak; sıcaksa SSD soğutucusu tak."}, "SSD hızı geri gelir."))
	k("disk_saglik", "Sistem", sorun20, sabitOneri("Diski kontrol ettir / değiştir", []string{
		"Önemli dosyaları hemen yedekle.",
		"Üreticinin SSD aracıyla (Samsung Magician, Crucial Storage Executive, Kingston SSD Manager vb.) diski test et."}, "Veri kaybı ve takılmalar önlenir."))
	k("disk_hata", "Sistem", sorun20, sabitOneri("Hemen yedek al, diski değiştir", []string{
		"Önemli dosyaları yedekle.",
		"Üreticinin SSD aracıyla test et; okuma hatası artıyorsa diski değiştir."}, "Veri kaybı önlenir."))
	k("disk_yipranma", "Sistem", uyari5, sabitOneri("Yıpranmış SSD'yi değiştirmeyi planla", []string{
		"Yedek al; ömrü %100'e yaklaşmadan yeni SSD'ye geç."}, "Veri kaybı önlenir."))
	k("disk_isi", "Sistem", uyari5, sabitOneri("SSD'yi soğut", []string{
		"Anakartla gelen M.2 soğutucusunu tak (koruyucu bandı sökerek); ekran kartının hemen altındaki yuva en sıcak olanıdır."}, "SSD kendini kısmaz, yükleme takılmaları azalır."))
	k("oyun_disk_dolu", "Sistem", uyari5, sabitOneri("Oyunun diskinde yer aç", []string{
		"Kullanılmayan oyunları kaldır; diskin en az %10-15'i boş kalsın."}, "Yükleme takılmaları azalır."))
	k("whea", "Sistem", uyari10, sabitOneri("Kararsız donanım ayarını bul", []string{
		"BIOS'ta EXPO/XMP açıksa bir alt hız profiliyle (ör. 6000 yerine 5600) dene.",
		"İşlemci/ekran kartı hız aşırtması veya düşük voltaj (undervolt) varsa kapat."}, "Ani donma/çökme ve görünmeyen hatalar gider."))
	k("ani_kapanma", "Sistem", uyari5, sabitOneri("Beklenmedik kapanmaların sebebini araştır", []string{
		"Oyunda kapanıyorsa güç kaynağını ve ısınmayı kontrol et.",
		"Hız aşırtma ve EXPO/XMP'yi geçici olarak kapatıp dene."}, "Çökme ve veri bozulması önlenir."))
	k("whea_pcie", "Ekran kartı", uyari8, sabitOneri("Ekran kartı ve SSD bağlantısını kontrol et", []string{
		"Ekran kartını çıkarıp yuvayı temizle, tam oturt (kilit tık diye kapanmalı).",
		"Riser kablo varsa çıkarıp doğrudan tak; BIOS'ta PCIe hızını 'Auto' yap."}, "Çökme ve takılma riskini azaltır."))
	k("whea_bellek", "RAM", sorun20, sabitOneri("RAM'i test et", []string{
		"BIOS'ta EXPO/XMP'yi kapat; Windows'ta 'Windows Bellek Tanılama' (mdsched) aracını çalıştır.",
		"Hata çıkarsa modülleri tek tek deneyerek arızalı olanı bul."}, "Ani donma/çökme ve görünmeyen hatalar gider."))
	k("sorunlu_aygit", "Sistem", sorun15, sabitOneri("Sorunlu aygıtların sürücüsünü kur", []string{
		"Başlat'a sağ tık → Aygıt Yöneticisi; sarı ünlemli aygıtlara sağ tık → Sürücüyü güncelleştir.",
		"Bulunamazsa anakart (masaüstü) ya da dizüstü üreticisinin destek sayfasından o aygıtın sürücüsünü indir."}, "Eksik/hatalı sürücü takılma, ses/ağ sorunu ve kararsızlık yapabilir."))
	k("surucu_eski", "Sistem", bilgi2, nil)

	// Akıcılık
	k("belirsiz", "Akıcılık", uyari8, sabitOneri("FPS sınırlarını ve V-Sync'i kontrol et", []string{
		"Oyun içi FPS sınırı, V-Sync ve NVIDIA Denetim Masası'ndaki 'Maksimum kare hızı' ayarını kontrol et.",
		"Bu programla aynı oyunda yeniden kayıt al ve karşılaştır."}, "FPS'in neden tavan yapamadığını netleştirir."))
	k("dusuk_cok", "Akıcılık", sorun25, nil)
	k("dusuk_biraz", "Akıcılık", uyari10, nil)
	k("takilma", "Akıcılık", map[string]int{"sorun": 20, "uyari": 8}, nil)
	k("mikro", "Akıcılık", uyari10, sabitOneri("FPS sınırı koy", []string{
		"Oyun içi FPS sınırını monitörün Hz'inin biraz altına (ör. 165 Hz için 160) ayarla.",
		"Oyun öncesi arka plan programlarını kapat."}, "Takılmalarda ve yüklemelerde belirgin iyileşme."))
	k("fps_sinir_dusuk", "Akıcılık", uyari8, sabitOneri("FPS sınırını monitörün Hz'ine eşitle ya da üstüne çıkar", []string{
		"Oyun içi FPS sınırını en az monitörün yenileme hızına (raporun Sistem sekmesinde) ayarla."}, "Ekranda görünen akıcılık artar."))
}

// ---------- Puanlama ----------
var katSirasi = []string{"Akıcılık", "İşlemci", "Ekran kartı", "RAM", "Sistem"}

func puanla(r *rapor) {
	ceza := map[string]int{}
	for _, k := range katSirasi {
		ceza[k] = 0
	}
	type aday struct {
		o    oneri
		ceza int
	}
	var adaylar []aday
	goruldu := map[string]bool{}
	for _, b := range r.Bulgular {
		kr, ok := kurallar[b.Kod]
		if !ok {
			continue
		}
		c := kr.ceza[b.Seviye]
		// Tek kanal ve aynı kanal birlikte çıkmaz; ikisi de varsa bir kez say
		if b.Kod == "ram_ayni_kanal" && goruldu["ram_tek_kanal"] {
			continue
		}
		goruldu[b.Kod] = true
		ceza[kr.kat] += c
		if c <= 0 || kr.oneri == nil || (b.Seviye != "sorun" && b.Seviye != "uyari" && b.Seviye != "bilgi") {
			continue
		}
		o := kr.oneri(r)
		if o == nil {
			continue
		}
		switch {
		case c >= 20:
			o.Oncelik = "Yüksek"
		case c >= 8:
			o.Oncelik = "Orta"
		default:
			o.Oncelik = "Düşük"
		}
		adaylar = append(adaylar, aday{*o, c})
	}
	// Akıcılık sorunlarının asıl sebebi bulunduysa (tek kanal RAM, işlemci darboğazı...) öneri o olur;
	// sebep bulunamadıysa genel akıcılık önerisi
	if (goruldu["dusuk_cok"] || goruldu["dusuk_biraz"] || goruldu["takilma"]) && len(adaylar) == 0 {
		adaylar = append(adaylar, aday{oneri{Baslik: "FPS sınırı koy", Oncelik: "Orta", Adimlar: []string{
			"Oyun içi FPS sınırını monitörün Hz'inin biraz altına ayarla.",
			"Oyun öncesi tarayıcıyı, Discord'un video/yayın özelliklerini ve gereksiz programları kapat."}, Etki: "Takılmalar azalır."}, 8})
	}
	sort.SliceStable(adaylar, func(i, j int) bool { return adaylar[i].ceza > adaylar[j].ceza })
	baslik := map[string]bool{}
	for _, a := range adaylar {
		if baslik[a.o.Baslik] {
			continue
		}
		baslik[a.o.Baslik] = true
		r.Oneriler = append(r.Oneriler, a.o)
	}
	top, enAz := 0.0, 100
	for _, k := range katSirasi {
		p := max(0, 100-ceza[k])
		r.Kategoriler = append(r.Kategoriler, kategori{k, p})
		top += float64(p)
		enAz = min(enAz, p)
	}
	// Genel puan: ortalama ve en zayıf kategori birlikte (tek bir ağır sorun puanı belirgin düşürsün)
	r.Puan = int(math.Round(0.6*top/float64(len(katSirasi)) + 0.4*float64(enAz)))
	switch {
	case r.Puan >= 90:
		r.Not = "Mükemmel"
	case r.Puan >= 75:
		r.Not = "İyi"
	case r.Puan >= 60:
		r.Not = "Orta"
	case r.Puan >= 40:
		r.Not = "Zayıf"
	default:
		r.Not = "Kötü"
	}
}
