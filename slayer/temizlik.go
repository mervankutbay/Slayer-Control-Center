//go:build windows

package main

// Tek tuşla temizlik: Windows'u şişiren, güvenle silinebilen her şey. Önce tarar (ne kadar yer, kaç dosya),
// sonra seçilenleri siler. Kullanımdaki dosyalar ve son 24 saatte oluşanlar atlanır.
// Bilerek DOKUNULMAYANLAR: oyun/ekran kartı shader önbellekleri (silinirse oyunlar takılır), Prefetch,
// İndirilenler, geri yükleme noktaları, hiberfil, Package Cache/Installer (kaldırma için gerekli), kayıt defteri.

import (
	"encoding/json"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

type temizKategori struct {
	Kod       string   `json:"kod"`
	Ad        string   `json:"ad"`
	Aciklama  string   `json:"aciklama"`
	Varsayil  bool     `json:"varsayilan"` // tek tuşta temizlenir
	Bayt      int64    `json:"bayt"`
	Adet      int      `json:"adet"`
	Not       string   `json:"not,omitempty"`
	Detay     []string `json:"detay,omitempty"` // en büyük kalemler (kontrol için)
	yollar    []string // klasörler (içindekiler silinir)
	desen     []string // tek tek dosya desenleri (glob)
	eskilik   time.Duration
	belgeKoru bool // kişisel belge/medya uzantılı dosyalara dokunma (ör. %temp%'te arşivden açılmış sohbet dökümü)
}

var belgeUzanti = map[string]bool{".txt": true, ".doc": true, ".docx": true, ".pdf": true, ".xls": true, ".xlsx": true, ".ppt": true, ".pptx": true,
	".csv": true, ".jpg": true, ".jpeg": true, ".png": true, ".gif": true, ".heic": true, ".webp": true, ".mp4": true, ".mov": true, ".mkv": true,
	".mp3": true, ".wav": true, ".m4a": true, ".opus": true, ".zip": true, ".rar": true, ".7z": true, ".psd": true, ".odt": true, ".rtf": true}

var (
	temizMu     sync.Mutex
	temizSon    []*temizKategori
	temizSurucu []surucuAday // eski sürücü paketleri (son taramadan)
	temizCalis  bool
)

type surucuAday struct {
	Inf  string // oemN.inf
	Ad   string
	Bayt int64
}

func ortam(a string) string { return os.Getenv(a) }

func temizKategoriler() []*temizKategori {
	la, win, pd, sd := ortam("LOCALAPPDATA"), ortam("WINDIR"), ortam("PROGRAMDATA"), ortam("SystemDrive")+`\`
	gun := 24 * time.Hour
	return []*temizKategori{
		{Kod: "temp", Ad: "Geçici dosyalar (%temp%)", Aciklama: "Programların bıraktığı geçici dosyalar", Varsayil: true, yollar: []string{filepath.Join(la, "Temp")}, eskilik: gun, belgeKoru: true},
		{Kod: "wintemp", Ad: "Windows geçici dosyaları", Aciklama: `C:\Windows\Temp`, Varsayil: true, yollar: []string{filepath.Join(win, "Temp")}, eskilik: gun, belgeKoru: true},
		{Kod: "wu", Ad: "Windows Update indirme artıkları", Aciklama: "Kurulmuş güncellemelerin indirilen dosyaları", Varsayil: true, yollar: []string{filepath.Join(win, `SoftwareDistribution\Download`)}, eskilik: gun},
		{Kod: "do", Ad: "Teslim iyileştirme önbelleği", Aciklama: "Güncellemeleri başka bilgisayarlarla paylaşmak için tutulan kopyalar", Varsayil: true, yollar: []string{filepath.Join(win, `ServiceProfiles\NetworkService\AppData\Local\Microsoft\Windows\DeliveryOptimization\Cache`)}},
		{Kod: "dokum", Ad: "Çökme dökümleri", Aciklama: "Mavi ekran ve program çökmesi dökümleri", Varsayil: true,
			yollar: []string{filepath.Join(win, "Minidump"), filepath.Join(la, "CrashDumps"), filepath.Join(win, "LiveKernelReports")},
			desen:  []string{filepath.Join(win, "MEMORY.DMP")}},
		{Kod: "wer", Ad: "Hata raporları", Aciklama: "Windows'un Microsoft'a gönderdiği/biriktirdiği hata raporları", Varsayil: true,
			yollar: []string{filepath.Join(pd, `Microsoft\Windows\WER\ReportArchive`), filepath.Join(pd, `Microsoft\Windows\WER\ReportQueue`), filepath.Join(pd, `Microsoft\Windows\WER\Temp`), filepath.Join(la, `Microsoft\Windows\WER`)}},
		{Kod: "log", Ad: "Windows günlük artıkları", Aciklama: "Eski bileşen/kurulum günlükleri (CbsPersist, DISM)", Varsayil: true,
			desen: []string{filepath.Join(win, `Logs\CBS\CbsPersist_*`), filepath.Join(win, `Logs\DISM\*.log`), filepath.Join(win, `Logs\WindowsUpdate\*.etl`)}, eskilik: gun},
		{Kod: "surucukur", Ad: "Sürücü kurulum artıkları", Aciklama: `NVIDIA/AMD kurulumlarından kalan C:\NVIDIA, C:\AMD ve NVIDIA uygulamasının indirdiği eski sürücüler`, Varsayil: true,
			yollar: []string{sd + "NVIDIA", sd + "AMD", filepath.Join(pd, `NVIDIA Corporation\Downloader`)}, eskilik: gun},
		{Kod: "eskisurucu", Ad: "Eski sürücü paketleri", Aciklama: "Sürücü deposunda yenisi kurulu olan eski sürümler (kullanımdakiler silinmez)", Varsayil: true},
		{Kod: "oyunlog", Ad: "Oyun ve başlatıcı günlükleri", Aciklama: "LoL, Riot Client, Steam log klasörleri", Varsayil: true,
			yollar: []string{sd + `Riot Games\League of Legends\Logs`, filepath.Join(la, `Riot Games\Riot Client\Logs`), filepath.Join(ortam("ProgramFiles(x86)"), `Steam\logs`), filepath.Join(ortam("ProgramFiles(x86)"), `Steam\dumps`)}, eskilik: gun},
		{Kod: "geridonusum", Ad: "Geri dönüşüm kutusu", Aciklama: "Sildiğin dosyalar (geri alınamaz)", Varsayil: true},
		{Kod: "tarayici", Ad: "Tarayıcı önbelleği", Aciklama: "Chrome/Edge önbelleği; siteler ilk açılışta biraz yavaş yüklenir, oturumlar kapanmaz", Varsayil: false,
			yollar: tarayiciOnbellek(la)},
		{Kod: "gecmis", Ad: "İnternet geçmişi", Aciklama: "Chrome/Edge/Brave ziyaret geçmişi, arama terimleri, indirme listesi. Şifreler, oturumlar, yer imleri ve adres çubuğuna yazıp girdiğin siteler (T yazınca Twitter) kalır. Tarayıcı kapalı olmalı", Varsayil: true},
		{Kod: "winold", Ad: "Eski Windows kurulumu (Windows.old)", Aciklama: "Büyük güncellemeden önceki Windows; silinince eskiye geri dönülemez", Varsayil: false,
			yollar: []string{sd + "Windows.old", sd + "$Windows.~BT", sd + "$Windows.~WS"}},
		{Kod: "bilesen", Ad: "Windows bileşen deposu", Aciklama: "Eski güncellemelerin yedekleri (DISM ile, birkaç dakika sürer, boyutu önceden ölçülemez)", Varsayil: false},
	}
}

func tarayiciOnbellek(la string) []string {
	var l []string
	for _, kok := range []string{filepath.Join(la, `Google\Chrome\User Data`), filepath.Join(la, `Microsoft\Edge\User Data`), filepath.Join(la, `BraveSoftware\Brave-Browser\User Data`)} {
		profiller, _ := os.ReadDir(kok)
		for _, p := range profiller {
			if !p.IsDir() || (p.Name() != "Default" && !strings.HasPrefix(p.Name(), "Profile ")) {
				continue
			}
			l = append(l, filepath.Join(kok, p.Name(), `Cache\Cache_Data`), filepath.Join(kok, p.Name(), "Code Cache"))
		}
	}
	return l
}

// klasördeki (eskilik filtresiyle) dosyalar; sil=true ise siler, boşalan alt klasörleri kaldırır
func klasorIsle(kok string, eskilik time.Duration, sil bool, koru ...bool) (bayt int64, adet int) {
	belge := len(koru) > 0 && koru[0]
	if _, err := os.Lstat(kok); err != nil {
		return
	}
	sinir := time.Now().Add(-eskilik)
	var dizinler []string
	filepath.WalkDir(kok, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if p != kok {
				dizinler = append(dizinler, p)
			}
			return nil
		}
		if d.Type()&fs.ModeIrregular != 0 || d.Type()&fs.ModeSymlink != 0 { // bağlantı/junction: hedefe dokunma
			return nil
		}
		if belge && belgeUzanti[strings.ToLower(filepath.Ext(p))] {
			return nil
		}
		bilgi, err := d.Info()
		if err != nil || (eskilik > 0 && bilgi.ModTime().After(sinir)) {
			return nil
		}
		if sil {
			if os.Remove(p) != nil {
				return nil // kullanımda: atla
			}
		}
		bayt += bilgi.Size()
		adet++
		return nil
	})
	if sil {
		for i := len(dizinler) - 1; i >= 0; i-- {
			os.Remove(dizinler[i]) // sadece boşsa kalkar
		}
	}
	return
}

func desenIsle(desen string, eskilik time.Duration, sil bool) (bayt int64, adet int) {
	l, _ := filepath.Glob(desen)
	sinir := time.Now().Add(-eskilik)
	for _, p := range l {
		b, err := os.Lstat(p)
		if err != nil || b.IsDir() || (eskilik > 0 && b.ModTime().After(sinir)) {
			continue
		}
		if sil && os.Remove(p) != nil {
			continue
		}
		bayt += b.Size()
		adet++
	}
	return
}

// ---- geri dönüşüm kutusu
var (
	pSHQueryRecycleBin = shell32.NewProc("SHQueryRecycleBinW")
	pSHEmptyRecycleBin = shell32.NewProc("SHEmptyRecycleBinW")
)

func geriDonusum(sil bool) (int64, int) {
	var bilgi struct {
		boy  uint32
		_    uint32
		bayt int64
		adet int64
	}
	bilgi.boy = uint32(unsafe.Sizeof(bilgi))
	pSHQueryRecycleBin.Call(0, uintptr(unsafe.Pointer(&bilgi)))
	if sil && bilgi.adet > 0 {
		pSHEmptyRecycleBin.Call(0, 0, 0x7) // onay yok, ilerleme yok, ses yok
	}
	return bilgi.bayt, int(bilgi.adet)
}

// ---- eski sürücü paketleri (Get-WindowsDriver: dil bağımsız, sürücünün klasör yolunu da verir)
func eskiSurucular() []surucuAday {
	out, err := gizliKomut("powershell", "-NoProfile", "-Command",
		"Get-WindowsDriver -Online | Select-Object Driver,OriginalFileName,ProviderName,ClassName,Version | ConvertTo-Json -Compress").Output()
	if err != nil {
		return nil
	}
	var l []struct{ Driver, OriginalFileName, ProviderName, ClassName, Version string }
	if json.Unmarshal(out, &l) != nil {
		return nil
	}
	gruplar := map[string][]int{}
	for i, s := range l {
		k := strings.ToLower(filepath.Base(s.OriginalFileName) + "|" + s.ProviderName + "|" + s.ClassName)
		gruplar[k] = append(gruplar[k], i)
	}
	var adaylar []surucuAday
	for _, ix := range gruplar {
		if len(ix) < 2 {
			continue
		}
		sort.Slice(ix, func(a, b int) bool { return surumKarsilastir(l[ix[a]].Version, l[ix[b]].Version) > 0 })
		for _, i := range ix[1:] { // en yenisi kalır
			b, _ := klasorIsle(filepath.Dir(l[i].OriginalFileName), 0, false)
			adaylar = append(adaylar, surucuAday{Inf: l[i].Driver, Ad: l[i].ProviderName + " " + l[i].ClassName + " " + l[i].Version, Bayt: b})
		}
	}
	return adaylar
}

func surumKarsilastir(a, b string) int {
	pa, pb := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < max(len(pa), len(pb)); i++ {
		var x, y int
		if i < len(pa) {
			x, _ = strconv.Atoi(pa[i])
		}
		if i < len(pb) {
			y, _ = strconv.Atoi(pb[i])
		}
		if x != y {
			if x > y {
				return 1
			}
			return -1
		}
	}
	return 0
}

func gizliKomut(ad string, arg ...string) *exec.Cmd {
	c := exec.Command(ad, arg...)
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	return c
}

func kategoriIsle(k *temizKategori, sil bool) {
	k.Bayt, k.Adet, k.Not = 0, 0, ""
	switch k.Kod {
	case "geridonusum":
		k.Bayt, k.Adet = geriDonusum(sil)
		return
	case "eskisurucu":
		if !sil {
			temizSurucu = eskiSurucular()
			for _, s := range temizSurucu {
				k.Bayt += s.Bayt
				k.Adet++
				k.Detay = append(k.Detay, s.Ad+" ("+s.Inf+", "+itoa(int(s.Bayt>>20))+" MB)")
			}
			return
		}
		for _, s := range temizSurucu {
			if gizliKomut("pnputil", "/delete-driver", s.Inf).Run() == nil { // /force yok: kullanımdaysa silinmez
				k.Bayt += s.Bayt
				k.Adet++
			}
		}
		return
	case "gecmis":
		k.Bayt, k.Adet, k.Not = gecmisIsle(sil)
		return
	case "bilesen":
		if !sil {
			k.Not = "boyut önceden ölçülemez"
			return
		}
		if gizliKomut("dism", "/Online", "/Cleanup-Image", "/StartComponentCleanup").Run() == nil {
			k.Not = "tamamlandı"
		} else {
			k.Not = "DISM hata verdi"
		}
		return
	case "winold":
		if sil {
			for _, y := range k.yollar {
				if _, err := os.Lstat(y); err == nil { // Windows.old sistem izinli: önce sahiplen
					gizliKomut("takeown", "/F", y, "/R", "/A", "/D", "Y").Run()
					gizliKomut("icacls", y, "/grant", "*S-1-5-32-544:F", "/T", "/C", "/Q").Run()
				}
			}
		}
	}
	for _, y := range k.yollar {
		b, a := klasorIsle(y, k.eskilik, sil, k.belgeKoru)
		k.Bayt += b
		k.Adet += a
		if !sil && b > 0 {
			k.Detay = append(k.Detay, enBuyukler(y, k.eskilik, k.belgeKoru)...)
		}
	}
	for _, d := range k.desen {
		b, a := desenIsle(d, k.eskilik, sil)
		k.Bayt += b
		k.Adet += a
	}
}

func temizlikTara() []*temizKategori {
	l := temizKategoriler()
	var wg sync.WaitGroup
	for _, k := range l {
		wg.Add(1)
		go func(k *temizKategori) { defer wg.Done(); kategoriIsle(k, false) }(k)
	}
	wg.Wait()
	temizMu.Lock()
	temizSon = l
	temizMu.Unlock()
	return l
}

var kodDeseni = regexp.MustCompile(`^[a-z]+$`)

func temizlikYap(kodlar []string, zorla bool) []*temizKategori {
	temizMu.Lock()
	if temizCalis {
		temizMu.Unlock()
		return nil
	}
	temizCalis = true
	l := temizSon
	temizMu.Unlock()
	defer func() { temizMu.Lock(); temizCalis = false; temizMu.Unlock() }()
	if l == nil {
		l = temizlikTara()
	}
	secili := map[string]bool{}
	for _, k := range kodlar {
		if kodDeseni.MatchString(k) {
			secili[k] = true
		}
	}
	if zorla && secili["gecmis"] {
		tarayicilariKapat()
	}
	var sonuc []*temizKategori
	for _, k := range l {
		if !secili[k.Kod] {
			continue
		}
		c := *k
		kategoriIsle(&c, true)
		sonuc = append(sonuc, &c)
	}
	temizMu.Lock()
	temizSon = nil // bir sonraki temizlik taze tarama ister
	temizMu.Unlock()
	return sonuc
}

// klasörün en büyük 8 alt öğesi (tarama ekranında neyin silineceğini görmek için)
func enBuyukler(kok string, eskilik time.Duration, belge bool) []string {
	ogeler, _ := os.ReadDir(kok)
	type o struct {
		ad string
		b  int64
	}
	var l []o
	for _, e := range ogeler {
		p := filepath.Join(kok, e.Name())
		var b int64
		if e.IsDir() {
			b, _ = klasorIsle(p, eskilik, false, belge)
		} else if belge && belgeUzanti[strings.ToLower(filepath.Ext(p))] {
			continue
		} else if bi, err := e.Info(); err == nil && (eskilik == 0 || bi.ModTime().Before(time.Now().Add(-eskilik))) {
			b = bi.Size()
		}
		if b > 0 {
			l = append(l, o{e.Name(), b})
		}
	}
	sort.Slice(l, func(i, j int) bool { return l[i].b > l[j].b })
	var s []string
	for i := 0; i < len(l) && i < 8; i++ {
		s = append(s, l[i].ad+" ("+itoa(int(l[i].b>>20))+" MB)")
	}
	return s
}
