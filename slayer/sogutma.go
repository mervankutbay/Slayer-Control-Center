//go:build windows

package main

// Soğutma sağlığı: macun/pedler bozulunca ya da fanlar tozlanınca AYNI KOŞULDA parçalar daha sıcak çalışır.
// Sabit watt bantları yerine her kararlı dakikayı koşullarıyla kaydederiz: işlemci W, ekran kartı W,
// mod (fan eğrisi), boşta/oyun ve dış hava sıcaklığı. Macun yenilendikten sonraki ilk 7 veri günü
// "temel" olur; o günlerden her mod için bir model çıkarılır (sıcaklık ≈ a + b·işlemciW + c·ekranKartıW + d·dışHava).
// Sonraki ölçümler modelin "bu koşulda olması gereken" sıcaklığıyla karşılaştırılır: fark kalıcı olarak
// büyürse soğutma kötüleşiyordur. İşlemci ve ekran kartı aynı ısı borularını paylaştığı için ikisinin gücü de
// iki modele girer. Temeldeki güç aralığının dışındaki ölçümler karşılaştırılmaz (tahmin uydurulmasın).
// Ek ölçüm yapmaz: zaten alınan durum verisini 10 sn'de bir okur.
// Dosyalar: sogutma.json (temel tarihi), sogutma-olcum.csv (ölçümler, 150 gün).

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
	"sync"
	"time"
)

type sogutmaVeri struct {
	Surum     int    `json:"surum,omitempty"` // 2 = koşullu ölçümler (csv) + eski bantlar
	Temel     string `json:"temel"`           // yeni modelin temeli bu günden başlar (macun yenilenince sıfırlanır)
	EskiTemel string `json:"eskiTemel,omitempty"`
	// eski watt bantları (eskisogutma.go): "2026-12-08" → "dengeli|30" → kova
	Gun map[string]map[string]*sogutmaKova `json:"gun"`
}

type sgOrnek struct {
	Z      int64   // unix sn
	Durum  string  // bosta / yuk / oyun:<profil adı>
	Mod    string  // performans / dengeli / ...
	CW, GW float64 // işlemci / ekran kartı gücü (W)
	CC, GC float64 // işlemci / ekran kartı sıcaklığı (°C)
	F1, F2 float64 // fan devirleri
	Dis    float64 // dış hava (°C), bilinmiyorsa NaN
}

var (
	sgMu       sync.Mutex
	sgVeri     sogutmaVeri
	sgKirli    bool
	sgOrnekler []sgOrnek
	sgOzet     map[string]any
	sgOzetZ    time.Time
)

const (
	sgGun       = 150 // ölçümler kaç gün tutulur
	sgTemelGun  = 7   // temel: veri olan ilk 7 gün
	sgEnAzTemel = 120 // bir mod için model kurmaya yetecek temel ölçüm (≈2 saat kararlı kullanım)
	sgEnAzKarsi = 20  // bir koşulun karşılaştırılması için son 7 günde en az ölçüm
)

func sogutmaYolu() string { return filepath.Join(klasor(), "sogutma.json") }
func sgCsvYolu() string   { return filepath.Join(klasor(), "sogutma-olcum.csv") }

