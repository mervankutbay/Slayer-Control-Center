//go:build windows

package main

// Oyun oturumu kaydı: profil açıkken 10 sn'lik ölçümler toplanır, profil kapanınca tek satır yazılır
// (oyun, süre, işlemci/ekran kartı gücü ve sıcaklığı, fan, dış hava). Ek ölçüm yapmaz; soğutma döngüsünün verisini kullanır.

import (
	"bufio"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
	"unsafe"
)

func oturumYolu() string     { return filepath.Join(klasor(), "oyun-oturumlari.csv") }
func acikOturumYolu() string { return filepath.Join(klasor(), "oturum-acik.json") }

// Açık oturum dakikada bir diske yazılır: Slayer oyun sırasında güncellenir/yeniden başlarsa oturum kaldığı yerden sürer
type oturumDisk struct {
	Oyun, Exe, Mod              string
	Bas, Son                    int64
	CW, GW, CC, GC, F1, F2, Dis []float64
	Fps, FpsDusuk               []float64
	Acik, ModSay, WinSay, TsSay map[string]int
	TikNo                       int
	SlayerMs                    float64 // önceki çalışmalarda harcanan işlemci süresi (ms)
}

func (o *oturumTopla) diskeYaz() {
	d := oturumDisk{o.oyun, o.exe, o.mod, o.bas.Unix(), time.Now().Unix(), o.cw, o.gw, o.cc, o.gc, o.f1, o.f2, o.dis,
		o.fps, o.fpsDusuk, o.acik, o.modSay, o.winSay, o.tsSay, o.tikNo, o.oncekiMs + float64(kendiCPU()-o.cpuBas)/1e4}
	if b, err := json.Marshal(d); err == nil {
		os.WriteFile(acikOturumYolu(), b, 0o644)
	}
}

// aynı oyunun 10 dk içinde yazılmış açık oturumu varsa devam et
func (o *oturumTopla) diskten(oyun string) bool {
	b, err := os.ReadFile(acikOturumYolu())
	if err != nil {
		return false
	}
	var d oturumDisk
	if json.Unmarshal(b, &d) != nil || d.Oyun != oyun || time.Since(time.Unix(d.Son, 0)) > 10*time.Minute {
		return false
	}
	bos := func(m map[string]int) map[string]int {
		if m == nil {
			return map[string]int{}
		}
		return m
	}
	*o = oturumTopla{oyun: d.Oyun, exe: d.Exe, mod: d.Mod, bas: time.Unix(d.Bas, 0), cw: d.CW, gw: d.GW, cc: d.CC, gc: d.GC,
		f1: d.F1, f2: d.F2, dis: d.Dis, fps: d.Fps, fpsDusuk: d.FpsDusuk, acik: bos(d.Acik), modSay: bos(d.ModSay),
		winSay: bos(d.WinSay), tsSay: bos(d.TsSay), tikNo: d.TikNo, cpuBas: kendiCPU(), oncekiMs: d.SlayerMs}
	ayarMu.Lock() // Slayer yeniden başladıysa profil süresi oturumun başından sayılsın (oyun sonu boost 10 dk şartı)
	if profAktif != nil && profBasZ.After(o.bas) {
		profBasZ = o.bas
	}
	ayarMu.Unlock()
	olay("oturum sürüyor: " + oyun)
	return true
}

type oturumTopla struct {
	oyun, mod              string
	bas                    time.Time
	cw, gw, cc, gc, f1, f2 []float64
	dis                    []float64
	exe                    string
	acik                   map[string]int // görev çubuğunda açık uygulama → dakika
	modSay, winSay, tsSay  map[string]int // güç ayarları → 10 sn'lik ölçüm sayısı
	tikNo                  int
	fps, fpsDusuk          []float64
	cpuBas                 uint64  // Slayer'ın kendi işlemci süresi (oturum başı, 100 ns)
	oncekiMs               float64 // yeniden başlamadan önceki çalışmada harcanan (ms)
}

// Slayer'ın kendi harcadığı işlemci süresi (100 ns)
func kendiCPU() uint64 {
	h, _, _ := pGetCurrentProcess.Call()
	var c, x, k, u filetime
	if r, _, _ := pGetProcessTimes.Call(h, uintptr(unsafe.Pointer(&c)), uintptr(unsafe.Pointer(&x)), uintptr(unsafe.Pointer(&k)), uintptr(unsafe.Pointer(&u))); r == 0 {
		return 0
	}
	return k.u() + u.u()
}

