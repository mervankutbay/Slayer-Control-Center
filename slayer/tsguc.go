//go:build windows

package main

// Oyun profiline ThrottleStop güç sınırı (PL1 = PL2). ThrottleStop sınırı ThrottleStop.ini'deki
// POWERLIMITEAX (PL1) / POWERLIMITEDX (PL2) değerlerinden alır ve açılışta işlemciye yazar.
// Bu değerlerin alt 15 biti gücü 1/8 W biriminde tutar (0xF0 = 240/8 = 30 W); diğer bitlere
// (aç/kapa, kıskaç, zaman penceresi) dokunulmaz.
//   Oyun açılınca: ThrottleStop kapatılır (kapanırken ini'yi kendi kaydeder), ini'ye oyunun değeri
//   yazılır, ThrottleStop yeniden açılır.
//   Oyun kapanınca: ini eski değerine döner, ThrottleStop yeniden açılıp eski sınırı işlemciye yazar;
//   oyundan önce kapalıysa birkaç sn sonra tekrar kapatılır (sınır işlemcide kalır).
//   Eski değerler ayar.json'a not edilir: oyun sırasında uygulama/bilgisayar kapanırsa açılışta geri alınır.

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type tsOnceki struct {
	EAX         string `json:"eax"`
	EDX         string `json:"edx"`
	Calisiyordu bool   `json:"calisiyordu"`
	Kaldir      bool   `json:"kaldir,omitempty"` // oyun bitince sınırı kaldır (ThrottleStop'un kendi ayarına dönme)
}

// "Sınırı kaldır": oyun bitince 85 W. Fabrika değerini sürücüsüz okumanın yolu yok; ThrottleStop kapalıyken
// (fabrika ayarında) yük altında en fazla 84 W ölçüldü, bu yüzden ona yakın sakin bir tavan (Intel'in üst sınırı 157 W).
const tsSinirsizW = 85

var tsMu sync.Mutex // ThrottleStop'u kapat/aç işlemleri üst üste binmesin

var tsSatir = regexp.MustCompile(`(?m)^(POWERLIMITE[AD]X)=0x([0-9A-Fa-f]{1,8})\r?$`)

func tsIniYolu() string {
	y := tsYolu()
	if y == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(y), "ThrottleStop.ini")
}

// ini'deki ham değerler (ör. "0x009F80F0")
func tsGucOku() (eax, edx string, err error) {
	b, err := os.ReadFile(tsIniYolu())
	if err != nil {
		return "", "", errors.New("ThrottleStop.ini okunamadı")
	}
	for _, m := range tsSatir.FindAllSubmatch(b, -1) {
		v := "0x" + string(m[2])
		if string(m[1]) == "POWERLIMITEAX" {
			eax = v
		} else {
			edx = v
		}
	}
	if eax == "" || edx == "" {
		return "", "", errors.New("ThrottleStop.ini'de güç sınırı yok (ThrottleStop'ta TPL'yi bir kez kaydet)")
	}
	return
}

func tsWatt(hex string) int {
	v, _ := strconv.ParseUint(hex[2:], 16, 32)
	return int(v&0x7FFF) / 8
}

// Ham değerin güç bitlerini değiştir, sınırı açık işaretle
func tsWattYaz(hex string, w int) string {
	v, _ := strconv.ParseUint(hex[2:], 16, 32)
	v = v&^0x7FFF | uint64(w*8)&0x7FFF | 0x8000
	return "0x" + strings.ToUpper(strconv.FormatUint(v|1<<32, 16)[1:]) // 8 haneli
}

func tsIniYaz(eax, edx string) error {
	yol := tsIniYolu()
	b, err := os.ReadFile(yol)
	if err != nil {
		return err
	}
	yeni := tsSatir.ReplaceAllFunc(b, func(s []byte) []byte {
		cr := ""
		if len(s) > 0 && s[len(s)-1] == '\r' {
			cr = "\r"
		}
		if s[11] == 'A' { // POWERLIMITEAX
			return []byte("POWERLIMITEAX=" + eax + cr)
		}
		return []byte("POWERLIMITEDX=" + edx + cr)
	})
	gecici := yol + ".slayer"
	if err := os.WriteFile(gecici, yeni, 0o644); err != nil {
		return err
	}
	return os.Rename(gecici, yol)
}

func tsKapat() {
	if !tsCalisiyor() {
		return
	}
	gizliCalistir("taskkill", "/IM", "ThrottleStop.exe") // nazikçe: ayarlarını kaydedip kapansın
	for i := 0; i < 20 && tsCalisiyor(); i++ {
		time.Sleep(250 * time.Millisecond)
	}
	if tsCalisiyor() {
		gizliCalistir("taskkill", "/F", "/IM", "ThrottleStop.exe")
		time.Sleep(500 * time.Millisecond)
	}
}