func sogutmaYukle() {
	sgMu.Lock()
	defer sgMu.Unlock()
	if b, err := os.ReadFile(sogutmaYolu()); err == nil {
		json.Unmarshal(b, &sgVeri)
	}
	if sgVeri.Gun == nil {
		sgVeri.Gun = map[string]map[string]*sogutmaKova{}
	}
	if sgVeri.Surum < 2 { // eski bantlar korunur ve sürer; yeni model kendi temelini bugünden toplar
		sgVeri.Surum, sgVeri.EskiTemel, sgVeri.Temel, sgKirli = 2, sgVeri.Temel, time.Now().Format("2006-01-02"), true
	}
	if sgVeri.Temel == "" {
		sgVeri.Temel, sgKirli = time.Now().Format("2006-01-02"), true
	}
	// 23 Aralık · 2 sürümü eski bantları dosyadan atıyordu: kurtarılan kopya varsa geri al
	kurtar := filepath.Join(klasor(), "sogutma-eski.json")
	if b, err := os.ReadFile(kurtar); err == nil {
		var e struct {
			Temel string                             `json:"temel"`
			Gun   map[string]map[string]*sogutmaKova `json:"gun"`
		}
		if json.Unmarshal(b, &e) == nil && len(e.Gun) > 0 {
			for g, m := range e.Gun {
				if sgVeri.Gun[g] == nil {
					sgVeri.Gun[g] = m
				}
			}
			sgVeri.EskiTemel, sgKirli = e.Temel, true
			os.Rename(kurtar, kurtar+".alindi")
		}
	}
	if sgVeri.EskiTemel == "" {
		sgVeri.EskiTemel = sgVeri.Temel
	}
	sgOrnekler = sgCsvOku(sgCsvYolu())
	sinir := time.Now().AddDate(0, 0, -sgGun).Unix()
	if len(sgOrnekler) > 0 && sgOrnekler[0].Z < sinir { // eskileri at, dosyayı yeniden yaz
		i := sort.Search(len(sgOrnekler), func(i int) bool { return sgOrnekler[i].Z >= sinir })
		sgOrnekler = append([]sgOrnek(nil), sgOrnekler[i:]...)
		sgCsvYaz(sgCsvYolu(), sgOrnekler)
	}
}

func sgCsvOku(yol string) []sgOrnek {
	f, err := os.Open(yol)
	if err != nil {
		return nil
	}
	defer f.Close()
	var l []sgOrnek
	tara := bufio.NewScanner(f)
	for tara.Scan() {
		p := strings.Split(tara.Text(), ";")
		if len(p) != 10 {
			continue
		}
		s := func(i int) float64 {
			v, err := strconv.ParseFloat(p[i], 64)
			if err != nil {
				return math.NaN()
			}
			return v
		}
		z, _ := strconv.ParseInt(p[0], 10, 64)
		l = append(l, sgOrnek{Z: z, Durum: p[1], Mod: p[2], CW: s(3), GW: s(4), CC: s(5), GC: s(6), F1: s(7), F2: s(8), Dis: s(9)})
	}
	sort.Slice(l, func(i, j int) bool { return l[i].Z < l[j].Z })
	return l
}

func (o sgOrnek) satir() string {
	d := "-"
	if !math.IsNaN(o.Dis) {
		d = strconv.FormatFloat(o.Dis, 'f', 1, 64)
	}
	f := func(x float64) string { return strconv.FormatFloat(x, 'f', 1, 64) }
	return fmt.Sprintf("%d;%s;%s;%s;%s;%s;%s;%.0f;%.0f;%s\n", o.Z, strings.ReplaceAll(o.Durum, ";", ","), o.Mod, f(o.CW), f(o.GW), f(o.CC), f(o.GC), o.F1, o.F2, d)
}

func sgCsvYaz(yol string, l []sgOrnek) {
	var b strings.Builder
	for _, o := range l {
		b.WriteString(o.satir())
	}
	gecici := yol + ".tmp"
	if os.WriteFile(gecici, []byte(b.String()), 0o644) == nil {
		os.Rename(gecici, yol)
	}
}

