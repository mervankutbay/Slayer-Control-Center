//go:build windows

// 📏 Saniyelik hafif ölçümler: işlemci (toplam, çekirdekler, hız), oyunun en yoğun iş parçacığı, RAM, sayfa okuma,
// sürücü gecikmesi (DPC), disk, ekran kartı yükü (Windows sayaçları) ve arka planda işlemci kullanan programlar.
// Ağır okumalar (sistem/sürücü/disk bilgisi) burada değil, kayıt başlamadan önce sistem.go'da yapılır.
package main

import (
	"math"
	"runtime"
	"strings"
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

// RAM: kullanılan ve toplam GB; sanal bellek (RAM + sayfa dosyası): kullanılan ve toplam GB
func ramOku() (kul, top, commit, commitTop float64) {
	m := memStatus{Length: 64}
	pGlobalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&m)))
	const gb = 1.0 / (1 << 30)
	return float64(m.TotalPhys-m.AvailPhys) * gb, float64(m.TotalPhys) * gb,
		float64(m.TotalPage-m.AvailPage) * gb, float64(m.TotalPage) * gb
}

// ---------- Windows performans sayaçları (PDH) ----------
var (
	pPdhOpenQueryW                = pdh.NewProc("PdhOpenQueryW")
	pPdhAddEnglishCounterW        = pdh.NewProc("PdhAddEnglishCounterW")
	pPdhCollectQueryData          = pdh.NewProc("PdhCollectQueryData")
	pPdhGetFormattedCounterValue  = pdh.NewProc("PdhGetFormattedCounterValue")
	pPdhGetFormattedCounterArrayW = pdh.NewProc("PdhGetFormattedCounterArrayW")
	pPdhGetRawCounterArrayW       = pdh.NewProc("PdhGetRawCounterArrayW")

	pdhDenendi bool
	pdhSorgu   uintptr
	sayac      struct {
		cekirdek, perf, frekans, sayfa, cekirdekPerf, dpc, kesme, diskBos, diskOkuma, guc, enerji uintptr
	}
	sonEnerji  float64
	sonEnerjiZ time.Time
	sonW       = -1.0
)

func pdhKur() {
	if pdhDenendi {
		return
	}
	pdhDenendi = true
	if r, _, _ := pPdhOpenQueryW.Call(0, 0, uintptr(unsafe.Pointer(&pdhSorgu))); r != 0 {
		pdhSorgu = 0
		return
	}
	ekle := func(yol string, h *uintptr) {
		if r, _, _ := pPdhAddEnglishCounterW.Call(pdhSorgu, uintptr(unsafe.Pointer(u16(yol))), 0, uintptr(unsafe.Pointer(h))); r != 0 {
			*h = 0
		}
	}
	ekle(`\Processor(*)\% Processor Time`, &sayac.cekirdek)
	ekle(`\Processor Information(_Total)\% Processor Performance`, &sayac.perf)
	ekle(`\Processor Information(_Total)\Processor Frequency`, &sayac.frekans)
	ekle(`\Memory\Pages Input/sec`, &sayac.sayfa)
	ekle(`\Processor Information(*)\% Processor Performance`, &sayac.cekirdekPerf)
	ekle(`\Processor(_Total)\% DPC Time`, &sayac.dpc)
	ekle(`\Processor(_Total)\% Interrupt Time`, &sayac.kesme)
	ekle(`\PhysicalDisk(_Total)\% Idle Time`, &sayac.diskBos)
	ekle(`\PhysicalDisk(*)\Avg. Disk sec/Read`, &sayac.diskOkuma)
	ekle(`\Energy Meter(*)\Power`, &sayac.guc)
	ekle(`\Energy Meter(*)\Energy`, &sayac.enerji)
	pPdhCollectQueryData.Call(pdhSorgu)
}

// Tek değerli sayaç; okunamazsa -1
func pdhTek(h uintptr) float64 {
	if h == 0 {
		return -1
	}
	var d struct {
		Durum uint32
		_     uint32
		Deger float64
	}
	if r, _, _ := pPdhGetFormattedCounterValue.Call(h, 0x8200 /* DOUBLE | NOCAP100 */, 0, uintptr(unsafe.Pointer(&d))); r != 0 {
		return -1
	}
	return d.Deger
}

