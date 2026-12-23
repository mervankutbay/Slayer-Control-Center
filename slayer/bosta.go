//go:build windows

package main

// Boşta işlemci tanısı: hangi işlem işlemciyi ne kadar meşgul ediyor (çekirdekleri uyutmayanlar).
// İki anlık görüntü arasındaki işlem CPU sürelerinin farkı; ek arka plan yükü yok, sadece istenince çalışır.

import (
	"sort"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

var pGetProcessTimes = kernel32.NewProc("GetProcessTimes")

type surecAnlik struct {
	ad   string
	cpu  uint64 // 100 ns
	ebev uint32
}

func surecCPUlari() map[uint32]surecAnlik {
	m := map[uint32]surecAnlik{}
	h, _, _ := pCreateToolhelp32.Call(2, 0)
	if h == ^uintptr(0) {
		return m
	}
	defer pCloseHandle.Call(h)
	var e processEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	for r, _, _ := pProcess32FirstW.Call(h, uintptr(unsafe.Pointer(&e))); r != 0; r, _, _ = pProcess32NextW.Call(h, uintptr(unsafe.Pointer(&e))) {
		if e.ProcessID == 0 {
			continue
		}
		ph, _, _ := pOpenProcess.Call(0x1000 /* QUERY_LIMITED_INFORMATION */, 0, uintptr(e.ProcessID))
		if ph == 0 {
			continue
		}
		var c, x, k, u filetime
		if r, _, _ := pGetProcessTimes.Call(ph, uintptr(unsafe.Pointer(&c)), uintptr(unsafe.Pointer(&x)), uintptr(unsafe.Pointer(&k)), uintptr(unsafe.Pointer(&u))); r != 0 {
			m[e.ProcessID] = surecAnlik{syscall.UTF16ToString(e.ExeFile[:]), k.u() + u.u(), e.ParentProcessID}
		}
		pCloseHandle.Call(ph)
	}
	return m
}

func bostaTani(sn int) map[string]any {
	sn = max(5, min(sn, 60))
	once := surecCPUlari()
	var wTop float64
	var wN int
	bas := time.Now()
	for time.Since(bas) < time.Duration(sn)*time.Second {
		time.Sleep(time.Second)
		wTop += cpuGucW()
		wN++
	}
	gecen := time.Since(bas).Seconds()
	sonra := surecCPUlari()
	adTop := map[string]float64{}
	adSay := map[string]int{}
	for pid, s := range sonra {
		o, ok := once[pid]
		if !ok || o.ad != s.ad || s.cpu < o.cpu {
			continue
		}
		ms := float64(s.cpu-o.cpu) / 1e4 / gecen // saniyede ms işlemci süresi
		ad := strings.ToLower(s.ad)
		if ad == "msedgewebview2.exe" { // webview işlemlerini sahibi olan uygulamaya göre ayır
			sahip, p := "?", s.ebev
			for i := 0; i < 8; i++ {
				e, ok := sonra[p]
				if !ok {
					break
				}
				if a := strings.ToLower(e.ad); a != "msedgewebview2.exe" {
					sahip = a
					break
				}
				p = e.ebev
			}
			ad += " ← " + sahip
		}
		adTop[ad] += ms
		adSay[ad]++
	}
	type satir struct {
		Ad   string  `json:"ad"`
		MsSn float64 `json:"msSn"` // saniyede ms (1000 = 1 çekirdek tam dolu)
		Adet int     `json:"adet"`
	}
	var l []satir
	toplam := 0.0
	for a, v := range adTop {
		toplam += v
		if v >= 1 {
			l = append(l, satir{a, float64(int(v*10)) / 10, adSay[a]})
		}
	}
	sort.Slice(l, func(i, j int) bool { return l[i].MsSn > l[j].MsSn })
	if len(l) > 30 {
		l = l[:30]
	}
	return map[string]any{"sn": gecen, "ortW": wTop / float64(max(wN, 1)), "toplamMsSn": toplam, "surecler": l}
}