func sogutmaKaydet() {
	sgMu.Lock()
	defer sgMu.Unlock()
	if !sgKirli {
		return
	}
	sinir := time.Now().AddDate(0, 0, -120).Format("2006-01-02") // eski bantlar: 120 gün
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

func sgOrnekEkle(o sgOrnek) {
	sgMu.Lock()
	sgOrnekler = append(sgOrnekler, o)
	sgOzet = nil
	sgMu.Unlock()
	if f, err := os.OpenFile(sgCsvYolu(), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644); err == nil {
		f.WriteString(o.satir())
		f.Close()
	}
}

// 60 sn'lik pencere: güçler ve sıcaklık kararlıysa ortancalarıyla tek ölçüm olarak kaydedilir
type sgPencere struct {
	mod, durum             string
	cw, gw, cc, gc, f1, f2 []float64
}

func (p *sgPencere) sifirla(mod, durum string) {
	p.mod, p.durum = mod, durum
	p.cw, p.gw, p.cc, p.gc, p.f1, p.f2 = p.cw[:0], p.gw[:0], p.cc[:0], p.gc[:0], p.f1[:0], p.f2[:0]
}

func aralik(l []float64) (float64, float64) {
	a, b := l[0], l[0]
	for _, x := range l {
		a, b = math.Min(a, x), math.Max(b, x)
	}
	return a, b
}

func ortancaF(l []float64) float64 {
	s := append([]float64(nil), l...)
	sort.Float64s(s)
	n := len(s)
	if n%2 == 1 {
		return s[n/2]
	}
	return (s[n/2-1] + s[n/2]) / 2
}

// kararlı mı: işlemci gücü ±%15 (en az ±4 W), ekran kartı ±%20 (en az ±5 W), işlemci sıcaklığı 5 °C içinde
func (p *sgPencere) kararli() bool {
	a, b := aralik(p.cw)
	if b-a > math.Max(8, 0.3*ortancaF(p.cw)) {
		return false
	}
	a, b = aralik(p.gw) // oyunda ekran kartı gücü sahneye göre daha çok oynar
	if b-a > math.Max(10, 0.4*ortancaF(p.gw)) {
		return false
	}
	a, b = aralik(p.cc)
	return b-a <= 5
}

func sogutmaIzle() {
	sogutmaYukle()
	var p sgPencere
	var cpuSeri, gpuSeri sgSeri // eski watt bantları
	var agirSon time.Time       // son ağır yük anı: sonrasındaki 15 dk boşta sayılmaz (kasa/ısı boruları ısınmış kalır)
	var agirC, agirG float64
	var oyunSonu oyunSonuIzleyici
	var otr oturumTopla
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
			p.sifirla("", "")
			continue
		}
		ec, _ := d["ec"].(map[string]any)
		mod, _ := d["mod"].(string)
		prizde := false
		if g, ok := d["gucModu"].(map[string]any); ok {
			prizde, _ = g["simdiPrizde"].(bool)
		}
		cw, cc := sayiAl(d["cpuW"]), float64(ecSayi(ec, "cpuIsi"))
		gw, gc := 0.0, 0.0
		if g, ok := d["gpu"].(map[string]any); ok {
			gw, gc = sayiAl(g["guc"]), sayiAl(g["isi"])
		}
		oyunSonu.tik(cw, gw, cc, gc, prizde, mod)
		if !prizde || mod == "" {
			p.sifirla("", "")
			cpuSeri.mod, gpuSeri.mod = "", ""
			continue
		}
		fan1, fan2 := 0.0, 0.0
		if f, ok := ec["fan"].([]any); ok && len(f) >= 2 {
			fan1, fan2 = sayiAl(f[0]), sayiAl(f[1])
		}
		ayarMu.Lock()
		oyunAd, oyunExe := "", ""
		if profAktif != nil {
			oyunAd, oyunExe = profAktif.Ad, profAktif.Exe
		}
		ayarMu.Unlock()
		winMod := ""
		if g, ok := d["gucModu"].(map[string]any); ok {
			winMod, _ = g["prizde"].(string)
		}
		tsAcik, _ := d["throttlestop"].(bool)
		guvenli("oturum", func() { otr.tik(oyunAd, oyunExe, mod, winMod, tsAcik, cw, gw, cc, gc, fan1, fan2) })
		cpuSeri.ekle(mod, cw, cc, fan1, gercekMHz(), sogutmaBantlari, "")
		gpuSeri.ekle(mod, gw, gc, fan2, 0, sogutmaGPUBantlari, "G")
		if cw <= 0 || cc < 20 || cc > 105 || gc < 15 || gc > 100 {
			p.sifirla("", "")
			continue
		}
		// ağır yük: anlık sıçrama (uygulama açılışı) değil, ~1 dk süren yük (üstel ortalama)
		agirC, agirG = agirC*0.8+cw*0.2, agirG*0.8+gw*0.2
		if agirC > 35 || agirG > 40 {
			agirSon = time.Now()
		}
		durum := "genel"
		ayarMu.Lock()
		if profAktif != nil {
			durum = "oyun:" + profAktif.Ad
		}
		ayarMu.Unlock()
		if mod != p.mod || durum != p.durum {
			p.sifirla(mod, durum)
		}
		p.cw, p.gw, p.cc, p.gc, p.f1, p.f2 = append(p.cw, cw), append(p.gw, gw), append(p.cc, cc), append(p.gc, gc), append(p.f1, fan1), append(p.f2, fan2)
		if len(p.cw) < 6 {
			continue
		}
		// dakikalık pencere ortancası; boşta işlemci güç ve sıcaklığı doğası gereği sürekli sıçrar
		// (9–20 W, 49–61 °C), orada kararlılık aranmaz, ortanca yeterli
		kayit := ""
		mcw, mgw := ortancaF(p.cw), ortancaF(p.gw)
		switch {
		case durum != "genel":
			if p.kararli() {
				kayit = durum
			}
		case mcw < 22 && mgw < 10: // ekran kartı gerçekten boşta ~3 W; video vb. 7–17 W "diğer yük"
			if time.Since(agirSon) >= 15*time.Minute { // ısı birikmesi: boşta değeri şişirmesin
				kayit = "bosta"
			}
		default:
			if p.kararli() {
				kayit = "yuk"
			}
		}
		if kayit != "" {
			sgOrnekEkle(sgOrnek{Z: time.Now().Unix(), Durum: kayit, Mod: mod, CW: mcw, GW: mgw,
				CC: ortancaF(p.cc), GC: ortancaF(p.gc), F1: ortancaF(p.f1), F2: ortancaF(p.f2), Dis: havaSicaklik()})
			p.sifirla(mod, durum) // dakikada en fazla bir ölçüm
		} else { // kaydır: en eski ölçümü at
			p.cw, p.gw, p.cc, p.gc, p.f1, p.f2 = p.cw[1:], p.gw[1:], p.cc[1:], p.gc[1:], p.f1[1:], p.f2[1:]
		}
	}
}

