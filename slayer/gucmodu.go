//go:build windows

// ⚡ Windows güç modu (Ayarlar › Sistem › Güç ve pil › Güç Modu): prize takılı ve pilde ayrı ayrı.
// Windows bunu güç planının üstüne bindirilen bir "katman" (overlay) olarak tutuyor.
package main

import (
	"errors"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

var gucModlari = map[string]string{ // ad → Windows'un katman kimliği
	"verimli":    "961cc777-2547-4f9d-8174-7d86181b8a7a", // En iyi güç verimliliği
	"dengeli":    "00000000-0000-0000-0000-000000000000", // Dengeli
	"performans": "ded574b5-45a0-4f42-8737-46345c09c238", // En iyi performans
}

const gucAnahtar = `SYSTEM\CurrentControlSet\Control\Power\User\PowerSchemes`

var (
	powrprof               = syscall.NewLazyDLL("powrprof.dll")
	pPowerSetActiveOverlay = powrprof.NewProc("PowerSetActiveOverlayScheme")
	pPowerSetACMode        = powrprof.NewProc("PowerSetUserConfiguredACPowerMode") // Windows 11'in resmi yolu (Ayarlar'ın kullandığı)
	pPowerSetDCMode        = powrprof.NewProc("PowerSetUserConfiguredDCPowerMode")
	pRegSetValueExW        = advapi32.NewProc("RegSetValueExW")
	pGetSystemPowerStatus  = kernel32.NewProc("GetSystemPowerStatus")
)

func gucModuAdi(guid string) string {
	guid = strings.ToLower(strings.Trim(guid, "{} \x00"))
	if guid == "" {
		return "dengeli"
	}
	for ad, g := range gucModlari {
		if g == guid {
			return ad
		}
	}
	return ""
}

func regOku(ad string) string {
	var k syscall.Handle
	yol, _ := syscall.UTF16PtrFromString(gucAnahtar)
	if syscall.RegOpenKeyEx(syscall.HKEY_LOCAL_MACHINE, yol, 0, syscall.KEY_READ, &k) != nil {
		return ""
	}
	defer syscall.RegCloseKey(k)
	a, _ := syscall.UTF16PtrFromString(ad)
	var tur, boy uint32 = 0, 512
	buf := make([]uint16, 256)
	if syscall.RegQueryValueEx(k, a, nil, &tur, (*byte)(unsafe.Pointer(&buf[0])), &boy) != nil {
		return ""
	}
	return syscall.UTF16ToString(buf)
}

func regYaz(ad, deger string) error {
	var k syscall.Handle
	yol, _ := syscall.UTF16PtrFromString(gucAnahtar)
	if err := syscall.RegOpenKeyEx(syscall.HKEY_LOCAL_MACHINE, yol, 0, syscall.KEY_SET_VALUE, &k); err != nil {
		return err
	}
	defer syscall.RegCloseKey(k)
	a, _ := syscall.UTF16PtrFromString(ad)
	v, _ := syscall.UTF16FromString(deger)
	if r, _, _ := pRegSetValueExW.Call(uintptr(k), uintptr(unsafe.Pointer(a)), 0, 1 /* REG_SZ */, uintptr(unsafe.Pointer(&v[0])), uintptr(len(v)*2)); r != 0 {
		return syscall.Errno(r)
	}
	return nil
}

type sistemGucDurumu struct {
	ACLine, Pil, PilYuzde, Sistem uint8
	Omur, TamOmur                 uint32
}

func gucDurumu() sistemGucDurumu {
	var d sistemGucDurumu
	pGetSystemPowerStatus.Call(uintptr(unsafe.Pointer(&d)))
	return d
}

func prizde() bool { return gucDurumu().ACLine == 1 }

// Şu anki güç modları (prizde, pilde)
func gucModu() map[string]any {
	return map[string]any{"prizde": gucModuAdi(regOku("ActiveOverlayAcPowerScheme")), "pilde": gucModuAdi(regOku("ActiveOverlayDcPowerScheme")), "simdiPrizde": prizde()}
}

func guidCoz(s string) (g [16]byte) {
	h := strings.ReplaceAll(s, "-", "")
	b := func(i int) byte {
		var x byte
		for _, c := range h[i : i+2] {
			x <<= 4
			switch {
			case c >= '0' && c <= '9':
				x |= byte(c - '0')
			case c >= 'a' && c <= 'f':
				x |= byte(c - 'a' + 10)
			}
		}
		return x
	}
	// GUID: Data1 (4, little-endian), Data2 (2, LE), Data3 (2, LE), Data4 (8)
	for i := 0; i < 4; i++ {
		g[i] = b(6 - 2*i)
	}
	g[4], g[5], g[6], g[7] = b(10), b(8), b(14), b(12)
	for i := 0; i < 8; i++ {
		g[8+i] = b(16 + 2*i)
	}
	return
}

// Katmanı hemen etkin yap (Windows Ayarlar'ın yaptığı gibi)
func overlayUygula(guid string) error {
	if pPowerSetActiveOverlay.Find() != nil {
		return nil
	}
	g := guidCoz(guid)
	if r, _, _ := pPowerSetActiveOverlay.Call(uintptr(unsafe.Pointer(&g))); r != 0 {
		return syscall.Errno(r)
	}
	return nil
}

// kaynak: "prizde" ya da "pilde"
func gucModuAyarla(kaynak, mod string) error {
	g, ok := gucModlari[mod]
	if !ok || (kaynak != "prizde" && kaynak != "pilde") {
		return errors.New("bilinmeyen güç modu")
	}
	// Önce Windows 11'in resmi işlevi; yoksa ya da reddederse kayıt defteri (yeni sürümlerde bu anahtar
	// yöneticiye bile kapalı olabiliyor: "Access is denied")
	proc := pPowerSetACMode
	ad := "ActiveOverlayAcPowerScheme"
	if kaynak == "pilde" {
		proc, ad = pPowerSetDCMode, "ActiveOverlayDcPowerScheme"
	}
	yazildi := false
	if proc.Find() == nil {
		gg := guidCoz(g)
		if r, _, _ := proc.Call(uintptr(unsafe.Pointer(&gg))); r == 0 {
			yazildi = true
		}
	}
	if !yazildi {
		if err := regYaz(ad, g); err != nil {
			return err
		}
	}
	ayarMu.Lock()
	if kaynak == "prizde" {
		ayar.GucPriz = mod
	} else {
		ayar.GucPil = mod
	}
	ayarKaydet()
	ayarMu.Unlock()
	// Şu an o kaynaktaysak hemen uygula
	if (kaynak == "prizde") == prizde() {
		return overlayUygula(g)
	}
	return nil
}

// Kablo takılınca/çıkınca o kaynak için seçilen güç modunu uygula
// (Windows bunu kendisi de yapmalı ama bazı sürümlerde katman değişmeden kalıyor).
func gucKaynagiIzle() {
	onceki := -1
	for {
		p := 0
		if prizde() {
			p = 1
		}
		if onceki != -1 && p != onceki {
			ayarMu.Lock()
			mod := ayar.GucPil
			if p == 1 {
				mod = ayar.GucPriz
				if profAktif != nil && profAktif.GucPriz != "" { // oyun profili açık
					mod = profAktif.GucPriz
				}
			}
			ayarMu.Unlock()
			if g, ok := gucModlari[mod]; ok {
				overlayUygula(g)
			}
			taze()
		}
		onceki = p
		time.Sleep(3 * time.Second)
	}
}
