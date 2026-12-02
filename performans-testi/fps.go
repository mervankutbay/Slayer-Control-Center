//go:build windows

// 🎮 FPS: Windows'un olay kaydını (ETW) dinler, PresentMon'un yöntemi. Oyun ekrana her kare bastığında DXGI
// "Present" olayı yazar; biz sayarız. Oyuna hiçbir şey enjekte edilmez (Vanguard/anti-cheat ile sorunsuz).
// DirectX 10/11/12 oyunları (LoL, Valorant, CS2, Fortnite...). Vulkan/OpenGL oyunlarda görünmeyebilir.
package main

import (
	"errors"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"syscall"
	"unsafe"
)

var (
	pStartTraceW       = advapi32.NewProc("StartTraceW")
	pControlTraceW     = advapi32.NewProc("ControlTraceW")
	pEnableTraceEx2    = advapi32.NewProc("EnableTraceEx2")
	pOpenTraceW        = advapi32.NewProc("OpenTraceW")
	pProcessTrace      = advapi32.NewProc("ProcessTrace")
	pCloseTrace        = advapi32.NewProc("CloseTrace")
	pGetCurrentThread  = kernel32.NewProc("GetCurrentThread")
	pSetThreadPriority = kernel32.NewProc("SetThreadPriority")

	dxgiGUID = [16]byte{0x36, 0xc0, 0x11, 0xca, 0x02, 0x01, 0x2d, 0x4a, 0xa6, 0xad, 0xf0, 0x3c, 0xfe, 0xd5, 0xd3, 0xc9} // {CA11C036-0102-4A2D-A6AD-F03CFED5D3C9}

	fpsMu     sync.Mutex
	fpsKare   = map[uint32][]int64{} // pid → son karelerin zaman damgaları (QPC)
	fpsFrek   int64
	fpsCalis  bool
	fpsOturum uint64
	fpsOkuma  uint64
	fpsCb     uintptr
)

const fpsOturumAdi = "PerformansTestiFPS"

func etwOzellik() []byte {
	b := make([]byte, 120+256)
	put32 := func(o int, v uint32) { *(*uint32)(unsafe.Pointer(&b[o])) = v }
	put32(0, uint32(len(b))) // Wnode.BufferSize
	put32(40, 1)             // ClientContext: QPC zaman damgası
	put32(44, 0x00020000)    // WNODE_FLAG_TRACED_GUID
	put32(64, 0x00000100)    // LogFileMode: EVENT_TRACE_REAL_TIME_MODE
	put32(68, 1)             // FlushTimer: 1 sn
	put32(116, 120)          // LoggerNameOffset
	return b
}

func fpsBaslat() error {
	fpsMu.Lock()
	if fpsCalis {
		fpsMu.Unlock()
		return nil
	}
	fpsCalis = true
	fpsMu.Unlock()
	pQPF.Call(uintptr(unsafe.Pointer(&fpsFrek)))
	ad := u16(fpsOturumAdi)
	o := etwOzellik()
	pControlTraceW.Call(0, uintptr(unsafe.Pointer(ad)), uintptr(unsafe.Pointer(&o[0])), 1) // önceki çalışmadan kalmışsa durdur
	o = etwOzellik()
	if r, _, _ := pStartTraceW.Call(uintptr(unsafe.Pointer(&fpsOturum)), uintptr(unsafe.Pointer(ad)), uintptr(unsafe.Pointer(&o[0]))); r != 0 {
		fpsMu.Lock()
		fpsCalis = false
		fpsMu.Unlock()
		return syscall.Errno(r)
	}
	if r, _, _ := pEnableTraceEx2.Call(uintptr(fpsOturum), uintptr(unsafe.Pointer(&dxgiGUID)), 1, 4, ^uintptr(0), 0, 0, 0); r != 0 {
		fpsDurdur()
		return syscall.Errno(r)
	}
	if fpsCb == 0 {
		fpsCb = syscall.NewCallback(fpsOlay)
	}
	lf := make([]byte, 448)                                           // EVENT_TRACE_LOGFILEW
	*(*uintptr)(unsafe.Pointer(&lf[8])) = uintptr(unsafe.Pointer(ad)) // LoggerName
	*(*uint32)(unsafe.Pointer(&lf[28])) = 0x00000100 | 0x10000000     // REAL_TIME | EVENT_RECORD
	*(*uintptr)(unsafe.Pointer(&lf[424])) = fpsCb                     // EventRecordCallback
	h, _, _ := pOpenTraceW.Call(uintptr(unsafe.Pointer(&lf[0])))
	if h == ^uintptr(0) {
		fpsDurdur()
		return errors.New("olay kaydı açılamadı")
	}
	fpsOkuma = uint64(h)
	go func() {
		runtime.LockOSThread()
		hh := fpsOkuma
		t, _, _ := pGetCurrentThread.Call()
		pSetThreadPriority.Call(t, 2)                             // THREAD_PRIORITY_HIGHEST: kare zaman damgaları gecikmesin
		pProcessTrace.Call(uintptr(unsafe.Pointer(&hh)), 1, 0, 0) // oturum durana kadar burada bekler
		// Oturum dışarıdan kapandıysa (başka program aynı adı durdurdu vb.) kendimizi kapalı say;
		// döngü 1 sn içinde yeniden başlatır.
		fpsMu.Lock()
		if fpsOkuma == hh && fpsCalis {
			pCloseTrace.Call(uintptr(hh))
			fpsOkuma = 0
			fpsCalis = false
			fpsKare = map[uint32][]int64{}
		}
		fpsMu.Unlock()
		runtime.KeepAlive(lf)
		runtime.KeepAlive(ad)
	}()
	return nil
}

