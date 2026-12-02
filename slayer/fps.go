//go:build windows

// 🎮 FPS: Windows'un olay kaydını (ETW) dinler, PresentMon'un yöntemi. Oyun ekrana her kare bastığında DXGI
// "Present" olayı yazar; biz sayarız. Oyuna hiçbir şey enjekte edilmez (hile korumalarıyla sorunsuz).
// DirectX 10/11/12 oyunları (LoL, Valorant, CS2...). Vulkan/OpenGL oyunlarda görünmeyebilir.
package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

var (
	pStartTraceW      = advapi32.NewProc("StartTraceW")
	pControlTraceW    = advapi32.NewProc("ControlTraceW")
	pEnableTraceEx2   = advapi32.NewProc("EnableTraceEx2")
	pOpenTraceW       = advapi32.NewProc("OpenTraceW")
	pProcessTrace     = advapi32.NewProc("ProcessTrace")
	pCloseTrace       = advapi32.NewProc("CloseTrace")
	pQPF              = kernel32.NewProc("QueryPerformanceFrequency")
	pQPC              = kernel32.NewProc("QueryPerformanceCounter")
	pGetForegroundWnd = user32.NewProc("GetForegroundWindow")
	pGetWndThreadPid  = user32.NewProc("GetWindowThreadProcessId")
	pQueryFullName    = kernel32.NewProc("QueryFullProcessImageNameW")

	dxgiGUID = [16]byte{0x36, 0xc0, 0x11, 0xca, 0x02, 0x01, 0x2d, 0x4a, 0xa6, 0xad, 0xf0, 0x3c, 0xfe, 0xd5, 0xd3, 0xc9} // {CA11C036-0102-4A2D-A6AD-F03CFED5D3C9}

	fpsMu     sync.Mutex
	fpsKare   = map[uint32][]int64{} // pid → son karelerin zaman damgaları (QPC)
	fpsFrek   int64
	fpsCalis  bool
	fpsOturum uint64
	fpsOkuma  uint64
	fpsCb     uintptr
)

const fpsOturumAdi = "SlayerFPS"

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
	ad, _ := syscall.UTF16PtrFromString(fpsOturumAdi)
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
		return errors.New("FPS kaydı açılamadı")
	}
	fpsOkuma = uint64(h)
	go func() {
		runtime.LockOSThread()
		hh := fpsOkuma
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
	go fpsTani()
	return nil
}

func fpsDurdur() {
	fpsMu.Lock()
	defer fpsMu.Unlock()
	if !fpsCalis {
		return
	}
	fpsCalis = false
	ad, _ := syscall.UTF16PtrFromString(fpsOturumAdi)
	o := etwOzellik()
	pControlTraceW.Call(uintptr(fpsOturum), uintptr(unsafe.Pointer(ad)), uintptr(unsafe.Pointer(&o[0])), 1)
	if fpsOkuma != 0 {
		pCloseTrace.Call(uintptr(fpsOkuma))
		fpsOkuma = 0
	}
	fpsKare = map[uint32][]int64{}
}

func fpsAcikMi() bool {
	fpsMu.Lock()
	defer fpsMu.Unlock()
	return fpsCalis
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
	if len(l) > 8000 { // ~10 sn'lik geçmiş yeter (yüksek FPS'te de)
		l = l[len(l)-6000:]
	}
	fpsKare[pid] = l
	fpsMu.Unlock()
	return 0
}

// Kare basan ama oyun olmayan programlar (tarayıcı, başlatıcılar, katmanlar, masaüstü)
var oyunOlmayanlar = map[string]bool{}

func init() {
	for _, a := range strings.Fields(`claude chrome msedge msedgewebview2 firefox opera brave discord spotify teams ms-teams whatsapp telegram
		gamebar gamebarftserver widgets lockapp explorer searchhost textinputhost shellexperiencehost startmenuexperiencehost
		applicationframehost systemsettings steamwebhelper leagueclientux leagueclientuxrender riotclientux riotclientservices
		epicgameslauncher epicwebhelper galaxyclient ubisoftconnect battle.net overwolf medal obs64 nvcontainer wallpaper32 wallpaper64
		slayercontrolcenter performanstesti`) {
		oyunOlmayanlar[a] = true
	}
	oyunOlmayanlar["nvidia overlay"] = true
}

func oyunDegil(ad string) bool {
	return ad == "" || oyunOlmayanlar[strings.ToLower(ad)]
}

type fpsSonuc struct {
	fps, ms, dusuk, maxMs float64
	ad                    string
}

func surecAdi(pid uint32) string {
	h, _, _ := pOpenProcess.Call(0x1000 /* QUERY_LIMITED_INFORMATION */, 0, uintptr(pid))
	if h == 0 {
		return ""
	}
	defer pCloseHandle.Call(h)
	buf := make([]uint16, 512)
	n := uint32(len(buf))
	pQueryFullName.Call(h, 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&n)))
	return strings.TrimSuffix(filepath.Base(syscall.UTF16ToString(buf[:n])), ".exe")
}

// Ad önbelleği (her saniye süreç açmayalım)
var adlar = map[uint32]string{}

