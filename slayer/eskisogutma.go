//go:build windows

package main

// Eski soğutma takibi (watt bantları: işlemci boşta/30 W/50 W, ekran kartı boşta). Yeni koşullu modelin
// yanında çalışmaya devam eder; verisi sogutma.json'daki "gun" alanında, temeli "eskiTemel".

import (
	"math"
	"sort"
	"time"
)

type sogutmaKova struct {
	N      int     `json:"n"`
	TopT   float64 `json:"t"`             // düzeltilmiş sıcaklıkların toplamı
	TopFan float64 `json:"fan"`           // fan 1 devirlerinin toplamı
	MaxMHz int     `json:"mhz,omitempty"` // bu ölçümlerde işlemcinin çıktığı en yüksek hız (ortalama çekirdek, MHz)
}

// bant merkezi (W) → kabul aralığı
// Boşta bandında (merkez 15) watt düzeltmesi yapılmaz: 8–22 W arasında sıcaklık güçle orantılı değişmiyor
// (kullanıcı 12–17 W'ta hep ~55 °C görüyor), 1,2 °C/W boşta değeri şişiriyordu. Yük bantlarında düzeltme sürer.
var sogutmaBantlari = []struct{ merkez, alt, ust float64 }{
	{15, 8, 22},  // boşta (12–20 W arası oynuyor)
	{30, 24, 36}, // hafif yük
	{50, 42, 58}, // oyun
}

// Ekran kartı (anahtarda "G" önekiyle): 10–20 W hafif yük (video vb.); gerçek boşta ~3 W, o yeni modelde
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
func eskiSogutmaDurumu() []map[string]any {
	ayarMu.Lock()
	sira := append([]string(nil), ayar.SogutmaSira...)
	ayarMu.Unlock()
	simdi := time.Now()                               // sgMu çağıranda kilitli
	gunAraligi := func(bas, son time.Time) []string { // [bas, son]
		var g []string
		for t := bas; !t.After(son); t = t.AddDate(0, 0, 1) {
			g = append(g, t.Format("2006-01-02"))
		}
		return g
	}
	temelBas, err := time.ParseInLocation("2006-01-02", sgVeri.EskiTemel, time.Local)
	if err != nil {
		temelBas = simdi
	}
	son7 := gunAraligi(simdi.AddDate(0, 0, -6), simdi)
	gecenAy := gunAraligi(simdi.AddDate(0, 0, -41), simdi.AddDate(0, 0, -28))

	// anahtarları veri miktarına göre sırala
	topN := map[string]int{}
	for g, m := range sgVeri.Gun {
		if g < sgVeri.EskiTemel {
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
	return satirlar
}
