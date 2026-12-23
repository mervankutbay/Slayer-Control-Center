//go:build windows

package main

// Dış hava sıcaklığı (soğutma sağlığı için): Open-Meteo, anahtarsız ve ücretsiz. Konum bir kez internet
// adresinden bulunur (ipwho.is) ve ayara yazılır; 30 dk'da bir güncellenir. İnternet yoksa son değer
// 3 saat geçerli kalır, sonra "bilinmiyor" (NaN) olur ve ölçümler havasız kaydedilir.

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"sync"
	"time"
)

type havaKonum struct {
	Lat, Lon float64
	Ad       string
}

var (
	havaMu   sync.Mutex
	havaDer  = math.NaN()
	havaZ    time.Time
	havaYer  havaKonum
	havaHata string
)

var havaIstemci = &http.Client{Timeout: 15 * time.Second}

func havaJSON(url string, v any) error {
	r, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return err
	}
	r.Header.Set("User-Agent", "SlayerControlCenter")
	c, err := havaIstemci.Do(r)
	if err != nil {
		return err
	}
	defer c.Body.Close()
	if c.StatusCode != 200 {
		return fmt.Errorf("HTTP %d", c.StatusCode)
	}
	return json.NewDecoder(c.Body).Decode(v)
}

func havaKonumBul() (havaKonum, error) {
	ayarMu.Lock()
	k := ayar.HavaKonum
	ayarMu.Unlock()
	if k.Lat != 0 || k.Lon != 0 {
		return k, nil
	}
	var y struct {
		Success   bool
		City      string
		Latitude  float64
		Longitude float64
	}
	if err := havaJSON("https://ipwho.is/?fields=success,city,latitude,longitude", &y); err != nil || !y.Success {
		return k, fmt.Errorf("konum bulunamadı")
	}
	k = havaKonum{Lat: y.Latitude, Lon: y.Longitude, Ad: y.City}
	ayarMu.Lock()
	ayar.HavaKonum = k
	ayarKaydet()
	ayarMu.Unlock()
	return k, nil
}

func havaGuncelle() {
	k, err := havaKonumBul()
	if err == nil {
		var y struct {
			Current struct {
				Temperature2m float64 `json:"temperature_2m"`
			}
		}
		url := fmt.Sprintf("https://api.open-meteo.com/v1/forecast?latitude=%.3f&longitude=%.3f&current=temperature_2m", k.Lat, k.Lon)
		if err = havaJSON(url, &y); err == nil {
			havaMu.Lock()
			havaDer, havaZ, havaYer, havaHata = y.Current.Temperature2m, time.Now(), k, ""
			havaMu.Unlock()
			return
		}
	}
	havaMu.Lock()
	havaHata = err.Error()
	havaMu.Unlock()
}

func havaIzle() {
	for {
		havaGuncelle()
		havaMu.Lock()
		basarili := havaHata == ""
		havaMu.Unlock()
		if basarili {
			time.Sleep(30 * time.Minute)
		} else {
			time.Sleep(5 * time.Minute)
		}
	}
}

// son bilinen dış sıcaklık; 3 saatten eskiyse NaN
func havaSicaklik() float64 {
	havaMu.Lock()
	defer havaMu.Unlock()
	if havaZ.IsZero() || time.Since(havaZ) > 3*time.Hour {
		return math.NaN()
	}
	return havaDer
}

func havaOzet() map[string]any {
	havaMu.Lock()
	defer havaMu.Unlock()
	m := map[string]any{"yer": havaYer.Ad}
	if !havaZ.IsZero() && time.Since(havaZ) <= 3*time.Hour {
		m["sicaklik"] = math.Round(havaDer*10) / 10
	}
	if havaHata != "" {
		m["hata"] = havaHata
	}
	return m
}
