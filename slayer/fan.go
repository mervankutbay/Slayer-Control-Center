//go:build windows

package main

// Fan eğrisi (Feature Manager'ın "Gelişmiş Ayarlar › Fan hızı" ekranının aynısı; 10.12.2026'da ölçüldü):
// Yüksek Performans modunda çipin fan modu "Advanced" (D4 = 0x80) ve fanlar şu tabloyu izler:
//   CPU: 0x72..0x77 = 6 kademe fan yüzdesi (fabrika 35 40 48 60 70 80), eşikleri 0x6A.. (50 57 64 70 76 82 °C)
//   GPU: 0x8A..0x8F = 6 kademe (fabrika 0 40 48 60 70 80), eşikleri 0x82.. (50 55 60 65 70 75 °C)
//   0x78 / 0x90 (100 °C'de %90) Feature Manager'da da düzenlenmiyor, dokunulmaz.
// Diğer modlarda (Auto) çip kendi eğrisini kullanır; tablo yalnız Yüksek Performans'ta etkilidir.
// Seçilen eğri ayar.json'a kaydedilir; Yüksek Performans'a geçince, açılışta, uyanınca yeniden yazılır.

import (
	"errors"
	"time"
)

type fanEgrisi struct {
	CPU [6]int `json:"cpu"`
	GPU [6]int `json:"gpu"`
}

var fanFabrika = fanEgrisi{CPU: [6]int{35, 40, 48, 60, 70, 80}, GPU: [6]int{0, 40, 48, 60, 70, 80}}

const (
	fanCPUAdr = 0x72
	fanGPUAdr = 0x8A
)

func fanEgrisiAl() fanEgrisi {
	ayarMu.Lock()
	defer ayarMu.Unlock()
	if ayar.FanEgrisi != nil {
		return *ayar.FanEgrisi
	}
	return fanFabrika
}

// 0–100 aralığına al ve kademeler azalmasın (sonraki kademe öncekinden düşük olamaz)
func fanDuzelt(d [6]int) [6]int {
	for i := range d {
		d[i] = max(0, min(100, d[i]))
		if i > 0 && d[i] < d[i-1] {
			d[i] = d[i-1]
		}
	}
	return d
}

func fanYazimlari(e fanEgrisi) [][2]int {
	var y [][2]int
	for i := 0; i < 6; i++ {
		y = append(y, [2]int{fanCPUAdr + i, e.CPU[i]}, [2]int{fanGPUAdr + i, e.GPU[i]})
	}
	return y
}

// Çipteki tablo kayıtlı eğriden farklıysa yeniden yazar (sadece Yüksek Performans'ta anlamlı ama tablo her modda yazılabilir)
func fanEgrisiDenetle() error {
	e := fanEgrisiAl()
	d, err := yard.sor("dokum")
	if err != nil {
		return err
	}
	ec, _ := d["ec"].([]any)
	if len(ec) < 256 {
		return errors.New("çip okunamadı")
	}
	for _, w := range fanYazimlari(e) {
		if v, _ := ec[w[0]].(float64); int(v) != w[1] {
			_, err := ecYaz(fanYazimlari(e))
			return err
		}
	}
	return nil
}

func fanEgrisiKaydet(e *fanEgrisi) error {
	if e != nil {
		e.CPU, e.GPU = fanDuzelt(e.CPU), fanDuzelt(e.GPU)
	}
	ayarMu.Lock()
	ayar.FanEgrisi = e
	ayarKaydet()
	ayarMu.Unlock()
	_, err := ecYaz(fanYazimlari(fanEgrisiAl()))
	return err
}

func fanDurumu() map[string]any {
	ayarMu.Lock()
	ozel := ayar.FanEgrisi != nil
	ayarMu.Unlock()
	return map[string]any{"ok": true, "egri": fanEgrisiAl(), "fabrika": fanFabrika, "ozel": ozel,
		"cpuEsik": []int{50, 57, 64, 70, 76, 82}, "gpuEsik": []int{50, 55, 60, 65, 70, 75}}
}

// Kayıtlı özel eğri varsa açılıştan 20 sn sonra bir kez yazar (sonrası pilIzle'deki uyanma/kablo denetimiyle)
func fanEgrisiAcilis() {
	time.Sleep(20 * time.Second)
	ayarMu.Lock()
	ozel := ayar.FanEgrisi != nil
	ayarMu.Unlock()
	if ozel {
		fanEgrisiDenetle()
	}
}