func (o *oturumTopla) tik(oyun, exe, mod, winMod string, ts bool, cw, gw, cc, gc, f1, f2 float64) {
	if oyun == "" { // oyun yok: açık oturum varsa kapat (oyun sonu boost ölçümleri oturuma girmez)
		o.bitir()
		return
	}
	if oyun != o.oyun {
		o.bitir()
		if oyun == "" {
			return
		}
		if !o.diskten(oyun) {
			*o = oturumTopla{oyun: oyun, exe: strings.ToLower(exe), mod: mod, bas: time.Now(), acik: map[string]int{}, modSay: map[string]int{}, winSay: map[string]int{}, tsSay: map[string]int{}, cpuBas: kendiCPU()}
		}
	}
	// FPS: maç sürecinin (öndeki oyun) son 1 sn'si; lobi/istemci sayılmaz
	if fpsAcikMi() {
		if r, ok := fpsOlc(); ok && strings.ToLower(r.ad) == otoMacAdi(o.exe) && r.fps > 1 {
			o.fps = append(o.fps, r.fps)
			if r.dusuk > 0 {
				o.fpsDusuk = append(o.fpsDusuk, r.dusuk)
			}
		}
	}
	o.modSay[mod]++
	o.winSay[winMod]++
	tsAd := "yok"
	if w := tsSonW.Load(); ts && w > 0 {
		tsAd = strconv.Itoa(int(w)) + " W"
	} else if ts {
		tsAd = "açık"
	}
	o.tsSay[tsAd]++
	// görev çubuğundaki uygulamalar (arka plan servisleri değil): dakikada bir
	if o.tikNo%6 == 0 {
		if o.tikNo > 0 {
			o.diskeYaz()
		}
		_, adlar := acikUygulamalar(otoMacAdi(o.exe))
		for _, a := range adlar {
			o.acik[a]++
		}
	}
	o.tikNo++
	if cw <= 0 || cc < 20 || cc > 105 {
		return
	}
	o.cw, o.gw, o.cc, o.gc, o.f1, o.f2 = append(o.cw, cw), append(o.gw, gw), append(o.cc, cc), append(o.gc, gc), append(o.f1, f1), append(o.f2, f2)
	if d := havaSicaklik(); !math.IsNaN(d) {
		o.dis = append(o.dis, d)
	}
}

func ortF(l []float64) float64 {
	if len(l) == 0 {
		return math.NaN()
	}
	t := 0.0
	for _, x := range l {
		t += x
	}
	return t / float64(len(l))
}

func enCokF(l []float64) float64 {
	m := math.NaN()
	for _, x := range l {
		if math.IsNaN(m) || x > m {
			m = x
		}
	}
	return m
}

// %95'lik değer: anlık tek sıçrama yerine "oyunun en sıcak hâli"
func yuzdelikF(l []float64, p float64) float64 {
	if len(l) == 0 {
		return math.NaN()
	}
	s := append([]float64(nil), l...)
	sort.Float64s(s)
	return s[int(math.Min(float64(len(s)-1), math.Round(p*float64(len(s)-1))))]
}

