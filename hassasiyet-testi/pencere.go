//go:build windows

// Pencere: Windows'un WebView2 bileşeni kendi penceremize gömülü. Pencere kapanınca uygulama da kapanır.
package main

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"sync"
	"syscall"
	"unsafe"
)

var wv struct {
	hwnd, env, controller, webview uintptr
	adres                          string
}

func comCagir(obj uintptr, sira int, arg ...uintptr) uintptr {
	vt := *(*uintptr)(unsafe.Pointer(obj))
	fn := *(*uintptr)(unsafe.Pointer(vt + uintptr(sira)*unsafe.Sizeof(uintptr(0))))
	r, _, _ := syscall.SyscallN(fn, append([]uintptr{obj}, arg...)...)
	return r
}

type isleyici struct {
	vt  *[4]uintptr
	ref int32
}

var (
	isleyiciVt   [4]uintptr
	isleyiciler  = map[uintptr]func(hr, sonuc uintptr){}
	isleyiciTut  []*isleyici
	isleyiciOnce sync.Once
)

func yeniIsleyici(f func(hr, sonuc uintptr)) uintptr {
	isleyiciOnce.Do(func() {
		isleyiciVt[0] = syscall.NewCallback(func(this, riid, ppv uintptr) uintptr { *(*uintptr)(unsafe.Pointer(ppv)) = this; return 0 })
		isleyiciVt[1] = syscall.NewCallback(func(this uintptr) uintptr { return 1 })
		isleyiciVt[2] = syscall.NewCallback(func(this uintptr) uintptr { return 1 })
		isleyiciVt[3] = syscall.NewCallback(func(this, hr, sonuc uintptr) uintptr {
			if f := isleyiciler[this]; f != nil {
				f(hr, sonuc)
			}
			return 0
		})
	})
	h := &isleyici{vt: &isleyiciVt, ref: 1}
	isleyiciTut = append(isleyiciTut, h)
	p := uintptr(unsafe.Pointer(h))
	isleyiciler[p] = f
	return p
}

func webviewDLL() (string, error) {
	for _, kok := range []string{os.Getenv("ProgramFiles(x86)"), os.Getenv("ProgramFiles"), filepath.Join(os.Getenv("LOCALAPPDATA"), "Microsoft")} {
		if kok == "" {
			continue
		}
		m, _ := filepath.Glob(filepath.Join(kok, `Microsoft\EdgeWebView\Application\*\EBWebView\x64\EmbeddedBrowserWebView.dll`))
		if len(m) == 0 {
			m, _ = filepath.Glob(filepath.Join(kok, `EdgeWebView\Application\*\EBWebView\x64\EmbeddedBrowserWebView.dll`))
		}
		if len(m) > 0 {
			sort.Strings(m)
			return m[len(m)-1], nil
		}
	}
	return "", errors.New("WebView2 bulunamadı")
}

func boyutla() {
	if wv.controller == 0 || wv.hwnd == 0 {
		return
	}
	var r [4]int32
	pGetClientRect.Call(wv.hwnd, uintptr(unsafe.Pointer(&r)))
	comCagir(wv.controller, 6, uintptr(unsafe.Pointer(&r))) // put_Bounds
}

// Pencereyi aç ve mesaj döngüsünü çalıştır (dönmez; pencere kapanınca süreç biter)
func pencereCalistir(adres string) error {
	runtime.LockOSThread()
	wv.adres = adres
	pCoInitializeEx.Call(0, 2)
	hInst, _, _ := pGetModuleHandleW.Call(0)
	imlec, _, _ := pLoadCursorW.Call(0, 32512)
	ikon, _, _ := pLoadImageW.Call(hInst, 1, 1, 0, 0, 0x40)
	sinif, _ := syscall.UTF16PtrFromString("HassasiyetTesti")
	wc := wndClassEx{LpszClassName: sinif, HInstance: hInst, HCursor: imlec, HIcon: ikon, HIconSm: ikon}
	wc.CbSize = uint32(unsafe.Sizeof(wc))
	wc.LpfnWndProc = syscall.NewCallback(func(hwnd, msg, wp, lp uintptr) uintptr {
		switch msg {
		case 0x0005: // WM_SIZE
			boyutla()
		case 0x0002: // WM_DESTROY
			pPostQuitMessage.Call(0)
			return 0
		}
		r, _, _ := pDefWindowProcW.Call(hwnd, msg, wp, lp)
		return r
	})
	pRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))

	dll, err := webviewDLL()
	if err != nil {
		return err
	}
	olustur := syscall.NewLazyDLL(dll).NewProc("CreateWebViewEnvironmentWithOptionsInternal")
	if olustur.Find() != nil {
		return errors.New("WebView2 sürümü uyumsuz")
	}
	ad, _ := syscall.UTF16PtrFromString("Hassasiyet Testi")
	hwnd, _, _ := pCreateWindowExW.Call(0, uintptr(unsafe.Pointer(sinif)), uintptr(unsafe.Pointer(ad)), 0x00CF0000,
		0x80000000, 0, 0x80000000, 0, 0, 0, hInst, 0)
	if hwnd == 0 {
		return errors.New("pencere açılamadı")
	}
	wv.hwnd = hwnd
	if pDwmSetWindowAttr.Find() == nil {
		bir := int32(1)
		pDwmSetWindowAttr.Call(hwnd, 20, uintptr(unsafe.Pointer(&bir)), 4) // koyu başlık çubuğu
	}
	pShowWindow.Call(hwnd, 3) // SW_MAXIMIZE
	pSetForegroundWindow.Call(hwnd)

	veri, _ := syscall.UTF16PtrFromString(filepath.Join(klasor(), "webview"))
	h := yeniIsleyici(func(hr, env uintptr) {
		if hr != 0 || env == 0 {
			mesaj("Hassasiyet Testi", "WebView2 başlatılamadı")
			os.Exit(1)
		}
		comCagir(env, 1)
		wv.env = env
		ch := yeniIsleyici(func(hr, ctrl uintptr) {
			if hr != 0 || ctrl == 0 {
				return
			}
			comCagir(ctrl, 1)
			wv.controller = ctrl
			var w uintptr
			comCagir(ctrl, 25, uintptr(unsafe.Pointer(&w))) // get_CoreWebView2
			wv.webview = w
			boyutla()
			u, _ := syscall.UTF16PtrFromString(wv.adres)
			comCagir(w, 5, uintptr(unsafe.Pointer(u))) // Navigate
		})
		comCagir(env, 3, hwnd, ch) // CreateCoreWebView2Controller
	})
	if r, _, _ := olustur.Call(1, 0, uintptr(unsafe.Pointer(veri)), 0, h); r != 0 {
		return errors.New("WebView2 başlatılamadı")
	}
	var msg [48]byte
	for {
		r, _, _ := pGetMessageW.Call(uintptr(unsafe.Pointer(&msg[0])), 0, 0, 0)
		if int32(r) <= 0 {
			return nil
		}
		pTranslateMessage.Call(uintptr(unsafe.Pointer(&msg[0])))
		pDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg[0])))
	}
}
