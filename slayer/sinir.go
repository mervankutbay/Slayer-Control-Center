//go:build windows

// 🌡️ Isı sınırlayıcı: bütün modlarda işlemciyi hedef sıcaklığın (70/75/80 °C) altında tutar.
// Serinken sınırsız çalışır; hedefe yaklaşınca Windows'un "en yüksek işlemci hızı" ayarını adım adım düşürür,
// soğuyunca geri açar. Sürücü gerekmez (powercfg). Her adım isi-kayit.csv'ye yazılır (ölçüp ayarlamak için).
// Ayrıca: işlemcinin gerçek hızı ve paket gücü (W), Windows performans sayaçlarından (PDH).
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

const (
	islemciAlt   = "54533251-82be-4824-96c1-47b60b740d00"
	frekansMaxP  = "75b0ae3f-bce0-45a7-8c89-c9611c25e100" // P çekirdekler (MHz, 0 = sınırsız)
	frekansMaxE  = "75b0ae3f-bce0-45a7-8c89-c9611c25e101" // E çekirdekler
	enYuksekMHz  = 5500                                   // i7-14700HX P çekirdek turbo
	eCekirdekMax = 3900                                   // i7-14700HX E çekirdek turbo
	enDusukMHz   = 1600
)

var (
	sinirMu    sync.Mutex
	sinirDurum = map[string]any{"aktif": false}
	sinirCanli bool // açıkken PowerShell yardımcısı kapatılmasın
)

// ---------- Gerçek işlemci hızı (Windows performans sayaçları, PDH) ----------
var (
	pdh                           = syscall.NewLazyDLL("pdh.dll")
	pPdhOpenQueryW                = pdh.NewProc("PdhOpenQueryW")
	pPdhAddEnglishCounterW        = pdh.NewProc("PdhAddEnglishCounterW")
	pPdhCollectQueryData          = pdh.NewProc("PdhCollectQueryData")
	pPdhGetFormattedCounterValue  = pdh.NewProc("PdhGetFormattedCounterValue")
	pPdhGetFormattedCounterArrayW = pdh.NewProc("PdhGetFormattedCounterArrayW")
	pdhMu                         sync.Mutex
	pdhSorgu, pdhPerf, pdhTaban   uintptr
)

type pdhDeger struct {
	Durum uint32
	_     uint32
	Deger float64
}

func pdhKur() bool {
	if pdhSorgu != 0 {
		return true
	}
	if r, _, _ := pPdhOpenQueryW.Call(0, 0, uintptr(unsafe.Pointer(&pdhSorgu))); r != 0 {
		pdhSorgu = 0
		return false
	}
	ekle := func(yol string, h *uintptr) bool {
		p, _ := syscall.UTF16PtrFromString(yol)
		r, _, _ := pPdhAddEnglishCounterW.Call(pdhSorgu, uintptr(unsafe.Pointer(p)), 0, uintptr(unsafe.Pointer(h)))
		return r == 0
	}
	if !ekle(`\Processor Information(_Total)\% Processor Performance`, &pdhPerf) || !ekle(`\Processor Information(_Total)\Processor Frequency`, &pdhTaban) {
		return false
	}
	pPdhCollectQueryData.Call(pdhSorgu)
	return true
}

// Ortalama gerçek işlemci hızı (MHz). Okunamazsa 0.
func gercekMHz() int {
	pdhMu.Lock()
	defer pdhMu.Unlock()
	if !pdhKur() {
		return 0
	}
	pPdhCollectQueryData.Call(pdhSorgu)
	var a, b pdhDeger
	if r, _, _ := pPdhGetFormattedCounterValue.Call(pdhPerf, 0x200, 0, uintptr(unsafe.Pointer(&a))); r != 0 {
		return 0
	}
	if r, _, _ := pPdhGetFormattedCounterValue.Call(pdhTaban, 0x200, 0, uintptr(unsafe.Pointer(&b))); r != 0 {
		return 0
	}
	return int(a.Deger * b.Deger / 100)
}

// ---------- Windows'un en yüksek işlemci hızı ayarı ----------
func frekansSiniri(mhz int) error {
	p, e := strconv.Itoa(mhz), strconv.Itoa(mhz)
	if mhz > 0 {
		e = strconv.Itoa(min(mhz, eCekirdekMax))
	}
	for _, a := range [][]string{
		{"/setacvalueindex", "SCHEME_CURRENT", islemciAlt, frekansMaxP, p}, {"/setdcvalueindex", "SCHEME_CURRENT", islemciAlt, frekansMaxP, p},
		{"/setacvalueindex", "SCHEME_CURRENT", islemciAlt, frekansMaxE, e}, {"/setdcvalueindex", "SCHEME_CURRENT", islemciAlt, frekansMaxE, e},
		{"/setactive", "SCHEME_CURRENT"},
	} {
		if out, err := gizliCalistir("powercfg", a...); err != nil {
			return fmt.Errorf("%s", out)
		}
	}
	return nil
}

