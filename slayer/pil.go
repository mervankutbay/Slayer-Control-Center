//go:build windows

package main

// Pil şarj sınırını koru: sınır gömülü denetleyiciye (EC 0xD7 = 0x80 + yüzde) yazılıyor ama
// bilgisayar kapanınca/uykudan uyanınca ya da üreticinin servisi araya girince %100'e dönüyor.
// Seçilen değer ayar.json'a kaydedilir ve şu anlarda kontrol edilip gerekirse yeniden yazılır:
// uygulama açılışı, uykudan uyanma (saat atlaması), şarj kablosunun takılıp çıkarılması ve
// yardımcı zaten açıkken (özet ekranı/pencere) 2 dk'da bir. Yardımcıyı sırf bunun için sürekli açık tutmaz.

import "time"

func pilHedef() int {
	ayarMu.Lock()
	defer ayarMu.Unlock()
	return ayar.PilSinir
}

// d7 farklıysa yeniden yazar; yazdıysa true
func pilDenetle() bool {
	y := pilHedef()
	if y != 60 && y != 80 && y != 100 {
		return false
	}
	ec, err := yard.sor("durum")
	if err != nil || ecSayi(ec, "d7") == 0x80+y {
		return false
	}
	_, err = ecYaz([][2]int{{0xD7, 0x80 + y}})
	return err == nil
}

func pilIzle() {
	time.Sleep(15 * time.Second)
	pilDenetle()
	onceki := time.Now()
	sonPriz := prizde()
	sonDenetim := time.Now()
	for {
		time.Sleep(15 * time.Second)
		simdi := time.Now()
		uyandi := simdi.Sub(onceki) > 60*time.Second // uyku/hazırda bekleme sonrası saat atlar
		onceki = simdi
		p := prizde()
		kablo := p != sonPriz
		sonPriz = p
		periyodik := yard.calisiyor() && simdi.Sub(sonDenetim) > 2*time.Minute
		if uyandi || kablo || periyodik {
			if uyandi {
				time.Sleep(5 * time.Second) // EC uyandıktan sonra otursun
			}
			pilDenetle()
			ayarMu.Lock()
			ozel := ayar.FanEgrisi != nil
			ayarMu.Unlock()
			if ozel && (uyandi || kablo) { // çip uyanınca/güç değişince tabloyu fabrikaya döndürebilir
				fanEgrisiDenetle()
			}
			sonDenetim = time.Now()
		}
	}
}
