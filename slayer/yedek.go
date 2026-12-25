//go:build windows

package main

// Ayarları yedekle / geri yükle: profiller, fan eğrisi, şarj sınırı, özet ekranı, soğutma verisi,
// ThrottleStop.ini ve Windows açılışında başlama seçenekleri tek bir .json dosyasında.
// Yedek masaüstüne (ve takılıysa D:\Format-Yedek'e) yazılır; geri yüklemeden sonra Slayer kendini yeniden başlatır.

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

type slayerYedek struct {
	Tur        string          `json:"tur"` // "slayer-yedek"
	Surum      int             `json:"surum"`
	Tarih      string          `json:"tarih"`
	Ayar       json.RawMessage `json:"ayar"`
	Sogutma    json.RawMessage `json:"sogutma,omitempty"`
	SgOlcum    []byte          `json:"sogutmaOlcumB64,omitempty"` // sogutma-olcum.csv
	Oturumlar  []byte          `json:"oturumlarB64,omitempty"`    // oyun-oturumlari.csv
	TsIni      []byte          `json:"tsIniB64,omitempty"`        // ham bayt (ini ANSI kodlamalı, Türkçe yol bozulmasın): base64
	Otomatik   bool            `json:"otomatik"`
	TsOtomatik bool            `json:"tsOtomatik"`
}

func masaustu() string {
	ev := os.Getenv("USERPROFILE")
	for _, y := range []string{filepath.Join(ev, "Desktop"), filepath.Join(ev, "OneDrive", "Desktop"), filepath.Join(ev, "OneDrive", "Masaüstü")} {
		if s, err := os.Stat(y); err == nil && s.IsDir() {
			return y
		}
	}
	return ev
}

func yedekAl() ([]string, error) {
	y := slayerYedek{Tur: "slayer-yedek", Surum: surumNo, Tarih: time.Now().Format("2006-01-02 15:04")}
	ayarMu.Lock()
	a := ayar
	a.ProfilOncekiMod, a.ProfilTsOnceki = "", nil // o anki geçici durum, yedeğe girmez
	y.Ayar, _ = json.Marshal(a)
	ayarMu.Unlock()
	sgMu.Lock()
	y.Sogutma, _ = json.Marshal(sgVeri)
	y.SgOlcum, _ = os.ReadFile(sgCsvYolu())
	y.Oturumlar, _ = os.ReadFile(oturumYolu())
	sgMu.Unlock()
	if p := tsIniYolu(); p != "" {
		if b, err := os.ReadFile(p); err == nil {
			y.TsIni = b
		}
	}
	y.Otomatik, y.TsOtomatik = otomatikAcilisVar(), tsOtomatikVar()
	b, _ := json.MarshalIndent(y, "", "  ")
	ad := "Slayer-Yedek-" + time.Now().Format("2006-01-02-1504") + ".json"
	var yazilan []string
	for _, k := range []string{masaustu(), `D:\Format-Yedek`} {
		if s, err := os.Stat(k); err != nil || !s.IsDir() {
			continue
		}
		p := filepath.Join(k, ad)
		if os.WriteFile(p, b, 0o644) == nil {
			yazilan = append(yazilan, p)
		}
	}
	if len(yazilan) == 0 {
		return nil, errors.New("yedek dosyası yazılamadı")
	}
	return yazilan, nil
}

func yedekYukle(icerik string) error {
	var y slayerYedek
	if err := json.Unmarshal([]byte(icerik), &y); err != nil || y.Tur != "slayer-yedek" || len(y.Ayar) == 0 {
		return errors.New("bu dosya bir Slayer yedeği değil")
	}
	var yeni Ayar
	if err := json.Unmarshal(y.Ayar, &yeni); err != nil {
		return errors.New("yedekteki ayarlar okunamadı")
	}
	var sg sogutmaVeri
	sgVar := len(y.Sogutma) > 0 && json.Unmarshal(y.Sogutma, &sg) == nil && sg.Temel != ""

	// ThrottleStop.ini: ThrottleStop kapanırken ini'yi yeniden yazar, önce kapat
	if len(y.TsIni) > 0 {
		if p := tsIniYolu(); p != "" {
			acikti := tsCalisiyor()
			tsKapat()
			os.WriteFile(p, y.TsIni, 0o644)
			if acikti {
				tsAc()
			}
		}
	}
	otomatikAcilisAyarla(y.Otomatik)
	tsOtomatikAyarla(y.TsOtomatik)

	ayarMu.Lock()
	yeni.ProfilOncekiMod, yeni.ProfilTsOnceki = ayar.ProfilOncekiMod, ayar.ProfilTsOnceki
	ayar = yeni
	ayarKaydet()
	ayarMu.Unlock()
	if sgVar {
		sgMu.Lock()
		sgVeri, sgKirli = sg, true
		if len(y.Oturumlar) > 0 {
			os.WriteFile(oturumYolu(), y.Oturumlar, 0o644)
		}
		if len(y.SgOlcum) > 0 {
			os.WriteFile(sgCsvYolu(), y.SgOlcum, 0o644)
		}
		sgMu.Unlock()
		sogutmaKaydet()
	}
	// her şey (fan eğrisi, şarj sınırı, profiller, özet ekranı) açılışta uygulansın diye yeniden başla
	go func() {
		time.Sleep(500 * time.Millisecond)
		exe, _ := os.Executable()
		cikisHazirla()
		exec.Command(exe, "--guncellendi").Start()
		os.Exit(0)
	}()
	return nil
}