func tsAc() error {
	y := tsYolu()
	if y == "" {
		return errors.New("ThrottleStop bulunamadı")
	}
	c := exec.Command(y)
	c.Dir = filepath.Dir(y)
	if err := c.Start(); err != nil {
		return err
	}
	go c.Wait()
	return nil
}

// Oyun profili açılınca: w watt (PL1 = PL2)
func tsProfilUygula(w int, kaldir bool) {
	tsMu.Lock()
	defer tsMu.Unlock()
	if tsYolu() == "" {
		return
	}
	calisiyordu := tsCalisiyor()
	tsKapat() // önce kapat: kapanırken ini'yi kendi kaydeder, bizimkini ezmesin
	eax, edx, err := tsGucOku()
	if err != nil {
		if calisiyordu {
			tsAc()
		}
		return
	}
	ayarMu.Lock()
	if ayar.ProfilTsOnceki == nil { // başka profilden geçiyorsak oyundan önceki hâl korunur
		ayar.ProfilTsOnceki = &tsOnceki{EAX: eax, EDX: edx, Calisiyordu: calisiyordu}
	}
	ayar.ProfilTsOnceki.Kaldir = kaldir // son açılan profilin isteği geçerli
	ayarKaydet()
	ayarMu.Unlock()
	if tsWatt(eax) != w || tsWatt(edx) != w {
		tsIniYaz(tsWattYaz(eax, w), tsWattYaz(edx, w))
	}
	tsAc()
	tsSonW.Store(int32(w))
}

var tsSonW atomic.Int32 // profilin/akıllı gücün uyguladığı ThrottleStop sınırı (0: uygulanmadı)

// Oyun kapanınca (ya da önceki çalışma yarıda kaldıysa açılışta)
func tsProfilGeriAl() {
	tsMu.Lock()
	defer tsMu.Unlock()
	tsSonW.Store(0)
	ayarMu.Lock()
	o := ayar.ProfilTsOnceki
	ayarMu.Unlock()
	if o == nil {
		return
	}
	tsKapat()
	if o.Kaldir && !o.Calisiyordu {
		// ThrottleStop'u bir kez yüksek sınırla açıp kapat (sınır işlemcide kalır), sonra ini'yi kullanıcının
		// kendi ayarına geri yaz: ThrottleStop'un kayıtlı ayarı değişmez, bir dahaki açılışında yine o geçerli olur.
		if tsIniYaz(tsWattYaz(o.EAX, tsSinirsizW), tsWattYaz(o.EDX, tsSinirsizW)) == nil && tsAc() == nil {
			time.Sleep(8 * time.Second)
			tsKapat()
		}
		tsIniYaz(o.EAX, o.EDX)
	} else if tsIniYaz(o.EAX, o.EDX) == nil && tsAc() == nil && !o.Calisiyordu {
		time.Sleep(8 * time.Second) // sınırı işlemciye yazsın, sonra oyundan önceki gibi kapalı kalsın
		tsKapat()
	}
	tsGenelMu.Lock()
	tsGenelOnbellek = nil
	tsGenelMu.Unlock()
	ayarMu.Lock()
	ayar.ProfilTsOnceki = nil
	ayarKaydet()
	ayarMu.Unlock()
}

var (
	tsGenelOnbellek map[string]any
	tsGenelZ        time.Time
	tsGenelMu       sync.Mutex
)

// Arayüz için: ThrottleStop'un oyun dışı (ini'deki) sınırı (dosyayı 30 sn'de bir okur)
func tsGenelSinir() map[string]any {
	tsGenelMu.Lock()
	defer tsGenelMu.Unlock()
	if time.Since(tsGenelZ) < 30*time.Second && tsGenelOnbellek != nil {
		return tsGenelOnbellek
	}
	tsGenelOnbellek, tsGenelZ = tsGenelOku(), time.Now()
	return tsGenelOnbellek
}

func tsGenelOku() map[string]any {
	ayarMu.Lock()
	o := ayar.ProfilTsOnceki
	ayarMu.Unlock()
	eax, edx := "", ""
	if o != nil {
		eax, edx = o.EAX, o.EDX
	} else {
		var err error
		if eax, edx, err = tsGucOku(); err != nil {
			return map[string]any{"var": tsYolu() != "", "hata": err.Error()}
		}
	}
	return map[string]any{"var": true, "pl1": tsWatt(eax), "pl2": tsWatt(edx)}
}
