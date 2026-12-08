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

// İşlemci sınıfı 1 (eski) - 5 (X3D); oyun performansına göre kaba sınıf
func cpuSinifi(ad string) int {
	a := strings.ToUpper(ad)
	m := func(d string) bool { return regexp.MustCompile(d).MatchString(a) }
	s := 1
	switch {
	case m(`X3D`):
		s = 5
		if m(`5\d{3}X3D`) {
			s = 4
		}
	case m(`RYZEN AI`): // Ryzen AI 300 / AI Max (Zen 5 dizüstü)
		s = 4
	case m(`RYZEN Z[12]`), m(`THREADRIPPER`):
		s = 3
	case m(`I[3579]-1[234]\d{2}[UP]\b`): // 12-14. nesil ince dizüstü (1255U, 1360P...)
		s = 3
	case m(`I[3579]-1[34]\d{3}`):
		s = 4
		if m(`I3-|I5-1[34][45]00|1[34]\d{3}H\b`) {
			s = 3
		}
	case m(`ULTRA [579] 2\d{2}`):
		s = 4
	case m(`I[79]-12\d{3}(K|KF|KS|HX)\b`):
		s = 4
	case m(`I[3579]-12\d{3}`), m(`ULTRA [579] 1\d{2}`):
		s = 3
	case m(`I[3579]-1[01]\d{3}`), m(`I[579]-[89]\d{3}`):
		s = 2
	default:
		// Ryzen: 1. hane seri; dizüstü 7000/8000'de 3. hane mimari (4 = Zen 4, 3 = Zen 3+, 2 = Zen 2)
		if g := regexp.MustCompile(`RYZEN\s+\d\s+(?:PRO\s+)?(\d)\d(\d)\d`).FindStringSubmatch(a); g != nil {
			seri, mimari := g[1], g[2]
			mobil := m(`RYZEN.*\d{4}(HX|HS|H|U)\b`)
			switch {
			case seri == "9":
				s = 4
			case (seri == "7" || seri == "8") && mobil:
				s = map[string]int{"4": 4, "5": 4, "3": 3, "2": 2}[mimari]
				if s == 0 {
					s = 3
				}
			case seri == "7":
				s = 4
			case seri == "8", seri == "5", seri == "6":
				s = 3
			case seri == "4", seri == "3":
				s = 2
			}
		}
	}
	// Düşük güçlü (U / V) dizüstü işlemciler bir alt sınıf
	if s > 1 && (m(`\d{3,4}[UP]\b`) || m(`ULTRA [579] \d{3}V\b`)) {
		s--
	}
	return s
}

// Ekran kartı sınıfı 1 (zayıf/bilinmiyor) - 6 (RTX 5090/4090). Dizüstü kartlar kendi tablosundan
// (aynı adlı masaüstü kartın 1-2 sınıf altı: güç sınırı çok daha düşük)
func gpuSinifi(ad string) int {
	a := strings.ToUpper(ad)
	dizustu := strings.Contains(a, "LAPTOP") || strings.Contains(a, "MOBILE") || strings.Contains(a, "MAX-Q")
	tablo := []struct {
		desen string
		sinif int
	}{
		{`RTX ?(5090|4090)`, 6},
		{`RTX ?(5080|4080)|RX ?7900 ?XTX`, 5},
		{`RTX ?(5070 ?TI|4070 ?(TI|SUPER)|3090|3080 ?TI)|RX ?(7900 ?(XT|GRE)|9070|69[05]0)`, 4},
		{`RTX ?(5070|4070|3080|3070 ?TI|5060 ?TI|4060 ?TI)|RX ?(7800|7700|9060|6800|6750)`, 3},
		{`RTX ?(5060|4060|3070|3060|20[678]0)|GTX ?1080 ?TI|RX ?(7600|6700|6650|6600|5700)|ARC.*(B5[78]0|A7[57]0)`, 2},
	}
	if dizustu {
		tablo = []struct {
			desen string
			sinif int
		}{
			{`RTX ?5090`, 5},
			{`RTX ?(5080|4090)`, 4},
			{`RTX ?(5070 ?TI|4080|3080 ?TI)`, 3},
			{`RTX ?(5070|4070|5060|4060|3080|3070|3060)`, 2},
		}
	}
	for _, x := range tablo {
		if regexp.MustCompile(x.desen).MatchString(a) {
			return x.sinif
		}
	}
	return 1
}

// Oyunlar: 1080p orta ayarda işlemci sınıfına (1-5) ve ekran kartı sınıfına (1-6) göre kaba ortalama FPS
var oyunlar = map[string]struct {
	ad  string
	cpu [5]float64
	gpu [6]float64
}{
	"league of legends":             {"League of Legends", [5]float64{100, 150, 220, 280, 380}, [6]float64{200, 350, 500, 600, 650, 700}},
	"valorant-win64-shipping":       {"Valorant", [5]float64{150, 220, 320, 420, 550}, [6]float64{200, 350, 450, 550, 650, 700}},
	"cs2":                           {"Counter-Strike 2", [5]float64{120, 180, 260, 350, 450}, [6]float64{120, 220, 320, 420, 500, 550}},
	"fortniteclient-win64-shipping": {"Fortnite", [5]float64{100, 140, 190, 240, 300}, [6]float64{80, 140, 190, 240, 290, 330}},
	"r5apex":                        {"Apex Legends", [5]float64{100, 140, 180, 220, 260}, [6]float64{90, 150, 200, 240, 280, 300}},
	"r5apex_dx12":                   {"Apex Legends", [5]float64{100, 140, 180, 220, 260}, [6]float64{90, 150, 200, 240, 280, 300}},
	"tslgame":                       {"PUBG", [5]float64{90, 120, 160, 200, 240}, [6]float64{120, 220, 300, 360, 420, 460}},
	"overwatch":                     {"Overwatch 2", [5]float64{150, 220, 300, 380, 450}, [6]float64{140, 240, 320, 400, 500, 600}},
	"rocketleague":                  {"Rocket League", [5]float64{200, 300, 400, 500, 600}, [6]float64{250, 400, 600, 700, 800, 900}},
	"gta5":                          {"GTA V", [5]float64{70, 100, 130, 160, 180}, [6]float64{80, 120, 150, 170, 180, 185}},
	"gta5_enhanced":                 {"GTA V", [5]float64{70, 100, 130, 160, 180}, [6]float64{70, 110, 140, 160, 175, 185}},
	"cod":                           {"Call of Duty", [5]float64{90, 120, 160, 200, 240}, [6]float64{70, 110, 150, 190, 230, 260}},
	"marvel-win64-shipping":         {"Marvel Rivals", [5]float64{80, 110, 140, 170, 200}, [6]float64{60, 90, 120, 150, 180, 210}},
	"dota2":                         {"Dota 2", [5]float64{100, 150, 200, 250, 300}, [6]float64{120, 200, 260, 300, 330, 350}},
}

