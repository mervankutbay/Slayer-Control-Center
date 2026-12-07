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
	"sync"
	"time"
)

type sogutmaKova struct {
	N      int     `json:"n"`
	TopT   float64 `json:"t"`   // düzeltilmiş sıcaklıkların toplamı
	TopFan float64 `json:"fan"` // fan 1 devirlerinin toplamı
}

type sogutmaVeri struct {
	Temel string                             `json:"temel"` // temel ölçüm bu günden başlar (macun yenilenince sıfırlanır)
	Gun   map[string]map[string]*sogutmaKova `json:"gun"`   // "2026-12-08" → "performans|30" → kova
}

var (
	sgMu    sync.Mutex
	sgVeri  sogutmaVeri
	sgKirli bool
)

// bant merkezi (W) → kabul aralığı
var sogutmaBantlari = []struct{ merkez, alt, ust float64 }{
	{30, 24, 36}, // hafif yük
	{50, 42, 58}, // oyun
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
	type an struct{ w, t float64 }
	var seri []an
	var seriMod string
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
			seri = seri[:0]
			continue
		}
		ec, _ := d["ec"].(map[string]any)
		mod, _ := d["mod"].(string)
		w := sayiAl(d["cpuW"])
		t := float64(ecSayi(ec, "cpuIsi"))
		fan := 0.0
		if f, ok := ec["fan"].([]any); ok && len(f) >= 1 {
			fan = sayiAl(f[0])
		}
		prizde := false
		if g, ok := d["gucModu"].(map[string]any); ok {
			prizde, _ = g["simdiPrizde"].(bool)
		}
		if !prizde || mod == "" || w <= 0 || t < 25 || t > 105 || mod != seriMod {
			seri, seriMod = seri[:0], mod
			continue
		}
		seri = append(seri, an{w, t})
		if len(seri) > 6 {
			seri = seri[1:]
		}
		if len(seri) < 6 { // 60 sn sabit yük şartı
			continue
		}
		enAz, enCok := seri[0].w, seri[0].w
		for _, a := range seri {
			enAz, enCok = math.Min(enAz, a.w), math.Max(enCok, a.w)
		}
		if enCok-enAz > 4 {
			continue
		}
		for _, b := range sogutmaBantlari {
			if enAz >= b.alt && enCok <= b.ust {
				duz := t + sogutmaWbasina*(b.merkez-w)
				anahtar := mod + "|" + itoa(int(b.merkez))
				gun := time.Now().Format("2006-01-02")
				sgMu.Lock()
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
				sgKirli = true
				sgMu.Unlock()
				break
			}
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
	sort.Slice(anahtarlar, func(i, j int) bool { return topN[anahtarlar[i]] > topN[anahtarlar[j]] })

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
		s := map[string]any{"mod": mod, "bant": bant, "temel": temel, "son7": suan, "gecenAy": ay}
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
		if len(satirlar) == 3 {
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