func itoa(n int) string { return strconv.Itoa(n) }

// --- model: en küçük kareler (sabit + işlemciW + ekran kartıW [+ dış hava]) ---

type sgModel struct {
	k          []float64 // katsayılar
	disVar     bool
	cwA, cwU   float64 // temeldeki güç aralığı
	gwA, gwU   float64
	disA, disU float64
	n          int
	hata       float64 // temelde tahminin ortalama sapması (°C)
}

func sgOzellik(o sgOrnek, dis bool) []float64 {
	x := []float64{1, o.CW, o.GW}
	if dis {
		x = append(x, o.Dis)
	}
	return x
}

// küçük doğrusal sistem: (XᵀX) k = Xᵀy
func enKucukKare(X [][]float64, y []float64) []float64 {
	m := len(X[0])
	A := make([][]float64, m)
	for i := range A {
		A[i] = make([]float64, m+1)
	}
	for r, x := range X {
		for i := 0; i < m; i++ {
			for j := 0; j < m; j++ {
				A[i][j] += x[i] * x[j]
			}
			A[i][m] += x[i] * y[r]
		}
	}
	for i := 0; i < m; i++ { // Gauss eleme, kısmi pivot
		p := i
		for r := i + 1; r < m; r++ {
			if math.Abs(A[r][i]) > math.Abs(A[p][i]) {
				p = r
			}
		}
		A[i], A[p] = A[p], A[i]
		if math.Abs(A[i][i]) < 1e-9 {
			return nil
		}
		for r := 0; r < m; r++ {
			if r != i {
				f := A[r][i] / A[i][i]
				for c := i; c <= m; c++ {
					A[r][c] -= f * A[i][c]
				}
			}
		}
	}
	k := make([]float64, m)
	for i := range k {
		k[i] = A[i][m] / A[i][i]
	}
	return k
}