func kisalt(ad string) string {
	for _, x := range []string{"(R)", "(TM)", "NVIDIA GeForce ", "Intel ", "AMD ", " Processor", "Core ", " 6-Core", " 8-Core", " 12-Core", " 16-Core"} {
		ad = strings.ReplaceAll(ad, x, "")
	}
	if i := strings.Index(ad, " CPU @"); i > 0 {
		ad = ad[:i]
	}
	if i := strings.Index(ad, " w/"); i > 0 {
		ad = ad[:i]
	}
	return strings.Join(strings.Fields(ad), " ")
}

// Bu oyunda bu sistemden beklenen FPS aralığı.
// darbogaz: ölçülen darboğaz ("işlemci", "ekran kartı" ya da ""); sinirVar/sinir: oyunun FPS sınırı.
func beklentiHesapla(r *rapor, s map[string]any, sinirVar bool, sinir, monHz float64, tekKanal bool, darbogaz string) {
	b := &beklenti{Durum: "bilinmiyor", Olculen: math.Round(r.FPSOrt)}
	r.Beklenti = b
	v, ok := oyunlar[strings.ToLower(r.Oyun)]
	b.Oyun = r.Oyun
	if !ok {
		b.Baslik = "Bu oyun için hazır karşılaştırma yok"
		b.Aciklama = "Karşılaştırma tablosunda olmayan bir oyun. Değerlendirme yine de darboğaz ve akıcılık bulgularına göre yapıldı."
		return
	}
	b.Oyun = v.ad
	gpuAd, _ := s["gpu"].(string)
	cpuAd := ""
	if c, ok := s["cpu"].(map[string]any); ok {
		cpuAd, _ = c["ad"].(string)
	}
	if gpuAd == "" || cpuAd == "" {
		b.Baslik = "Donanım okunamadı, karşılaştırma yapılamadı"
		return
	}
	cs, gs := cpuSinifi(cpuAd), gpuSinifi(gpuAd)
	gen, yuk := sayi(s["ekranGen"]), sayi(s["ekranYuk"])
	kalite, ayarAd := -1.0, ""
	if a, ok := s["oyunAyar"].(map[string]any); ok {
		if g := sayi(a["gen"]); g > 0 {
			gen, yuk = g, sayi(a["yuk"])
		}
		if k, ok := a["kalite"].(float64); ok {
			kalite = k
			kAd, _ := a["kaliteAd"].(string)
			ayarAd = kAd + " grafik ayarları"
		}
	}
	if gen <= 0 {
		gen, yuk = 1920, 1080
	}
	b.Cozunurluk = fmt.Sprintf("%.0f×%.0f", gen, yuk)
	if ayarAd == "" {
		ayarAd = "ayarlar okunamadı, orta ayar varsayıldı"
	}
	b.Ayar = ayarAd
	cFPS := v.cpu[cs-1]
	gFPS := v.gpu[gs-1] / math.Pow(gen*yuk/2073600, 0.8)
	if kalite >= 0 {
		gFPS *= 1.35 - kalite*0.6
	}
	bek := min(cFPS, gFPS)
	b.Sinirlayan = "işlemci"
	if cFPS > gFPS {
		b.Sinirlayan = "ekran kartı"
	}
	if darbogaz == "işlemci" {
		b.Sinirlayan = "işlemci (ölçüldü)"
		bek = cFPS
	} else if darbogaz == "ekran kartı" {
		b.Sinirlayan = "ekran kartı (ölçüldü)"
		bek = gFPS
	}
	b.Alt = math.Round(bek*0.8/5) * 5
	b.Ust = math.Round(bek*1.2/5) * 5
	sistem := fmt.Sprintf("%s + %s", kisalt(cpuAd), kisalt(gpuAd))
	tekKanalNot := ""
	if tekKanal && b.Sinirlayan == "işlemci" {
		tekKanalNot = " Tek kanal RAM işlemcinin verebileceği FPS'i doğrudan düşürür; bu farkın en olası sebebi o."
	}
	switch {
	case sinirVar && b.Alt > sinir:
		b.Durum = "sinirli"
		b.Baslik = fmt.Sprintf("FPS %.0f'de sınırlı; bu sistem yaklaşık %.0f-%.0f verebilir", sinir, b.Alt, b.Ust)
		b.Aciklama = fmt.Sprintf("%s ile %s, %s çözünürlükte (%s) genelde %.0f-%.0f FPS verir. FPS sınırı isteyerek konduysa sorun değil.", sistem, v.ad, b.Cozunurluk, ayarAd, b.Alt, b.Ust)
		if monHz > 0 && monHz-5 > sinir {
			b.Aciklama += fmt.Sprintf(" Ama sınır monitörün %.0f Hz'inin altında: en azından %.0f'e çıkarmak görüntüyü akıcılaştırır.", monHz, monHz)
		}
	case r.FPSOrt >= b.Ust:
		b.Durum = "iyi"
		b.Baslik = "Bu sistem için beklenenden iyi"
		b.Aciklama = fmt.Sprintf("%s ile %s, %s çözünürlükte (%s) genelde %.0f-%.0f FPS verir; ölçülen ortalama %.0f.", sistem, v.ad, b.Cozunurluk, ayarAd, b.Alt, b.Ust, r.FPSOrt)
	case r.FPSOrt >= b.Alt || (sinirVar && sinir >= b.Alt):
		b.Durum = "normal"
		b.Baslik = "Bu sistem için normal"
		b.Aciklama = fmt.Sprintf("%s ile %s, %s çözünürlükte (%s) genelde %.0f-%.0f FPS verir; ölçülen ortalama %.0f.", sistem, v.ad, b.Cozunurluk, ayarAd, b.Alt, b.Ust, r.FPSOrt)
	case r.FPSOrt >= b.Alt*0.75:
		b.Durum = "biraz_dusuk"
		b.Baslik = "Bu sistem için biraz düşük"
		b.Aciklama = fmt.Sprintf("%s ile %s, %s çözünürlükte (%s) genelde %.0f-%.0f FPS verir; ölçülen ortalama %.0f, alt sınırın %%%.0f altında. Aşağıdaki önerileri uygulayınca beklenen aralığa yaklaşmalı.%s", sistem, v.ad, b.Cozunurluk, ayarAd, b.Alt, b.Ust, r.FPSOrt, (1-r.FPSOrt/b.Alt)*100, tekKanalNot)
	default:
		b.Durum = "dusuk"
		b.Baslik = "Bu sistem için düşük"
		b.Aciklama = fmt.Sprintf("%s ile %s, %s çözünürlükte (%s) genelde %.0f-%.0f FPS verir; ölçülen ortalama %.0f, yani belirgin şekilde altında. Bir şey performansı tutuyor: önce aşağıdaki yüksek öncelikli önerilere bak.%s", sistem, v.ad, b.Cozunurluk, ayarAd, b.Alt, b.Ust, r.FPSOrt, tekKanalNot)
	}
	b.Aciklama += " (Aralık kaba bir tahmindir; harita, yama ve sahneye göre değişir.)"
}

