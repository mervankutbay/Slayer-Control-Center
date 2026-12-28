//go:build windows

// Test sırasında fare: tarayıcının imleç kilidine güvenmeden, ham sayımlar doğrudan Windows'tan okunup
// sayfaya akış olarak gönderilir (2 ms'de bir). İmleç pencerenin ortasında tutulur (ClipCursor), tıklamalar sayfaya gider.
package main

import (
	"fmt"
	"net/http"
	"sync"
	"time"
	"unsafe"
)

var (
	pClipCursor     = user32.NewProc("ClipCursor")
	pClientToScreen = user32.NewProc("ClientToScreen")
)

var ak struct {
	sync.Mutex
	acik     bool // test sürüyor: imleç tutulsun, sayımlar aksın
	dx, dy   int64
	dinleyen chan [2]int64
}

func akisEkle(dx, dy int32) {
	ak.Lock()
	if ak.dinleyen != nil {
		ak.dx += int64(dx)
		ak.dy += int64(dy)
	}
	ak.Unlock()
}

// /api/akis: sayfa EventSource ile dinler
func akisIsle(w http.ResponseWriter, r *http.Request) {
	fl, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "akış yok", 500)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	ch := make(chan [2]int64, 256)
	ak.Lock()
	ak.dinleyen, ak.dx, ak.dy = ch, 0, 0
	ak.Unlock()
	defer func() {
		ak.Lock()
		if ak.dinleyen == ch {
			ak.dinleyen = nil
		}
		ak.Unlock()
	}()
	fmt.Fprint(w, ": ok\n\n")
	fl.Flush()
	t := time.NewTicker(2 * time.Millisecond)
	defer t.Stop()
	nabiz := time.Now()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-t.C:
			ak.Lock()
			dx, dy := ak.dx, ak.dy
			ak.dx, ak.dy = 0, 0
			ak.Unlock()
			if dx != 0 || dy != 0 {
				if _, err := fmt.Fprintf(w, "data: %d,%d\n\n", dx, dy); err != nil {
					return
				}
				fl.Flush()
				nabiz = time.Now()
			} else if time.Since(nabiz) > 10*time.Second {
				fmt.Fprint(w, ": n\n\n")
				fl.Flush()
				nabiz = time.Now()
			}
		}
	}
}

// İmleci pencerenin ortasında tut (pencere öndeyken); test bitince bırak
func kilitAyarla(ac bool) {
	ak.Lock()
	ak.acik = ac
	ak.Unlock()
	if !ac {
		pClipCursor.Call(0)
	}
}

func kilitDongusu() {
	for range time.Tick(150 * time.Millisecond) {
		ak.Lock()
		ac := ak.acik
		ak.Unlock()
		if !ac || wv.hwnd == 0 {
			continue
		}
		on, _, _ := pGetForegroundWindow.Call()
		if on != wv.hwnd {
			pClipCursor.Call(0)
			continue
		}
		var r [4]int32
		pGetClientRect.Call(wv.hwnd, uintptr(unsafe.Pointer(&r)))
		n := nokta{(r[0] + r[2]) / 2, (r[1] + r[3]) / 2}
		pClientToScreen.Call(wv.hwnd, uintptr(unsafe.Pointer(&n)))
		k := [4]int32{n.X - 1, n.Y - 1, n.X + 1, n.Y + 1}
		pClipCursor.Call(uintptr(unsafe.Pointer(&k[0])))
	}
}