// Birden çok örnekli sayaç: BÜYÜK HARF ad → değer. ham: işlenmemiş sayaç değeri (enerji toplamı için)
func pdhDizi(h uintptr, ham bool) map[string]float64 {
	if h == 0 {
		return nil
	}
	var boy, say uint32
	cagir := func(buf uintptr) uintptr {
		if ham {
			r, _, _ := pPdhGetRawCounterArrayW.Call(h, uintptr(unsafe.Pointer(&boy)), uintptr(unsafe.Pointer(&say)), buf)
			return r
		}
		r, _, _ := pPdhGetFormattedCounterArrayW.Call(h, 0x8200, uintptr(unsafe.Pointer(&boy)), uintptr(unsafe.Pointer(&say)), buf)
		return r
	}
	cagir(0)
	if boy == 0 {
		return nil
	}
	buf := make([]byte, boy)
	if cagir(uintptr(unsafe.Pointer(&buf[0]))) != 0 {
		return nil
	}
	m := map[string]float64{}
	oge := 0x18
	if ham {
		oge = 0x30
	}
	for i := 0; i < int(say); i++ {
		o := i * oge
		ad := strings.ToUpper(windowsDizi(*(**uint16)(unsafe.Pointer(&buf[o]))))
		if ham {
			m[ad] = float64(*(*int64)(unsafe.Pointer(&buf[o+0x18])))
		} else {
			m[ad] = *(*float64)(unsafe.Pointer(&buf[o+0x10]))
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

// Saniyelik sayaç okuması. Sırayla: en dolu çekirdek %, en hızlı çekirdeğin anma hızına göre %'si,
// DPC %, kesme %, disk meşgul %, en yavaş diskin okuma süresi (ms), işlemci MHz, işlemci paket gücü (W), sayfa okuma/sn.
// Okunamayanlar -1 (ilk değer 0).
func pdhOku() (cekirdek, perf, dpc, kesme, disk, diskMS, mhz, cpuW, sayfa float64) {
	pdhKur()
	perf, dpc, kesme, disk, diskMS, mhz, cpuW, sayfa = -1, -1, -1, -1, -1, -1, -1, -1
	if pdhSorgu == 0 {
		return
	}
	pPdhCollectQueryData.Call(pdhSorgu)
	for ad, v := range pdhDizi(sayac.cekirdek, false) {
		if !strings.Contains(ad, "TOTAL") && v > cekirdek {
			cekirdek = v
		}
	}
	if f, p := pdhTek(sayac.frekans), pdhTek(sayac.perf); f > 0 && p > 0 {
		mhz = p * f / 100
	}
	sayfa = pdhTek(sayac.sayfa)
	for ad, v := range pdhDizi(sayac.cekirdekPerf, false) {
		if !strings.Contains(ad, "TOTAL") && v > perf {
			perf = v
		}
	}
	if perf < 0 {
		perf = pdhTek(sayac.perf)
	}
	dpc, kesme = pdhTek(sayac.dpc), pdhTek(sayac.kesme)
	for ad, v := range pdhDizi(sayac.diskOkuma, false) {
		if !strings.Contains(ad, "TOTAL") && v*1000 > diskMS {
			diskMS = v * 1000
		}
	}
	if b := pdhTek(sayac.diskBos); b >= 0 {
		disk = math.Max(0, 100-b)
	}
	// İşlemci paket gücü: anlık (mW) ya da toplam enerjinin farkından
	g, gVar := 0.0, false
	for ad, v := range pdhDizi(sayac.guc, false) {
		if strings.HasSuffix(ad, "_PKG") {
			g, gVar = v, true
			break
		}
	}
	if gVar && g > 0 {
		cpuW = g / 1000
		sonW = cpuW
		return
	}
	e, eVar := 0.0, false
	for ad, v := range pdhDizi(sayac.enerji, true) {
		if strings.HasSuffix(ad, "_PKG") {
			e, eVar = v, true
			break
		}
	}
	if !eVar {
		return
	}
	simdi := time.Now()
	if sonEnerjiZ.IsZero() || e < sonEnerji {
		sonEnerji, sonEnerjiZ = e, simdi
	} else if sn := simdi.Sub(sonEnerjiZ).Seconds(); sn > 0.2 {
		if w := (e - sonEnerji) / sn / 1e12; w >= 0 && w < 500 {
			sonW = w
		}
		sonEnerji, sonEnerjiZ = e, simdi
	}
	cpuW = sonW
	return
}

// ---------- Oyunun en yoğun iş parçacığı ----------
// Oyunlar ana işi tek bir iş parçacığında yapar: toplam işlemci %30 görünürken o iş parçacığı bir çekirdeği
// %100 doldurmuş olabilir (işlemci darboğazının asıl göstergesi). Bir çekirdeğin yüzdesi olarak döner, okunamazsa -1.
type izThread struct {
	h   uintptr
	son uint64
}

var (
	izPid   uint32
	izler   = map[uint32]*izThread{}
	izZaman time.Time
)

func enYogunThread(pid uint32) float64 {
	if pid == 0 {
		for id, t := range izler {
			pCloseHandle.Call(t.h)
			delete(izler, id)
		}
		izPid = 0
		return -1
	}
	if izPid != pid {
		for id, t := range izler {
			pCloseHandle.Call(t.h)
			delete(izler, id)
		}
		izPid = pid
		izZaman = time.Time{}
	}
	h, _, _ := pCreateToolhelp32.Call(4 /* TH32CS_SNAPTHREAD */, 0)
	if h == ^uintptr(0) {
		return -1
	}
	defer pCloseHandle.Call(h)
	te := &threadEntry32{}
	te.Size = 0x1c
	simdi := time.Now()
	goruldu := map[uint32]bool{}
	var enCok uint64
	for r, _, _ := pThread32First.Call(h, uintptr(unsafe.Pointer(te))); r != 0; r, _, _ = pThread32Next.Call(h, uintptr(unsafe.Pointer(te))) {
		if te.OwnerProcessID != pid {
			continue
		}
		id := te.ThreadID
		goruldu[id] = true
		t := izler[id]
		if t == nil {
			th, _, _ := pOpenThread.Call(0x0800 /* THREAD_QUERY_LIMITED_INFORMATION */, 0, uintptr(id))
			if th == 0 {
				continue
			}
			t = &izThread{h: th}
			izler[id] = t
		}
		var c, e, k, u filetime
		if r, _, _ := pGetThreadTimes.Call(t.h, uintptr(unsafe.Pointer(&c)), uintptr(unsafe.Pointer(&e)), uintptr(unsafe.Pointer(&k)), uintptr(unsafe.Pointer(&u))); r == 0 {
			continue
		}
		top := k.u() + u.u()
		if t.son != 0 && t.son <= top && top-t.son > enCok {
			enCok = top - t.son
		}
		t.son = top
	}
	for id, t := range izler {
		if !goruldu[id] {
			pCloseHandle.Call(t.h)
			delete(izler, id)
		}
	}
	onceki := izZaman
	izZaman = simdi
	if onceki.IsZero() {
		return -1
	}
	sn := simdi.Sub(onceki).Seconds()
	if sn <= 0 {
		return -1
	}
	y := float64(enCok) / 1e7 / sn * 100 // 100 ns birimi
	if y > 100 {
		y = 100
	}
	return y
}

// ---------- İşlemci kullanan programlar ----------
// Son çağrıdan beri her programın (küçük harf, .exe'siz ad) tüm işlemciden aldığı pay %. İlk çağrıda nil.
type izSurec struct {
	h   uintptr
	son uint64
	ad  string
}

var (
	surecler   = map[uint32]*izSurec{}
	surecZaman time.Time
)

func surecTara() map[string]float64 {
	h, _, _ := pCreateToolhelp32.Call(2 /* TH32CS_SNAPPROCESS */, 0)
	if h == ^uintptr(0) {
		return nil
	}
	defer pCloseHandle.Call(h)
	pe := &processEntry32{}
	pe.Size = 0x238
	simdi := time.Now()
	sn := simdi.Sub(surecZaman).Seconds()
	ilk := surecZaman.IsZero()
	surecZaman = simdi
	pay := map[string]float64{}
	goruldu := map[uint32]bool{}
	for r, _, _ := pProcess32FirstW.Call(h, uintptr(unsafe.Pointer(pe))); r != 0; r, _, _ = pProcess32NextW.Call(h, uintptr(unsafe.Pointer(pe))) {
		pid := pe.ProcessID
		if pid == 0 {
			continue
		}
		goruldu[pid] = true
		p := surecler[pid]
		if p == nil {
			ph, _, _ := pOpenProcess.Call(0x1000 /* PROCESS_QUERY_LIMITED_INFORMATION */, 0, uintptr(pid))
			if ph == 0 {
				continue
			}
			ad := strings.ToLower(syscall.UTF16ToString(pe.ExeFile[:]))
			ad = strings.TrimSuffix(ad, ".exe")
			p = &izSurec{h: ph, ad: ad}
			surecler[pid] = p
		}
		var c, x, k, u filetime
		if r, _, _ := pGetProcessTimes.Call(p.h, uintptr(unsafe.Pointer(&c)), uintptr(unsafe.Pointer(&x)), uintptr(unsafe.Pointer(&k)), uintptr(unsafe.Pointer(&u))); r == 0 {
			continue
		}
		top := k.u() + u.u()
		if !ilk && p.son != 0 && p.son <= top && sn > 0 {
			pay[p.ad] += float64(top-p.son) / 1e7 / sn / float64(runtime.NumCPU()) * 100
		}
		p.son = top
	}
	for pid, p := range surecler {
		if !goruldu[pid] {
			pCloseHandle.Call(p.h)
			delete(surecler, pid)
		}
	}
	if ilk {
		return nil
	}
	return pay
}

// ---------- Güç kaynağı ----------
func prizde() bool {
	var d struct {
		ACLine, Pil, PilYuzde, Sistem uint8
		Omur, TamOmur                 uint32
	}
	pGetSystemPowerStatus.Call(uintptr(unsafe.Pointer(&d)))
	return d.ACLine != 0
}

// ---------- Ekran kartı yükü (Windows'un sayacı; NVIDIA okunamazsa) ----------
// En yoğun ekran kartının 3D motor yükü %; okunamazsa -1
var (
	gpuDenendi         bool
	gpuSorgu, gpuSayac uintptr
)

func gpuYukuWindows() float64 {
	if !gpuDenendi {
		gpuDenendi = true
		if r, _, _ := pPdhOpenQueryW.Call(0, 0, uintptr(unsafe.Pointer(&gpuSorgu))); r == 0 {
			if r, _, _ := pPdhAddEnglishCounterW.Call(gpuSorgu, uintptr(unsafe.Pointer(u16(`\GPU Engine(*engtype_3D)\Utilization Percentage`))), 0, uintptr(unsafe.Pointer(&gpuSayac))); r != 0 {
				gpuSayac = 0
			}
		}
	}
	if gpuSayac == 0 {
		return -1
	}
	pPdhCollectQueryData.Call(gpuSorgu)
	kart := map[string]float64{} // LUID (kart) → toplam 3D yükü
	for ad, v := range pdhDizi(gpuSayac, false) {
		if !strings.Contains(ad, "ENGTYPE_3D") {
			continue
		}
		if i := strings.Index(ad, "LUID_"); i >= 0 {
			ad = ad[i:]
			if j := strings.Index(ad, "_PHYS"); j > 0 {
				ad = ad[:j]
			}
		}
		kart[ad] += v
	}
	if len(kart) == 0 {
		return -1
	}
	enY := 0.0
	for _, v := range kart {
		enY = math.Max(enY, v)
	}
	return math.Min(100, enY)
}
