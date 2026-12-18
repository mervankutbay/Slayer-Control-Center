//go:build windows

package main

// Virüs taraması: Windows Defender'ın kendi motoru (MpCmdRun.exe) ile. Ayrı bir antivirüs kurmayız;
// Defender başka bir antivirüs yüzünden pasif ya da kapalıysa tarama düğmeleri kapanır ve neden yazılır.
// Durum sadece PC sağlığı sayfası açılınca ya da tarama sürerken okunur (PowerShell her çağrıda ~0,5 sn
// işlemci yer; arka planda sürekli sorgulamayız). Tarama sırasında Defender kendini işlemcinin ~%50'siyle sınırlar.

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

type virusDurum struct {
	Mod           string        `json:"mod"`       // Normal / Passive / ... (Defender çalışma modu)
	Acik          bool          `json:"acik"`      // antivirüs etkin
	Gercek        bool          `json:"gercek"`    // gerçek zamanlı koruma
	ImzaTarih     string        `json:"imzaTarih"` // virüs tanımları en son ne zaman güncellendi
	ImzaGun       int           `json:"imzaGun"`   // kaç gün önce
	HizliSon      string        `json:"hizliSon"`  // son hızlı tarama bitişi
	TamSon        string        `json:"tamSon"`    // son tam tarama bitişi
	Tehditler     []virusTehdit `json:"tehditler"`
	Hata          string        `json:"hata,omitempty"`
	Tarama        *virusTarama  `json:"tarama,omitempty"`
	Guncelleniyor bool          `json:"guncelleniyor"`
}

type virusTehdit struct {
	Ad    string `json:"ad"`
	Tarih string `json:"tarih"`
	Durum string `json:"durum"` // temizlendi / karantinada / işlem bekliyor
	Yol   string `json:"yol"`
}

type virusTarama struct {
	Tur   string `json:"tur"` // hizli / tam
	Basla int64  `json:"basla"`
	Bitti int64  `json:"bitti,omitempty"`
	Sonuc string `json:"sonuc,omitempty"` // temiz / tehdit / iptal / hata
	Mesaj string `json:"mesaj,omitempty"`
}

var (
	virusMu     sync.Mutex
	virusSon    *virusDurum
	virusSonAn  time.Time
	virusTara   *virusTarama
	virusGuncel bool
)

// En yeni Defender platformundaki MpCmdRun.exe (Program Files'taki eski kalabilir)
func mpCmdRun() string {
	pd := os.Getenv("ProgramData")
	if pd == "" {
		pd = `C:\ProgramData`
	}
	ler, _ := filepath.Glob(filepath.Join(pd, `Microsoft\Windows Defender\Platform\*\MpCmdRun.exe`))
	sort.Strings(ler)
	if len(ler) > 0 {
		return ler[len(ler)-1]
	}
	pf := os.Getenv("ProgramFiles")
	if pf == "" {
		pf = `C:\Program Files`
	}
	return filepath.Join(pf, `Windows Defender\MpCmdRun.exe`)
}

const virusPS = `$ErrorActionPreference='Stop'
$s=Get-MpComputerStatus
function T($d){ if($d -and $d.Year -gt 2000){ $d.ToString('yyyy-MM-ddTHH:mm:ss') } else { '' } }
$names=@{}; try { Get-MpThreat | % { $names[[string]$_.ThreatID]=$_.ThreatName } } catch {}
$det=@(); try { $det=@(Get-MpThreatDetection | Sort-Object InitialDetectionTime -Descending | Select-Object -First 8 | % {
  [pscustomobject]@{ ad=$names[[string]$_.ThreatID]; tarih=(T $_.InitialDetectionTime); eylem=[int]$_.ThreatStatusID; yol=(@($_.Resources) -join ' | ') } }) } catch {}
[pscustomobject]@{ mod=[string]$s.AMRunningMode; acik=[bool]$s.AntivirusEnabled; gercek=[bool]$s.RealTimeProtectionEnabled;
  imza=(T $s.AntivirusSignatureLastUpdated); hizli=(T $s.QuickScanEndTime); tam=(T $s.FullScanEndTime); tehdit=$det } | ConvertTo-Json -Depth 4 -Compress`