func (o *oturumTopla) bitir() {
	defer func() { *o = oturumTopla{} }()
	if o.oyun != "" {
		os.Remove(acikOturumYolu())
	}
	if o.oyun == "" || len(o.cw) < 30 { // 5 dk'dan kısa oturum yazılmaz
		return
	}
	son := time.Now()
	f := func(x float64) string {
		if math.IsNaN(x) {
			return ""
		}
		return strconv.FormatFloat(math.Round(x*10)/10, 'f', -1, 64)
	}
	alan := []string{strconv.FormatInt(o.bas.Unix(), 10), strconv.FormatInt(son.Unix(), 10), strings.ReplaceAll(o.oyun, ";", ","), o.mod,
		f(ortF(o.cw)), f(yuzdelikF(o.cw, 0.95)), f(ortF(o.gw)), f(yuzdelikF(o.gw, 0.95)),
		f(ortF(o.cc)), f(yuzdelikF(o.cc, 0.95)), f(enCokF(o.cc)), f(ortF(o.gc)), f(yuzdelikF(o.gc, 0.95)), f(enCokF(o.gc)),
		f(ortF(o.f1)), f(ortF(o.f2)), f(ortF(o.dis)), acikYaz(o.acik), dakikaYaz(o.modSay), dakikaYaz(o.winSay), dakikaYaz(o.tsSay),
		f(ortF(o.fps)), f(yuzdelikF(o.fps, 0.05)), f(ortF(o.fpsDusuk)), strconv.Itoa(len(o.fps) / 6), f(kendiYuk(o.cpuBas, o.oncekiMs, son.Sub(o.bas)))}
	d, err := os.OpenFile(oturumYolu(), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	fmt.Fprintln(d, strings.Join(alan, ";"))
	d.Close()
	dk := int(son.Sub(o.bas).Minutes())
	olay(fmt.Sprintf("oturum kaydedildi: %s · %d dk · işlemci %s W %s° · ekran kartı %s W %s°", o.oyun, dk, f(ortF(o.cw)), f(ortF(o.cc)), f(ortF(o.gw)), f(ortF(o.gc))))
}

// "Chrome:85|Dudescord:40" (dakika, çoktan aza)
func acikYaz(m map[string]int) string {
	type ak struct {
		a string
		n int
	}
	var l []ak
	for a, n := range m {
		l = append(l, ak{strings.NewReplacer(";", ",", "|", ",", ":", ",").Replace(a), n})
	}
	sort.Slice(l, func(i, j int) bool { return l[i].n > l[j].n || l[i].n == l[j].n && l[i].a < l[j].a })
	var p []string
	for _, x := range l {
		p = append(p, x.a+":"+strconv.Itoa(x.n))
	}
	return strings.Join(p, "|")
}

// oturum boyunca Slayer'ın saniyede harcadığı işlemci süresi (ms; 1000 = bir çekirdek)
func kendiYuk(bas uint64, onceki float64, sure time.Duration) float64 {
	simdi := kendiCPU()
	if bas == 0 || simdi < bas || sure <= 0 {
		return math.NaN()
	}
	return (float64(simdi-bas)/1e4 + onceki) / sure.Seconds()
}

// 10 sn'lik sayımları dakikaya çevirip yazar
func dakikaYaz(m map[string]int) string {
	d := map[string]int{}
	for a, n := range m {
		if a != "" {
			d[a] = int(math.Round(float64(n) / 6))
		}
	}
	return acikYaz(d)
}

// son oturumlar (en yeni önce)
func oturumlar(n int) []map[string]any {
	d, err := os.Open(oturumYolu())
	if err != nil {
		return nil
	}
	defer d.Close()
	var l []map[string]any
	sc := bufio.NewScanner(d)
	for sc.Scan() {
		p := strings.Split(sc.Text(), ";")
		if len(p) < 17 {
			continue
		}
		s := func(i int) any {
			if i >= len(p) {
				return nil
			}
			v, err := strconv.ParseFloat(p[i], 64)
			if err != nil {
				return nil
			}
			return v
		}
		bas, _ := strconv.ParseInt(p[0], 10, 64)
		son, _ := strconv.ParseInt(p[1], 10, 64)
		liste := func(i int) []map[string]any {
			var r []map[string]any
			if len(p) > i && p[i] != "" {
				for _, x := range strings.Split(p[i], "|") {
					a, n, _ := strings.Cut(x, ":")
					dk, _ := strconv.Atoi(n)
					r = append(r, map[string]any{"ad": a, "dk": dk})
				}
			}
			return r
		}
		l = append(l, map[string]any{"acik": liste(17), "modlar": liste(18), "winModlar": liste(19), "ts": liste(20), "fps": s(21), "fps5": s(22), "fpsDusuk": s(23), "fpsDk": s(24), "slayerMs": s(25), "bas": bas, "dk": (son - bas) / 60, "oyun": p[2], "mod": p[3],
			"cw": s(4), "cw95": s(5), "gw": s(6), "gw95": s(7), "cc": s(8), "cc95": s(9), "ccMax": s(10),
			"gc": s(11), "gc95": s(12), "gcMax": s(13), "f1": s(14), "f2": s(15), "dis": s(16)})
	}
	for i, j := 0, len(l)-1; i < j; i, j = i+1, j-1 {
		l[i], l[j] = l[j], l[i]
	}
	if len(l) > n {
		l = l[:n]
	}
	return l
}
