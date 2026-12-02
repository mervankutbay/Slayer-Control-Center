//go:build windows

// 🎛️ Oyun içi grafik ayarları: oyunların kendi ayar dosyalarından çözünürlük, pencere modu, V-Sync, FPS sınırı ve
// genel kalite. Beklenen FPS'i doğru çözünürlük/ayarla karşılaştırmak için. Desteklenenler: League of Legends,
// Valorant, Fortnite, Marvel Rivals (Unreal: GameUserSettings.ini), Counter-Strike 2 (cs2_video.txt).
package main

import (
	"bufio"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// "anahtar=değer" satırlarını okur (anahtarlar küçük harfe çevrilir, ; ile başlayanlar açıklama)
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
		if i := strings.IndexByte(s, '='); i > 0 && !strings.HasPrefix(s, ";") {
			m[strings.ToLower(strings.TrimSpace(s[:i]))] = strings.TrimSpace(s[i+1:])
		}
	}
	return m
}

// Sayıya çevir (tırnakları ve boşlukları at); olmazsa 0
func sayiS(s string) float64 {
	f, _ := strconv.ParseFloat(strings.Trim(s, "\" "), 64)
	return f
}

// Kalıba uyan en yeni dosya
func sonDosya(kalip string) string {
	m, _ := filepath.Glob(kalip)
	en, enZaman := "", time.Time{}
	for _, d := range m {
		if b, err := os.Stat(d); err == nil && b.ModTime().After(enZaman) {
			en, enZaman = d, b.ModTime()
		}
	}
	return en
}

func ortS(l []float64) float64 {
	t := 0.0
	for _, v := range l {
		t += v
	}
	return t / float64(len(l))
}

// Oyunun kendi ayar dosyasından: gen, yuk (çözünürlük), mod, vsync, sinir (FPS sınırı),
// kalite (0 = en düşük, 1 = en yüksek) ve kaliteAd.
func oyunAyarlari(oyunYolu string) map[string]any {
	ad := strings.ToLower(strings.TrimSuffix(filepath.Base(oyunYolu), ".exe"))
	yerel := os.Getenv("LOCALAPPDATA")
	m := map[string]any{}
	switch {
	case ad == "league of legends":
		// ...\League of Legends\Game\League of Legends.exe → ...\League of Legends\Config\game.cfg
		ini := iniOku(filepath.Join(filepath.Dir(filepath.Dir(oyunYolu)), "Config", "game.cfg"))
		if ini == nil {
			return nil
		}
		m["gen"], m["yuk"] = sayiS(ini["width"]), sayiS(ini["height"])
		m["vsync"] = ini["waitforverticalsync"] == "1"
		var k []float64
		for _, a := range []string{"characterquality", "environmentquality", "effectsquality", "shadowquality"} {
			if v, ok := ini[a]; ok {
				k = append(k, sayiS(v)*0.25)
			}
		}
		if len(k) > 0 {
			m["kalite"] = ortS(k)
		}
	case strings.HasPrefix(ad, "valorant") || strings.HasPrefix(ad, "fortniteclient") || strings.HasPrefix(ad, "marvel-win64"):
		var yol string
		switch {
		case strings.HasPrefix(ad, "valorant"):
			yol = sonDosya(filepath.Join(yerel, "VALORANT", "Saved", "Config", "*", "Windows", "GameUserSettings.ini"))
		case strings.HasPrefix(ad, "fortnite"):
			yol = filepath.Join(yerel, "FortniteGame", "Saved", "Config", "WindowsClient", "GameUserSettings.ini")
		default:
			yol = filepath.Join(yerel, "Marvel", "Saved", "Config", "Windows", "GameUserSettings.ini")
		}
		ini := iniOku(yol)
		if ini == nil {
			return nil
		}
		m["gen"], m["yuk"] = sayiS(ini["resolutionsizex"]), sayiS(ini["resolutionsizey"])
		if m["gen"] == 0.0 {
			m["gen"], m["yuk"] = sayiS(ini["lastuserconfirmedresolutionsizex"]), sayiS(ini["lastuserconfirmedresolutionsizey"])
		}
		switch ini["fullscreenmode"] {
		case "0":
			m["mod"] = "Tam ekran"
		case "1":
			m["mod"] = "Kenarlıksız"
		case "2":
			m["mod"] = "Pencere"
		}
		m["vsync"] = strings.EqualFold(ini["busevsync"], "true")
		if v := sayiS(ini["frameratelimit"]); v > 0 {
			m["sinir"] = v
		}
		// Unreal kalite grupları: sg.ShadowQuality, sg.TextureQuality... (0 düşük - 3 epik)
		var k []float64
		for a, d := range ini {
			if strings.HasPrefix(a, "sg.") && strings.HasSuffix(a, "quality") {
				k = append(k, sayiS(d)/3)
			}
		}
		if len(k) > 0 {
			m["kalite"] = min(ortS(k), 1)
		}
	case ad == "cs2":
		b, err := os.ReadFile(sonDosya(`C:\Program Files (x86)\Steam\userdata\*\730\local\cfg\cs2_video.txt`))
		if err != nil {
			return nil
		}
		// "setting.defaultres"		"1920" biçimindeki satırlar
		v := map[string]string{}
		for _, s := range strings.Split(string(b), "\n") {
			p := strings.Fields(strings.ReplaceAll(s, "\"", " "))
			if len(p) >= 2 {
				v[strings.ToLower(p[0])] = p[1]
			}
		}
		m["gen"], m["yuk"] = sayiS(v["setting.defaultres"]), sayiS(v["setting.defaultresheight"])
		if v["setting.fullscreen"] == "1" {
			m["mod"] = "Tam ekran"
		} else if v["setting.nowindowborder"] == "1" {
			m["mod"] = "Kenarlıksız"
		}
		m["vsync"] = v["setting.mat_vsync"] == "1"
		var k []float64
		for _, a := range []string{"setting.shaderquality", "setting.r_texturefilteringquality", "setting.csm_quality_level", "setting.r_particle_max_detail_level"} {
			if x, ok := v[a]; ok {
				k = append(k, min(sayiS(x)/3, 1))
			}
		}
		if len(k) > 0 {
			m["kalite"] = ortS(k)
		}
	default:
		return nil
	}
	if k, ok := m["kalite"].(float64); ok {
		switch {
		case k < 0.2:
			m["kaliteAd"] = "Çok düşük"
		case k < 0.45:
			m["kaliteAd"] = "Düşük"
		case k < 0.7:
			m["kaliteAd"] = "Orta"
		case k < 0.9:
			m["kaliteAd"] = "Yüksek"
		default:
			m["kaliteAd"] = "En yüksek"
		}
	}
	if g, _ := m["gen"].(float64); g == 0 {
		delete(m, "gen")
		delete(m, "yuk")
	}
	return m
}
