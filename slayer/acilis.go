//go:build windows

package main

// Açılışta mod: çip görünen modu tutsa da Windows turbo ayarı ve üretici servisinin açılış işleri
// modla uyuşmayabilir. Açılıştan 30 sn sonra görünen modu bir kez baştan uygular, öncesini kaydeder.

import (
	"regexp"
	"strconv"
	"time"
)

var turboDeger = regexp.MustCompile(`0x([0-9a-fA-F]{8})`)

// Windows işlemci turbo modu (prizde, pilde); okunamazsa -1
func turboOku() (int, int) {
	out, err := gizliCalistir("powercfg", "/query", "SCHEME_CURRENT", islemciAlt, "be337238-0d82-4146-a960-4f3749d470c7")
	if err != nil {
		return -1, -1
	}
	m := turboDeger.FindAllStringSubmatch(out, -1)
	if len(m) < 2 {
		return -1, -1
	}
	ac, _ := strconv.ParseInt(m[len(m)-2][1], 16, 32)
	dc, _ := strconv.ParseInt(m[len(m)-1][1], 16, 32)
	return int(ac), int(dc)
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
	not := ""
	if ac != m.Turbo || dc != m.Turbo {
		not = " · turbo " + strconv.Itoa(ac) + "/" + strconv.Itoa(dc) + " → " + strconv.Itoa(m.Turbo)
	}
	olay("açılış: " + m.Ad + " yeniden uygulandı" + not)
}