// ---------- Öneri tablosu ----------
// Her bulgu kodu: kategorisi, seviyeye göre ceza puanı ve "ne yapmalı" önerisi
type kural struct {
	kat   string
	ceza  map[string]int // seviye → puan kesintisi
	oneri func(r *rapor, s map[string]any) oneri
}

func sabitOneri(baslik string, adimlar []string, etki string) func(*rapor, map[string]any) oneri {
	return func(*rapor, map[string]any) oneri { return oneri{Baslik: baslik, Adimlar: adimlar, Etki: etki} }
}

// Tek modül takılıysa: aynısından ikinci bir modül
func ikinciRAMOnerisi(r *rapor, s map[string]any) oneri {
	ad := ""
	if l, ok := s["ram"].([]any); ok && len(l) == 1 {
		m, _ := l[0].(map[string]any)
		ad = strings.TrimSpace(fmt.Sprintf("%v %v (%v GB)", m["uretici"], m["model"], m["gb"]))
	}
	ek := map[bool]string{false: "", true: ": " + ad}
	yuvaAdimi := "Bilgisayarı kapat, fişi çek. İki modülü anakart kılavuzunun 'iki modül' için gösterdiği yuvalara tak (masaüstü anakartların çoğunda A2 + B2; kılavuzdan kontrol et)."
	if int(sayi(s["yuvaSayisi"])) == 2 {
		yuvaAdimi = "Bilgisayarı kapat, fişi çek (dizüstünde pili de devreden çıkar). Yeni modülü boştaki yuvaya tak: iki yuvalı kartlarda her yuva ayrı kanaldadır."
	}
	return oneri{Baslik: "İkinci RAM modülünü tak (çift kanal)", Adimlar: []string{
		"Takılı modülün aynısından ikinci bir modül al" + ek[ad != ""] + ". Farklı model alınacaksa aynı hız ve boyutta olsun.",
		yuvaAdimi,
		"İlk açılış RAM eğitimi yüzünden 1-2 dakika siyah ekranda kalabilir, bekle. Sonra BIOS'ta EXPO/XMP'yi tekrar aç.",
		"Bu programla aynı oyunda yeniden kayıt al ve karşılaştır.",
	}, Etki: "En büyük kazanç. İşlemcinin sınırladığı oyunlarda genelde %10-25 daha fazla FPS; %1 düşük ve takılmalarda daha da büyük iyileşme."}
}

