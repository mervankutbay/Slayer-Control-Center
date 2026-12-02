//go:build windows

// 🎛️ Oyun içi grafik ayarları: oyunların kendi ayar dosyalarından çözünürlük, pencere modu, V-Sync, FPS sınırı ve
// genel kalite. Beklenen FPS'i doğru çözünürlük/ayarla karşılaştırmak için. Desteklenenler: League of Legends,
// Valorant, Fortnite, Marvel Rivals (Unreal: GameUserSettings.ini), Counter-Strike 2 (cs2_video.txt).
package main

import (
	"bufio"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// "anahtar=değer" satırlarını okur (anahtarlar küçük harfe çevrilir)
func iniOku(yol string) map[string]string {
	f, err := os.Open(yol)
	if err != nil {
		return nil
	}
	defer f.Close()
	m := map[string]string{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		s := strings.TrimSpace(sc.Text())
		if i := strings.IndexByte(s, '='); i > 0 {
			m[strings.ToLower(strings.TrimSpace(s[:i]))] = strings.TrimSpace(s[i+1:])
		}
	}
	return m
}

// Sayıya çevir (tırnakları ve boşlukları at); olmazsa -1
func sayiS(s string) float64 {
	f, err := strconv.ParseFloat(strings.Trim(s, "\" "), 64)
	if err != nil {
		return -1
	}
	return f
}

// Kalıba uyan en yeni dosya
func sonDosya(kalip string) string {
	m, _ := filepath.Glob(kalip)
	sort.Slice(m, func(i, j int) bool {
		a, _ := os.Stat(m[i])
		b, _ := os.Stat(m[j])
		return a != nil && b != nil && a.ModTime().After(b.ModTime())
	})
	if len(m) == 0 {
		return ""
	}
	return m[0]
}

func kaliteAdi(k float64) string { // 0 = en düşük, 3 = yüksek ve üstü
	switch {
	case k < 0.75:
		return "Çok düşük"
	case k < 1.5:
		return "Düşük"
	case k < 2.5:
		return "Orta"
	}
	return "Yüksek"
}

func oyunAyarlari(oyunYolu string) map[string]any {
	ad := strings.ToLower(strings.TrimSuffix(filepath.Base(oyunYolu), ".exe"))
	yerel := os.Getenv("LOCALAPPDATA")
	m := map[string]any{}
	switch {
	case ad == "league of legends":
		// ...\League of Legends\Game\League of Legends.exe → ...\League of Legends\Config\game.cfg
		ini := iniOku(filepath.Join(filepath.Dir(filepath.Dir(oyunYolu)), "Config", "game.cfg"))
		if ini == nil {
			ini = iniOku(filepath.Join(filepath.Dir(oyunYolu), "Config", "game.cfg"))
		}
		if ini == nil {
			return nil
		}
		if g, y := sayiS(ini["width"]), sayiS(ini["height"]); g > 0 && y > 0 {
			m["gen"], m["yuk"] = g, y
		}
		if v := ini["waitforverticalsync"]; v != "" {
			m["vsync"] = v == "1"
		}
		// LoL kalitesi 0-4 arası (4 = çok yüksek); 0-3 ölçeğine çek
		t, n := 0.0, 0
		for _, a := range []string{"characterquality", "environmentquality", "effectsquality"} {
			if v := sayiS(ini[a]); v >= 0 {
				t, n = t+v, n+1
			}
		}
		if n > 0 {
			k := t / float64(n) * 3 / 4
			m["kalite"], m["kaliteAd"] = k, kaliteAdi(k)
		}
	case strings.HasPrefix(ad, "valorant") || strings.HasPrefix(ad, "fortniteclient") || strings.HasPrefix(ad, "marvel-win64"):
		var yol string
		switch {
		case strings.HasPrefix(ad, "fortniteclient"):
			yol = filepath.Join(yerel, "FortniteGame", "Saved", "Config", "WindowsClient", "GameUserSettings.ini")
		case strings.HasPrefix(ad, "marvel-win64"):
			yol = filepath.Join(yerel, "Marvel", "Saved", "Config", "Windows", "GameUserSettings.ini")
		default:
			yol = sonDosya(filepath.Join(yerel, "VALORANT", "Saved", "Config", "*", "Windows", "GameUserSettings.ini"))
		}
		ini := iniOku(yol)
		if ini == nil {
			return nil
		}
		g, y := sayiS(ini["resolutionsizex"]), sayiS(ini["resolutionsizey"])
		if g <= 0 {
			g, y = sayiS(ini["lastuserconfirmedresolutionsizex"]), sayiS(ini["lastuserconfirmedresolutionsizey"])
		}
		if g > 0 && y > 0 {
			m["gen"], m["yuk"] = g, y
		}
		switch ini["fullscreenmode"] {
		case "0":
			m["mod"] = "Tam ekran"
		case "1":
			m["mod"] = "Kenarlıksız"
		case "2":
			m["mod"] = "Pencere"
		}
		if v := ini["busevsync"]; v != "" {
			m["vsync"] = strings.EqualFold(v, "true")
		}
		if v := sayiS(ini["frameratelimit"]); v > 0 {
			m["sinir"] = v
		}
		// Unreal kalite grupları: sg.ShadowQuality, sg.TextureQuality... (0 düşük - 3 epik)
		t, n := 0.0, 0
		for a, d := range ini {
			if strings.HasPrefix(a, "sg.") && strings.HasSuffix(a, "quality") {
				if v := sayiS(d); v >= 0 && v <= 4 {
					t, n = t+min(v, 3), n+1
				}
			}
		}
		if n > 0 {
			k := t / float64(n)
			m["kalite"], m["kaliteAd"] = k, kaliteAdi(k)
		}
	case ad == "cs2":
		yol := sonDosya(`C:\Program Files (x86)\Steam\userdata\*\730\local\cfg\cs2_video.txt`)
		b, err := os.ReadFile(yol)
		if err != nil {
			return nil
		}
		// "setting.defaultres"		"1920" biçimindeki satırlar
		v := map[string]string{}
		for _, s := range strings.Split(string(b), "\n") {
			p := strings.Fields(s)
			if len(p) >= 2 {
				v[strings.ToLower(strings.Trim(p[0], "\""))] = strings.Trim(p[1], "\"")
			}
		}
		if g, y := sayiS(v["setting.defaultres"]), sayiS(v["setting.defaultresheight"]); g > 0 && y > 0 {
			m["gen"], m["yuk"] = g, y
		}
		switch {
		case v["setting.fullscreen"] == "1":
			m["mod"] = "Tam ekran"
		case v["setting.nowindowborder"] == "1":
			m["mod"] = "Kenarlıksız"
		case v["setting.fullscreen"] == "0":
			m["mod"] = "Pencere"
		}
		if s := v["setting.mat_vsync"]; s != "" {
			m["vsync"] = s == "1"
		}
		t, n := 0.0, 0
		for _, a := range []string{"setting.shaderquality", "setting.r_texturefilteringquality", "setting.csm_quality_level"} {
			if x := sayiS(v[a]); x >= 0 {
				t, n = t+min(x, 3), n+1
			}
		}
		if n > 0 {
			k := t / float64(n)
			m["kalite"], m["kaliteAd"] = k, kaliteAdi(k)
		}
	default:
		return nil
	}
	return m
}
