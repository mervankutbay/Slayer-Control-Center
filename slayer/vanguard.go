//go:build windows

package main

// Vanguard bekçisi: Riot Vanguard'ın kullanıcı servisi (vgc) her oyun kapanışında
// duruyor ve her Oyna'da baştan başlatılıyor. Bu bilgisayarda başlaması 28–50 sn
// sürüyor (Riot Client logu: vanguard_spawn). Servis hazırken bu süre ~4 sn.
// Bekçi vgc'yi 3 sn'de bir yoklar; durmuşsa arka planda başlatır, böylece Oyna'ya
// basıldığında servis zaten ayakta olur. Yoklama tek bir API çağrısı (süreç açmaz).

import (
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"
)

var (
	pOpenSCManagerW     = advapi32.NewProc("OpenSCManagerW")
	pOpenServiceW       = advapi32.NewProc("OpenServiceW")
	pQueryServiceStatus = advapi32.NewProc("QueryServiceStatus")
	pStartServiceW      = advapi32.NewProc("StartServiceW")
	pCloseServiceHandle = advapi32.NewProc("CloseServiceHandle")
	vgcDurum            atomic.Value // "yok" | "calisiyor" | "baslatiliyor" | "durdu" | "hata"
	vgcBaslatma         atomic.Int64 // bekçinin bu oturumda kaç kez başlattığı
)

const (
	scManagerConnect   = 0x0001
	serviceQueryStatus = 0x0004
	serviceStart       = 0x0010
	svcStopped         = 1
	svcStartPending    = 2
	svcRunning         = 4
)

type servisDurumu struct {
	tur, durum, kabul, cikis, ozelCikis, kontrol, bekle uint32
}

func vanguardHazirAcik() bool {
	ayarMu.Lock()
	defer ayarMu.Unlock()
	return !ayar.VanguardHazirKapali
}

func vanguardIzle() {
	vgcDurum.Store("yok")
	ad, _ := syscall.UTF16PtrFromString("vgc")
	var bekle time.Time
	var basliyor atomic.Bool
	for {
		time.Sleep(3 * time.Second)
		if !vanguardHazirAcik() {
			vgcDurum.Store("kapali")
			continue
		}
		scm, _, _ := pOpenSCManagerW.Call(0, 0, scManagerConnect)
		if scm == 0 {
			vgcDurum.Store("hata")
			continue
		}
		h, _, _ := pOpenServiceW.Call(scm, uintptr(unsafe.Pointer(ad)), serviceQueryStatus|serviceStart)
		if h == 0 { // Vanguard kurulu değil
			pCloseServiceHandle.Call(scm)
			vgcDurum.Store("yok")
			time.Sleep(60 * time.Second)
			continue
		}
		var d servisDurumu
		r, _, _ := pQueryServiceStatus.Call(h, uintptr(unsafe.Pointer(&d)))
		switch {
		case r == 0:
			vgcDurum.Store("hata")
		case d.durum == svcRunning:
			vgcDurum.Store("calisiyor")
		case d.durum == svcStartPending || basliyor.Load():
			vgcDurum.Store("baslatiliyor")
		case d.durum == svcStopped && time.Now().After(bekle):
			vgcDurum.Store("baslatiliyor")
			basliyor.Store(true)
			bekle = time.Now().Add(20 * time.Second) // başarısızsa sürekli zorlamasın
			hh := h
			h = 0 // tutamaç başlatma bitince kapanır
			go func() {
				ok, _, _ := pStartServiceW.Call(hh, 0, 0)
				pCloseServiceHandle.Call(hh)
				if ok != 0 {
					vgcBaslatma.Add(1)
				} else {
					vgcDurum.Store("hata")
				}
				basliyor.Store(false)
			}()
		default:
			vgcDurum.Store("durdu")
		}
		if h != 0 {
			pCloseServiceHandle.Call(h)
		}
		pCloseServiceHandle.Call(scm)
	}
}