var kurallar = map[string]kural{
	"ram_tek_kanal":         {"RAM", map[string]int{"sorun": 30}, ikinciRAMOnerisi},
	"ram_tek_kanal_yuvasiz": {"RAM", map[string]int{"uyari": 15}, nil},
	"bosta_cpu":             {"Sistem", map[string]int{"uyari": 10}, sabitOneri("Boştaki işlemci yükünün kaynağını bul", []string{"Görev Yöneticisi (Ctrl+Shift+Esc) → İşlemler → CPU sütununa göre sırala: en üsttekine bak.", "Tanımadığın ya da gereksiz bir programsa kapat / kaldır; Windows Update ya da antivirüs ise bitmesini bekle."}, "Oyunda işlemciye daha çok yer kalır, %1 düşük FPS iyileşir.")},
	"bosta_gpu":             {"Ekran kartı", map[string]int{"uyari": 8}, sabitOneri("Boşta ekran kartını kullanan programı bul", []string{"Görev Yöneticisi → İşlemler → GPU sütununa göre sırala.", "Canlı duvar kâğıdı, tarayıcıda açık video ya da tanımadığın bir program varsa kapat."}, "Oyunda ekran kartının tamamı oyuna kalır.")},
	"ram_bant_dusuk":        {"RAM", map[string]int{"uyari": 10}, nil},
	"ram_ayni_kanal":        {"RAM", map[string]int{"sorun": 25}, sabitOneri("RAM'leri doğru yuvalara taşı", []string{"Anakart kılavuzunda 'iki modül takılacaksa' yazan yuvaları bul (genelde A2 + B2).", "Modülleri o yuvalara taşı, BIOS'ta EXPO/XMP'yi kontrol et."}, "Tek kanaldan çift kanala geçiş: %10-25 FPS ve belirgin akıcılık.")},
	"ram_karisik":           {"RAM", map[string]int{"uyari": 8}, sabitOneri("RAM'leri eşleşen setle değiştir", []string{"Farklı modüller birlikte en yavaşın hızına iner ve EXPO/XMP'de kararsız olabilir. İleride aynı model iki modüllü set tercih et."}, "Kararlılık ve EXPO/XMP hızına çıkabilme.")},
	"ram_yavas":             {"RAM", map[string]int{"uyari": 15}, sabitOneri("BIOS'ta EXPO / XMP'yi aç", []string{"Açılışta Del (ya da F2) ile BIOS'a gir.", "Memory / AI Tweaker / OC menüsünde EXPO (AMD) ya da XMP (Intel) profilini 'Profile 1' yap.", "Kaydet ve çık (F10). Açılış 1-2 dk sürebilir."}, "İşlemcinin sınırladığı oyunlarda %5-15 FPS.")},
	"ram_az":                {"RAM", map[string]int{"uyari": 15}, sabitOneri("RAM'i en az 16 GB yap", []string{"Çift kanal kalacak şekilde 2×8 ya da 2×16 GB'a çık."}, "Takılmalarda ve yüklemelerde belirgin iyileşme.")},
	"ram_yetmiyor":          {"RAM", map[string]int{"sorun": 20}, sabitOneri("Oyun sırasında RAM'i boşalt", []string{"Oyun öncesi tarayıcıyı, Discord'un video/yayın özelliklerini ve gereksiz programları kapat.", "Sorun sürerse RAM'i artır."}, "Takılmalar azalır.")},
	"ram_sinirda":           {"RAM", map[string]int{"uyari": 5}, nil},
	"commit":                {"RAM", map[string]int{"uyari": 8}, sabitOneri("Sayfa dosyasını sistem yönetsin", []string{"Denetim Masası → Sistem → Gelişmiş sistem ayarları → Performans Ayarlar → Gelişmiş → Sanal bellek → 'Tüm sürücüler için... otomatik yönet' işaretli olsun."}, "Çökme ve takılma riskini azaltır.")},
	"monitor_hz":            {"Sistem", map[string]int{"uyari": 15}, sabitOneri("Monitörü en yüksek yenileme hızına al", []string{"Ayarlar → Sistem → Ekran → Gelişmiş ekran → Yenileme hızı → en yüksek değer.", "Listede düşük değerler varsa kablo yetersiz olabilir: DisplayPort kablosu kullan ve ekran kartına tak."}, "Ekranda görünen akıcılık 2-3 kat artabilir.")},
	"guc_plani":             {"Sistem", map[string]int{"uyari": 10}, sabitOneri("Güç planını Dengeli / Yüksek performans yap", []string{"Denetim Masası → Güç Seçenekleri → Dengeli ya da Yüksek performans."}, "İşlemci kısılmadan çalışır.")},
	"c_dolu":                {"Sistem", map[string]int{"uyari": 8}, sabitOneri("C: diskinde yer aç", []string{"Ayarlar → Sistem → Depolama → Geçici dosyalar'ı temizle; kullanılmayan oyunları başka diske taşı. En az 30-50 GB boş kalsın."}, "Takılma ve yükleme sorunlarını azaltır.")},
	"oyun_hdd":              {"Sistem", map[string]int{"sorun": 15}, sabitOneri("Oyunu SSD'ye taşı", []string{"Steam/Epic/Riot başlatıcısındaki 'taşı' özelliğiyle ya da yeniden kurarak oyunu SSD'ye al."}, "Yükleme takılmaları büyük ölçüde gider.")},
	"oyun_usb":              {"Sistem", map[string]int{"uyari": 8}, sabitOneri("Oyunu dahili diske taşı", []string{"Oyunu bilgisayarın içindeki SSD'ye kur."}, "Yükleme takılmaları azalır.")},
	"pil":                   {"Sistem", map[string]int{"uyari": 10}, sabitOneri("Prize takılıyken oyna", []string{"Şarj aletini tak; pilde Windows işlemci ve ekran kartını kısar."}, "Dizüstünde FPS genelde %30-50 artar.")},
	"bios_eski":             {"Sistem", map[string]int{"sorun": 15, "uyari": 6, "bilgi": 1}, sabitOneri("BIOS'u güncelle", []string{"Anakartın tam modelini bul (raporun Sistem sekmesinde yazıyor).", "Üreticinin sitesinden (ASUS/MSI/Gigabyte/ASRock) en son BIOS'u indir, kılavuzdaki USB ile güncelleme (Q-Flash / EZ Flash / M-Flash) adımlarını izle. Güncelleme sırasında elektrik kesilmemeli.", "Güncelleme sonrası BIOS ayarları sıfırlanır: EXPO/XMP'yi tekrar aç."}, "AMD'de fTPM donmalarını giderir, RAM uyumu ve kararlılık artar.")},
	"rebar":                 {"Ekran kartı", map[string]int{"uyari": 8, "sorun": 25}, sabitOneri("Resizable BAR'ı aç", []string{"BIOS'ta 'Above 4G Decoding' → Enabled, 'Re-Size BAR Support' → Enabled (AMD'de 'Smart Access Memory'). CSM kapalı olmalı.", "NVIDIA Uygulaması/Denetim Masası → Sistem Bilgisi'nde 'Resizable BAR: Evet' görünmeli."}, "Birçok oyunda %0-10 FPS.")},
	"hags":                  {"Sistem", map[string]int{"bilgi": 2}, sabitOneri("Donanım hızlandırmalı GPU zamanlamasını aç", []string{"Ayarlar → Sistem → Ekran → Grafik → Varsayılan grafik ayarlarını değiştir → aç, yeniden başlat."}, "Küçük; bazı oyunlarda gecikme azalır.")},
	"oyun_modu":             {"Sistem", map[string]int{"bilgi": 2}, sabitOneri("Windows Oyun Modu'nu aç", []string{"Ayarlar → Oyun → Oyun Modu → Açık."}, "Küçük; arka plan işleri oyunda kısılır.")},
	"arka_plan":             {"Sistem", map[string]int{"uyari": 10}, sabitOneri("Oyun öncesi arka plan programlarını kapat", []string{"Raporun 'arka planda en çok işlemci kullananlar' listesindekileri oyun öncesi kapat (sağ alttaki simgelerden çık).", "Görev Yöneticisi → Başlangıç uygulamaları'ndan gereksizleri devre dışı bırak."}, "İşlemci yükü azalır, %1 düşük FPS iyileşir.")},
	"disk_mesgul":           {"Sistem", map[string]int{"uyari": 8}, sabitOneri("Oyun sırasında disk işlerini durdur", []string{"Steam/Epic indirmelerini, Windows Update'i ve antivirüs taramasını oyun dışına ertele."}, "Takılmalar azalır.")},
	"dpc":                   {"Sistem", map[string]int{"sorun": 20}, sabitOneri("Sürücüleri güncelle (DPC gecikmesi)", []string{"Anakart üreticisinin sitesinden yonga seti (chipset), ağ (LAN/Wi-Fi) ve ses sürücülerini güncelle.", "Sürmezse ücretsiz LatencyMon programıyla hangi sürücünün sorun çıkardığına bak."}, "Periyodik takılmalar gider.")},
	"igpu":                  {"Ekran kartı", map[string]int{"sorun": 60}, sabitOneri("Monitör kablosunu ekran kartına tak", []string{"Kasanın arkasında monitör kablosu üstteki (anakart) çıkışa değil, aşağıdaki yatay ekran kartı çıkışlarına takılı olmalı.", "Ayarlar → Ekran → Grafik'ten oyun için 'Yüksek performans' seç."}, "Çok büyük: FPS kat kat artar.")},
	"gpu_isi":               {"Ekran kartı", map[string]int{"sorun": 20}, sabitOneri("Ekran kartının soğumasını düzelt", []string{"Kasa fanlarının yönünü kontrol et (önden giriş, arkadan/üstten çıkış).", "Kartın fanlarını ve soğutucusunu tozdan temizle; kasa yan kapağı açıkken fark var mı dene."}, "Ekran kartı kısılmadan tam hızda çalışır.")},
	"gpu_sicak":             {"Ekran kartı", map[string]int{"uyari": 6}, nil},
	"gpu_guc_freni":         {"Ekran kartı", map[string]int{"sorun": 25}, sabitOneri("Ekran kartının güç kablosunu kontrol et", []string{"12V-2x6 (16 pin) konnektörü sonuna kadar it, boşluk kalmasın; kablo konnektörün hemen dibinden bükülmesin.", "Ayrı 8 pin kablolar varsa her biri güç kaynağından ayrı kabloyla gelsin (çatallı tek kablo değil).", "Sürerse güç kaynağının gücünü ve kalitesini kontrol et."}, "Kart tam gücüne çıkar; ani düşüşler gider.")},
	"vram_dolu":             {"Ekran kartı", map[string]int{"uyari": 8}, sabitOneri("Doku kalitesini bir kademe düşür", []string{"Oyun grafik ayarlarında doku (texture) kalitesini bir kademe düşür."}, "Takılmalar azalır.")},
	"pcie_genislik":         {"Ekran kartı", map[string]int{"uyari": 12}, sabitOneri("Ekran kartını doğru yuvaya tam oturt", []string{"Kart en üstteki uzun (x16) yuvada olmalı ve tam oturmalı (yuvanın kilidi kapanmalı).", "Dikey montaj/riser kablo varsa onu çıkarıp doğrudan takarak dene."}, "Bant genişliği iki katına çıkar.")},
	"pcie_nesil":            {"Ekran kartı", map[string]int{"uyari": 6}, sabitOneri("BIOS'ta PCIe hızını Auto yap", []string{"BIOS'ta PCIe/PEG Link Speed ayarını 'Auto' ya da en yüksek nesle al."}, "Ekran kartı veri yolu tam hızına çıkar.")},
	"cpu_darbogaz":          {"İşlemci", map[string]int{"sorun": 12}, sabitOneri("İşlemci yükünü azalt", []string{"Oyun içinde işlemciye yük bindiren ayarları düşür (görüş mesafesi, kalabalık/fizik, gölge).", "Arka plan programlarını kapat; RAM çift kanal ve EXPO/XMP açık olsun (bunlar işlemcinin hızını doğrudan etkiler)."}, "Oyuna göre %5-20 FPS.")},
	"cpu_tum_dolu":          {"İşlemci", map[string]int{"sorun": 20}, sabitOneri("İşlemciyi meşgul eden programı bul", []string{"Görev Yöneticisi'ni CPU'ya göre sırala; oyun dışında yük bindireni kapat ya da kaldır.", "Bilmediğin, sürekli yüksek işlemci kullanan bir program varsa virüs taraması yap."}, "Belirgin FPS ve akıcılık artışı.")},
	"cpu_yavas":             {"İşlemci", map[string]int{"sorun": 25}, sabitOneri("İşlemcinin soğutmasını ve güç ayarını kontrol et", []string{"Soğutucunun tam oturduğunu ve fanının döndüğünü kontrol et; termal macun yıllanmışsa yenile.", "BIOS'ta Eco Mode kapalı, güç sınırları (PPT/PL1/PL2) 'Auto' olsun.", "Güç planı Dengeli ya da Yüksek performans olsun."}, "İşlemci tam hızına çıkar; FPS ve %1 düşük artar.")},
	"disk_yavas":            {"Sistem", map[string]int{"uyari": 10}, sabitOneri("Diskin yavaşlama sebebini gider", []string{"Oyunun diskinde en az %10-15 boş alan bırak.", "Oyun sırasında indirme, güncelleme ve antivirüs taramasını durdur.", "Raporun Sistem sekmesinde diskin sıcaklığına ve yıpranmasına bak; sıcaksa SSD soğutucusu tak."}, "Yükleme anlarındaki takılmalar azalır.")},
	"disk_saglik":           {"Sistem", map[string]int{"sorun": 25}, sabitOneri("Diski kontrol ettir / değiştir", []string{"Önemli dosyaları hemen yedekle.", "Üreticinin SSD aracıyla (Samsung Magician, Crucial Storage Executive, Kingston SSD Manager vb.) disk sağlığını kontrol et; arızalıysa garantiye gönder."}, "Veri kaybı önlenir, takılmalar gider.")},
	"disk_hata":             {"Sistem", map[string]int{"sorun": 25}, sabitOneri("Hemen yedek al, diski değiştir", []string{"Önemli dosyaları yedekle.", "Üreticinin SSD aracıyla test et; okuma hatası artıyorsa diski değiştir."}, "Veri kaybı önlenir.")},
	"disk_yipranma":         {"Sistem", map[string]int{"uyari": 8}, sabitOneri("Yıpranmış SSD'yi değiştirmeyi planla", []string{"Yedek al; ömrü %100'e yaklaşmadan yeni SSD'ye geç."}, "Hız ve güvenlik.")},
	"disk_isi":              {"Sistem", map[string]int{"uyari": 8}, sabitOneri("SSD'yi soğut", []string{"Anakartla gelen M.2 soğutucusunu tak (koruyucu bandı sökerek); ekran kartının hemen altındaki yuva en sıcak olanıdır."}, "SSD kendini kısmaz, yükleme takılmaları azalır.")},
	"oyun_disk_dolu":        {"Sistem", map[string]int{"uyari": 8}, sabitOneri("Oyunun diskinde yer aç", []string{"Kullanılmayan oyunları kaldır; diskin en az %10-15'i boş kalsın."}, "SSD hızı geri gelir.")},
	"whea":                  {"Sistem", map[string]int{"uyari": 12}, sabitOneri("Kararsız donanım ayarını bul", []string{"BIOS'ta EXPO/XMP açıksa bir alt hız profiliyle (ör. 6000 yerine 5600) dene.", "İşlemci/ekran kartı hız aşırtması veya düşük voltaj (undervolt) varsa kapat.", "BIOS'u güncelle."}, "Ani donma/çökme ve görünmeyen hatalar gider.")},
	"ani_kapanma":           {"Sistem", map[string]int{"uyari": 10}, sabitOneri("Beklenmedik kapanmaların sebebini araştır", []string{"Oyunda kapanıyorsa güç kaynağını ve ısınmayı kontrol et.", "Hız aşırtma ve EXPO/XMP'yi geçici olarak kapatıp dene."}, "Kararlılık.")},
	"whea_cpu":              {"İşlemci", map[string]int{"sorun": 20, "uyari": 8}, sabitOneri("İşlemci hatalarının sebebini bul", []string{"BIOS'ta EXPO/XMP açıksa bir alt hız profiliyle dene (ör. 6000 → 5600).", "Hız aşırtma, PBO/Curve Optimizer ya da undervolt ayarı varsa varsayılana döndür.", "BIOS'u güncelle. Varsayılan ayarlarda da hata sürüyorsa işlemci garantiye."}, "Ani çökme ve donmalar gider, işlemci korunur.")},
	"whea_pcie":             {"Ekran kartı", map[string]int{"uyari": 10}, sabitOneri("Ekran kartı ve SSD bağlantısını kontrol et", []string{"Ekran kartını çıkarıp yuvayı temizle, tam oturt (kilit tık diye kapanmalı).", "Riser kablo varsa çıkarıp doğrudan tak; BIOS'ta PCIe hızını 'Auto' yap."}, "Takılma ve siyah ekranlar azalır.")},
	"whea_bellek":           {"RAM", map[string]int{"sorun": 25, "uyari": 10}, sabitOneri("RAM'i test et", []string{"BIOS'ta EXPO/XMP'yi kapat; Windows'ta 'Windows Bellek Tanılama' (mdsched) aracını çalıştır.", "Hata çıkarsa modülleri tek tek deneyerek arızalı olanı bul."}, "Çökme ve veri bozulması önlenir.")},
	"gpu_surucu_cokme":      {"Ekran kartı", map[string]int{"sorun": 25, "uyari": 8}, sabitOneri("Ekran kartı çökmelerinin sebebini bul", []string{"Ekran kartında hız aşırtma (Afterburner vb.) varsa sıfırla.", "Sürücüyü DDU ile temizleyip NVIDIA'nın son sürücüsünü temiz kur.", "Güç kablosunu kontrol et (12V konnektör tam oturmalı); sürerse güç kaynağını, en son kartı test ettir."}, "Oyun içi donma/kapanma ve siyah ekranlar gider.")},
	"intel_mikrokod":        {"İşlemci", map[string]int{"sorun": 35}, sabitOneri("BIOS'u hemen güncelle (Intel mikrokod düzeltmesi)", []string{"Anakart üreticisinin sitesinden Intel 0x12B (veya sonrası) mikrokodlu son BIOS'u yükle.", "Oyunlarda çökme zaten başladıysa Intel destekle iletişime geç (uzatılmış garanti)."}, "İşlemcinin kalıcı hasar görmesi önlenir.")},
	"turbo_yok":             {"İşlemci", map[string]int{"uyari": 12}, sabitOneri("İşlemcinin turbo hızını aç", []string{"Denetim Masası → Güç Seçenekleri → Plan ayarları → Gelişmiş → İşlemci güç yönetimi → En yüksek işlemci durumu: %100.", "BIOS'ta Turbo Boost (Intel) / Core Performance Boost (AMD) açık olsun; ThrottleStop gibi sınırlayıcılar kapalı olsun."}, "Tek çekirdek gücü %20-40 artar.")},
	"gpu_saat_dusuk":        {"Ekran kartı", map[string]int{"uyari": 12}, sabitOneri("Ekran kartının tam hızına çıkmasını sağla", []string{"Afterburner vb. programlardaki güç/saat ayarlarını sıfırla.", "Kartta BIOS anahtarı varsa 'Performance/OC' konumunda olsun; güç kablolarını kontrol et."}, "Ekran kartının sınırladığı oyunlarda belirgin FPS.")},
	"gpu_guc_dusuk":         {"Ekran kartı", map[string]int{"uyari": 10}, sabitOneri("Ekran kartının güç sınırını sıfırla", []string{"MSI Afterburner/EVGA Precision gibi programda Power Limit'i %100'e al ya da programı kaldır."}, "Kart tam performansına döner.")},
	"gpu_fan":               {"Ekran kartı", map[string]int{"sorun": 25}, sabitOneri("Ekran kartı fanlarını kontrol et", []string{"Kasayı açıp oyun sırasında fanların döndüğüne bak.", "Fan eğrisini değiştiren program varsa sıfırla; dönmeyen fan varsa kartı servise/garantiye gönder."}, "Kart ısıdan korunur, kısılma biter.")},
	"islemci_durumu":        {"İşlemci", map[string]int{"sorun": 30}, sabitOneri("Windows'un işlemci sınırını kaldır", []string{"Denetim Masası → Güç Seçenekleri → seçili planın yanında 'Plan ayarlarını değiştir' → 'Gelişmiş güç ayarlarını değiştir'.", "İşlemci güç yönetimi → En yüksek işlemci durumu → Pilde ve Prize takılı: %100 → Tamam.", "İşlemci daha çok güç çekeceği için sıcaklık artar; normaldir."}, "Turbo açılır: işlemcinin sınırladığı oyunlarda genelde +%15-30 FPS ve belirgin daha iyi %1 düşük (bir test sisteminde 172 → 211 FPS).")},
	"turbo_kapali":          {"İşlemci", map[string]int{"sorun": 30}, sabitOneri("İşlemci turbo modunu aç", []string{"Yönetici olarak açılan Komut İstemi'nde: powercfg /setacvalueindex SCHEME_CURRENT SUB_PROCESSOR PERFBOOSTMODE 2 ve ardından powercfg /setactive SCHEME_CURRENT"}, "Tek çekirdek hızı %30-60 artar.")},
	"mhz_siniri":            {"İşlemci", map[string]int{"uyari": 15}, sabitOneri("Gizli işlemci hız sınırını kaldır", []string{"Yönetici Komut İstemi'nde: powercfg /setacvalueindex SCHEME_CURRENT SUB_PROCESSOR PROCFREQMAX 0 ve powercfg /setactive SCHEME_CURRENT", "Sınırı koyan programı (ısı sınırlayıcı, ayar aracı) kapat."}, "İşlemci tam hızına çıkar.")},
	"sorunlu_aygit":         {"Sistem", map[string]int{"sorun": 15, "uyari": 6}, sabitOneri("Sorunlu aygıtların sürücüsünü kur", []string{"Başlat'a sağ tık → Aygıt Yöneticisi; sarı ünlemli aygıtlara sağ tık → Sürücüyü güncelleştir.", "Bulunamazsa anakart (masaüstü) ya da dizüstü üreticisinin destek sayfasından o aygıtın sürücüsünü indir."}, "Eksik/hatalı sürücü takılma, ses/ağ sorunu ve kararsızlık yapabilir.")},
	"amd_yonga_yok":         {"Sistem", map[string]int{"uyari": 12}, sabitOneri("AMD yonga seti sürücüsünü kur", []string{"amd.com → Destek → Sürücüler → Yonga Setleri → anakartın yonga seti (ör. AM5 için B650/X670/A620) → indir ve kur.", "Bilgisayarı yeniden başlat."}, "Ryzen'de daha düzgün çekirdek yönetimi, daha az FPS dalgalanması.")},
	"surucu_gpu_eski":       {"Ekran kartı", map[string]int{"uyari": 8}, sabitOneri("Ekran kartı sürücüsünü güncelle", []string{"NVIDIA Uygulaması (ya da AMD Adrenalin) → Sürücüler → güncelle; sorun yaşanıyorsa 'Temiz kurulum' seç."}, "Yeni oyunlarda performans ve kararlılık.")},
	"surucu_eski":           {"Sistem", map[string]int{"bilgi": 2}, nil},
	"cpu_sinirda":           {"İşlemci", map[string]int{"uyari": 8}, nil},
	"belirsiz":              {"Akıcılık", map[string]int{"uyari": 8}, sabitOneri("FPS sınırlarını ve V-Sync'i kontrol et", []string{"Oyun içi FPS sınırı, V-Sync ve NVIDIA Denetim Masası'ndaki 'Maksimum kare hızı' ayarını kontrol et."}, "FPS'in neden tavan yapamadığını netleştirir.")},
	"cpu_isi":               {"İşlemci", map[string]int{"sorun": 15, "uyari": 5}, nil},
	"isi_sinir_kisti":       {"İşlemci", map[string]int{"uyari": 5}, nil},
	"dusuk_cok":             {"Akıcılık", map[string]int{"sorun": 25}, nil},
	"dusuk_biraz":           {"Akıcılık", map[string]int{"uyari": 10}, nil},
	"takilma":               {"Akıcılık", map[string]int{"sorun": 20, "uyari": 8}, nil},
	"mikro":                 {"Akıcılık", map[string]int{"uyari": 10}, sabitOneri("FPS sınırı koy", []string{"Oyunda ya da NVIDIA Denetim Masası → 3D ayarları → Maksimum kare hızı'ndan, normalde ulaşılan FPS'in biraz altında sabit bir sınır koy."}, "Görüntü daha düzgün akar.")},
	"fps_sinir_dusuk":       {"Akıcılık", map[string]int{"uyari": 8}, sabitOneri("FPS sınırını monitörün Hz'ine eşitle ya da üstüne çıkar", []string{"Oyun içi FPS sınırını en az monitörün yenileme hızına (raporun Sistem sekmesinde) ayarla."}, "Ekranda görünen akıcılık artar.")},
}

