//go:build windows

// ⏺ Oyun kaydı: özet ekranındaki düğmeyle başlar (3 sn geri sayım) / biter. Her saniye FPS, kare süreleri, sıcaklıklar,
// kullanım, bellek ve ısı sınırı kaydedilir; bitince sorunları (darboğaz, ısı, bellek, takılma) çıkaran bir rapor yazılır.
package main

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// JSON'da alan adlarıyla (T, FPS, GPU, CPUC...) yazılır: arayüzdeki grafik bu adları okur.
type ornek struct {
	T                     int64   // kayıt başından saniye
	FPS, MS, Dusuk, MaxMS float64 // MS: ortalama kare süresi, MaxMS: o saniyedeki en uzun kare
	CPU, GPU              float64 // kullanım %
	CPUC, GPUC            int
	GHz, CPUW, GPUW       float64
	VRAM, VRAMTop         float64 // MB
	RAM, RAMTop           float64 // GB
	Ping, Sinir           int     // Ping: ölçülmüyor (-1), eski kayıtlarla uyum için duruyor; Sinir: ısı sınırı MHz
	Oyun                  string
}

type bulgu struct {
	Seviye   string `json:"seviye"` // iyi, uyari, sorun
	Baslik   string `json:"baslik"`
	Aciklama string `json:"aciklama"`
}

type rapor struct {
	ID        string  `json:"id"`
	Baslangic string  `json:"baslangic"`
	Sure      int     `json:"sure"` // sn
	Oyun      string  `json:"oyun"`
	Mod       string  `json:"mod"`
	FPSOrt    float64 `json:"fpsOrt"`
	FPSMin    float64 `json:"fpsMin"`
	Dusuk     float64 `json:"dusuk"`   // tipik %1 düşük
	Takilma   int     `json:"takilma"` // belirgin takılma sayısı
	CPUCMax   int     `json:"cpuCMax"`
	GPUCMax   int     `json:"gpuCMax"`
	CPUOrt    float64 `json:"cpuOrt"`
	GPUOrt    float64 `json:"gpuOrt"`
	Bulgular  []bulgu `json:"bulgular"`
	Ornekler  []ornek `json:"ornekler,omitempty"`
}

var kyt = struct {
	sync.Mutex
	aktif    bool
	bas      time.Time // kaydın başlayacağı an (geri sayım sırasında gelecekte)
	mod      string
	ornek    []ornek
	sonRapor string // görülmemiş yeni rapor
	fpsBiz   bool   // FPS ölçümünü kayıt için biz açtık (bitince kapat)
}{}

func kayitKlasoru() string { d := filepath.Join(klasor(), "kayitlar"); os.MkdirAll(d, 0o755); return d }

// Süre geri sayım sırasında eksidir
func kayitAktif() (bool, time.Duration) {
	kyt.Lock()
	defer kyt.Unlock()
	if !kyt.aktif {
		return false, 0
	}
	return true, time.Since(kyt.bas)
}

func kayitBaslat() {
	fpsBiz := false
	if !fpsAcikMi() { // FPS'siz rapor eksik kalır: kayıt boyunca ölç
		if fpsBaslat() == nil {
			fpsBiz = true
		}
	}
	kyt.Lock()
	kyt.aktif, kyt.bas, kyt.ornek, kyt.mod, kyt.fpsBiz = true, time.Now().Add(3*time.Second), nil, "", fpsBiz
	kyt.Unlock()
}