func fpsDurdur() {
	fpsMu.Lock()
	defer fpsMu.Unlock()
	if !fpsCalis {
		return
	}
	fpsCalis = false
	o := etwOzellik()
	pControlTraceW.Call(uintptr(fpsOturum), uintptr(unsafe.Pointer(u16(fpsOturumAdi))), uintptr(unsafe.Pointer(&o[0])), 1)
	if fpsOkuma != 0 {
		pCloseTrace.Call(uintptr(fpsOkuma))
		fpsOkuma = 0
	}
	fpsKare = map[uint32][]int64{}
}

// Her ETW olayı: DXGI Present_Start (42) ise kareyi say
func fpsOlay(kayit uintptr) uintptr {
	b := (*[56]byte)(unsafe.Pointer(kayit))
	if *(*[16]byte)(unsafe.Pointer(&b[24])) != dxgiGUID || *(*uint16)(unsafe.Pointer(&b[40])) != 42 {
		return 0
	}
	pid := *(*uint32)(unsafe.Pointer(&b[12]))
	zaman := *(*int64)(unsafe.Pointer(&b[16]))
	fpsMu.Lock()
	l := append(fpsKare[pid], zaman)
	if len(l) > 8000 {
		l = l[len(l)-6000:]
	}
	fpsKare[pid] = l
	fpsMu.Unlock()
	return 0
}

// Sürecin tam yolu (oyunun hangi diskte olduğunu ve ayar dosyalarını bulmak için)
func surecYolu(pid uint32) string {
	h, _, _ := pOpenProcess.Call(0x1000 /* QUERY_LIMITED_INFORMATION */, 0, uintptr(pid))
	if h == 0 {
		return ""
	}
	defer pCloseHandle.Call(h)
	buf := make([]uint16, 1024)
	n := uint32(len(buf))
	if r, _, _ := pQueryFullName.Call(h, 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&n))); r == 0 {
		return ""
	}
	return syscall.UTF16ToString(buf[:n])
}

// Kare basan ama oyun olmayan programlar
var oyunOlmayanlar = map[string]bool{
	"dwm": true, "claude": true, "chrome": true, "msedge": true, "msedgewebview2": true, "firefox": true, "opera": true,
	"brave": true, "discord": true, "explorer": true, "spotify": true, "steamwebhelper": true, "epicwebhelper": true,
	"epicgameslauncher": true, "obs64": true, "performanstesti": true, "slayercontrolcenter": true,
	"leagueclientuxrender": true, "leagueclientux": true, "riotclientux": true, "riotclientservices": true, "code": true,
	"teams": true, "ms-teams": true, "whatsapp": true, "telegram": true, "applicationframehost": true, "searchhost": true,
	"shellexperiencehost": true, "startmenuexperiencehost": true, "textinputhost": true, "nvidia overlay": true,
	"nvcontainer": true, "gamebar": true, "widgets": true, "lockapp": true, "systemsettings": true, "battle.net": true,
	"eadesktop": true, "ubisoftconnect": true, "upc": true, "galaxyclient": true, "medal": true, "overwolf": true,
	"wallpaper64": true, "wallpaper32": true, "wallpaperui": true, "lively": true, "livelywpf": true,
}

var adOnbellek = map[uint32]string{} // pid → küçük harf ad (fpsMu altında)

