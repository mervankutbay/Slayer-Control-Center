//go:build windows

// 📏 Saniyelik hafif ölçümler: işlemci (toplam, çekirdekler, hız), oyunun en yoğun iş parçacığı, RAM, sayfa okuma,
// sürücü gecikmesi (DPC), disk, ekran kartı yükü (Windows sayaçları) ve arka planda işlemci kullanan programlar.
// Ağır okumalar (sistem/sürücü/disk bilgisi) burada değil, kayıt başlamadan önce sistem.go'da yapılır.
package main

import (
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

// ---------- Toplam işlemci ----------
var oncekiCPU [3]uint64

func cpuToplam() float64 {
	var idle, kern, usr filetime
	pGetSystemTimes.Call(uintptr(unsafe.Pointer(&idle)), uintptr(unsafe.Pointer(&kern)), uintptr(unsafe.Pointer(&usr)))
	i, k, u := idle.u(), kern.u(), usr.u()
	di, dk, du := i-oncekiCPU[0], k-oncekiCPU[1], u-oncekiCPU[2]
	oncekiCPU = [3]uint64{i, k, u}
	toplam := dk + du
	if toplam == 0 || di > toplam {
		return 0
	}
	return float64(toplam-di) * 100 / float64(toplam)
}

// ---------- RAM ----------
type memStatus struct {
	Length, MemoryLoad                               uint32
	TotalPhys, AvailPhys, TotalPage, AvailPage       uint64
	TotalVirtual, AvailVirtual, AvailExtendedVirtual uint64
}

// kullanılan GB, toplam GB, sanal bellek (RAM + sayfa dosyası) doluluğu %
func ramOku() (kul, top, commit float64) {
	m := memStatus{Length: 64}
	pGlobalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&m)))
	gb := func(b uint64) float64 { return float64(b) / (1 << 30) }
	top = gb(m.TotalPhys)
	kul = top - gb(m.AvailPhys)
	if m.TotalPage > 0 {
		commit = float64(m.TotalPage-m.AvailPage) * 100 / float64(m.TotalPage)
	}
	return
}

// ---------- Windows performans sayaçları (PDH) ----------
var (
	pPdhOpenQueryW                = pdh.NewProc("PdhOpenQueryW")
	pPdhAddEnglishCounterW        = pdh.NewProc("PdhAddEnglishCounterW")
	pPdhCollectQueryData          = pdh.NewProc("PdhCollectQueryData")
	pPdhGetFormattedCounterValue  = pdh.NewProc("PdhGetFormattedCounterValue")
	pPdhGetFormattedCounterArrayW = pdh.NewProc("PdhGetFormattedCounterArrayW")

	pdhMu    sync.Mutex
	pdhHazir bool
	pdhSorgu uintptr
	sayac    struct {
		cekirdek, perf, taban, sayfa, cekirdekPerf, dpc, kesme, diskBos, diskOkuma, guc, enerji uintptr
	}
	sonEnerji  float64
	sonEnerjiZ time.Time
)

func pdhKur() bool {
	if pdhHazir {
		return true
	}
	if r, _, _ := pPdhOpenQueryW.Call(0, 0, uintptr(unsafe.Pointer(&pdhSorgu))); r != 0 {
		return false
	}
	ekle := func(yol string, h *uintptr) {
		if r, _, _ := pPdhAddEnglishCounterW.Call(pdhSorgu, uintptr(unsafe.Pointer(u16(yol))), 0, uintptr(unsafe.Pointer(h))); r != 0 {
			*h = 0
		}
	}
	ekle(`\Processor(*)\% Processor Time`, &sayac.cekirdek)
	ekle(`\Processor Information(_Total)\% Processor Performance`, &sayac.perf)
	ekle(`\Processor Information(_Total)\Processor Frequency`, &sayac.taban)
	ekle(`\Memory\Pages Input/sec`, &sayac.sayfa)
	ekle(`\Processor Information(*)\% Processor Performance`, &sayac.cekirdekPerf)
	ekle(`\Processor(_Total)\% DPC Time`, &sayac.dpc)
	ekle(`\Processor(_Total)\% Interrupt Time`, &sayac.kesme)
	ekle(`\PhysicalDisk(_Total)\% Idle Time`, &sayac.diskBos)
	ekle(`\PhysicalDisk(*)\Avg. Disk sec/Read`, &sayac.diskOkuma)
	ekle(`\Energy Meter(*)\Power`, &sayac.guc)
	ekle(`\Energy Meter(*)\Energy`, &sayac.enerji)
	pPdhCollectQueryData.Call(pdhSorgu)
	pdhHazir = true
	return true
}