func sgModelKur(l []sgOrnek, hedef func(sgOrnek) float64) *sgModel {
	if len(l) < sgEnAzTemel {
		return nil
	}
	md := &sgModel{n: len(l), cwA: 1e9, gwA: 1e9, disA: 1e9, cwU: -1e9, gwU: -1e9, disU: -1e9}
	disli := 0
	for _, o := range l {
		md.cwA, md.cwU = math.Min(md.cwA, o.CW), math.Max(md.cwU, o.CW)
		md.gwA, md.gwU = math.Min(md.gwA, o.GW), math.Max(md.gwU, o.GW)
		if !math.IsNaN(o.Dis) {
			disli++
			md.disA, md.disU = math.Min(md.disA, o.Dis), math.Max(md.disU, o.Dis)
		}
	}
	// dış hava ancak temelde yeterince değiştiyse öğrenilebilir (≥6 °C aralık, ölçümlerin %80'inde var)
	md.disVar = disli*5 >= len(l)*4 && md.disU-md.disA >= 6
	var X [][]float64
	var y []float64
	for _, o := range l {
		if md.disVar && math.IsNaN(o.Dis) {
			continue
		}
		X, y = append(X, sgOzellik(o, md.disVar)), append(y, hedef(o))
	}
	md.k = enKucukKare(X, y)
	if md.k == nil { // güçler temelde hiç değişmediyse (tek koşul): sadece ortalama
		md.disVar = false
		ort := 0.0
		for _, v := range y {
			ort += v
		}
		md.k = []float64{ort / float64(len(y)), 0, 0}
	}
	top := 0.0
	for i, x := range X {
		top += math.Abs(md.tahmin(x) - y[i])
	}
	md.hata = top / float64(len(X))
	return md
}

func (m *sgModel) tahmin(x []float64) float64 {
	t := 0.0
	for i := range m.k {
		t += m.k[i] * x[i]
	}
	return t
}

// ölçüm temelin kapsadığı koşullarda mı (dışına tahmin yürütülmez)
func (m *sgModel) kapsar(o sgOrnek) bool {
	if o.CW < m.cwA-3 || o.CW > m.cwU+3 || o.GW < m.gwA-5 || o.GW > m.gwU+5 {
		return false
	}
	if m.disVar {
		return !math.IsNaN(o.Dis) && o.Dis >= m.disA-3 && o.Dis <= m.disU+3
	}
	// dış hava öğrenilmediyse sadece temeldeki hava aralığına yakın günler karşılaştırılır
	if m.disA < 1e8 && !math.IsNaN(o.Dis) {
		return o.Dis >= m.disA-4 && o.Dis <= m.disU+4
	}
	return true
}

func durumAdi(d string) string {
	switch {
	case d == "bosta":
		return "Boşta"
	case d == "yuk":
		return "Diğer yük"
	case strings.HasPrefix(d, "oyun:"):
		return d[5:]
	}
	return d
}

