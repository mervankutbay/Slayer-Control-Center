// 🧮 RAM bant genişliği ölçümü: tek/çift kanalı yuva adlarından bağımsız doğrulamak için.
// Tek kanal (64 bit) en fazla "MT/s × 8" bayt/sn taşıyabilir (5600 MT/s → 44,8 GB/sn). Ölçülen okuma hızı
// bunun belirgin üstündeyse RAM kesinlikle çok kanallı çalışıyordur; altında kalıyorsa (ve işlemci daha
// fazlasını okuyabilecek güçteyse) tek kanaldır.
package main

import (
	"runtime"
	"runtime/debug"
	"sync"
	"time"
)

// Okuma döngüsü: 8 ayrı toplayıcı, işlemcinin bekleme yapmadan art arda yük isteği göndermesi için
func bantTopla(b []uint64) uint64 {
	var t0, t1, t2, t3, t4, t5, t6, t7 uint64
	for i := 0; i+8 <= len(b); i += 8 {
		t0 += b[i]
		t1 += b[i+1]
		t2 += b[i+2]
		t3 += b[i+3]
		t4 += b[i+4]
		t5 += b[i+5]
		t6 += b[i+6]
		t7 += b[i+7]
	}
	return t0 + t1 + t2 + t3 + t4 + t5 + t6 + t7
}

var bantCop uint64 // derleyici okumayı atmasın

// Okunan GB/sn: cok = bütün çekirdeklerle (RAM'in verebileceği), tek = tek çekirdekle.
// 256 MB'lık alan (önbelleklerden çok büyük) 5 kez okunur, en iyisi alınır. Toplam ~1-2 sn sürer.
func ramBantOlc() (cok, tek float64) {
	const boyut = 256 << 20
	b := make([]uint64, boyut/8)
	for i := range b { // sayfaları gerçekten ayır
		b[i] = uint64(i)
	}
	defer func() {
		b = nil
		debug.FreeOSMemory()
	}()
	n := runtime.NumCPU()
	parca := len(b) / n &^ 7
	var mu sync.Mutex
	for tur := 0; tur < 5; tur++ {
		var wg sync.WaitGroup
		bas := time.Now()
		for i := 0; i < n; i++ {
			wg.Add(1)
			go func(l []uint64) {
				defer wg.Done()
				t := bantTopla(l)
				mu.Lock()
				bantCop += t
				mu.Unlock()
			}(b[i*parca : (i+1)*parca])
		}
		wg.Wait()
		if sn := time.Since(bas).Seconds(); sn > 0 {
			cok = max(cok, float64(parca*n*8)/sn/1e9)
		}
	}
	l := b[:len(b)/4] // tek çekirdek: 64 MB yeter
	for tur := 0; tur < 3; tur++ {
		bas := time.Now()
		bantCop += bantTopla(l)
		if sn := time.Since(bas).Seconds(); sn > 0 {
			tek = max(tek, float64(len(l)*8)/sn/1e9)
		}
	}
	return
}

// Ölçüme göre kanal kararı: "cift" (çok kanallı kesin), "tek" (tek kanal seviyesinde) ya da "" (karar verilemez)
// ayarli: RAM'in çalıştığı hız (MT/s)
func bantKanal(cok, tek, ayarli float64, cekirdek int) string {
	if cok <= 0 || ayarli <= 0 {
		return ""
	}
	tekKanalTepe := ayarli * 8 / 1000 // GB/sn
	switch {
	case cok >= tekKanalTepe: // tek kanal kendi teorik tepesini fiziksel olarak aşamaz (ölçülen verim: masaüstü/dizüstü çift kanal %62-66)
		return "cift"
	case cok <= tekKanalTepe*0.85 && tek*float64(cekirdek) >= tekKanalTepe*1.5: // tek kanal pratikte tepenin %60-75'i
		// işlemci tek kanalın çok üstünü okuyabilecek güçte ama RAM vermedi
		return "tek"
	}
	return ""
}
