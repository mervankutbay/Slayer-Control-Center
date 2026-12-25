//go:build windows

package main

// Fan boost (Cooler Boost): kontrol çipinde 0x98'in en üst biti. Oyun sonu boost: prizdeyken ve Silent modda
// değilken fanlar 5 dk tam hızda döner; kasa ve ısı borularında biriken ısı atılır.
// Tetik: oyun profili kapanınca (LoL'de istemci kapanınca; maç aralarında değil), profil en az 10 dk açık
// kaldıysa. Boost'u kullanıcı açtıysa dokunulmaz; ağır yük geri gelirse (yeni oyun) erken kapanır.
// Her seferin sıcaklık eğrisi kaydedilir.

import (
	"fmt"
	"strconv"
	"sync"
	"time"
)

const (
	boostAdres = 0x98
	boostBit   = 0x80
	boostSure  = 5 * time.Minute
)

type boostKayit struct {
	Tarih string    `json:"tarih"`
	CPU   []float64 `json:"cpu"` // dakika başı işlemci sıcaklığı (0. eleman başlangıç)
	GPU   []float64 `json:"gpu"`
	Erken bool      `json:"erken,omitempty"` // yük geri geldiği için erken bitti
}

var (
	sonCC, sonGC float64 // son ölçüm (oyun sonu tetiği için)
	sonPrizde    bool
	sonMod       string
	profOyunSonZ time.Time // profilli oyunun en son çalıştığı an (yük tetiği bu sırada devre dışı)
	boostMu      sync.Mutex
	boostBiz     bool      // şu an boost'u biz açtık
	boostBas     time.Time // başlama anı
	boostSimdi   *boostKayit
)

func boostOku() (bool, error) {
	r, err := yard.sor("oku", fmt.Sprintf("%X", boostAdres))
	if err != nil {
		return false, err
	}
	v := int(sayiAl(r["v"]))
	if v < 0 {
		return false, fmt.Errorf("okunamadı")
	}
	return v&boostBit != 0, nil
}

func boostAyarla(ac bool) error {
	r, err := yard.sor("oku", fmt.Sprintf("%X", boostAdres))
	if err != nil {
		return err
	}
	v := int(sayiAl(r["v"]))
	if v < 0 {
		return fmt.Errorf("okunamadı")
	}
	yeni := v &^ boostBit
	if ac {
		yeni = v | boostBit
	}
	if yeni == v {
		return nil
	}
	_, err = ecYaz([][2]int{{boostAdres, yeni}})
	return err
}

// sogutmaIzle her 10 sn'de çağırır
type oyunSonuIzleyici struct {
	agirBas, agirSon time.Time
	agirSure         time.Duration
	dusukBas         time.Time
	sonTik           time.Time
	agirSay          int // art arda ağır yük ölçümü (10 sn)
}

func (o *oyunSonuIzleyici) tik(cw, gw, cc, gc float64, prizde bool, mod string) {
	boostMu.Lock()
	sonCC, sonGC, sonPrizde, sonMod = cc, gc, prizde, mod
	biz := boostBiz
	boostMu.Unlock()
	// ağır yük ancak ~1 dk sürerse (yeni oyun) boost'u keser; oyun kapanırken istemcinin/pencerelerin
	// anlık sıçraması saymaz
	if cw > 35 || gw > 40 {
		o.agirSay++
	} else {
		o.agirSay = 0
	}
	if biz {
		boostTik(cc, gc, o.agirSay >= 6)
	} else {
		o.agirSay = 0
	}
}

func boostBaslat(neden string) {
	boostMu.Lock()
	cc, gc, prizde, mod, zatenBiz := sonCC, sonGC, sonPrizde, sonMod, boostBiz
	boostMu.Unlock()
	ayarMu.Lock()
	acik := !ayar.OyunSonuBoostKapali
	ayarMu.Unlock()
	if zatenBiz || !acik || !prizde || mod == "silent" {
		return
	}
	if zaten, err := boostOku(); err != nil || zaten { // kullanıcı açmışsa dokunma
		return
	}
	if boostAyarla(true) != nil {
		return
	}
	simdi := time.Now()
	boostMu.Lock()
	boostBiz, boostBas = true, simdi
	boostSimdi = &boostKayit{Tarih: simdi.Format("2006-01-02 15:04"), CPU: []float64{cc}, GPU: []float64{gc}}
	boostMu.Unlock()
	time.AfterFunc(boostSure+30*time.Second, func() { // ölçüm gelmese de (pencereler kapalı) mutlaka kapansın
		boostMu.Lock()
		ayni := boostBiz && boostBas.Equal(simdi)
		boostMu.Unlock()
		if ayni {
			boostBitir(false)
		}
	})
	olay("oyun sonu boost açıldı (" + neden + ") · işlemci " + strconv.Itoa(int(cc)) + " °C")
}

func boostTik(cc, gc float64, agir bool) {
	boostMu.Lock()
	k, bas := boostSimdi, boostBas
	if k != nil && int(time.Since(bas)/time.Minute) >= len(k.CPU) { // dakika başı nokta
		k.CPU, k.GPU = append(k.CPU, cc), append(k.GPU, gc)
	}
	bitti := time.Since(bas) >= boostSure
	boostMu.Unlock()
	if bitti || agir {
		boostBitir(agir && !bitti)
	}
}

func boostBitir(erken bool) {
	boostMu.Lock()
	if !boostBiz {
		boostMu.Unlock()
		return
	}
	boostBiz = false
	k := boostSimdi
	boostSimdi = nil
	boostMu.Unlock()
	if acik, err := boostOku(); err == nil && acik { // kullanıcı bu arada kapattıysa tekrar yazma
		boostAyarla(false)
	}
	if k != nil {
		k.Erken = erken
		ayarMu.Lock()
		ayar.BoostKayitlari = append(ayar.BoostKayitlari, *k)
		if len(ayar.BoostKayitlari) > 20 {
			ayar.BoostKayitlari = ayar.BoostKayitlari[len(ayar.BoostKayitlari)-20:]
		}
		ayarKaydet()
		ayarMu.Unlock()
		if len(k.CPU) > 0 {
			not := ""
			if erken {
				not = " · erken: yük geldi"
			}
			olay(fmt.Sprintf("oyun sonu boost kapandı · işlemci %.0f→%.0f °C%s", k.CPU[0], k.CPU[len(k.CPU)-1], not))
		}
	}
}

func boostDurumu() map[string]any {
	ayarMu.Lock()
	l := append([]boostKayit(nil), ayar.BoostKayitlari...)
	kapali := ayar.OyunSonuBoostKapali
	ayarMu.Unlock()
	boostMu.Lock()
	suruyor := boostBiz
	boostMu.Unlock()
	m := map[string]any{"acik": !kapali, "suruyor": suruyor}
	if len(l) > 0 {
		m["son"] = l[len(l)-1]
	}
	return m
}