// Arayüz özeti (5 dk önbellekli)
func sogutmaDurumu() map[string]any {
	sgMu.Lock()
	defer sgMu.Unlock()
	if sgOzet != nil && time.Since(sgOzetZ) < 5*time.Minute {
		return sgKopya(sgOzet)
	}
	simdi := time.Now()
	temelBas, err := time.ParseInLocation("2006-01-02", sgVeri.Temel, time.Local)
	if err != nil {
		temelBas = simdi
	}
	// temel: temel gününden itibaren veri olan ilk 7 gün
	var temel, sonra []sgOrnek
	gunler := map[string]bool{}
	temelBitti := false
	for _, o := range sgOrnekler {
		if o.Z < temelBas.Unix() {
			continue
		}
		g := time.Unix(o.Z, 0).Format("2006-01-02")
		if !temelBitti && !gunler[g] && len(gunler) == sgTemelGun {
			temelBitti = true
		}
		if temelBitti {
			sonra = append(sonra, o)
		} else {
			gunler[g] = true
			temel = append(temel, o)
		}
	}
	son7 := simdi.AddDate(0, 0, -7).Unix()
	var yakin []sgOrnek
	for _, o := range sonra {
		if o.Z >= son7 {
			yakin = append(yakin, o)
		}
	}
	// temel toplanırken: hangi durumlardan ne kadar var
	say := map[string]int{}
	for _, o := range temel {
		if o.Durum != "yuk" {
			say[durumAdi(o.Durum)]++
		}
	}
	// temel: her durum/mod için alışkanlık profili (ortanca güç, sıcaklık, dış hava)
	type profil struct{ cw, gw, cc, gc, dis []float64 }
	tp := map[string]*profil{}
	for _, o := range temel {
		a := o.Mod + "|" + o.Durum
		if tp[a] == nil {
			tp[a] = &profil{}
		}
		t := tp[a]
		t.cw, t.gw, t.cc, t.gc = append(t.cw, o.CW), append(t.gw, o.GW), append(t.cc, o.CC), append(t.gc, o.GC)
		if !math.IsNaN(o.Dis) {
			t.dis = append(t.dis, o.Dis)
		}
	}
	yuv := func(x float64) float64 { return math.Round(x*10) / 10 }
	ortDis := func(l []float64) any {
		if len(l) == 0 {
			return nil
		}
		return math.Round(ortancaF(l))
	}
	var temelSat []map[string]any
	for a, t := range tp {
		if len(t.cw) < 10 || strings.HasSuffix(a, "|yuk") { // "diğer yük" karışık iş: dosyada kalır, karşılaştırılmaz
			continue
		}
		md, du, _ := strings.Cut(a, "|")
		temelSat = append(temelSat, map[string]any{"durum": durumAdi(du), "mod": md, "n": len(t.cw),
			"cw": math.Round(ortancaF(t.cw)), "gw": math.Round(ortancaF(t.gw)), "cc": yuv(ortancaF(t.cc)), "gc": yuv(ortancaF(t.gc)), "dis": ortDis(t.dis)})
	}
	sort.Slice(temelSat, func(i, j int) bool { return temelSat[i]["n"].(int) > temelSat[j]["n"].(int) })
	sonuc := map[string]any{"temelSatirlar": temelSat, "temelTarih": sgVeri.Temel, "temelGun": len(gunler), "temelGunHedef": sgTemelGun,
		"temelOlcum": len(temel), "temelDurum": say, "toplamOlcum": len(sgOrnekler), "hava": havaOzet()}

	// mod başına model; karşılaştırma durum (boşta / oyun / diğer) başına
	modlar := map[string][]sgOrnek{}
	for _, o := range temel {
		modlar[o.Mod] = append(modlar[o.Mod], o)
	}
	type grup struct {
		mod, durum                    string
		n                             int
		cw, gw, cc, gc, ccB, gcB, dis []float64
	}
	gruplar := map[string]*grup{}
	modelVar := false
	for mod, l := range modlar {
		mc := sgModelKur(l, func(o sgOrnek) float64 { return o.CC })
		mg := sgModelKur(l, func(o sgOrnek) float64 { return o.GC })
		if mc == nil || mg == nil {
			continue
		}
		modelVar = true
		// modelin her koşuldaki kendi sapması (fan eğrisi doğrusal değil): temeldeki ortanca sapma çıkarılır,
		// böylece fark gerçekten "temele göre" olur
		sapC, sapG := map[string][]float64{}, map[string][]float64{}
		for _, o := range l {
			if mc.disVar && math.IsNaN(o.Dis) {
				continue
			}
			sapC[o.Durum] = append(sapC[o.Durum], o.CC-mc.tahmin(sgOzellik(o, mc.disVar)))
			sapG[o.Durum] = append(sapG[o.Durum], o.GC-mg.tahmin(sgOzellik(o, mg.disVar)))
		}
		for _, o := range yakin {
			if o.Mod != mod || !mc.kapsar(o) || !mg.kapsar(o) {
				continue
			}
			a := mod + "|" + o.Durum
			g := gruplar[a]
			if g == nil {
				g = &grup{mod: mod, durum: o.Durum}
				gruplar[a] = g
			}
			g.n++
			g.cw, g.gw, g.cc, g.gc = append(g.cw, o.CW), append(g.gw, o.GW), append(g.cc, o.CC), append(g.gc, o.GC)
			if !math.IsNaN(o.Dis) {
				g.dis = append(g.dis, o.Dis)
			}
			dc, dg := 0.0, 0.0
			if len(sapC[o.Durum]) >= sgEnAzKarsi {
				dc, dg = ortancaF(sapC[o.Durum]), ortancaF(sapG[o.Durum])
			}
			g.ccB = append(g.ccB, mc.tahmin(sgOzellik(o, mc.disVar))+dc)
			g.gcB = append(g.gcB, mg.tahmin(sgOzellik(o, mg.disVar))+dg)
		}
	}
	sonuc["hazir"] = modelVar && len(gunler) >= sgTemelGun
	var satirlar []map[string]any
	var cpuFark, gpuFark, agirlik float64
	isaret := false // aynı alışkanlıkta güç düşmüş ama sıcaklık artmış (hava ısınmadan)
	for _, g := range gruplar {
		if g.n < sgEnAzKarsi || g.durum == "yuk" {
			continue
		}
		cf := ortancaF(g.cc) - ortancaF(g.ccB)
		gf := ortancaF(g.gc) - ortancaF(g.gcB)
		r := map[string]any{"durum": durumAdi(g.durum), "mod": g.mod, "n": g.n,
			"cw": math.Round(ortancaF(g.cw)), "gw": math.Round(ortancaF(g.gw)), "dis": ortDis(g.dis),
			"cc": yuv(ortancaF(g.cc)), "ccBek": yuv(ortancaF(g.ccB)), "cpuFark": yuv(cf),
			"gc": yuv(ortancaF(g.gc)), "gcBek": yuv(ortancaF(g.gcB)), "gpuFark": yuv(gf)}
		if t := tp[g.mod+"|"+g.durum]; t != nil && len(t.cw) >= sgEnAzKarsi {
			tcw, tgw, tcc, tgc := ortancaF(t.cw), ortancaF(t.gw), ortancaF(t.cc), ortancaF(t.gc)
			r["temel"] = map[string]any{"cw": math.Round(tcw), "gw": math.Round(tgw), "cc": yuv(tcc), "gc": yuv(tgc), "dis": ortDis(t.dis)}
			havaIsindi := len(g.dis) > 0 && len(t.dis) > 0 && ortancaF(g.dis)-ortancaF(t.dis) > 3
			if !havaIsindi {
				if ortancaF(g.cw) <= tcw && ortancaF(g.cc)-tcc >= 2 {
					r["cpuIsaret"], isaret = true, true
				}
				if ortancaF(g.gw) <= tgw && ortancaF(g.gc)-tgc >= 2 {
					r["gpuIsaret"], isaret = true, true
				}
			}
		}
		satirlar = append(satirlar, r)
		w := float64(g.n)
		cpuFark, gpuFark, agirlik = cpuFark+cf*w, gpuFark+gf*w, agirlik+w
	}
	sort.Slice(satirlar, func(i, j int) bool { return satirlar[i]["n"].(int) > satirlar[j]["n"].(int) })
	sonuc["satirlar"] = satirlar
	if agirlik > 0 {
		cf, gf := cpuFark/agirlik, gpuFark/agirlik
		sonuc["cpuFark"], sonuc["gpuFark"] = math.Round(cf*10)/10, math.Round(gf*10)/10
		sonuc["yorum"] = sgYorum(cf, gf)
		if isaret && sonuc["yorum"].(map[string]string)["seviye"] == "iyi" {
			sonuc["yorum"] = map[string]string{"seviye": "dikkat", "metin": "Güç düştü, sıcaklık arttı: takipte"}
		}
	}
	sonuc["eski"], sonuc["eskiTemel"] = eskiSogutmaDurumu(), sgVeri.EskiTemel
	sonuc["boost"] = boostDurumu()
	sgOzet, sgOzetZ = sonuc, simdi
	return sgKopya(sonuc)
}

