//go:build windows

package main

// Soğutma sağlığı: termal macun zamanla "pump-out" yapınca aynı güçte işlemci daha sıcak çalışır.
// Bunu ölçmek için ek yük üretmeden, zaten alınan ölçümlerden (özet ekranı / pencere açıkken her sn)
// "sabit yük" anlarını toplar: prizde, aynı modda, işlemci gücü 60 sn boyunca hafif (~30 W) ya da
// oyun (~50 W) bandında ve neredeyse sabitken. O anki sıcaklık banda göre düzeltilip (≈1,2 °C/W) günlük
// kovalara eklenir. Macun yenilendikten sonraki ilk 7 günün ortalaması "temel" olur; son 7 gün
// temelden ve geçen aydan belirgin sıcaksa uyarır. Dosya: %LOCALAPPDATA%\SlayerControlCenter\sogutma.json

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

type sogutmaKova struct {
	N      int     `json:"n"`
	TopT   float64 `json:"t"`             // düzeltilmiş sıcaklıkların toplamı
	TopFan float64 `json:"fan"`           // fan 1 devirlerinin toplamı
	MaxMHz int     `json:"mhz,omitempty"` // bu ölçümlerde işlemcinin çıktığı en yüksek hız (ortalama çekirdek, MHz)
}

type sogutmaVeri struct {
	Surum int                                `json:"surum,omitempty"` // veri biçimi: 1 = boşta bandı düzeltmesiz
	Temel string                             `json:"temel"`           // temel ölçüm bu günden başlar (macun yenilenince sıfırlanır)
	Gun   map[string]map[string]*sogutmaKova `json:"gun"`             // "2026-12-08" → "performans|30" → kova
}

var (
	sgMu    sync.Mutex
	sgVeri  sogutmaVeri
	sgKirli bool
)

// bant merkezi (W) → kabul aralığı
// Boşta bandında (merkez 15) watt düzeltmesi yapılmaz: 8–22 W arasında sıcaklık güçle orantılı değişmiyor
// (kullanıcı 12–17 W'ta hep ~55 °C görüyor), 1,2 °C/W boşta değeri şişiriyordu. Yük bantlarında düzeltme sürer.
var sogutmaBantlari = []struct{ merkez, alt, ust float64 }{
	{15, 8, 22},  // boşta (12–20 W arası oynuyor)
	{30, 24, 36}, // hafif yük
	{50, 42, 58}, // oyun
}

// Ekran kartı (anahtarda "G" önekiyle): boşta ~15 W
var sogutmaGPUBantlari = []struct{ merkez, alt, ust float64 }{
	{15, 10, 20},
}

type sgSeri struct {
	w, t []float64
	mhz  []int
	mod  string
}

// 60 sn (6 ölçüm) boyunca aynı modda ve güç ±4 W içinde sabitse bandına göre kaydet
func (s *sgSeri) ekle(mod string, w, t, fan float64, mhz int, bantlar []struct{ merkez, alt, ust float64 }, onek string) {
	if mod != s.mod || w <= 0 || t < 20 || t > 105 {
		s.w, s.t, s.mhz, s.mod = s.w[:0], s.t[:0], s.mhz[:0], mod
		if w <= 0 || t < 20 || t > 105 {
			return
		}
	}
	s.w, s.t, s.mhz = append(s.w, w), append(s.t, t), append(s.mhz, mhz)
	if len(s.w) > 6 {
		s.w, s.t, s.mhz = s.w[1:], s.t[1:], s.mhz[1:]
	}
	if len(s.w) < 6 {
		return
	}
	enAz, enCok := s.w[0], s.w[0]
	for _, x := range s.w {
		enAz, enCok = math.Min(enAz, x), math.Max(enCok, x)
	}
	// yük bantlarında güç ±4 W sabit olmalı; boşta bandında güç sürekli 10–17 W arası oynadığından
	// bu şart ölçümü neredeyse hiç kaydettirmiyordu, orada 6 ölçümün de bant içinde olması yeterli
	if enCok-enAz > 4 && !(enAz >= bantlar[0].alt && enCok <= bantlar[0].ust && bantlar[0].merkez == 15) {
		return
	}
	for _, b := range bantlar {
		if enAz >= b.alt && enCok <= b.ust {
			enHizli := 0
			for _, m := range s.mhz {
				enHizli = max(enHizli, m)
			}
			// anlık sıçramalar sayılmasın: son 6 ölçümün ortancası
			sirali := append([]float64(nil), s.t...)
			sort.Float64s(sirali)
			isi := (sirali[2] + sirali[3]) / 2
			if b.merkez != 15 {
				isi += sogutmaWbasina * (b.merkez - w)
			}
			sgKovaEkle(mod+"|"+onek+itoa(int(b.merkez)), isi, fan, enHizli)
			return
		}
	}
}