// Özet ekranının her saniyelik ölçümünden bir örnek
func kayitEkle(b ozetBilgi) {
	kyt.Lock()
	defer kyt.Unlock()
	if !kyt.aktif || time.Now().Before(kyt.bas) {
		return
	}
	if kyt.mod == "" || b.mod != "" {
		kyt.mod = b.mod
	}
	o := ornek{T: int64(time.Since(kyt.bas).Seconds()), CPU: b.cpuY, GPU: b.gpuY, CPUC: b.cpuC, GPUC: b.gpuC, GHz: b.cpuGHz, CPUW: b.cpuW, GPUW: b.gpuW,
		VRAM: b.vramKul, VRAMTop: b.vramTop, RAM: b.ramKul, RAMTop: b.ramTop, Ping: -1, Sinir: kayitSinirMHz()}
	if b.fpsVar {
		o.FPS, o.MS, o.Dusuk, o.MaxMS, o.Oyun = b.fps.fps, b.fps.ms, b.fps.dusuk, b.fps.maxMs, b.fps.ad
	}
	if len(kyt.ornek) < 14400 { // en fazla 4 saat
		kyt.ornek = append(kyt.ornek, o)
	}
}

func kayitSinirMHz() int {
	s := sinirBilgi()
	return int(sayiAl(s["sinirMHz"]))
}

// Kaydı bitir, analiz et, kaydet. Rapor kimliğini döndürür ("" = yeterli veri yok)
func kayitBitir() string {
	kyt.Lock()
	o, bas, mod, fpsBiz := kyt.ornek, kyt.bas, kyt.mod, kyt.fpsBiz
	kyt.aktif, kyt.ornek, kyt.fpsBiz = false, nil, false
	kyt.Unlock()
	ayarMu.Lock()
	fpsAyar := ayar.OzetFPS
	ayarMu.Unlock()
	if fpsBiz && !fpsAyar {
		fpsDurdur()
	}
	if len(o) < 10 {
		return ""
	}
	r := analiz(o, bas, mod)
	b, _ := json.Marshal(r)
	os.WriteFile(filepath.Join(kayitKlasoru(), r.ID+".json"), b, 0o644)
	kyt.Lock()
	kyt.sonRapor = r.ID
	kyt.Unlock()
	return r.ID
}

func ort(l []float64) float64 {
	if len(l) == 0 {
		return 0
	}
	t := 0.0
	for _, v := range l {
		t += v
	}
	return t / float64(len(l))
}

func yuzdelik(l []float64, p float64) float64 {
	if len(l) == 0 {
		return 0
	}
	c := append([]float64(nil), l...)
	sort.Float64s(c)
	return c[int(math.Min(float64(len(c)-1), math.Max(0, p*float64(len(c)-1))))]
}