func surecAdiOnbellek(pid uint32) string {
	if a, ok := adlar[pid]; ok {
		return a
	}
	a := surecAdi(pid)
	if len(adlar) > 200 {
		adlar = map[uint32]string{}
	}
	adlar[pid] = a
	return a
}

// Öndeki oyunun FPS'i (öndeki pencere kare basmıyorsa en çok kare basan oyun).
// ETW olayları ~1-2 sn gecikmeli gelir (fps-tani.txt: fark = simdi - son ≈ 1.2-1.9 sn), bu yüzden
// pencere "şimdi"ye göre değil, o sürecin son karesine göre alınır; yoksa FPS olduğundan düşük çıkar.
func fpsOlc() (fpsSonuc, bool) {
	if fpsFrek == 0 {
		return fpsSonuc{}, false
	}
	var simdi int64
	pQPC.Call(uintptr(unsafe.Pointer(&simdi)))
	hw, _, _ := pGetForegroundWnd.Call()
	var on uint32
	pGetWndThreadPid.Call(hw, uintptr(unsafe.Pointer(&on)))
	fpsMu.Lock()
	defer fpsMu.Unlock()
	on10, eski := simdi-12*fpsFrek, simdi-4*fpsFrek
	enIyi, enSay := uint32(0), 0
	for pid, l := range fpsKare {
		i := sort.Search(len(l), func(i int) bool { return l[i] >= on10 })
		l = l[i:]
		if len(l) == 0 {
			delete(fpsKare, pid)
			continue
		}
		fpsKare[pid] = l
		son := l[len(l)-1]
		if son < eski || oyunDegil(surecAdiOnbellek(pid)) { // 4 sn'dir kare yok: oyun kapandı/arka planda
			continue
		}
		say := len(l) - sort.Search(len(l), func(i int) bool { return l[i] >= son-fpsFrek })
		if pid == on && say > 0 {
			enIyi, enSay = pid, 1<<30
		} else if say > enSay {
			enIyi, enSay = pid, say
		}
	}
	l := fpsKare[enIyi]
	if enIyi == 0 || len(l) < 3 {
		return fpsSonuc{}, false
	}
	son := l[len(l)-1]
	bir := l[sort.Search(len(l), func(i int) bool { return l[i] >= son-fpsFrek }):]
	if len(bir) < 2 {
		return fpsSonuc{}, false
	}
	r := fpsSonuc{fps: float64(len(bir) - 1)}
	r.ms = float64(bir[len(bir)-1]-bir[0]) / float64(len(bir)-1) / float64(fpsFrek) * 1000
	if r.ms > 0 {
		r.fps = 1000 / r.ms
	}
	for i := 1; i < len(bir); i++ {
		if m := float64(bir[i]-bir[i-1]) / float64(fpsFrek) * 1000; m > r.maxMs {
			r.maxMs = m
		}
	}
	// %1 düşük: son 10 sn'deki en uzun %1 kare sürelerinin ortalamasına karşılık gelen FPS
	sure := make([]float64, 0, len(l))
	for i := 1; i < len(l); i++ {
		sure = append(sure, float64(l[i]-l[i-1])/float64(fpsFrek))
	}
	sort.Float64s(sure)
	n := len(sure) / 100
	if n < 1 {
		n = 1
	}
	top := 0.0
	for _, s := range sure[len(sure)-n:] {
		top += s
	}
	if top > 0 {
		r.dusuk = float64(n) / top
	}
	r.ad = surecAdiOnbellek(enIyi)
	return r, true
}

// Tanı kaydı: exe'nin yanında fps-tani.txt varsa FPS açıkken 10 sn'de bir ölçümün ayrıntısını ona ekler
// (dosyayı sen oluşturursan açılır; ilk 60 satırdan sonra durur)
func fpsTani() {
	exe, _ := os.Executable()
	yol := filepath.Join(filepath.Dir(exe), "fps-tani.txt")
	if _, err := os.Stat(yol); err != nil {
		return
	}
	for i := 0; i < 60 && fpsAcikMi(); i++ {
		time.Sleep(10 * time.Second)
		r, ok := fpsOlc()
		if !ok {
			continue
		}
		var simdi int64
		pQPC.Call(uintptr(unsafe.Pointer(&simdi)))
		fpsMu.Lock()
		var kare int
		var ilk, son int64
		for pid, l := range fpsKare {
			if len(l) > 0 && surecAdiOnbellek(pid) == r.ad {
				kare, ilk, son = len(l), l[0], l[len(l)-1]
			}
		}
		fpsMu.Unlock()
		f, err := os.OpenFile(yol, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			return
		}
		fmt.Fprintf(f, "%s oyun=%s fps=%.0f ms=%.2f dusuk=%.0f max=%.1f | kare=%d ilk=%d son=%d simdi=%d frek=%d fark(simdi-son)=%d\n",
			time.Now().Format("15:04:05"), r.ad, r.fps, r.ms, r.dusuk, r.maxMs, kare, ilk, son, simdi, fpsFrek, simdi-son)
		f.Close()
	}
}