// fark: aynı koşulda temelden kaç derece sıcak
func sgYorum(cf, gf float64) map[string]string {
	sev := func(f float64) int {
		switch {
		case f >= 5:
			return 2
		case f >= 3:
			return 1
		}
		return 0
	}
	c, g := sev(cf), sev(gf)
	switch {
	case c == 0 && g == 0:
		return map[string]string{"seviye": "iyi", "metin": "Soğutma temeldeki gibi"}
	case c > 0 && g > 0:
		return map[string]string{"seviye": [3]string{"", "dikkat", "uyari"}[max(c, g)], "metin": "İkisi birden ısınmış: fanlar/ızgaralar tozlanmış olabilir"}
	case c > 0:
		return map[string]string{"seviye": [3]string{"", "dikkat", "uyari"}[c], "metin": "Sadece işlemci ısınmış: işlemci macunu"}
	default:
		return map[string]string{"seviye": [3]string{"", "dikkat", "uyari"}[g], "metin": "Sadece ekran kartı ısınmış: ekran kartı macunu/pedleri"}
	}
}

func sgKopya(m map[string]any) map[string]any {
	c := make(map[string]any, len(m)+1)
	for k, v := range m {
		c[k] = v
	}
	return c
}

func sogutmaSifirla() {
	sgMu.Lock()
	sgVeri.Temel = time.Now().Format("2006-01-02")
	sgVeri.EskiTemel = sgVeri.Temel
	sgKirli, sgOzet = true, nil
	sgMu.Unlock()
	sogutmaKaydet()
}