type pdhDeger struct {
	Durum uint32
	_     uint32
	Deger float64
}

// Tek değerli sayaç; okunamazsa -1
func pdhTek(h uintptr) float64 {
	if h == 0 {
		return -1
	}
	var d pdhDeger
	if r, _, _ := pPdhGetFormattedCounterValue.Call(h, 0x8200 /* DOUBLE | NOCAP100 */, 0, uintptr(unsafe.Pointer(&d))); r != 0 || d.Durum > 1 {
		return -1
	}
	return d.Deger
}

type pdhOge struct {
	Ad    *uint16
	Durum uint32
	_     uint32
	Deger float64
}

// Birden çok örnekli sayaç: ad → değer
func pdhDizi(h uintptr) map[string]float64 {
	if h == 0 {
		return nil
	}
	var boy, say uint32
	r, _, _ := pPdhGetFormattedCounterArrayW.Call(h, 0x8200, uintptr(unsafe.Pointer(&boy)), uintptr(unsafe.Pointer(&say)), 0)
	if uint32(r) != 0x800007D2 /* PDH_MORE_DATA */ || boy == 0 {
		return nil
	}
	buf := make([]byte, boy)
	if r, _, _ := pPdhGetFormattedCounterArrayW.Call(h, 0x8200, uintptr(unsafe.Pointer(&boy)), uintptr(unsafe.Pointer(&say)), uintptr(unsafe.Pointer(&buf[0]))); r != 0 {
		return nil
	}
	m := map[string]float64{}
	for i := 0; i < int(say); i++ {
		o := (*pdhOge)(unsafe.Pointer(&buf[i*int(unsafe.Sizeof(pdhOge{}))]))
		if o.Durum <= 1 {
			m[windowsDizi(o.Ad)] = o.Deger
		}
	}
	return m
}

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

// Saniyelik sayaç okuması
type pdhSonuc struct {
	enYogunCekirdek float64 // en dolu mantıksal çekirdek %
	ghz             float64 // ortalama işlemci hızı
	enHizliGHz      float64 // en hızlı çekirdeğin hızı
	perf            float64 // anma hızına göre % (100 = taban hız, turboda 100'ün üstü)
	enHizliPerf     float64
	sayfaGiris      float64 // sn'de diskten okunan sayfa (RAM yetmeyince artar)
	dpc, kesme      float64 // sürücü kesmelerinin işlemci payı %
	diskMesgul      float64 // %
	diskOkumaMS     float64 // en yavaş diskin ortalama okuma süresi
	cpuW            float64 // işlemci paket gücü (W), okunamazsa -1
}

