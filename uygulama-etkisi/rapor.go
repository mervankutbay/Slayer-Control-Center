package main

import (
	"fmt"
	"html"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// ---------- rapor ----------
type ornek struct {
	T             time.Time
	Durum         string // önde / arkada / kapalı
	On            string // öndeki uygulama
	Yuk, GHz, Guc float64
	Surec         map[string]float64 // bu aralıkta süreçlerin kullandığı işlemci (tek çekirdeğin %'si)
	cekirdek      int
}
type ozet struct {
	Ad            string
	Sn            int
	Yuk, GHz, Guc float64
	GucVar        bool
	Surec         []surecPay
}
type surecPay struct {
	Ad  string
	Pay float64 // tüm işlemcinin %'si
}

var raporAdi string

func raporYaz() string {
	mu.Lock()
	l := append([]ornek(nil), ornekler...)
	mu.Unlock()
	if raporAdi == "" {
		exe, _ := os.Executable()
		raporAdi = filepath.Join(filepath.Dir(exe), "etki-"+basla.Format("20060102-150405")+".html")
	}
	var oz []ozet
	for _, d := range []string{"önde", "arkada", "kapalı"} {
		z := ozet{Ad: d}
		sp, spN := map[string]float64{}, 0
		var gT float64
		gN := 0
		for _, o := range l {
			if o.Durum != d {
				continue
			}
			z.Sn++
			z.Yuk += o.Yuk
			z.GHz += o.GHz
			if o.Guc >= 0 {
				gT += o.Guc
				gN++
			}
			if o.Surec != nil {
				spN++
				for a, v := range o.Surec {
					sp[a] += v / float64(o.cekirdek)
				}
			}
		}
		if z.Sn == 0 {
			oz = append(oz, z)
			continue
		}
		z.Yuk /= float64(z.Sn)
		z.GHz /= float64(z.Sn)
		if gN > 0 {
			z.Guc, z.GucVar = gT/float64(gN), true
		}
		for a, v := range sp {
			z.Surec = append(z.Surec, surecPay{a, v / float64(spN)})
		}
		sort.Slice(z.Surec, func(i, j int) bool { return z.Surec[i].Pay > z.Surec[j].Pay })
		if len(z.Surec) > 6 {
			z.Surec = z.Surec[:6]
		}
		oz = append(oz, z)
	}
	os.WriteFile(raporAdi, []byte(raporHTML(l, oz)), 0644)
	return raporAdi
}

var (
	mu       sync.Mutex
	ornekler []ornek
	aranan   string
	basla    = time.Now()
)

var renk = map[string]string{"önde": "#4f8cff", "arkada": "#f5a524", "kapalı": "#3ccf8e"}

func raporHTML(l []ornek, oz []ozet) string {
	var b strings.Builder
	e := html.EscapeString
	b.WriteString(`<!doctype html><html lang="tr"><meta charset="utf-8"><title>Uygulama Etkisi – ` + e(aranan) + `</title>
<style>body{font:15px/1.5 system-ui,Segoe UI,sans-serif;background:#14161b;color:#e6e8ee;max-width:1100px;margin:28px auto;padding:0 18px}
h1{font-size:22px;margin:0}small,.s{color:#9aa1ae}.kartlar{display:grid;grid-template-columns:repeat(3,1fr);gap:12px;margin:18px 0}
.k{background:#1c1f26;border:1px solid #2a2e38;border-radius:10px;padding:14px;border-top:4px solid}.k h3{margin:0 0 6px;font-size:16px}
.b{font-size:26px;font-weight:700}.sat{display:flex;justify-content:space-between}table{width:100%;border-collapse:collapse;font-size:13px;margin-top:8px}
td{padding:2px 0}td:last-child{text-align:right}svg{background:#1c1f26;border:1px solid #2a2e38;border-radius:10px;width:100%;height:auto;margin-top:6px}
.lj span{display:inline-block;width:12px;height:12px;border-radius:3px;margin:0 5px 0 14px;vertical-align:-1px}</style>`)
	fmt.Fprintf(&b, `<h1>Uygulama etkisi: %s</h1><small>%s · %d sn ölçüm · ölçüm aracının kendi yükü dahil (düşük öncelikte çalışır)</small>`, e(aranan), basla.Format("02.01.2006 15:04"), len(l))
	b.WriteString(`<div class="kartlar">`)
	for _, z := range oz {
		fmt.Fprintf(&b, `<div class="k" style="border-top-color:%s"><h3>%s %s</h3>`, renk[z.Ad], e(aranan), z.Ad)
		if z.Sn == 0 {
			b.WriteString(`<div class="s">Bu durumda ölçüm yok</div></div>`)
			continue
		}
		fmt.Fprintf(&b, `<div class="sat"><span class="s">İşlemci yükü</span><span class="b">%%%.1f</span></div>`, z.Yuk)
		fmt.Fprintf(&b, `<div class="sat"><span class="s">Ortalama hız</span><span class="b">%.2f GHz</span></div>`, z.GHz)
		if z.GucVar {
			fmt.Fprintf(&b, `<div class="sat"><span class="s">İşlemci gücü</span><span class="b">%.1f W</span></div>`, z.Guc)
		}
		fmt.Fprintf(&b, `<div class="s">%d sn · en çok işlemci kullananlar (tüm işlemcinin %%'si):</div><table>`, z.Sn)
		for _, s := range z.Surec {
			fmt.Fprintf(&b, `<tr><td>%s</td><td>%%%.2f</td></tr>`, e(s.Ad), s.Pay)
		}
		b.WriteString(`</table></div>`)
	}
	b.WriteString(`</div>`)
	b.WriteString(`<div class="lj">Zaman çizgisi (arka plan rengi = durum):<span style="background:#4f8cff"></span>önde<span style="background:#f5a524"></span>arkada<span style="background:#3ccf8e"></span>kapalı</div>`)
	grafik(&b, l, "İşlemci yükü (%)", func(o ornek) float64 { return o.Yuk }, 100, "#e6e8ee")
	grafik(&b, l, "Ortalama işlemci hızı (GHz)", func(o ornek) float64 { return o.GHz }, 0, "#c9a4ff")
	grafik(&b, l, "İşlemci gücü (W)", func(o ornek) float64 { return o.Guc }, 0, "#ff7a7a")
	b.WriteString(`<p class="s">Not: Windows hafif bir iş için bile birkaç saniyeliğine yüksek GHz'e çıkar; karşılaştırmada ortalamalara bak. Her durumda en az 1 dakika ölç, öndeki diğer uygulama (YouTube vb.) her durumda aynı olsun.</p></html>`)
	return b.String()
}

func grafik(b *strings.Builder, l []ornek, baslik string, f func(ornek) float64, ust float64, cizgi string) {
	const W, H, sol, alt = 1000.0, 180.0, 40.0, 20.0
	if len(l) < 2 {
		return
	}
	mx := ust
	if mx <= 0 {
		for _, o := range l {
			if v := f(o); v > mx {
				mx = v
			}
		}
		mx *= 1.1
	}
	if mx <= 0 {
		return
	}
	n := float64(len(l) - 1)
	x := func(i int) float64 { return sol + float64(i)/n*(W-sol-6) }
	y := func(v float64) float64 { return 8 + (1-v/mx)*(H-alt-8) }
	fmt.Fprintf(b, `<svg viewBox="0 0 %.0f %.0f"><text x="%.0f" y="16" fill="#9aa1ae" font-size="12">%s</text>`, W, H, sol+6, baslik)
	for i := 0; i < len(l); {
		j := i
		for j < len(l) && l[j].Durum == l[i].Durum {
			j++
		}
		x1 := x(i)
		x2 := x(min(j, len(l)-1))
		fmt.Fprintf(b, `<rect x="%.1f" y="8" width="%.1f" height="%.1f" fill="%s" opacity=".13"/>`, x1, max(x2-x1, 1), H-alt-8, renk[l[i].Durum])
		i = j
	}
	for _, t := range []float64{0, .5, 1} {
		fmt.Fprintf(b, `<text x="4" y="%.1f" fill="#6b7280" font-size="11">%.1f</text><line x1="%.0f" x2="%.0f" y1="%.1f" y2="%.1f" stroke="#2a2e38"/>`, y(mx*t)+4, mx*t, sol, W-6, y(mx*t), y(mx*t))
	}
	b.WriteString(`<polyline fill="none" stroke-width="1.6" stroke="` + cizgi + `" points="`)
	for i, o := range l {
		if v := f(o); v >= 0 {
			fmt.Fprintf(b, "%.1f,%.1f ", x(i), y(v))
		}
	}
	b.WriteString(`"/>`)
	dk := int(l[len(l)-1].T.Sub(l[0].T).Minutes())
	fmt.Fprintf(b, `<text x="%.0f" y="%.0f" fill="#6b7280" font-size="11">0</text><text x="%.0f" y="%.0f" fill="#6b7280" font-size="11" text-anchor="end">%d dk</text></svg>`, sol, H-4, W-6, H-4, dk)
}