// Uygulanan hedef: oyun profili açıksa onun ısı sınırı, değilse ayardaki
func isiHedefi() int {
	switch p := profilIsi(); {
	case p > 0:
		return p
	case p == -1:
		return 0
	}
	return isiTemel()
}

// Ayarlardaki ısı sınırı (profilden bağımsız)
func isiTemel() int {
	ayarMu.Lock()
	defer ayarMu.Unlock()
	if ayar.IsiSinirKapali {
		return 0
	}
	if ayar.IsiHedef == 0 {
		return 70
	}
	return ayar.IsiHedef
}

// ---------- Kayıt (ölçmek için): zaman, hedef, işlemci °C, ekran kartı °C, sınır MHz, gerçek MHz, işlemci % ----------
func kayitYaz(satir string) {
	yol := filepath.Join(klasor(), "isi-kayit.csv")
	if fi, err := os.Stat(yol); err == nil && fi.Size() > 3<<20 {
		os.Rename(yol, yol+".eski")
	}
	yeni := false
	if _, err := os.Stat(yol); err != nil {
		yeni = true
	}
	f, err := os.OpenFile(yol, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	if yeni {
		f.WriteString("zaman;hedef;cpu_c;gpu_c;sinir_mhz;gercek_mhz;cpu_yuzde\r\n")
	}
	f.WriteString(satir + "\r\n")
}

// ---------- Ana döngü ----------
func isiSinirlayici() {
	frekansSiniri(0) // önceki çalışma yarıda kaldıysa sınırı kaldır
	sinir, soguk, yazilan := 0, 0, 0
	for {
		hedef := isiHedefi()
		aktif, cpuC, gpuC := false, 0, 0
		sinirMu.Lock()
		sinirCanli = hedef > 0
		sinirMu.Unlock()
		if hedef > 0 {
			if r, err := yard.sor("isi"); err == nil {
				if ok, _ := r["ok"].(bool); ok {
					cpuC, gpuC = int(sayiAl(r["cpu"])), int(sayiAl(r["gpu"]))
					cpuC = sinirCPU(cpuC)
					aktif = cpuC > 0 // bütün modlarda (Dengeli'de oynanan oyunlar için de)
				}
			}
		}
		mhz := gercekMHz()
		tavan := profilTavan() // oyun profilinin sabit hız tavanı (ısıdan bağımsız, baştan uygulanır)
		ust := enYuksekMHz
		if tavan > 0 {
			ust = tavan
		}
		if !aktif {
			sinir, soguk = 0, 0
		} else if cpuC >= hedef-1 {
			adim := 300
			if cpuC >= hedef+3 {
				adim = 500
			}
			if sinir == 0 {
				sinir = ust
				if mhz > 0 && mhz < sinir {
					sinir = mhz // şu anki hızdan kısmaya başla (yoksa ilk adımlar boşa gider)
				}
			}
			sinir = max(enDusukMHz, sinir-adim)
			soguk = 0
		} else if cpuC <= hedef-5 && sinir > 0 {
			if soguk++; soguk > 2 { // 6 sn boyunca serinse biraz aç
				sinir += 500
				soguk = 0
				if sinir >= ust {
					sinir = 0
				}
			}
		} else {
			soguk = 0
		}
		uygula := sinir // ısı sınırının kıstığı değer ile profil tavanının küçüğü
		if tavan > 0 && (uygula == 0 || tavan < uygula) {
			uygula = tavan
		}
		if uygula != yazilan {
			if err := frekansSiniri(uygula); err == nil {
				yazilan = uygula
			}
		}
		if aktif && (sinir > 0 || cpuC >= hedef-3) {
			kayitYaz(fmt.Sprintf("%s;%d;%d;%d;%d;%d;%.0f", time.Now().Format("2006-01-02 15:04:05"), hedef, cpuC, gpuC, sinir, mhz, cpuYuzde()))
		}
		sinirMu.Lock()
		sinirDurum = map[string]any{"aktif": aktif, "hedef": hedef, "sinirMHz": sinir, "tavan": tavan, "mhz": mhz, "cpuC": cpuC}
		sinirMu.Unlock()
		if hedef > 0 {
			time.Sleep(2 * time.Second)
		} else {
			time.Sleep(5 * time.Second)
		}
	}
}

func sinirBilgi() map[string]any {
	sinirMu.Lock()
	defer sinirMu.Unlock()
	m := map[string]any{}
	for k, v := range sinirDurum {
		m[k] = v
	}
	m["hedefAyar"] = isiTemel()
	m["uygulanan"] = isiHedefi()
	return m
}

// Sınırlayıcının baktığı işlemci sıcaklığı: son 3 okumanın ortalaması
// (HX işlemcilerde anlık sıçramalar olur; tek okumaya göre kısmak gereksiz dalgalanma yapar)
var sonIsilar []int

func sinirCPU(c int) int {
	if c <= 0 {
		return c
	}
	sonIsilar = append(sonIsilar, c)
	if len(sonIsilar) > 3 {
		sonIsilar = sonIsilar[len(sonIsilar)-3:]
	}
	t := 0
	for _, x := range sonIsilar {
		t += x
	}
	return (t + len(sonIsilar)/2) / len(sonIsilar)
}

// ---------- Birden çok örnekli sayaçlar (ör. \Energy Meter(*)\Power) ----------
type pdhOge struct {
	Ad    *uint16
	Durum uint32
	_     uint32
	Deger float64
}

// Sayacın bütün örneklerini okur: ad → değer
func pdhDizi(sayac uintptr) map[string]float64 {
	var boy, say uint32
	r, _, _ := pPdhGetFormattedCounterArrayW.Call(sayac, 0x8200 /* DOUBLE | NOCAP100 */, uintptr(unsafe.Pointer(&boy)), uintptr(unsafe.Pointer(&say)), 0)
	if uint32(r) != 0x800007D2 /* PDH_MORE_DATA */ || boy == 0 {
		return nil
	}
	buf := make([]byte, boy)
	if r, _, _ := pPdhGetFormattedCounterArrayW.Call(sayac, 0x8200, uintptr(unsafe.Pointer(&boy)), uintptr(unsafe.Pointer(&say)), uintptr(unsafe.Pointer(&buf[0]))); r != 0 {
		return nil
	}
	m := map[string]float64{}
	for i := 0; i < int(say); i++ {
		o := (*pdhOge)(unsafe.Pointer(&buf[i*int(unsafe.Sizeof(pdhOge{}))]))
		if o.Durum == 0 || o.Durum == 1 { // PDH_CSTATUS_VALID_DATA / NEW_DATA
			m[windowsDizi(o.Ad)] = o.Deger
		}
	}
	return m
}

// İşlemci paketi mi (RAPL_Package0_PKG)
func paket(ad string) bool {
	a := strings.ToUpper(ad)
	return strings.HasSuffix(a, "_PKG") || strings.Contains(a, "PKG")
}

// İşlemci paket gücü (W). Okunamazsa -1.
var (
	gucMu                sync.Mutex
	gucSorgu, gucP, gucE uintptr
	gucKur               int // 0 denenmedi, 1 hazır, -1 yok
	sonEnerji            float64
	sonEnerjiZ           time.Time
)

func cpuGucW() float64 {
	gucMu.Lock()
	defer gucMu.Unlock()
	if gucKur == -1 {
		return -1
	}
	if gucKur == 0 {
		gucKur = -1
		if r, _, _ := pPdhOpenQueryW.Call(0, 0, uintptr(unsafe.Pointer(&gucSorgu))); r != 0 {
			return -1
		}
		ekle := func(yol string, h *uintptr) {
			p, _ := syscall.UTF16PtrFromString(yol)
			if r, _, _ := pPdhAddEnglishCounterW.Call(gucSorgu, uintptr(unsafe.Pointer(p)), 0, uintptr(unsafe.Pointer(h))); r != 0 {
				*h = 0
			}
		}
		ekle(`\Energy Meter(*)\Power`, &gucP)
		ekle(`\Energy Meter(*)\Energy`, &gucE)
		if gucP == 0 && gucE == 0 {
			return -1
		}
		gucKur = 1
	}
	if r, _, _ := pPdhCollectQueryData.Call(gucSorgu); r != 0 {
		return -1
	}
	if gucP != 0 { // anlık güç, miliwatt
		t, var_ := 0.0, false
		for ad, v := range pdhDizi(gucP) {
			if paket(ad) {
				t, var_ = t+v, true
			}
		}
		if var_ && t > 0 {
			return t / 1000
		}
	}
	if gucE != 0 { // toplam enerji (pikowatt-saat): iki okuma arasındaki farktan
		t, var_ := 0.0, false
		for ad, v := range pdhDizi(gucE) {
			if paket(ad) {
				t, var_ = t+v, true
			}
		}
		if var_ {
			simdi := time.Now()
			defer func() { sonEnerji, sonEnerjiZ = t, simdi }()
			if sn := simdi.Sub(sonEnerjiZ).Seconds(); !sonEnerjiZ.IsZero() && sn > 0.2 && sn < 60 && t >= sonEnerji {
				w := (t - sonEnerji) * 3600 / 1e12 / sn
				if w > 0 && w < 300 {
					return w
				}
			}
		}
	}
	return -1
}

// Windows'un sıfırla biten UTF-16 dizisini Go dizisine çevir
func windowsDizi(p *uint16) string {
	if p == nil {
		return ""
	}
	var s []uint16
	for i := 0; i < 256; i++ {
		c := *(*uint16)(unsafe.Add(unsafe.Pointer(p), 2*i))
		if c == 0 {
			break
		}
		s = append(s, c)
	}
	return syscall.UTF16ToString(s)
}