func sgKovaEkle(anahtar string, duz, fan float64, mhz int) {
	gun := time.Now().Format("2006-01-02")
	sgMu.Lock()
	defer sgMu.Unlock()
	if sgVeri.Gun == nil {
		sgVeri.Gun = map[string]map[string]*sogutmaKova{}
	}
	if sgVeri.Gun[gun] == nil {
		sgVeri.Gun[gun] = map[string]*sogutmaKova{}
	}
	k := sgVeri.Gun[gun][anahtar]
	if k == nil {
		k = &sogutmaKova{}
		sgVeri.Gun[gun][anahtar] = k
	}
	k.N++
	k.TopT += duz
	k.TopFan += fan
	k.MaxMHz = max(k.MaxMHz, mhz)
	sgKirli = true
}

const sogutmaWbasina = 1.2 // °C/W: bant içindeki güç farkını merkeze taşımak için
const sogutmaEnAz = 60     // bir dönemin sayılması için en az ölçüm (≈10 dk sabit yük)

func sogutmaYolu() string { return filepath.Join(klasor(), "sogutma.json") }

func sogutmaYukle() {
	sgMu.Lock()
	defer sgMu.Unlock()
	if b, err := os.ReadFile(sogutmaYolu()); err == nil {
		json.Unmarshal(b, &sgVeri)
	}
	if sgVeri.Gun == nil {
		sgVeri.Gun = map[string]map[string]*sogutmaKova{}
	}
	if sgVeri.Surum < 1 { // eski boşta ölçümleri 1,2 °C/W ile şişirilmişti: at, yeniden toplansın
		for _, m := range sgVeri.Gun {
			for a := range m {
				if strings.HasSuffix(a, "|15") { // ekran kartı boşta zaten ~15 W, düzeltmesi ±1 °C idi: o veri kalır
					delete(m, a)
				}
			}
		}
		sgVeri.Surum = 1
		sgKirli = true
	}
	if sgVeri.Temel == "" {
		sgVeri.Temel = time.Now().Format("2006-01-02")
		sgKirli = true
	}
}

func sogutmaKaydet() {
	sgMu.Lock()
	defer sgMu.Unlock()
	if !sgKirli {
		return
	}
	// 120 günden eskiyi at
	sinir := time.Now().AddDate(0, 0, -120).Format("2006-01-02")
	for g := range sgVeri.Gun {
		if g < sinir {
			delete(sgVeri.Gun, g)
		}
	}
	if b, err := json.Marshal(sgVeri); err == nil {
		gecici := sogutmaYolu() + ".tmp"
		if os.WriteFile(gecici, b, 0o644) == nil && os.Rename(gecici, sogutmaYolu()) == nil {
			sgKirli = false
		}
	}
}

// Ek ölçüm yapmaz: durum()'un son sonucunu (en fazla 2 sn eski) okur.
func sogutmaIzle() {
	sogutmaYukle()
	var cpuSeri, gpuSeri sgSeri
	sonKayit := time.Now()
	for {
		time.Sleep(10 * time.Second)
		if time.Since(sonKayit) > 10*time.Minute {
			sogutmaKaydet()
			sonKayit = time.Now()
		}
		olcumMu.Lock()
		d, z := sonDurum, sonDurumZ
		olcumMu.Unlock()
		if d == nil || time.Since(z) > 2*time.Second {
			cpuSeri.mod, gpuSeri.mod = "", ""
			continue
		}
		ec, _ := d["ec"].(map[string]any)
		mod, _ := d["mod"].(string)
		prizde := false
		if g, ok := d["gucModu"].(map[string]any); ok {
			prizde, _ = g["simdiPrizde"].(bool)
		}
		if !prizde || mod == "" {
			cpuSeri.mod, gpuSeri.mod = "", ""
			continue
		}
		fan1, fan2 := 0.0, 0.0
		if f, ok := ec["fan"].([]any); ok && len(f) >= 2 {
			fan1, fan2 = sayiAl(f[0]), sayiAl(f[1])
		}
		mhz := gercekMHz() // PDH sayacı, ucuz (ekran kartı satırına işlemci hızı yazılmaz)
		cpuSeri.ekle(mod, sayiAl(d["cpuW"]), float64(ecSayi(ec, "cpuIsi")), fan1, mhz, sogutmaBantlari, "")
		if g, ok := d["gpu"].(map[string]any); ok {
			gpuSeri.ekle(mod, sayiAl(g["guc"]), sayiAl(g["isi"]), fan2, 0, sogutmaGPUBantlari, "G")
		}
	}
}

func itoa(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}

type sogutmaDonem struct {
	N   int     `json:"n"`
	T   float64 `json:"t"`
	Fan float64 `json:"fan"`
	MHz int     `json:"mhz,omitempty"` // dönemdeki en yüksek işlemci hızı
	Bas string  `json:"bas"`
	Son string  `json:"son"`
}