func oyunDegil(pid uint32) bool {
	ad, ok := adOnbellek[pid]
	if !ok {
		ad = strings.ToLower(surecAdi(pid))
		adOnbellek[pid] = ad
		if len(adOnbellek) > 500 {
			adOnbellek = map[uint32]string{}
		}
	}
	return oyunOlmayanlar[ad] || ad == kendiAd
}

// Sürecin .exe'siz adı
func surecAdi(pid uint32) string {
	h, _, _ := pOpenProcess.Call(0x1000 /* QUERY_LIMITED_INFORMATION */, 0, uintptr(pid))
	if h == 0 {
		return ""
	}
	defer pCloseHandle.Call(h)
	buf := make([]uint16, 512)
	n := uint32(512)
	pQueryFullName.Call(h, 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&n)))
	return strings.TrimSuffix(filepath.Base(syscall.UTF16ToString(buf[:n])), ".exe")
}

type fpsSonuc struct {
	fps, ms, dusuk, maxMs float64
	ad                    string
	pid                   uint32
}

// Öndeki oyunun FPS'i (öndeki pencere kare basmıyorsa en çok kare basan oyun). ETW olayları ~1-2 sn gecikmeli
// geldiği için pencere sürecin son karesine göre alınır (yoksa FPS olduğundan düşük çıkar).
// fps: son karenin 1 sn öncesinden sonraki kare sayısı; ms: o karelerin ortalama süresi; maxMs: en uzunu;
// dusuk: son 12 sn'deki en uzun %1 karenin ortalamasına karşılık gelen FPS.
func fpsOlc() (r fpsSonuc, ok bool) {
	if fpsFrek == 0 {
		return
	}
	var simdi int64
	pQPC.Call(uintptr(unsafe.Pointer(&simdi)))
	hw, _, _ := pGetForegroundWindow.Call()
	var on uint32
	pGetWindowThreadPid.Call(hw, uintptr(unsafe.Pointer(&on)))
	fpsMu.Lock()
	defer fpsMu.Unlock()
	pencere, eski := simdi-12*fpsFrek, simdi-5*fpsFrek
	enIyi, enSay := uint32(0), 0
	for pid, l := range fpsKare {
		if !sort.SliceIsSorted(l, func(i, j int) bool { return l[i] < l[j] }) {
			sort.Slice(l, func(i, j int) bool { return l[i] < l[j] })
		}
		t := l[:0] // aynı zamanlı olanları at
		for i, v := range l {
			if i > 0 && l[i-1] == v {
				continue
			}
			t = append(t, v)
		}
		l = t
		l = l[sort.Search(len(l), func(i int) bool { return l[i] >= pencere }):]
		if len(l) == 0 {
			delete(fpsKare, pid)
			continue
		}
		fpsKare[pid] = l
		son := l[len(l)-1]
		if son < eski && son > simdi-3600*fpsFrek {
			continue
		}
		say := len(l) - sort.Search(len(l), func(i int) bool { return l[i] >= son-fpsFrek })
		if oyunDegil(pid) {
			continue
		}
		if pid == on && say > 0 {
			enIyi, enSay = pid, 1<<30
			continue
		}
		if say > enSay {
			enIyi, enSay = pid, say
		}
	}
	l := fpsKare[enIyi]
	if enIyi == 0 || len(l) < 3 {
		return
	}
	son := l[len(l)-1]
	bir := l[sort.Search(len(l), func(i int) bool { return l[i] > son-fpsFrek }):]
	if len(bir) < 2 {
		return
	}
	r.fps = float64(len(bir))
	r.ms = float64(bir[len(bir)-1]-bir[0]) / float64(len(bir)-1) / float64(fpsFrek) * 1000
	for i := 1; i < len(bir); i++ {
		if m := float64(bir[i]-bir[i-1]) / float64(fpsFrek) * 1000; m > r.maxMs {
			r.maxMs = m
		}
	}
	sure := make([]float64, 0, len(l))
	for i := 1; i < len(l); i++ {
		sure = append(sure, float64(l[i]-l[i-1])/float64(fpsFrek))
	}
	sort.Float64s(sure)
	n := len(sure) / 100
	if n <= 0 {
		n = 1
	}
	top := 0.0
	for _, s := range sure[len(sure)-n:] {
		top += s
	}
	if top > 0 {
		r.dusuk = float64(n) / top
	}
	r.ad, r.pid = surecAdi(enIyi), enIyi
	return r, true
}
