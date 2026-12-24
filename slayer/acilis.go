//go:build windows

package main

// Açılışta mod: çip görünen modu tutsa da Windows turbo ayarı ve üretici servisinin açılış işleri
// modla uyuşmayabilir. Açılıştan 30 sn sonra görünen modu bir kez baştan uygular, öncesini kaydeder.

import (
	"strconv"
	"syscall"
	"time"
	"unsafe"
)

var (
	pPowerGetActiveScheme = powrprof.NewProc("PowerGetActiveScheme")
	pPowerReadACIndex     = powrprof.NewProc("PowerReadACValueIndex")
	pPowerReadDCIndex     = powrprof.NewProc("PowerReadDCValueIndex")
	pLocalFree            = kernel32.NewProc("LocalFree")
)

// Windows işlemci turbo modu (prizde, pilde); okunamazsa -1
func turboOku() (int, int) {
	var sema uintptr
	if r, _, _ := pPowerGetActiveScheme.Call(0, uintptr(unsafe.Pointer(&sema))); r != 0 || sema == 0 {
		return -1, -1
	}
	defer pLocalFree.Call(sema)
	alt, ayr := guidCoz(islemciAlt), guidCoz("be337238-0d82-4146-a960-4f3749d470c7")
	oku := func(p *syscall.LazyProc) int {
		var v uint32
		if r, _, _ := p.Call(0, sema, uintptr(unsafe.Pointer(&alt)), uintptr(unsafe.Pointer(&ayr)), uintptr(unsafe.Pointer(&v))); r != 0 {
			return -1
		}
		return int(v)
	}
	return oku(pPowerReadACIndex), oku(pPowerReadDCIndex)
}

func acilisModu() {
	time.Sleep(30 * time.Second)
	ayarMu.Lock()
	oyunda := profAktif != nil
	ayarMu.Unlock()
	if oyunda { // oyun profili modu kendisi yönetiyor
		return
	}
	ad := modBul(durum()["ec"].(map[string]any))
	m, ok := modlar[ad]
	if !ok {
		olay("açılış: mod okunamadı")
		return
	}
	ac, dc := turboOku()
	if err := modUygula(ad); err != nil {
		olay("açılış: " + m.Ad + " uygulanamadı: " + err.Error())
		return
	}
	not := " · turbo " + strconv.Itoa(ac) + "/" + strconv.Itoa(dc)
	if ac != m.Turbo || dc != m.Turbo {
		not += " → " + strconv.Itoa(m.Turbo)
	}
	olay("açılış: " + m.Ad + " yeniden uygulandı" + not)
}
