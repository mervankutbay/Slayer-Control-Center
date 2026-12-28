//go:build windows

// Oyunların ayar dosyalarından mevcut hassasiyetleri okur (sadece okur, hiçbir dosyayı değiştirmez)
package main

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

func sayi(s string) any {
	v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil {
		return nil
	}
	return v
}

func lolAyar() map[string]any {
	adaylar := []string{`C:\Riot Games\League of Legends\Config\game.cfg`, `D:\Riot Games\League of Legends\Config\game.cfg`}
	for _, y := range adaylar {
		b, err := os.ReadFile(y)
		if err != nil {
			continue
		}
		d := map[string]any{"dosya": y}
		for _, satir := range strings.Split(string(b), "\n") {
			k, v, ok := strings.Cut(strings.TrimSpace(satir), "=")
			if !ok {
				continue
			}
			switch k {
			case "GameMouseSpeed":
				d["hiz"] = sayi(v)
			case "Width":
				d["en"] = sayi(v)
			case "Height":
				d["boy"] = sayi(v)
			}
		}
		return d
	}
	return nil
}

var (
	rePubgDurbun = regexp.MustCompile(`SensitiveName="([A-Za-z0-9]+)",Sensitivity=([0-9.]+),LastConvertedSensitivity=([0-9.]+)`)
	rePubgDeger  = func(ad string) *regexp.Regexp { return regexp.MustCompile(ad + `=([0-9.]+)`) }
)

func pubgAyar() map[string]any {
	y := filepath.Join(os.Getenv("LOCALAPPDATA"), `TslGame\Saved\Config\WindowsNoEditor\GameUserSettings.ini`)
	b, err := os.ReadFile(y)
	if err != nil {
		return nil
	}
	s := string(b)
	i := strings.Index(s, "SensitiveMap=((Mouse") // fare bloğu (oyun kolu ayrı)
	if i < 0 {
		return nil
	}
	blok := s[i:]
	if j := strings.Index(blok, "bEnableAimAccPad"); j > 0 {
		blok = blok[:j]
	}
	d := map[string]any{"dosya": y}
	ayarlar := map[string]any{}
	for _, m := range rePubgDurbun.FindAllStringSubmatch(blok, -1) {
		ayarlar[m[1]] = map[string]any{"deger": sayi(m[2]), "cevrilmis": sayi(m[3])}
	}
	d["ayarlar"] = ayarlar
	if m := rePubgDeger("MouseVerticalSensitivityMultiplierAdjusted").FindStringSubmatch(blok); m != nil {
		d["dikey"] = sayi(m[1])
	}
	// görüş açısı: fare bloğundan sonra gelen ilk değer (dosyada eski bir kopya da olabiliyor)
	if m := rePubgDeger("FpsCameraFov").FindStringSubmatch(s[i:]); m != nil {
		d["fppFov"] = sayi(m[1])
	}
	return d
}

var reVcfg = regexp.MustCompile(`"([a-z_]+)"\s+"([^"]*)"`)

func cs2Ayar() map[string]any {
	kokler := []string{filepath.Join(os.Getenv("ProgramFiles(x86)"), `Steam\userdata`), `C:\Program Files (x86)\Steam\userdata`, `D:\Steam\userdata`}
	var adaylar []string
	for _, k := range kokler {
		m, _ := filepath.Glob(filepath.Join(k, `*`, `730`, `local`, `cfg`, `cs2_user_convars_0_slot0.vcfg`))
		adaylar = append(adaylar, m...)
	}
	if len(adaylar) == 0 {
		return nil
	}
	sort.Slice(adaylar, func(i, j int) bool { // en son değişen hesap
		a, _ := os.Stat(adaylar[i])
		b, _ := os.Stat(adaylar[j])
		return a != nil && b != nil && a.ModTime().After(b.ModTime())
	})
	b, err := os.ReadFile(adaylar[0])
	if err != nil {
		return nil
	}
	d := map[string]any{"dosya": adaylar[0], "yaw": 0.022, "durbun": 1.0}
	for _, m := range reVcfg.FindAllStringSubmatch(string(b), -1) {
		switch m[1] {
		case "sensitivity":
			d["hassasiyet"] = sayi(m[2])
		case "zoom_sensitivity_ratio":
			d["durbun"] = sayi(m[2])
		case "m_yaw":
			d["yaw"] = sayi(m[2])
		}
	}
	return d
}

func oyunAyarlari() map[string]any {
	hiz, ivme := windowsFare()
	return map[string]any{"lol": lolAyar(), "pubg": pubgAyar(), "cs2": cs2Ayar(),
		"windows": map[string]any{"hiz": hiz, "ivme": ivme}}
}