// ---------- Puanlama ----------
var katSirasi = []string{"Akıcılık", "İşlemci", "Ekran kartı", "RAM", "Sistem"}

func puanla(r *rapor, s map[string]any) {
	puan := map[string]int{}
	for _, k := range katSirasi {
		puan[k] = 100
	}
	cezalar := map[string][]int{}
	goruldu := map[string]bool{}
	for _, b := range r.Bulgular {
		goruldu[b.Kod] = true
	}
	oneriVar := map[string]bool{}
	for _, b := range r.Bulgular {
		kr, ok := kurallar[b.Kod]
		if !ok {
			continue
		}
		c := kr.ceza[b.Seviye]
		// Tek kanal RAM varken işlemci darboğazının asıl sebebi o: ikinci kez cezalandırma
		bastir := b.Kod == "cpu_darbogaz" && (goruldu["ram_tek_kanal"] || goruldu["ram_tek_kanal_yuvasiz"] || goruldu["ram_ayni_kanal"])
		puan[kr.kat] -= c
		if c > 0 && !bastir {
			cezalar[kr.kat] = append(cezalar[kr.kat], c)
		}
		if kr.oneri == nil || c <= 0 || oneriVar[b.Kod] {
			continue
		}
		oneriVar[b.Kod] = true
		o := kr.oneri(r, s)
		switch {
		case c >= 20:
			o.Oncelik = "Yüksek"
		case c >= 8:
			o.Oncelik = "Orta"
		default:
			o.Oncelik = "Düşük"
		}
		o.agirlik = c
		r.Oneriler = append(r.Oneriler, o)
	}
	if r.Beklenti != nil {
		switch r.Beklenti.Durum {
		case "dusuk":
			puan["Akıcılık"] -= 25
			cezalar["Akıcılık"] = append(cezalar["Akıcılık"], 25)
		case "biraz_dusuk":
			puan["Akıcılık"] -= 10
			cezalar["Akıcılık"] = append(cezalar["Akıcılık"], 10)
		}
	}
	sort.SliceStable(r.Oneriler, func(i, j int) bool { return r.Oneriler[i].agirlik > r.Oneriler[j].agirlik })
	for _, k := range katSirasi {
		r.Kategoriler = append(r.Kategoriler, kategori{k, max(0, puan[k])})
	}
	// Genel puan: her kategorinin en büyük cezası tam, diğerleri %40 sayılır (kategori başına en çok 70); kategoriler çarpılarak birleşir.
	// Akıcılık ölçülen deneyimdir ve tam ağırlıkta sayılır; diğer kategoriler (donanım/ayar bulguları) %60 ağırlıkta:
	// bunların asıl etkisi zaten Akıcılık'a (FPS, %1 düşük, takılma) yansıyor, tam sayılınca aynı sorun iki kez düşülüyordu
	// (ör. 240 Hz'de 220 FPS, takılmasız bir sistem tek RAM + bir çökme yüzünden "Zayıf" çıkıyordu).
	carpan := 1.0
	for k, l := range cezalar {
		sort.Sort(sort.Reverse(sort.IntSlice(l)))
		t := float64(l[0])
		for _, c := range l[1:] {
			t += float64(c) * 0.4
		}
		t = min(70, t)
		if k != "Akıcılık" {
			t *= 0.6
		}
		carpan *= 1 - t/100
	}
	r.Puan = int(math.Round(100 * carpan))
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