func virusDurumOku(taze bool) *virusDurum {
	virusMu.Lock()
	if !taze && virusSon != nil && time.Since(virusSonAn) < 60*time.Second {
		d := *virusSon
		d.Tarama, d.Guncelleniyor = taramaKopya(), virusGuncel
		virusMu.Unlock()
		return &d
	}
	virusMu.Unlock()

	d := &virusDurum{Tehditler: []virusTehdit{}}
	out, err := gizliCalistir("powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", virusPS)
	var h struct {
		Mod, Imza, Hizli, Tam string
		Acik, Gercek          bool
		Tehdit                json.RawMessage
	}
	if i := strings.Index(out, "{"); err == nil && i >= 0 && json.Unmarshal([]byte(out[i:]), &h) == nil {
		d.Mod, d.Acik, d.Gercek, d.ImzaTarih, d.HizliSon, d.TamSon = h.Mod, h.Acik, h.Gercek, h.Imza, h.Hizli, h.Tam
		if t, e := time.ParseInLocation("2006-01-02T15:04:05", h.Imza, time.Local); e == nil {
			d.ImzaGun = int(time.Since(t).Hours() / 24)
		}
		// Tek tehdit nesne, birden çok dizi olarak gelir
		var liste []struct {
			Ad, Tarih, Yol string
			Eylem          int
		}
		if len(h.Tehdit) > 0 && h.Tehdit[0] == '{' {
			h.Tehdit = append(append([]byte{'['}, h.Tehdit...), ']')
		}
		json.Unmarshal(h.Tehdit, &liste)
		for _, t := range liste {
			durum := map[int]string{1: "işlem bekliyor", 2: "temizlendi", 3: "karantinada", 4: "silindi", 5: "izin verildi", 6: "engellendi",
				102: "karantina başarısız", 103: "silme başarısız", 105: "bırakıldı", 107: "engelleme başarısız"}[t.Eylem]
			if durum == "" {
				durum = "bilinmiyor"
			}
			ad := t.Ad
			if ad == "" {
				ad = "Bilinmeyen tehdit"
			}
			d.Tehditler = append(d.Tehditler, virusTehdit{Ad: ad, Tarih: t.Tarih, Durum: durum, Yol: kisaYol(t.Yol)})
		}
	} else {
		d.Hata = "Windows Defender durumu okunamadı"
		if out != "" && len(out) < 300 {
			d.Hata += ": " + out
		}
	}
	virusMu.Lock()
	virusSon, virusSonAn = d, time.Now()
	c := *d
	c.Tarama, c.Guncelleniyor = taramaKopya(), virusGuncel
	virusMu.Unlock()
	return &c
}

func kisaYol(y string) string {
	y = strings.TrimPrefix(y, "file:_")
	if len(y) > 120 {
		y = "…" + y[len(y)-118:]
	}
	return y
}

// Defender etkin ve asıl antivirüs mü? (başka bir antivirüs varken Defender pasif kalır, tarama yapmaz)
func virusKullanilabilir(d *virusDurum) bool {
	return d != nil && d.Hata == "" && d.Acik && strings.EqualFold(d.Mod, "Normal")
}

// Taramayı arka planda başlatır; false: zaten bir tarama sürüyor
func virusTaramaBaslat(tur string) bool {
	virusMu.Lock()
	if virusTara != nil && virusTara.Bitti == 0 {
		virusMu.Unlock()
		return false
	}
	t := &virusTarama{Tur: tur, Basla: time.Now().Unix()}
	virusTara = t
	virusMu.Unlock()
	go func() {
		kod := "1"
		if tur == "tam" {
			kod = "2"
		}
		out, err := gizliCalistir(mpCmdRun(), "-Scan", "-ScanType", kod)
		virusMu.Lock()
		defer virusMu.Unlock()
		t.Bitti = time.Now().Unix()
		cikis := 0
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			cikis = ee.ExitCode()
		} else if err != nil {
			cikis = -1
		}
		switch {
		case t.Sonuc == "iptal":
		case cikis == 0:
			t.Sonuc = "temiz"
		case cikis == 2:
			t.Sonuc, t.Mesaj = "tehdit", "Tehdit bulundu; Defender karantinaya aldı ya da senin onayını bekliyor"
		default:
			t.Sonuc, t.Mesaj = "hata", sonSatir(out)
		}
		virusSonAn = time.Time{} // durum (son tarama zamanı, tehditler) yeniden okunsun
	}()
	return true
}

func virusTaramaIptal() {
	virusMu.Lock()
	t := virusTara
	if t == nil || t.Bitti != 0 {
		virusMu.Unlock()
		return
	}
	t.Sonuc = "iptal"
	virusMu.Unlock()
	gizliCalistir(mpCmdRun(), "-Scan", "-Cancel")
}

func virusImzaGuncelle() bool {
	virusMu.Lock()
	if virusGuncel {
		virusMu.Unlock()
		return false
	}
	virusGuncel = true
	virusMu.Unlock()
	go func() {
		gizliCalistir(mpCmdRun(), "-SignatureUpdate")
		virusMu.Lock()
		virusGuncel, virusSonAn = false, time.Time{}
		virusMu.Unlock()
	}()
	return true
}

func sonSatir(s string) string {
	l := strings.Split(strings.TrimSpace(s), "\n")
	r := strings.TrimSpace(l[len(l)-1])
	if len(r) > 200 {
		r = r[:200]
	}
	return r
}

// virusMu kilitliyken çağrılır (JSON'a yazılırken tarama goroutine'i alanları değiştirmesin)
func taramaKopya() *virusTarama {
	if virusTara == nil {
		return nil
	}
	t := *virusTara
	return &t
}
