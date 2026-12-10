//go:build windows

package main

// Windows › Gelişmiş güç ayarları › İşlemci güç yönetimi › "En yüksek işlemci durumu" (prizde / pilde).
// Windows arayüzündeki ayarın aynısı: sadece "En yüksek işlemci durumu" (PROCTHROTTLEMAX) değişir.
// Gizli "1. sınıf" satırına (PROCTHROTTLEMAX1, E çekirdekler) dokunulmaz.
// Intel'de %100'ün altı turboyu kapatır (%99 = turbo kapalı, taban hız civarı).

import (
	"errors"
	"regexp"
	"strconv"
)

const (
	islemciMaxP = "bc5038f7-23e0-4960-96da-33abaf5935ec"
	islemciMaxE = "bc5038f7-23e0-4960-96da-33abaf5935ed"
)

// powercfg /q çıktısının son iki onaltılık değeri: geçerli AC ve DC dizini (dil/kod sayfasından bağımsız)
var powercfgHex = regexp.MustCompile(`(?m):\s*0x([0-9a-fA-F]{8})\s*$`) // Performans Testi ile aynı: satır sonundaki değerler

func islemciDurumuOku(guid string) (ac, dc int, err error) {
	out, err := gizliCalistir("powercfg", "/qh", "SCHEME_CURRENT", islemciAlt, guid) // /qh: gizli ayarlar dahil (E çekirdek satırı gizli)
	if err != nil {
		return 0, 0, errors.New("okunamadı")
	}
	m := powercfgHex.FindAllStringSubmatch(out, -1)
	if len(m) < 2 {
		return 0, 0, errors.New("okunamadı")
	}
	a, _ := strconv.ParseInt(m[len(m)-2][1], 16, 32)
	d, _ := strconv.ParseInt(m[len(m)-1][1], 16, 32)
	return int(a), int(d), nil
}

func islemciDurumu() map[string]any {
	ac, dc, err := islemciDurumuOku(islemciMaxP)
	if err != nil {
		return map[string]any{"ok": false, "hata": err.Error()}
	}
	eac, edc, _ := islemciDurumuOku(islemciMaxE)
	return map[string]any{"ok": true, "prizde": ac, "pilde": dc, "ePrizde": eac, "ePilde": edc}
}

func islemciDurumuAyarla(ac, dc int) error { return islemciYaz([]string{islemciMaxP}, ac, dc) }

// Sadece bir kez: önceki sürümün E satırına yanlışlıkla yazdığını geri almak için
func islemciEAyarla(ac, dc int) error { return islemciYaz([]string{islemciMaxE}, ac, dc) }

func islemciYaz(guidler []string, ac, dc int) error {
	for _, v := range []int{ac, dc} {
		if v < 5 || v > 100 {
			return errors.New("5–100 arası olmalı")
		}
	}
	for _, g := range guidler {
		for _, a := range [][]string{
			{"/setacvalueindex", "SCHEME_CURRENT", islemciAlt, g, strconv.Itoa(ac)},
			{"/setdcvalueindex", "SCHEME_CURRENT", islemciAlt, g, strconv.Itoa(dc)},
		} {
			if out, err := gizliCalistir("powercfg", a...); err != nil {
				return errors.New(out)
			}
		}
	}
	_, err := gizliCalistir("powercfg", "/setactive", "SCHEME_CURRENT")
	return err
}