func analiz(o []ornek, bas time.Time, mod string) rapor {
	r := rapor{ID: bas.Format("20060102-150405"), Baslangic: bas.Format("02.01.2006 15:04"), Sure: int(o[len(o)-1].T) + 1, Mod: mod, Ornekler: o}
	var fps, dusuk, gpu, cpu, ms []float64
	oyunSay := map[string]int{}
	for _, x := range o {
		if x.FPS > 0 {
			fps = append(fps, x.FPS)
			ms = append(ms, x.MS)
			if x.Dusuk > 0 {
				dusuk = append(dusuk, x.Dusuk)
			}
			gpu = append(gpu, x.GPU)
			cpu = append(cpu, x.CPU)
			oyunSay[x.Oyun]++
		}
		r.CPUCMax = max(r.CPUCMax, x.CPUC)
		r.GPUCMax = max(r.GPUCMax, x.GPUC)
	}
	for ad, n := range oyunSay {
		if n > oyunSay[r.Oyun] {
			r.Oyun = ad
		}
	}
	ekle := func(sv, bas, ac string, a ...any) {
		r.Bulgular = append(r.Bulgular, bulgu{sv, bas, fmt.Sprintf(ac, a...)})
	}
	if len(fps) < 10 {
		ekle("uyari", "FPS ölçülemedi", "Kayıt boyunca bir oyunun kare bastığı görülmedi. Oyun DirectX dışında (Vulkan/OpenGL) çalışıyor olabilir ya da kayıt oyun dışında alındı. Sıcaklık ve kullanım bulguları yine de aşağıda.")
	}
	r.FPSOrt, r.FPSMin = ort(fps), yuzdelik(fps, 0)
	r.Dusuk = yuzdelik(dusuk, 0.5)
	r.CPUOrt, r.GPUOrt = ort(cpu), ort(gpu)
	medMS := yuzdelik(ms, 0.5)

	// Takılmalar: o saniyedeki en uzun kare, normal kare süresinin 3 katı ve 50 ms'den uzun
	type an struct {
		t     int64
		neden []string
	}
	var takilmalar []an
	for i, x := range o {
		if x.FPS == 0 || x.MaxMS < math.Max(50, 3*medMS) {
			continue
		}
		var n []string
		if x.VRAMTop > 0 && x.VRAM/x.VRAMTop > 0.95 {
			n = append(n, "VRAM dolu")
		}
		if x.RAMTop > 0 && x.RAM/x.RAMTop > 0.9 {
			n = append(n, "RAM dolu")
		}
		if x.Sinir > 0 {
			n = append(n, "ısı sınırı kısıyordu")
		}
		if i > 0 && x.CPU-o[i-1].CPU > 25 {
			n = append(n, "işlemcide ani yük")
		}
		takilmalar = append(takilmalar, an{x.T, n})
	}
	r.Takilma = len(takilmalar)

	// ---- Genel değerlendirme ----
	if len(fps) >= 10 {
		// FPS sınırına takılı mı? (değerlerin çoğu tepe değere çok yakın)
		tepe := yuzdelik(fps, 0.95)
		sabit := 0
		for _, f := range fps {
			if f >= tepe-3 {
				sabit++
			}
		}
		sinirli := float64(sabit)/float64(len(fps)) > 0.6 && tepe > 30
		gpuYuksek, gpuDusuk := 0, 0
		for _, g := range gpu {
			if g >= 92 {
				gpuYuksek++
			}
			if g < 75 {
				gpuDusuk++
			}
		}
		oran := func(n int) float64 { return float64(n) / float64(len(gpu)) }
		switch {
		case sinirli:
			ekle("iyi", "FPS sınırında sabit", "FPS zamanın %%%.0f'inde %.0f civarında sabit kaldı: oyun ya da sürücü FPS sınırına takılı. Bu iyi; donanım daha fazlasını verebiliyor.", 100*float64(sabit)/float64(len(fps)), tepe)
		case oran(gpuYuksek) > 0.6:
			ekle("iyi", "Ekran kartı tam güçte", "Ekran kartı zamanın %%%.0f'inde %%92 üstünde çalıştı: FPS'i belirleyen ekran kartı (normal olan bu). Daha fazla FPS için grafik ayarlarını düşürmek gerekir.", 100*oran(gpuYuksek))
		case oran(gpuDusuk) > 0.5:
			ekle("sorun", "İşlemci / oyun motoru darboğazı", "Ekran kartı zamanın %%%.0f'inde %%75'in altında kaldı, FPS de sabit değil: ekran kartı bekliyor, kareleri işlemci yetiştiremiyor. LoL gibi oyunlarda tek çekirdek sınırı olur (toplam CPU %%%.0f görünse bile). Yüksek Performans modu ve ısı sınırının açık olmaması/yüksek olması yardımcı olur.", 100*oran(gpuDusuk), r.CPUOrt)
		default:
			ekle("uyari", "Karışık yük", "Ne ekran kartı ne de işlemci sürekli dolu: FPS bazen işlemciye bazen ekran kartına bağlı. Belirgin tek bir darboğaz yok.")
		}
		if r.Dusuk > 0 && r.FPSOrt > 0 && r.Dusuk < 0.5*r.FPSOrt {
			ekle("sorun", "%1 düşük FPS çok düşük", "Ortalama %.0f FPS ama %%1 düşük %.0f: oyun akıcı görünse de ara ara belirgin yavaşlamalar var.", r.FPSOrt, r.Dusuk)
		}
	}
	if r.Takilma > 0 {
		say := map[string]int{}
		zaman := []string{}
		for _, t := range takilmalar {
			for _, n := range t.neden {
				say[n]++
			}
			if len(zaman) < 6 {
				zaman = append(zaman, fmt.Sprintf("%d:%02d", t.t/60, t.t%60))
			}
		}
		neden := []string{}
		for n, c := range say {
			neden = append(neden, fmt.Sprintf("%s (%d kez)", n, c))
		}
		sort.Strings(neden)
		ac := fmt.Sprintf("%d kez belirgin takılma oldu (bir kare %.0f ms'den uzun sürdü). Zamanlar: %s.", r.Takilma, math.Max(50, 3*medMS), strings.Join(zaman, ", "))
		if len(neden) > 0 {
			ac += " Aynı anda görülenler: " + strings.Join(neden, ", ") + "."
		} else {
			ac += " Aynı anda belirgin bir sebep görülmedi (oyunun kendisi, arka plandaki bir program ya da sürücü olabilir)."
		}
		sv := "uyari"
		if r.Takilma > 5 {
			sv = "sorun"
		}
		ekle(sv, "Takılmalar", "%s", ac)
	} else if len(fps) >= 10 {
		ekle("iyi", "Takılma yok", "Kayıt boyunca belirgin bir takılma görülmedi.")
	}
	// Isı
	sinirSn := 0
	for _, x := range o {
		if x.Sinir > 0 {
			sinirSn++
		}
	}
	switch {
	case r.CPUCMax >= 95:
		ekle("sorun", "İşlemci çok ısındı", "İşlemci %d °C'yi gördü: kendini kısıyor olabilir. Isı sınırını açmak ya da fanları kontrol etmek gerekir.", r.CPUCMax)
	case r.CPUCMax >= 85:
		ekle("uyari", "İşlemci sıcak", "İşlemci en yüksek %d °C.", r.CPUCMax)
	default:
		ekle("iyi", "İşlemci sıcaklığı iyi", "İşlemci en yüksek %d °C.", r.CPUCMax)
	}
	if r.GPUCMax >= 87 {
		ekle("uyari", "Ekran kartı sıcak", "Ekran kartı %d °C'yi gördü; 87 °C üstünde kendini kısmaya başlar.", r.GPUCMax)
	} else if r.GPUCMax > 0 {
		ekle("iyi", "Ekran kartı sıcaklığı iyi", "Ekran kartı en yüksek %d °C.", r.GPUCMax)
	}
	if sinirSn > 0 {
		ekle("uyari", "Isı sınırı devreye girdi", "Isı sınırı kaydın %%%.0f'inde işlemciyi kıstı. FPS düşüklüğüyle çakışıyorsa sınırı bir kademe yükselt.", 100*float64(sinirSn)/float64(len(o)))
	}
	// Bellek
	vramMax, ramMax := 0.0, 0.0
	for _, x := range o {
		if x.VRAMTop > 0 {
			vramMax = math.Max(vramMax, x.VRAM/x.VRAMTop)
		}
		if x.RAMTop > 0 {
			ramMax = math.Max(ramMax, x.RAM/x.RAMTop)
		}
	}
	if vramMax > 0.95 {
		ekle("sorun", "Ekran kartı belleği (VRAM) doldu", "VRAM %%%.0f doldu: doku kalitesini bir kademe düşür, takılmaların sık sebebidir.", 100*vramMax)
	}
	if ramMax > 0.9 {
		ekle("sorun", "RAM doldu", "RAM %%%.0f doldu: arka plandaki programları kapat ya da RAM'i temizle.", 100*ramMax)
	}
	return r
}

// Kayıt listesi (en yeni önce, örnekler hariç)
func kayitListesi() []rapor {
	m, _ := filepath.Glob(filepath.Join(kayitKlasoru(), "*.json"))
	sort.Sort(sort.Reverse(sort.StringSlice(m)))
	var l []rapor
	for _, y := range m {
		b, err := os.ReadFile(y)
		if err != nil {
			continue
		}
		var r rapor
		if json.Unmarshal(b, &r) == nil {
			r.Ornekler = nil
			l = append(l, r)
		}
		if len(l) >= 30 {
			break
		}
	}
	return l
}