func pdhOku() pdhSonuc {
	pdhMu.Lock()
	defer pdhMu.Unlock()
	s := pdhSonuc{enYogunCekirdek: -1, cpuW: -1, dpc: -1, kesme: -1, diskMesgul: -1, diskOkumaMS: -1}
	if !pdhKur() {
		return s
	}
	pPdhCollectQueryData.Call(pdhSorgu)
	for ad, v := range pdhDizi(sayac.cekirdek) {
		if !strings.Contains(strings.ToUpper(ad), "TOTAL") && v > s.enYogunCekirdek {
			s.enYogunCekirdek = min(v, 100)
		}
	}
	taban := pdhTek(sayac.taban)
	if p := pdhTek(sayac.perf); p > 0 && taban > 0 {
		s.perf, s.ghz = p, p*taban/100/1000
	}
	for ad, v := range pdhDizi(sayac.cekirdekPerf) {
		if strings.Contains(strings.ToUpper(ad), "TOTAL") {
			continue
		}
		if v > s.enHizliPerf {
			s.enHizliPerf = v
			if taban > 0 {
				s.enHizliGHz = v * taban / 100 / 1000
			}
		}
	}
	s.sayfaGiris = pdhTek(sayac.sayfa)
	s.dpc, s.kesme = pdhTek(sayac.dpc), pdhTek(sayac.kesme)
	if b := pdhTek(sayac.diskBos); b >= 0 {
		s.diskMesgul = max(0, 100-b)
	}
	for ad, v := range pdhDizi(sayac.diskOkuma) {
		if !strings.Contains(strings.ToUpper(ad), "TOTAL") && v*1000 > s.diskOkumaMS {
			s.diskOkumaMS = v * 1000
		}
	}
	// İşlemci paket gücü: anlık (mW) ya da toplam enerjinin (pWh) farkından
	t, var_ := 0.0, false
	for ad, v := range pdhDizi(sayac.guc) {
		if strings.HasSuffix(strings.ToUpper(ad), "_PKG") {
			t, var_ = t+v, true
		}
	}
	if var_ && t > 0 {
		s.cpuW = t / 1000
	} else {
		e, evar := 0.0, false
		for ad, v := range pdhDizi(sayac.enerji) {
			if strings.HasSuffix(strings.ToUpper(ad), "_PKG") {
				e, evar = e+v, true
			}
		}
		if evar {
			simdi := time.Now()
			if sn := simdi.Sub(sonEnerjiZ).Seconds(); !sonEnerjiZ.IsZero() && sn > 0.2 && e >= sonEnerji {
				if w := (e - sonEnerji) * 3600 / 1e12 / sn; w > 0 && w < 500 {
					s.cpuW = w
				}
			}
			sonEnerji, sonEnerjiZ = e, simdi
		}
	}
	return s
}

// ---------- Oyunun en yoğun iş parçacığı ----------
// Oyunlar ana işi tek bir iş parçacığında yapar: toplam işlemci %30 görünürken o iş parçacığı bir çekirdeği
// %100 doldurmuş olabilir (işlemci darboğazının asıl göstergesi). Bir çekirdeğin yüzdesi olarak döner, okunamazsa -1.
var (
	threadOnce  map[uint32]uint64
	threadPid   uint32
	threadZaman time.Time
)

func enYogunThread(pid uint32) float64 {
	if pid == 0 {
		threadOnce = nil
		return -1
	}
	h, _, _ := pCreateToolhelp32.Call(4 /* TH32CS_SNAPTHREAD */, 0)
	if h == ^uintptr(0) {
		return -1
	}
	defer pCloseHandle.Call(h)
	simdi := time.Now()
	yeni := map[uint32]uint64{}
	var t threadEntry32
	t.Size = uint32(unsafe.Sizeof(t))
	for r, _, _ := pThread32First.Call(h, uintptr(unsafe.Pointer(&t))); r != 0; r, _, _ = pThread32Next.Call(h, uintptr(unsafe.Pointer(&t))) {
		if t.OwnerProcessID != pid {
			continue
		}
		th, _, _ := pOpenThread.Call(0x0800 /* THREAD_QUERY_LIMITED_INFORMATION */, 0, uintptr(t.ThreadID))
		if th == 0 {
			continue
		}
		var c, e, k, u filetime
		if r, _, _ := pGetThreadTimes.Call(th, uintptr(unsafe.Pointer(&c)), uintptr(unsafe.Pointer(&e)), uintptr(unsafe.Pointer(&k)), uintptr(unsafe.Pointer(&u))); r != 0 {
			yeni[t.ThreadID] = k.u() + u.u()
		}
		pCloseHandle.Call(th)
	}
	sonuc := -1.0
	if pid == threadPid && threadOnce != nil {
		sn := simdi.Sub(threadZaman).Seconds()
		if sn > 0.2 {
			for id, z := range yeni {
				if o, ok := threadOnce[id]; ok && z >= o {
					if y := float64(z-o) / 1e7 / sn * 100; y > sonuc { // 100 ns birimi
						sonuc = min(y, 100)
					}
				}
			}
		}
	}
	threadOnce, threadPid, threadZaman = yeni, pid, simdi
	return sonuc
}

// ---------- Arka planda işlemci kullanan programlar ----------
type surec struct {
	Ad  string  `json:"ad"`
	Pay float64 `json:"pay"` // tüm işlemcinin yüzdesi
}

var (
	surecOnce   map[uint32]uint64
	surecAd     map[uint32]string
	surecZaman  time.Time
	cekirdekSay = float64(max(1, runtimeCPU()))
)