// Boşta: gün gün ortanca değerler (oturum grafiğiyle aynı biçimde); en az 10 dk ölçülen günler
func bostaGunluk() []map[string]any {
	sgMu.Lock()
	type gun struct{ cw, gw, cc, gc, dis []float64 }
	g := map[int64]*gun{}
	var sira []int64
	for _, o := range sgOrnekler {
		if o.Durum != "bosta" {
			continue
		}
		t := time.Unix(o.Z, 0)
		k := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.Local).Unix()
		if g[k] == nil {
			g[k] = &gun{}
			sira = append(sira, k)
		}
		x := g[k]
		x.cw, x.gw, x.cc, x.gc = append(x.cw, o.CW), append(x.gw, o.GW), append(x.cc, o.CC), append(x.gc, o.GC)
		if !math.IsNaN(o.Dis) {
			x.dis = append(x.dis, o.Dis)
		}
	}
	sgMu.Unlock()
	sort.Slice(sira, func(i, j int) bool { return sira[i] > sira[j] }) // yeniden eskiye (oturumlar gibi)
	yuv := func(x float64) float64 { return math.Round(x*10) / 10 }
	var l []map[string]any
	for _, k := range sira {
		x := g[k]
		if len(x.cw) < 10 {
			continue
		}
		m := map[string]any{"bas": k, "dk": len(x.cw), "cw": yuv(ortancaF(x.cw)), "gw": yuv(ortancaF(x.gw)), "cc": yuv(ortancaF(x.cc)), "gc": yuv(ortancaF(x.gc))}
		if len(x.dis) > 0 {
			m["dis"] = yuv(ortancaF(x.dis))
		}
		l = append(l, m)
	}
	return l
}