func donemTopla(gunler []string, veri map[string]map[string]*sogutmaKova, anahtar string) sogutmaDonem {
	var d sogutmaDonem
	var tt, tf float64
	for _, g := range gunler {
		if k := veri[g][anahtar]; k != nil && k.N > 0 {
			d.N += k.N
			tt += k.TopT
			tf += k.TopFan
			d.MHz = max(d.MHz, k.MaxMHz)
			if d.Bas == "" || g < d.Bas {
				d.Bas = g
			}
			if g > d.Son {
				d.Son = g
			}
		}
	}
	if d.N > 0 {
		d.T, d.Fan = math.Round(tt/float64(d.N)*10)/10, math.Round(tf/float64(d.N))
	}
	return d
}

// Arayüz için özet: en çok veri olan mod+bant için temel / geçen ay / son 7 gün ve yorum
func sogutmaDurumu() map[string]any {
	ayarMu.Lock()
	sira := append([]string(nil), ayar.SogutmaSira...)
	ayarMu.Unlock()
	sgMu.Lock()
	defer sgMu.Unlock()
	simdi := time.Now()
	gunAraligi := func(bas, son time.Time) []string { // [bas, son]
		var g []string
		for t := bas; !t.After(son); t = t.AddDate(0, 0, 1) {
			g = append(g, t.Format("2006-01-02"))
		}
		return g
	}
	temelBas, err := time.ParseInLocation("2006-01-02", sgVeri.Temel, time.Local)
	if err != nil {
		temelBas = simdi
	}
	son7 := gunAraligi(simdi.AddDate(0, 0, -6), simdi)
	gecenAy := gunAraligi(simdi.AddDate(0, 0, -41), simdi.AddDate(0, 0, -28))

	// anahtarları veri miktarına göre sırala
	topN := map[string]int{}
	for g, m := range sgVeri.Gun {
		if g < sgVeri.Temel {
			continue
		}
		for a, k := range m {
			topN[a] += k.N
		}
	}
	var anahtarlar []string
	for a := range topN {
		anahtarlar = append(anahtarlar, a)
	}
	// kullanıcının sürükleyerek verdiği sıra önce; listede olmayanlar veri miktarına göre sonda
	yer := map[string]int{}
	for i, a := range sira {
		yer[a] = i + 1
	}
	sort.Slice(anahtarlar, func(i, j int) bool {
		yi, yj := yer[anahtarlar[i]], yer[anahtarlar[j]]
		if yi != 0 || yj != 0 {
			if yi == 0 || yj == 0 {
				return yi != 0
			}
			return yi < yj
		}
		return topN[anahtarlar[i]] > topN[anahtarlar[j]]
	})

	sonuc := map[string]any{"temelTarih": sgVeri.Temel, "olcumSn": 0}
	var satirlar []map[string]any
	for _, a := range anahtarlar {
		// temel: temel gününden itibaren veri olan ilk 7 takvim günü
		var temelGun []string
		for t := temelBas; !t.After(simdi) && len(temelGun) < 7; t = t.AddDate(0, 0, 1) {
			g := t.Format("2006-01-02")
			if k := sgVeri.Gun[g][a]; k != nil && k.N > 0 {
				temelGun = append(temelGun, g)
			}
		}
		temel := donemTopla(temelGun, sgVeri.Gun, a)
		suan := donemTopla(son7, sgVeri.Gun, a)
		ay := donemTopla(gecenAy, sgVeri.Gun, a)
		mod, bant := a, ""
		for i := range a {
			if a[i] == '|' {
				mod, bant = a[:i], a[i+1:]
			}
		}
		s := map[string]any{"anahtar": a, "mod": mod, "bant": bant, "temel": temel, "son7": suan, "gecenAy": ay}
		seviye, not := "toplaniyor", ""
		if temel.N >= sogutmaEnAz && suan.N >= sogutmaEnAz && temel.Son < suan.Bas {
			fark := math.Round((suan.T-temel.T)*10) / 10
			s["fark"] = fark
			switch {
			case fark >= 5:
				seviye = "uyari"
			case fark >= 3:
				seviye = "dikkat"
			default:
				seviye = "iyi"
			}
			if ay.N >= sogutmaEnAz {
				s["ayFark"] = math.Round((suan.T-ay.T)*10) / 10
			}
		} else if temel.N >= sogutmaEnAz {
			not = "temel hazır, karşılaştırma için 1 hafta sonra"
			seviye = "temel"
		}
		s["seviye"], s["not"] = seviye, not
		satirlar = append(satirlar, s)
		if len(satirlar) == 8 {
			break
		}
	}
	toplam := 0
	for _, n := range topN {
		toplam += n
	}
	sonuc["olcumSn"] = toplam * 10
	sonuc["satirlar"] = satirlar
	return sonuc
}

func sogutmaSifirla() {
	sgMu.Lock()
	sgVeri.Temel = time.Now().Format("2006-01-02")
	sgKirli = true
	sgMu.Unlock()
	sogutmaKaydet()
}