// Son çağrıdan beri her programın işlemci payı (oyun hariç). kendi: bu programın payı.
func surecTara(oyunPid uint32) (l []surec, kendi float64) {
	h, _, _ := pCreateToolhelp32.Call(2 /* TH32CS_SNAPPROCESS */, 0)
	if h == ^uintptr(0) {
		return nil, -1
	}
	defer pCloseHandle.Call(h)
	simdi := time.Now()
	benim, _, _ := pGetCurrentProcessId.Call()
	yeni, adlar := map[uint32]uint64{}, map[uint32]string{}
	var e processEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	for r, _, _ := pProcess32FirstW.Call(h, uintptr(unsafe.Pointer(&e))); r != 0; r, _, _ = pProcess32NextW.Call(h, uintptr(unsafe.Pointer(&e))) {
		if e.ProcessID == 0 {
			continue
		}
		ph, _, _ := pOpenProcess.Call(0x1000, 0, uintptr(e.ProcessID))
		if ph == 0 {
			continue
		}
		var c, x, k, u filetime
		if r, _, _ := pGetProcessTimes.Call(ph, uintptr(unsafe.Pointer(&c)), uintptr(unsafe.Pointer(&x)), uintptr(unsafe.Pointer(&k)), uintptr(unsafe.Pointer(&u))); r != 0 {
			yeni[e.ProcessID] = k.u() + u.u()
			adlar[e.ProcessID] = strings.TrimSuffix(syscall.UTF16ToString(e.ExeFile[:]), ".exe")
		}
		pCloseHandle.Call(ph)
	}
	if surecOnce != nil {
		sn := simdi.Sub(surecZaman).Seconds()
		if sn > 0.5 {
			for pid, z := range yeni {
				o, ok := surecOnce[pid]
				if !ok || z < o {
					continue
				}
				pay := float64(z-o) / 1e7 / sn / cekirdekSay * 100
				switch {
				case pid == uint32(benim):
					kendi = pay
				case pid == oyunPid:
				case pay >= 0.05:
					l = append(l, surec{adlar[pid], pay})
				}
			}
		}
	}
	surecOnce, surecAd, surecZaman = yeni, adlar, simdi
	return l, kendi
}

// ---------- Güç kaynağı ----------
func prizde() bool {
	var d struct {
		ACLine, Pil, PilYuzde, Sistem uint8
		Omur, TamOmur                 uint32
	}
	if r, _, _ := pGetSystemPowerStatus.Call(uintptr(unsafe.Pointer(&d))); r == 0 {
		return true
	}
	return d.ACLine != 0 // 1 prizde, 255 bilinmiyor (masaüstü)
}

// ---------- Ekran kartı yükü (Windows'un sayacı; NVIDIA dışı kartlar ve yedek için) ----------
// En yoğun ekran kartının 3D motor yükü %; okunamazsa -1
var gpuSorgu, gpuSayac uintptr

func gpuYukuWindows() float64 {
	if gpuSorgu == 0 {
		if r, _, _ := pPdhOpenQueryW.Call(0, 0, uintptr(unsafe.Pointer(&gpuSorgu))); r != 0 {
			return -1
		}
		pPdhAddEnglishCounterW.Call(gpuSorgu, uintptr(unsafe.Pointer(u16(`\GPU Engine(*engtype_3D)\Utilization Percentage`))), 0, uintptr(unsafe.Pointer(&gpuSayac)))
		pPdhCollectQueryData.Call(gpuSorgu)
		return -1
	}
	if gpuSayac == 0 {
		return -1
	}
	pPdhCollectQueryData.Call(gpuSorgu)
	kart := map[string]float64{} // LUID (kart) → toplam 3D yükü
	for ad, v := range pdhDizi(gpuSayac) {
		a := strings.ToUpper(ad)
		if !strings.Contains(a, "ENGTYPE_3D") {
			continue
		}
		i := strings.Index(a, "LUID_")
		j := strings.Index(a, "_PHYS")
		if i < 0 || j < i {
			continue
		}
		kart[a[i:j]] += v
	}
	if len(kart) == 0 {
		return -1
	}
	enY := 0.0
	for _, v := range kart {
		enY = max(enY, v)
	}
	return min(enY, 100)
}

func runtimeCPU() int { return runtime.NumCPU() }
