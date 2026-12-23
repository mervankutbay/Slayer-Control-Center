//go:build windows

// Slayer Control Center: Game Garaj Slayer 4 (MSI gövdeli) için kendi kontrol merkezimiz.
// Tek .exe: yerel bir web sunucusu açar (sadece 127.0.0.1), arayüzü kendi penceremizde (WebView2) gösterir,
// WebView2 yoksa Edge'i uygulama penceresi olarak açar. Pencere kapanınca simge durumunda (tepside) çalışmaya devam eder.
// İnternete hiçbir şey göndermez.
//
// Derleme: GOOS=windows GOARCH=amd64 go build -ldflags="-H windowsgui -s -w" -o SlayerControlCenter.exe
package main

import (
	"bufio"
	"crypto/rand"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

//go:embed helper.ps1
var yardimciBetik string

//go:embed web/index.html
var arayuz []byte

const port = 47391

var (
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	shell32  = syscall.NewLazyDLL("shell32.dll")
	user32   = syscall.NewLazyDLL("user32.dll")
	advapi32 = syscall.NewLazyDLL("advapi32.dll")
	psapi    = syscall.NewLazyDLL("psapi.dll")
	ntdll    = syscall.NewLazyDLL("ntdll.dll")

	pGetSystemTimes         = kernel32.NewProc("GetSystemTimes")
	pGlobalMemoryStatusEx   = kernel32.NewProc("GlobalMemoryStatusEx")
	pGetDiskFreeSpaceExW    = kernel32.NewProc("GetDiskFreeSpaceExW")
	pOpenProcess            = kernel32.NewProc("OpenProcess")
	pCloseHandle            = kernel32.NewProc("CloseHandle")
	pGetCurrentProcess      = kernel32.NewProc("GetCurrentProcess")
	pCreateToolhelp32       = kernel32.NewProc("CreateToolhelp32Snapshot")
	pProcess32FirstW        = kernel32.NewProc("Process32FirstW")
	pProcess32NextW         = kernel32.NewProc("Process32NextW")
	pIsUserAnAdmin          = shell32.NewProc("IsUserAnAdmin")
	pShellExecuteW          = shell32.NewProc("ShellExecuteW")
	pSetWindowsHookExW      = user32.NewProc("SetWindowsHookExW")
	pCallNextHookEx         = user32.NewProc("CallNextHookEx")
	pGetMessageW            = user32.NewProc("GetMessageW")
	pMessageBoxW            = user32.NewProc("MessageBoxW")
	pOpenProcessToken       = advapi32.NewProc("OpenProcessToken")
	pLookupPrivilegeValueW  = advapi32.NewProc("LookupPrivilegeValueW")
	pAdjustTokenPrivileges  = advapi32.NewProc("AdjustTokenPrivileges")
	pEnumProcesses          = psapi.NewProc("EnumProcesses")
	pEmptyWorkingSet        = psapi.NewProc("EmptyWorkingSet")
	pNtSetSystemInformation = ntdll.NewProc("NtSetSystemInformation")
)

const gizliPencere = 0x08000000 // CREATE_NO_WINDOW

func mesaj(baslik, metin string) {
	t, _ := syscall.UTF16PtrFromString(metin)
	b, _ := syscall.UTF16PtrFromString(baslik)
	pMessageBoxW.Call(0, uintptr(unsafe.Pointer(t)), uintptr(unsafe.Pointer(b)), 0x40)
}

// ---------- Ayarlar (uygulamanın kendi tuttukları) ----------
type Ayar struct {
	WinKilit            bool                    `json:"winKilit"`
	SogutmaSira         []string                `json:"sogutmaSira,omitempty"` // soğutma sağlığı satır sırası (sürükle-bırak)
	HavaKonum           havaKonum               `json:"havaKonum,omitempty"`   // dış hava için konum (bir kez bulunur)
	OyunSonuBoostKapali bool                    `json:"oyunSonuBoostKapali,omitempty"`
	BoostKayitlari      []boostKayit            `json:"boostKayitlari,omitempty"`
	FanEgrisi           *fanEgrisi              `json:"fanEgrisi,omitempty"` // Yüksek Performans fan eğrisi; nil = fabrika
	PilSinir            int                     `json:"pilSinir,omitempty"`  // seçilen şarj sınırı (60/80/100); 0 = hiç seçilmedi
	Ozet                bool                    `json:"ozet"`                // özet ekranı açık
	OzetX               int                     `json:"ozetX"`               // özet ekranının yeri
	OzetY               int                     `json:"ozetY"`               //
	OzetKonum           bool                    `json:"ozetKonum"`           // yer kaydedildi mi
	OzetFPS             bool                    `json:"ozetFps"`             // özet ekranında FPS göster (FPS ölçümü açık)
	OzetGizli           map[string]bool         `json:"ozetGizli,omitempty"`
	Pencere             [4]int                  `json:"pencere"` // x, y, genişlik, yükseklik
	IsiHedef            int                     `json:"isiHedef"`
	IsiSinirKapali      bool                    `json:"isiSinirKapali"`
	GucPriz             string                  `json:"gucPriz,omitempty"`         // seçilen Windows güç modu (prizde)
	GucPil              string                  `json:"gucPil,omitempty"`          // (pilde)
	Silent              bool                    `json:"silent"`                    // Silent modu seçildi (turbo kapalı)
	Profiller           []OyunProfili           `json:"profiller"`                 // oyun profilleri (nil = ilk açılış: PUBG örneği eklenir)
	ProfilOncekiMod     string                  `json:"profilOncekiMod,omitempty"` // profil açılmadan önceki mod (yarıda kalırsa geri almak için)
	ProfilTsOnceki      *tsOnceki               `json:"profilTsOnceki,omitempty"`  // profil ThrottleStop sınırını değiştirmeden önceki ini değerleri
	VanguardHazirKapali bool                    `json:"vanguardHazirKapali,omitempty"`
	AkilliGuc           map[string]*akilliDurum `json:"akilliGuc,omitempty"` // akıllı güç: kalibrasyonlar (exe → durum) // Vanguard bekçisi kapalı (varsayılan açık)
}

var (
	ayarYolu string
	ayar     Ayar
	ayarMu   sync.Mutex
)

func ayarYukle() {
	os.MkdirAll(klasor(), 0o755)
	ayarYolu = filepath.Join(klasor(), "ayar.json")
	b, err := os.ReadFile(ayarYolu)
	if err != nil { // eski adla (GG Feature Manager) kaydedilmiş ayarları taşı
		b, err = os.ReadFile(filepath.Join(os.Getenv("LOCALAPPDATA"), "GGFeatureManager", "ayar.json"))
	}
	if err == nil {
		json.Unmarshal(b, &ayar)
	}
	if ayar.Profiller == nil {
		ayar.Profiller = []OyunProfili{{Exe: "tslgame.exe", Ad: "PUBG", Mod: "performans", GucPriz: "performans", IsiHedef: 80}}
		ayarKaydet()
	}
}

// ayarMu kilitliyken çağrılır
func ayarKaydet() {
	b, _ := json.MarshalIndent(ayar, "", "  ")
	os.WriteFile(ayarYolu, b, 0o644)
}

// ---------- PowerShell yardımcısı (MSI kontrol çipi + başlangıç programları) ----------
type Yardimci struct {
	mu    sync.Mutex
	cmd   *exec.Cmd
	giris io.WriteCloser
	cikis *bufio.Reader
}

var yard = &Yardimci{}

func (y *Yardimci) baslat() error {
	yol := filepath.Join(klasor(), "slayer-yardimci.ps1")
	if err := os.WriteFile(yol, []byte("\ufeff"+yardimciBetik), 0o644); err != nil {
		return err
	}
	c := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", yol)
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: gizliPencere}
	in, err := c.StdinPipe()
	if err != nil {
		return err
	}
	out, err := c.StdoutPipe()
	if err != nil {
		return err
	}
	if err := c.Start(); err != nil {
		return err
	}
	y.cmd, y.giris, y.cikis = c, in, bufio.NewReaderSize(out, 1<<20)
	return nil
}

// komut: alanlar sekmeyle ayrılır; cevap tek satır JSON
func (y *Yardimci) sor(alanlar ...string) (map[string]any, error) {
	if len(alanlar) > 0 && alanlar[0] == "yaz" {
		modTazeZ = time.Time{} // yazmadan sonraki ilk durum okuması mod adreslerini de okusun
	}
	y.mu.Lock()
	defer y.mu.Unlock()
	for deneme := 0; deneme < 2; deneme++ {
		if y.cmd == nil {
			if err := y.baslat(); err != nil {
				return nil, err
			}
		}
		if _, err := io.WriteString(y.giris, strings.Join(alanlar, "\t")+"\n"); err != nil {
			y.kapatIc()
			continue
		}
		type sonuc struct {
			satir string
			err   error
		}
		ch := make(chan sonuc, 1)
		go func() { s, err := y.cikis.ReadString('\n'); ch <- sonuc{s, err} }()
		select {
		case r := <-ch:
			if r.err != nil {
				y.kapatIc()
				continue
			}
			var m map[string]any
			if err := json.Unmarshal([]byte(strings.TrimSpace(strings.TrimPrefix(r.satir, "\ufeff"))), &m); err != nil {
				return nil, fmt.Errorf("yardımcı anlaşılmadı: %s", strings.TrimSpace(r.satir))
			}
			return m, nil
		case <-time.After(15 * time.Second):
			y.kapatIc()
			return nil, errors.New("yardımcı yanıt vermedi")
		}
	}
	return nil, errors.New("yardımcı başlatılamadı")
}

func (y *Yardimci) kapat() {
	y.mu.Lock()
	defer y.mu.Unlock()
	y.kapatIc()
}

func (y *Yardimci) kapatIc() {
	if y.cmd != nil {
		y.giris.Close()
		y.cmd.Process.Kill()
		y.cmd.Wait()
		y.cmd = nil
	}
}

func (y *Yardimci) calisiyor() bool {
	y.mu.Lock()
	defer y.mu.Unlock()
	return y.cmd != nil
}

// ---------- Windows ölçümleri ----------
type filetime struct{ lo, hi uint32 }

func (f filetime) u() uint64 { return uint64(f.hi)<<32 | uint64(f.lo) }

var (
	oncekiCPU   [3]uint64
	cpuMu       sync.Mutex
	oncekiNet   [2]float64
	modTazeZ    time.Time
	modOnbellek map[string]any
	oncekiZmn   time.Time
	olcumMu     sync.Mutex
	sonDurum    map[string]any
	sonDurumZ   time.Time
	sonGpu      map[string]any
	sonGpuZ     time.Time
	sonIstek    = time.Now()
	sonIstekMu  sync.Mutex

	otoMu            sync.Mutex
	otoZ             time.Time
	otoVar, tsOtoVar bool
)

func cpuYuzde() float64 {
	cpuMu.Lock()
	defer cpuMu.Unlock()
	var idle, kern, usr filetime
	pGetSystemTimes.Call(uintptr(unsafe.Pointer(&idle)), uintptr(unsafe.Pointer(&kern)), uintptr(unsafe.Pointer(&usr)))
	i, k, u := idle.u(), kern.u(), usr.u()
	di, dk, du := i-oncekiCPU[0], k-oncekiCPU[1], u-oncekiCPU[2]
	oncekiCPU = [3]uint64{i, k, u}
	toplam := dk + du // çekirdek süresi boşta süreyi de içerir
	if toplam == 0 || di > toplam {
		return 0
	}
	return float64(toplam-di) * 100 / float64(toplam)
}

type memStatus struct {
	Length, MemoryLoad                               uint32
	TotalPhys, AvailPhys, TotalPage, AvailPage       uint64
	TotalVirtual, AvailVirtual, AvailExtendedVirtual uint64
}

func bellekDurumu() memStatus {
	m := memStatus{Length: 64}
	pGlobalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&m)))
	return m
}

func bellek() (yuzde float64, toplamGB float64) {
	m := bellekDurumu()
	return float64(m.MemoryLoad), float64(m.TotalPhys) / (1 << 30)
}

func bosBellekMB() float64 { return float64(bellekDurumu().AvailPhys) / (1 << 20) }

func disk() (dolu float64, bosGB float64, toplamGB float64) {
	yol, _ := syscall.UTF16PtrFromString(`C:\`)
	var bos, toplam, toplamBos uint64
	pGetDiskFreeSpaceExW.Call(uintptr(unsafe.Pointer(yol)), uintptr(unsafe.Pointer(&bos)), uintptr(unsafe.Pointer(&toplam)), uintptr(unsafe.Pointer(&toplamBos)))
	if toplam == 0 {
		return 0, 0, 0
	}
	return float64(toplam-toplamBos) * 100 / float64(toplam), float64(bos) / (1 << 30), float64(toplam) / (1 << 30)
}

func nvidiaYolu() string {
	for _, y := range []string{`C:\Windows\System32\nvidia-smi.exe`, `C:\Program Files\NVIDIA Corporation\NVSMI\nvidia-smi.exe`} {
		if _, err := os.Stat(y); err == nil {
			return y
		}
	}
	return ""
}

// Ekran kartı: önce NVML (sürücünün kendi kütüphanesi, program başlatmaz), olmazsa nvidia-smi
func gpu() map[string]any {
	if time.Since(sonGpuZ) < 1900*time.Millisecond && sonGpu != nil {
		return sonGpu
	}
	sonGpuZ = time.Now()
	if g := nvmlOku(); g != nil {
		sonGpu = g
		return sonGpu
	}
	y := nvidiaYolu()
	if y == "" {
		sonGpu = map[string]any{"var": false}
		return sonGpu
	}
	c := exec.Command(y, "--query-gpu=utilization.gpu,temperature.gpu,clocks.gr,clocks.mem,power.draw,memory.used,memory.total,name", "--format=csv,noheader,nounits")
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: gizliPencere}
	b, err := c.Output()
	if err != nil {
		sonGpu = map[string]any{"var": false}
		return sonGpu
	}
	p := strings.Split(strings.TrimSpace(string(b)), ",")
	if len(p) < 8 {
		sonGpu = map[string]any{"var": false}
		return sonGpu
	}
	sayi := func(i int) float64 {
		f, _ := strconv.ParseFloat(strings.TrimSpace(p[i]), 64)
		return f
	}
	sonGpu = map[string]any{"var": true, "kullanim": sayi(0), "isi": sayi(1), "saat": sayi(2), "vram": sayi(3), "guc": sayi(4),
		"vramKul": sayi(5), "vramTop": sayi(6), "ad": strings.TrimSpace(strings.Join(p[7:], ",")), "kaynak": "smi"}
	return sonGpu
}

func durum() map[string]any {
	olcumMu.Lock()
	defer olcumMu.Unlock()
	if time.Since(sonDurumZ) < 900*time.Millisecond && sonDurum != nil {
		return sonDurum
	}
	d := map[string]any{}
	d["cpu"] = cpuYuzde()
	d["ram"], d["ramGB"] = bellek()
	d["disk"], d["diskBosGB"], d["diskGB"] = disk()
	d["gpu"] = gpu()
	d["cpuW"] = cpuGucW()
	// mod adresleri (D4/D6/EB/E8) 5 sn'de bir ve her yazmadan sonra; arada son değer kullanılır
	tam := time.Since(modTazeZ) > 5*time.Second
	var ec map[string]any
	var err error
	if tam {
		ec, err = yard.sor("durum", "tam")
	} else {
		ec, err = yard.sor("durum")
	}
	if err != nil {
		ec = map[string]any{"ok": false, "hata": err.Error()}
	} else {
		if tam {
			modOnbellek = map[string]any{}
			for _, k := range []string{"d4", "d6", "eb", "e8", "b98"} {
				modOnbellek[k] = ec[k]
			}
			modTazeZ = time.Now()
		} else {
			for k, v := range modOnbellek {
				ec[k] = v
			}
		}
		simdi := time.Now()
		if al, ver, ok := agBaytlari(); ok {
			if !oncekiZmn.IsZero() {
				if sn := simdi.Sub(oncekiZmn).Seconds(); sn > 0 {
					d["netAlHiz"] = (al - oncekiNet[0]) / sn
					d["netVerHiz"] = (ver - oncekiNet[1]) / sn
				}
			}
			oncekiNet, oncekiZmn = [2]float64{al, ver}, simdi
		}
	}
	d["ec"] = ec
	d["mod"] = modBul(ec)
	ayarMu.Lock()
	d["winKilit"] = ayar.WinKilit
	d["vanguardHazir"] = !ayar.VanguardHazirKapali
	d["vgc"] = vgcDurum.Load()
	d["vgcBaslatma"] = vgcBaslatma.Load()
	ayarMu.Unlock()
	// Zamanlanmış görev sorguları program çalıştırır: 5 sn'de bir yeter
	otoMu.Lock()
	if time.Since(otoZ) > 5*time.Second {
		otoVar, tsOtoVar, otoZ = otomatikAcilisVar(), tsOtomatikVar(), time.Now()
	}
	d["otomatik"], d["tsOtomatik"] = otoVar, tsOtoVar
	otoMu.Unlock()
	d["throttlestop"] = tsCalisiyor()
	d["tsYol"] = tsYolu()
	d["sinir"] = sinirBilgi()
	d["ozet"] = ozetAcikMi()
	ayarMu.Lock()
	d["ozetFps"] = ayar.OzetFPS
	ayarMu.Unlock()
	d["gucModu"] = gucModu()
	d["profil"] = profilDurumu()
	d["ptKayit"] = ptKayitta()
	d["ptSon"] = ptSonRapor()
	aktif, sure := kayitAktif()
	kyt.Lock()
	d["kayit"] = map[string]any{"aktif": aktif, "sure": int(sure.Seconds()), "yeniRapor": kyt.sonRapor}
	kyt.Unlock()
	if wv.hazir {
		d["pencereMotoru"] = "WebView2"
	} else {
		d["pencereMotoru"] = "Edge"
	}
	sonDurum, sonDurumZ = d, time.Now()
	return d
}

// ---------- Modlar: Feature Manager'ın kontrol çipine yazdığı değerler (26.11.2026'da ölçüldü) ----------
type Mod struct {
	Ad    string
	Yazim [][2]int // adres, değer
	Turbo int      // Windows'un işlemci turbo ayarı: 0 kapalı, 2 Aggressive (Windows varsayılanı)
}

func ecSayi(ec map[string]any, a string) int {
	if ec == nil {
		return -1
	}
	f, ok := ec[a].(float64)
	if !ok {
		return -1
	}
	return int(f)
}

var modlar = map[string]Mod{
	"performans": {"Yüksek Performans", [][2]int{{0xD2, 0xC4}, {0xD3, 0x83}, {0xEB, 0x00}, {0xD4, 0x80}, {0xD6, 0x03}}, 2},
	"dengeli":    {"Dengeli", [][2]int{{0xD2, 0xC1}, {0xD3, 0x83}, {0xEB, 0x00}, {0xD4, 0x00}, {0xD6, 0x05}}, 2},
	// Silent: Dengeli güç + sessiz fan (D4=10) + işlemci turbosu kapalı (silenttesti2 ile seçildi)
	"silent": {"Silent", [][2]int{{0xD2, 0xC1}, {0xD3, 0x83}, {0xEB, 0x00}, {0xD4, 0x10}, {0xD6, 0x05}}, 0},
	"pil":    {"Süper Pil Ömrü", [][2]int{{0xD2, 0xC2}, {0xD3, 0x80}, {0xEB, 0x0F}, {0xD4, 0x00}, {0xD6, 0x05}}, 2},
}

func modBul(ec map[string]any) string {
	switch ecSayi(ec, "d2") {
	case 0xC4:
		return "performans"
	case 0xC1:
		if ecSayi(ec, "d4") == 0x10 {
			return "silent"
		}
		return "dengeli"
	case 0xC2:
		return "pil"
	}
	return ""
}

func ecYaz(ciftler [][2]int) (map[string]any, error) {
	alanlar := []string{"yaz"}
	for _, c := range ciftler {
		alanlar = append(alanlar, fmt.Sprintf("%X", c[0]), fmt.Sprintf("%X", c[1]))
	}
	r, err := yard.sor(alanlar...)
	olcumMu.Lock()
	sonDurum = nil // bir sonraki ölçüm taze olsun
	olcumMu.Unlock()
	if err != nil {
		return nil, err
	}
	if ok, _ := r["ok"].(bool); !ok {
		return r, fmt.Errorf("çip yazılan değeri kabul etmedi: %v %v", r["sonuc"], r["hata"])
	}
	return r, nil
}

// Modu uygula: kontrol çipi + Windows turbo ayarı
func modUygula(ad string) error {
	m, ok := modlar[ad]
	if !ok {
		return errors.New("bilinmeyen mod")
	}
	if _, err := ecYaz(m.Yazim); err != nil {
		return err
	}
	if ad == "performans" {
		ayarMu.Lock()
		ozel := ayar.FanEgrisi != nil
		ayarMu.Unlock()
		if ozel {
			go fanEgrisiDenetle()
		}
	}
	ayarMu.Lock()
	eski := ayar.Silent
	ayar.Silent = ad == "silent"
	if eski != ayar.Silent {
		ayarKaydet()
	}
	ayarMu.Unlock()
	if err := turboAyarla(m.Turbo); err != nil {
		return err
	}
	trayIpucu()
	return nil
}

// İşlemci turbo modu (Windows güç planı, prizde ve pilde): 0 kapalı, 2 Aggressive
func turboAyarla(deger int) error {
	const turbo = "be337238-0d82-4146-a960-4f3749d470c7"
	d := strconv.Itoa(deger)
	for _, a := range [][]string{
		{"/setacvalueindex", "SCHEME_CURRENT", islemciAlt, turbo, d},
		{"/setdcvalueindex", "SCHEME_CURRENT", islemciAlt, turbo, d},
		{"/setactive", "SCHEME_CURRENT"},
	} {
		if out, err := gizliCalistir("powercfg", a...); err != nil {
			return fmt.Errorf("%s", out)
		}
	}
	return nil
}

// ---------- ThrottleStop ----------
func tsYolu() string {
	adaylar := []string{filepath.Join(os.Getenv("USERPROFILE"), `Downloads\ThrottleStop_9.6\ThrottleStop.exe`)}
	if m, _ := filepath.Glob(filepath.Join(os.Getenv("USERPROFILE"), `Downloads\ThrottleStop*\ThrottleStop.exe`)); len(m) > 0 {
		adaylar = append(adaylar, m...)
	}
	for _, y := range adaylar {
		if _, err := os.Stat(y); err == nil {
			return y
		}
	}
	return ""
}

// Süreç listesinden bakar (tasklist çalıştırmaktan çok daha ucuz)
func tsCalisiyor() bool {
	return surecVar("throttlestop.exe")
}

type processEntry32 struct {
	Size            uint32
	Usage           uint32
	ProcessID       uint32
	DefaultHeapID   uintptr
	ModuleID        uint32
	Threads         uint32
	ParentProcessID uint32
	PriClassBase    int32
	Flags           uint32
	ExeFile         [260]uint16
}

func surecVar(ad string) bool {
	h, _, _ := pCreateToolhelp32.Call(2 /* TH32CS_SNAPPROCESS */, 0)
	if h == ^uintptr(0) {
		return false
	}
	defer pCloseHandle.Call(h)
	var e processEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	for r, _, _ := pProcess32FirstW.Call(h, uintptr(unsafe.Pointer(&e))); r != 0; r, _, _ = pProcess32NextW.Call(h, uintptr(unsafe.Pointer(&e))) {
		if strings.EqualFold(syscall.UTF16ToString(e.ExeFile[:]), ad) {
			return true
		}
	}
	return false
}

// ---------- Windows tuşu kilidi (oyun sırasında yanlışlıkla masaüstüne düşmesin) ----------
type kbdllhook struct {
	VkCode, ScanCode, Flags, Time uint32
	ExtraInfo                     uintptr
}

func klavyeKancasi() {
	runtime.LockOSThread()
	cb := syscall.NewCallback(func(kod int, wparam uintptr, lparam uintptr) uintptr {
		if kod == 0 {
			k := (*kbdllhook)(unsafe.Pointer(lparam))
			if k.VkCode == 0x5B || k.VkCode == 0x5C {
				ayarMu.Lock()
				kilit := ayar.WinKilit
				ayarMu.Unlock()
				if kilit {
					return 1
				}
			}
		}
		r, _, _ := pCallNextHookEx.Call(0, uintptr(kod), wparam, lparam)
		return r
	})
	pSetWindowsHookExW.Call(13 /* WH_KEYBOARD_LL */, cb, 0, 0)
	var msg [48]byte
	for {
		r, _, _ := pGetMessageW.Call(uintptr(unsafe.Pointer(&msg[0])), 0, 0, 0)
		if int32(r) <= 0 {
			return
		}
	}
}

// ---------- Web ----------
var (
	anahtar      string
	pencereAdres string
)

func jsonYaz(w http.ResponseWriter, v any, kod int) {
	w.Header().Set("content-type", "application/json; charset=utf-8")
	w.Header().Set("cache-control", "no-store")
	w.WriteHeader(kod)
	json.NewEncoder(w).Encode(v)
}

// Sadece bizim pencere çağırabilsin: rastgele anahtar + yalnızca 127.0.0.1 (başka bir site tarayıcıdan buraya istek atamasın)
func korumali(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-anahtar") != anahtar {
			jsonYaz(w, map[string]any{"ok": false, "hata": "yetkisiz"}, 403)
			return
		}
		sonIstekMu.Lock()
		sonIstek = time.Now()
		sonIstekMu.Unlock()
		h(w, r)
	}
}

func govde(r *http.Request) map[string]any { return govdeSinir(r, 1<<16) }

func govdeSinir(r *http.Request, sinir int64) map[string]any {
	var m map[string]any
	json.NewDecoder(io.LimitReader(r.Body, sinir)).Decode(&m)
	if m == nil {
		m = map[string]any{}
	}
	return m
}

func taze() {
	olcumMu.Lock()
	sonDurum = nil
	olcumMu.Unlock()
}

func sunucu(dinleyici net.Listener) {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("content-type", "text/html; charset=utf-8")
		w.Header().Set("cache-control", "no-store")
		w.Write(arayuz)
	})
	mux.HandleFunc("/api/durum", korumali(func(w http.ResponseWriter, r *http.Request) { jsonYaz(w, durum(), 200) }))
	mux.HandleFunc("/api/mod", korumali(func(w http.ResponseWriter, r *http.Request) {
		ad := fmt.Sprint(govde(r)["mod"])
		m, ok := modlar[ad]
		if !ok {
			jsonYaz(w, map[string]any{"ok": false, "hata": "bilinmeyen mod"}, 400)
			return
		}
		if err := modUygula(ad); err != nil {
			jsonYaz(w, map[string]any{"ok": false, "hata": err.Error()}, 500)
			return
		}
		jsonYaz(w, map[string]any{"ok": true, "mod": m.Ad}, 200)
	}))
	mux.HandleFunc("/api/pil", korumali(func(w http.ResponseWriter, r *http.Request) {
		y, _ := govde(r)["yuzde"].(float64)
		if y != 60 && y != 80 && y != 100 {
			jsonYaz(w, map[string]any{"ok": false, "hata": "60, 80 ya da 100 olmalı"}, 400)
			return
		}
		if _, err := ecYaz([][2]int{{0xD7, 0x80 + int(y)}}); err != nil {
			jsonYaz(w, map[string]any{"ok": false, "hata": err.Error()}, 500)
			return
		}
		ayarMu.Lock()
		ayar.PilSinir = int(y)
		ayarKaydet()
		ayarMu.Unlock()
		jsonYaz(w, map[string]any{"ok": true}, 200)
	}))
	mux.HandleFunc("/api/fn", korumali(func(w http.ResponseWriter, r *http.Request) {
		acik, _ := govde(r)["acik"].(bool)
		ec, err := yard.sor("durum", "tam")
		if err != nil {
			jsonYaz(w, map[string]any{"ok": false, "hata": err.Error()}, 500)
			return
		}
		e8 := ecSayi(ec, "e8")
		if e8 < 0 {
			jsonYaz(w, map[string]any{"ok": false, "hata": "Fn durumu okunamadı"}, 500)
			return
		}
		yeni := e8 &^ 0x10
		if acik {
			yeni = e8 | 0x10
		}
		if _, err := ecYaz([][2]int{{0xE8, yeni}}); err != nil {
			jsonYaz(w, map[string]any{"ok": false, "hata": err.Error()}, 500)
			return
		}
		jsonYaz(w, map[string]any{"ok": true}, 200)
	}))
	mux.HandleFunc("/api/guncelle", korumali(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
			switch islem, _ := govde(r)["islem"].(string); islem {
			case "denetle":
				guncellemeDenetle()
			case "kur":
				if err := guncellemeKur(); err != nil {
					jsonYaz(w, map[string]any{"ok": false, "hata": err.Error()}, 200)
					return
				}
				jsonYaz(w, map[string]any{"ok": true, "kuruluyor": true}, 200)
				return
			}
		}
		d := guncellemeDurumu()
		d["ok"] = true
		jsonYaz(w, d, 200)
	}))
	// Arayüz kendi durumunu bildirir (hangi sekme, kare hızı, uzun işler); tanı için. Tanı bayrağı: animasyonları durdur
	mux.HandleFunc("/api/sayfa", korumali(func(w http.ResponseWriter, r *http.Request) {
		sayfaMu.Lock()
		defer sayfaMu.Unlock()
		if r.Method == "POST" {
			g := govde(r)
			if v, ok := g["animDur"].(bool); ok && g["rapor"] == nil {
				sayfaAnimDur = v
			}
			if v, ok := g["odakZorla"].(bool); ok && g["rapor"] == nil {
				sayfaOdakZorla = v
			}
			if rp, ok := g["rapor"]; ok {
				sayfaRapor = map[string]any{"z": time.Now().Format("15:04:05"), "r": rp}
			}
		}
		jsonYaz(w, map[string]any{"ok": true, "animDur": sayfaAnimDur, "odakZorla": sayfaOdakZorla, "son": sayfaRapor}, 200)
	}))
	mux.HandleFunc("/api/bosta", korumali(func(w http.ResponseWriter, r *http.Request) {
		sn, _ := strconv.Atoi(r.URL.Query().Get("sn"))
		jsonYaz(w, bostaTani(sn), 200)
	}))
	mux.HandleFunc("/api/sogutma", korumali(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
			g := govde(r)
			switch islem, _ := g["islem"].(string); islem {
			case "sifirla":
				sogutmaSifirla()
			case "boost":
				ac, _ := g["ac"].(bool)
				ayarMu.Lock()
				ayar.OyunSonuBoostKapali = !ac
				ayarKaydet()
				ayarMu.Unlock()
				if !ac {
					boostBitir(true)
				}
			case "sira":
				var sira []string
				if l, ok := g["sira"].([]any); ok {
					for _, v := range l {
						if a, ok := v.(string); ok && len(a) < 40 && len(sira) < 50 {
							sira = append(sira, a)
						}
					}
				}
				ayarMu.Lock()
				ayar.SogutmaSira = sira
				ayarKaydet()
				ayarMu.Unlock()
			}
		}
		d := sogutmaDurumu()
		d["ok"] = true
		jsonYaz(w, d, 200)
	}))
	mux.HandleFunc("/api/islemci", korumali(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
			g := govde(r)
			ac, _ := g["prizde"].(float64)
			dc, _ := g["pilde"].(float64)
			var err error
			if e, _ := g["e"].(bool); e {
				err = islemciEAyarla(int(ac), int(dc))
			} else {
				err = islemciDurumuAyarla(int(ac), int(dc))
			}
			if err != nil {
				jsonYaz(w, map[string]any{"ok": false, "hata": err.Error()}, 400)
				return
			}
		}
		jsonYaz(w, islemciDurumu(), 200)
	}))
	mux.HandleFunc("/api/fan", korumali(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
			g := govde(r)
			var e *fanEgrisi
			if s, _ := g["sifirla"].(bool); !s {
				e = &fanEgrisi{}
				for i, k := range []string{"cpu", "gpu"} {
					l, _ := g[k].([]any)
					if len(l) != 6 {
						jsonYaz(w, map[string]any{"ok": false, "hata": "6 kademe gerekli"}, 400)
						return
					}
					for j, v := range l {
						f, _ := v.(float64)
						if i == 0 {
							e.CPU[j] = int(f)
						} else {
							e.GPU[j] = int(f)
						}
					}
				}
			}
			if err := fanEgrisiKaydet(e); err != nil {
				jsonYaz(w, map[string]any{"ok": false, "hata": err.Error()}, 500)
				return
			}
		}
		jsonYaz(w, fanDurumu(), 200)
	}))
	mux.HandleFunc("/api/ecdokum", korumali(func(w http.ResponseWriter, r *http.Request) { // teşhis: Feature Manager ile karşılaştırma
		d, err := yard.sor("dokum")
		if err != nil {
			jsonYaz(w, map[string]any{"ok": false, "hata": err.Error()}, 500)
			return
		}
		jsonYaz(w, d, 200)
	}))
	mux.HandleFunc("/api/vanguard", korumali(func(w http.ResponseWriter, r *http.Request) {
		a, _ := govde(r)["acik"].(bool)
		ayarMu.Lock()
		ayar.VanguardHazirKapali = !a
		ayarKaydet()
		ayarMu.Unlock()
		jsonYaz(w, map[string]any{"ok": true}, 200)
	}))
	mux.HandleFunc("/api/winkilit", korumali(func(w http.ResponseWriter, r *http.Request) {
		k, _ := govde(r)["kilit"].(bool)
		ayarMu.Lock()
		ayar.WinKilit = k
		ayarKaydet()
		ayarMu.Unlock()
		taze()
		jsonYaz(w, map[string]any{"ok": true}, 200)
	}))
	mux.HandleFunc("/api/baslangic", korumali(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			g := govde(r)
			k, _ := g["k"].(float64)
			ad := fmt.Sprint(g["ad"])
			acik, _ := g["acik"].(bool)
			if strings.ContainsAny(ad, "\t\r\n") {
				jsonYaz(w, map[string]any{"ok": false, "hata": "geçersiz ad"}, 400)
				return
			}
			bir := "0"
			if acik {
				bir = "1"
			}
			res, err := yard.sor("baslangicAyarla", strconv.Itoa(int(k)), ad, bir)
			if err != nil {
				jsonYaz(w, map[string]any{"ok": false, "hata": err.Error()}, 500)
				return
			}
			jsonYaz(w, res, 200)
			return
		}
		res, err := yard.sor("baslangic")
		if err != nil {
			jsonYaz(w, map[string]any{"ok": false, "hata": err.Error()}, 500)
			return
		}
		jsonYaz(w, res, 200)
	}))
	mux.HandleFunc("/api/throttlestop", korumali(func(w http.ResponseWriter, r *http.Request) {
		ac, _ := govde(r)["ac"].(bool)
		if ac {
			y := tsYolu()
			if y == "" {
				jsonYaz(w, map[string]any{"ok": false, "hata": "ThrottleStop bulunamadı (İndirilenler\\ThrottleStop_9.6)"}, 404)
				return
			}
			c := exec.Command(y)
			c.Dir = filepath.Dir(y)
			if err := c.Start(); err != nil {
				jsonYaz(w, map[string]any{"ok": false, "hata": err.Error()}, 500)
				return
			}
			go c.Wait()
		} else {
			gizliCalistir("taskkill", "/IM", "ThrottleStop.exe")
		}
		taze()
		jsonYaz(w, map[string]any{"ok": true}, 200)
	}))
	mux.HandleFunc("/api/ac", korumali(func(w http.ResponseWriter, r *http.Request) {
		// Windows'un kendi araçlarını açar (sabit liste; dışarıdan komut almaz)
		araclar := map[string][]string{
			"temizlik":   {"cleanmgr.exe", "/d", "C:"},
			"gorev":      {"taskmgr.exe"},
			"guc":        {"control.exe", "powercfg.cpl"},
			"featuremgr": {`C:\Program Files (x86)\Feature Manager\Feature_Manager.exe`},
		}
		a, ok := araclar[fmt.Sprint(govde(r)["arac"])]
		if !ok {
			jsonYaz(w, map[string]any{"ok": false, "hata": "bilinmeyen araç"}, 400)
			return
		}
		c := exec.Command(a[0], a[1:]...)
		if err := c.Start(); err != nil {
			jsonYaz(w, map[string]any{"ok": false, "hata": err.Error()}, 500)
			return
		}
		go c.Wait()
		jsonYaz(w, map[string]any{"ok": true}, 200)
	}))
	mux.HandleFunc("/api/gucmodu", korumali(func(w http.ResponseWriter, r *http.Request) {
		g := govde(r)
		kaynak, mod := fmt.Sprint(g["kaynak"]), fmt.Sprint(g["mod"])
		if err := gucModuAyarla(kaynak, mod); err != nil {
			jsonYaz(w, map[string]any{"ok": false, "hata": err.Error()}, 500)
			return
		}
		taze()
		// Şu an diğer kaynaktaysak (ör. pildeyken prizde ayarı) kablo takılınca/çıkınca uygulanır
		jsonYaz(w, map[string]any{"ok": true, "bekliyor": (kaynak == "prizde") != prizde(), "gucModu": gucModu()}, 200)
	}))
	mux.HandleFunc("/api/profil", korumali(func(w http.ResponseWriter, r *http.Request) {
		g := govde(r)
		exe := strings.ToLower(strings.TrimSpace(fmt.Sprint(g["exe"])))
		if exe == "" || exe == "<nil>" || strings.ContainsAny(exe, `\/:`) {
			jsonYaz(w, map[string]any{"ok": false, "hata": "oyunun .exe adı gerekli"}, 400)
			return
		}
		if !strings.HasSuffix(exe, ".exe") {
			exe += ".exe"
		}
		ayarMu.Lock()
		i, _ := profilBul(exe)
		switch g["islem"] {
		case "sil":
			if i >= 0 {
				ayar.Profiller = append(ayar.Profiller[:i], ayar.Profiller[i+1:]...)
			}
		default:
			s := func(k string) string { v, _ := g[k].(string); return v }
			isi, _ := g["isiHedef"].(float64)
			kapali, _ := g["kapali"].(bool)
			p := OyunProfili{Exe: exe, Ad: strings.TrimSpace(s("ad")), Mod: s("mod"), GucPriz: s("gucPriz"), IsiHedef: int(isi), Kapali: kapali}
			if p.Ad == "" {
				p.Ad = strings.TrimSuffix(exe, ".exe")
			}
			if _, ok := modlar[p.Mod]; !ok {
				p.Mod = ""
			}
			if _, ok := gucModlari[p.GucPriz]; !ok {
				p.GucPriz = ""
			}
			if p.IsiHedef != -1 && (p.IsiHedef < 60 || p.IsiHedef > 95) {
				p.IsiHedef = 0
			}
			if mhz, _ := g["maxMHz"].(float64); mhz >= 3000 && mhz <= enYuksekMHz {
				p.MaxMHz = int(mhz)
			}
			if tw, _ := g["tsW"].(float64); tw >= 15 && tw <= 115 {
				p.TsW = int(tw)
			}
			if ts, _ := g["tsSonra"].(string); ts == "kaldir" {
				p.TsSonra = ts
			}
			p.OtoAyar, _ = g["otoAyar"].(bool)
			if i >= 0 {
				ayar.Profiller[i] = p
			} else {
				ayar.Profiller = append(ayar.Profiller, p)
			}
		}
		ayarKaydet()
		ayarMu.Unlock()
		taze()
		jsonYaz(w, map[string]any{"ok": true, "profil": profilDurumu()}, 200)
	}))
	mux.HandleFunc("/api/isisinir", korumali(func(w http.ResponseWriter, r *http.Request) {
		h, _ := govde(r)["hedef"].(float64)
		ayarMu.Lock()
		if h <= 0 {
			ayar.IsiSinirKapali = true
		} else {
			ayar.IsiSinirKapali, ayar.IsiHedef = false, int(h)
		}
		ayarKaydet()
		ayarMu.Unlock()
		taze()
		jsonYaz(w, map[string]any{"ok": true}, 200)
	}))
	mux.HandleFunc("/api/ozet", korumali(func(w http.ResponseWriter, r *http.Request) {
		g := govde(r)
		if f, ok := g["fps"].(bool); ok {
			ozetFPSAyarla(f)
			jsonYaz(w, map[string]any{"ok": true}, 200)
			return
		}
		ac, _ := g["ac"].(bool)
		ozetAyarla(ac)
		taze()
		jsonYaz(w, map[string]any{"ok": true}, 200)
	}))
	mux.HandleFunc("/api/kayitlar", korumali(func(w http.ResponseWriter, r *http.Request) {
		jsonYaz(w, map[string]any{"ok": true, "liste": kayitListesi(), "pt": ptRaporlari(), "ptVar": ptYolu() != ""}, 200)
	}))
	mux.HandleFunc("/api/isi", korumali(func(w http.ResponseWriter, r *http.Request) { jsonYaz(w, isiAnlik(), 200) }))
	mux.HandleFunc("/api/ptrapor", korumali(func(w http.ResponseWriter, r *http.Request) {
		if !ptRaporAc(fmt.Sprint(govde(r)["dosya"])) {
			jsonYaz(w, map[string]any{"ok": false, "hata": "rapor bulunamadı"}, 404)
			return
		}
		jsonYaz(w, map[string]any{"ok": true}, 200)
	}))
	mux.HandleFunc("/api/kayit", korumali(func(w http.ResponseWriter, r *http.Request) {
		id := r.URL.Query().Get("id")
		var g map[string]any
		if r.Method == http.MethodPost {
			g = govde(r)
			id = fmt.Sprint(g["id"])
		}
		if id == "" || strings.Trim(id, "0123456789-") != "" {
			jsonYaz(w, map[string]any{"ok": false, "hata": "geçersiz kayıt"}, 400)
			return
		}
		yol := filepath.Join(kayitKlasoru(), id+".json")
		if r.Method == http.MethodPost {
			switch g["islem"] {
			case "goruldu":
				kyt.Lock()
				if kyt.sonRapor == id {
					kyt.sonRapor = ""
				}
				kyt.Unlock()
				taze()
			case "sil":
				os.Remove(yol)
			}
			jsonYaz(w, map[string]any{"ok": true}, 200)
			return
		}
		b, err := os.ReadFile(yol)
		if err != nil {
			jsonYaz(w, map[string]any{"ok": false, "hata": "kayıt bulunamadı"}, 404)
			return
		}
		w.Header().Set("content-type", "application/json; charset=utf-8")
		w.Header().Set("cache-control", "no-store")
		fmt.Fprintf(w, `{"ok":true,"rapor":%s}`, b)
	}))
	mux.HandleFunc("/api/pencere", korumali(func(w http.ResponseWriter, r *http.Request) {
		g := govde(r)
		yon, _ := g["yon"].(float64)
		pencereIstegi(fmt.Sprint(g["islem"]), int(yon))
		jsonYaz(w, map[string]any{"ok": true}, 200)
	}))
	mux.HandleFunc("/api/goster", korumali(func(w http.ResponseWriter, r *http.Request) { // ikinci kez açılınca çalışan uygulamaya gelir
		go pencereGoster()
		jsonYaz(w, map[string]any{"ok": true}, 200)
	}))
	mux.HandleFunc("/api/cik", korumali(func(w http.ResponseWriter, r *http.Request) {
		jsonYaz(w, map[string]any{"ok": true}, 200)
		go func() { time.Sleep(300 * time.Millisecond); cikis() }()
	}))
	mux.HandleFunc("/api/boost", korumali(func(w http.ResponseWriter, r *http.Request) { // elle fan boost
		ac, _ := govde(r)["ac"].(bool)
		boostMu.Lock()
		boostBiz = false // elle açılan/kapanan boost'a oyun sonu zamanlayıcısı dokunmasın
		boostSimdi = nil
		boostMu.Unlock()
		if err := boostAyarla(ac); err != nil {
			jsonYaz(w, map[string]any{"ok": false, "hata": err.Error()}, 500)
			return
		}
		olay(map[bool]string{true: "boost elle açıldı", false: "boost elle kapatıldı"}[ac])
		taze()
		jsonYaz(w, map[string]any{"ok": true}, 200)
	}))
	mux.HandleFunc("/api/ram", korumali(func(w http.ResponseWriter, r *http.Request) { jsonYaz(w, ramTemizle(), 200) }))
	mux.HandleFunc("/api/tsotomatik", korumali(func(w http.ResponseWriter, r *http.Request) {
		ac, _ := govde(r)["ac"].(bool)
		if err := tsOtomatikAyarla(ac); err != nil {
			jsonYaz(w, map[string]any{"ok": false, "hata": err.Error()}, 500)
			return
		}
		otoMu.Lock()
		otoZ = time.Time{}
		otoMu.Unlock()
		taze()
		jsonYaz(w, map[string]any{"ok": true}, 200)
	}))
	mux.HandleFunc("/api/akilli", korumali(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			g := govde(r)
			exe, _ := g["exe"].(string)
			islem, _ := g["islem"].(string)
			akilliIslem(exe, islem)
		}
		jsonYaz(w, map[string]any{"ok": true, "durum": akilliOzet()}, 200)
	}))
	mux.HandleFunc("/api/temizlik", korumali(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			jsonYaz(w, map[string]any{"ok": true, "kategoriler": temizlikTara()}, 200)
			return
		}
		var kodlar []string
		g := govde(r)
		zorla, _ := g["zorla"].(bool)
		if l, ok := g["kodlar"].([]any); ok {
			for _, x := range l {
				if k, ok := x.(string); ok {
					kodlar = append(kodlar, k)
				}
			}
		}
		if len(kodlar) == 1 && kodlar[0] == "varsayilan" { // tek tuş: güvenli olanların hepsi
			kodlar = nil
			for _, k := range temizKategoriler() {
				if k.Varsayil {
					kodlar = append(kodlar, k.Kod)
				}
			}
		}
		sonuc := temizlikYap(kodlar, zorla)
		if sonuc == nil {
			jsonYaz(w, map[string]any{"ok": false, "hata": "temizlik zaten sürüyor"}, 409)
			return
		}
		jsonYaz(w, map[string]any{"ok": true, "sonuc": sonuc}, 200)
	}))
	mux.HandleFunc("/api/virus", korumali(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			jsonYaz(w, map[string]any{"ok": true, "durum": virusDurumOku(r.URL.Query().Get("taze") == "1")}, 200)
			return
		}
		g := govde(r)
		switch g["islem"] {
		case "hizli", "tam":
			if d := virusDurumOku(false); !virusKullanilabilir(d) {
				jsonYaz(w, map[string]any{"ok": false, "hata": "Windows Defender etkin değil"}, 409)
				return
			}
			if !virusTaramaBaslat(g["islem"].(string)) {
				jsonYaz(w, map[string]any{"ok": false, "hata": "bir tarama zaten sürüyor"}, 409)
				return
			}
		case "iptal":
			virusTaramaIptal()
		case "guncelle":
			virusImzaGuncelle()
		default:
			jsonYaz(w, map[string]any{"ok": false, "hata": "bilinmeyen işlem"}, 400)
			return
		}
		jsonYaz(w, map[string]any{"ok": true, "durum": virusDurumOku(false)}, 200)
	}))
	mux.HandleFunc("/api/yedek", korumali(func(w http.ResponseWriter, r *http.Request) {
		g := govdeSinir(r, 8<<20) // yedek dosyası soğutma verisiyle büyüyebilir
		switch g["islem"] {
		case "al":
			yollar, err := yedekAl()
			if err != nil {
				jsonYaz(w, map[string]any{"ok": false, "hata": err.Error()}, 500)
				return
			}
			jsonYaz(w, map[string]any{"ok": true, "yollar": yollar}, 200)
		case "yukle":
			icerik, _ := g["icerik"].(string)
			if err := yedekYukle(icerik); err != nil {
				jsonYaz(w, map[string]any{"ok": false, "hata": err.Error()}, 400)
				return
			}
			jsonYaz(w, map[string]any{"ok": true}, 200)
		default:
			jsonYaz(w, map[string]any{"ok": false, "hata": "islem al ya da yukle"}, 400)
		}
	}))
	mux.HandleFunc("/api/otomatik", korumali(func(w http.ResponseWriter, r *http.Request) {
		ac, _ := govde(r)["ac"].(bool)
		if err := otomatikAcilisAyarla(ac); err != nil {
			jsonYaz(w, map[string]any{"ok": false, "hata": err.Error()}, 500)
			return
		}
		otoMu.Lock()
		otoZ = time.Time{}
		otoMu.Unlock()
		taze()
		jsonYaz(w, map[string]any{"ok": true, "acik": otomatikAcilisVar()}, 200)
	}))
	http.Serve(dinleyici, mux)
}

func edgeYolu() string {
	for _, y := range []string{`C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe`, `C:\Program Files\Microsoft\Edge\Application\msedge.exe`} {
		if _, err := os.Stat(y); err == nil {
			return y
		}
	}
	return ""
}

func yoneticiMi() bool {
	r, _, _ := pIsUserAnAdmin.Call()
	return r != 0
}

func yoneticiOlarakYenidenAc() {
	exe, _ := os.Executable()
	fiil, _ := syscall.UTF16PtrFromString("runas")
	dosya, _ := syscall.UTF16PtrFromString(exe)
	var param *uint16
	if len(os.Args) > 1 {
		param, _ = syscall.UTF16PtrFromString(strings.Join(os.Args[1:], " "))
	}
	pShellExecuteW.Call(0, uintptr(unsafe.Pointer(fiil)), uintptr(unsafe.Pointer(dosya)), uintptr(unsafe.Pointer(param)), 0, 1)
}

func klasor() string { return filepath.Join(os.Getenv("LOCALAPPDATA"), "SlayerControlCenter") }

// Edge'i uygulama penceresi olarak aç (WebView2 yoksa)
func pencereAc() {
	edge := edgeYolu()
	if edge == "" {
		mesaj("Slayer Control Center", "Microsoft Edge bulunamadı. Tarayıcında şu adresi aç:\n"+pencereAdres)
		return
	}
	profil := filepath.Join(klasor(), "pencere")
	g, y := pencereBoyutu(0)
	c := exec.Command(edge, "--app="+pencereAdres, "--user-data-dir="+profil, fmt.Sprintf("--window-size=%d,%d", g, y), "--no-first-run", "--disable-features=Translate")
	if err := c.Start(); err != nil {
		mesaj("Slayer Control Center", "Pencere açılamadı: "+err.Error())
		return
	}
	go c.Wait()
	go boyutla()
}

var (
	sayfaMu        sync.Mutex
	sayfaAnimDur   bool
	sayfaOdakZorla bool
	sayfaRapor     map[string]any
)

func main() {
	arkaplan := len(os.Args) > 1 && os.Args[1] == "--arkaplan"       // Windows açılışında: pencere açmadan tepside başla
	guncellendi := len(os.Args) > 1 && os.Args[1] == "--guncellendi" // eski sürüm kendini kapatırken başlattı
	if !yoneticiMi() {
		// Zaten çalışıyorsa yönetici izni (UAC) istemeden çalışan kopyanın penceresini öne getir
		if !guncellendi && !arkaplan && calisanaGoster() {
			return
		}
		yoneticiOlarakYenidenAc()
		return
	}
	dpiFarkinda()
	cokusKaydiKur()
	ayarYukle()
	olay("başladı · " + surumAd)
	oturum := filepath.Join(klasor(), "oturum")

	dinleyici, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	for i := 0; err != nil && guncellendi && i < 30; i++ { // eski sürümün kapanmasını bekle
		time.Sleep(500 * time.Millisecond)
		dinleyici, err = net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	}
	if err != nil {
		// Zaten çalışıyor: çalışanın penceresini öne getir
		if arkaplan || calisanaGoster() {
			return
		}
		time.Sleep(1500 * time.Millisecond) // kapanmakta olan bir kopya olabilir
		if dinleyici, err = net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port)); err != nil {
			mesaj("Slayer Control Center", "Uygulama zaten açık görünüyor.")
			return
		}
	}
	b := make([]byte, 16)
	rand.Read(b)
	anahtar = hex.EncodeToString(b)
	os.WriteFile(oturum, []byte(anahtar), 0o600) // ikinci açılış çalışan kopyaya "pencereni göster" diyebilsin
	pencereAdres = fmt.Sprintf("http://127.0.0.1:%d/#%s", port, anahtar)

	// test klasöründeki denemeler Windows açılış görevlerine dokunmasın
	testSurumu := func() bool {
		exe, _ := os.Executable()
		return strings.Contains(strings.ToLower(exe), `\test\`)
	}
	if !testSurumu() {
		eskiGoreviTasi()
	}

	go klavyeKancasi()
	go sunucu(dinleyici)
	go tray()
	go ozetDongusu()
	go isiSinirlayici()
	go gucKaynagiIzle()
	go profilIzle()
	go akilliIzle()
	go vanguardIzle()
	go sogutmaIzle()
	go havaIzle()
	go pilIzle()
	go fanEgrisiAcilis()
	go guncellemeIzle()
	go yard.sor("durum") // yardımcıyı önceden ısıt
	if err := webviewBaslat(); err != nil {
		// WebView2 yok/bozuk: Edge'e düşeriz; sebebi bir kenara yaz
		yol := filepath.Join(klasor(), "pencere-hata.txt")
		os.WriteFile(yol, []byte(time.Now().Format("2006-01-02 15:04:05")+" "+err.Error()+"\r\n"), 0o644)
	}
	if !arkaplan {
		pencereGoster()
	}

	// PowerShell yardımcısı sadece gerektiğinde çalışsın: pencere, özet ekranı, ısı sınırı ve kayıt kapalıyken
	// 30 sn kimse sormazsa kapat (bir sonraki istekte kendiliğinden açılır).
	for {
		time.Sleep(15 * time.Second)
		sonIstekMu.Lock()
		sessiz := time.Since(sonIstek)
		sonIstekMu.Unlock()
		sinirMu.Lock()
		canli := sinirCanli
		sinirMu.Unlock()
		kayitta, _ := kayitAktif()
		if sessiz > 30*time.Second && !canli && !ozetAcikMi() && !kayitta && yard.calisiyor() {
			yard.kapat()
		}
	}
}

// Tamamen kapat: sınırları geri al, simgeyi kaldır
func cikis() {
	olay("tamamen kapatıldı")
	cikisHazirla()
	os.Exit(0)
}

func cikisHazirla() {
	boostBitir(false)
	frekansSiniri(0)
	fpsDurdur()
	trayKaldir()
	yard.kapat()
	sogutmaKaydet()
	os.Remove(filepath.Join(klasor(), "oturum"))
}

// Eski adla (GG Feature Manager) kurulmuş açılış görevini yeni ada taşı
func eskiGoreviTasi() {
	if _, err := gizliCalistir("schtasks", "/Query", "/TN", "GG Feature Manager"); err == nil {
		gizliCalistir("schtasks", "/Delete", "/TN", "GG Feature Manager", "/F")
		otomatikAcilisAyarla(true)
	}
}

func gizliCalistir(ad string, arg ...string) (string, error) {
	c := exec.Command(ad, arg...)
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: gizliPencere}
	b, err := c.CombinedOutput()
	return strings.TrimSpace(string(b)), err
}

// ---------- Windows açılınca başlama (Görev Zamanlayıcı: yönetici olarak, UAC sormadan) ----------
const gorevAdi = "Slayer Control Center"

func otomatikAcilisVar() bool {
	_, err := gizliCalistir("schtasks", "/Query", "/TN", gorevAdi)
	return err == nil
}

func otomatikAcilisAyarla(ac bool) error {
	if !ac {
		if out, err := gizliCalistir("schtasks", "/Delete", "/TN", gorevAdi, "/F"); err != nil && otomatikAcilisVar() {
			return fmt.Errorf("%s", out)
		}
		return nil
	}
	exe, _ := os.Executable()
	if out, err := gizliCalistir("schtasks", "/Create", "/TN", gorevAdi, "/TR", fmt.Sprintf(`"%s" --arkaplan`, exe), "/SC", "ONLOGON", "/RL", "HIGHEST", "/F"); err != nil {
		return fmt.Errorf("%s", out)
	}
	return nil
}

// ThrottleStop'u girişten 20 sn sonra yönetici olarak başlatan görev (30 W güç sınırı ancak açıkken geçerli)
const tsGorevAdi = "ThrottleStop (Slayer)"

func tsOtomatikVar() bool {
	_, err := gizliCalistir("schtasks", "/Query", "/TN", tsGorevAdi)
	return err == nil
}

func tsOtomatikAyarla(ac bool) error {
	if !ac {
		if out, err := gizliCalistir("schtasks", "/Delete", "/TN", tsGorevAdi, "/F"); err != nil && tsOtomatikVar() {
			return fmt.Errorf("%s", out)
		}
		return nil
	}
	y := tsYolu()
	if y == "" {
		return errors.New("ThrottleStop bulunamadı")
	}
	if out, err := gizliCalistir("schtasks", "/Create", "/TN", tsGorevAdi, "/TR", fmt.Sprintf(`"%s"`, y), "/SC", "ONLOGON", "/DELAY", "0000:20", "/RL", "HIGHEST", "/F"); err != nil {
		return fmt.Errorf("%s", out)
	}
	return nil
}

// ---------- RAM temizleme ----------
type luidAndAttr struct {
	Luid [2]uint32
	Attr uint32
}

func ayricalikAc(ad string) bool {
	var token uintptr
	cur, _, _ := pGetCurrentProcess.Call()
	if r, _, _ := pOpenProcessToken.Call(cur, 0x28 /* ADJUST_PRIVILEGES | QUERY */, uintptr(unsafe.Pointer(&token))); r == 0 {
		return false
	}
	defer pCloseHandle.Call(token)
	var tp struct {
		Say uint32
		L   luidAndAttr
	}
	a, _ := syscall.UTF16PtrFromString(ad)
	if r, _, _ := pLookupPrivilegeValueW.Call(0, uintptr(unsafe.Pointer(a)), uintptr(unsafe.Pointer(&tp.L.Luid))); r == 0 {
		return false
	}
	tp.Say, tp.L.Attr = 1, 2 // SE_PRIVILEGE_ENABLED
	r, _, e := pAdjustTokenPrivileges.Call(token, 0, uintptr(unsafe.Pointer(&tp)), 0, 0, 0)
	return r != 0 && e == syscall.Errno(0)
}

// RAM temizliği. Hafif adım her zaman: programların kullanmadığı sayfalar bırakılır
// (Windows önbellekte tutar, gerekince anında geri gelir; diske yazma yok).
// Ağır adım sadece RAM gerçekten dolunca (%15'in altında boş): değişmiş sayfalar diske
// yazılır ve önbelleğin en düşük öncelikli kısmı boşaltılır. Tüm önbellek hiç silinmez:
// silinirse programlar diskten yeniden okur, takılma yapar.
// Ön plandaki pencere (oyun), profili olan oyunlar ve sistem/ekran süreçleri hiç ellenmez.
func ramTemizle() map[string]any {
	ayricalikAc("SeIncreaseQuotaPrivilege")
	m0 := bellekDurumu()
	once := float64(m0.AvailPhys) / (1 << 20)

	dokunma := map[string]bool{"dwm": true, "csrss": true, "audiodg": true, "lsass": true, "winlogon": true, "smss": true, "wininit": true, "services": true, "memory compression": true}
	ayarMu.Lock()
	for _, p := range ayar.Profiller {
		dokunma[strings.ToLower(strings.TrimSuffix(p.Exe, ".exe"))] = true
	}
	ayarMu.Unlock()
	var onPid uint32
	if hw, _, _ := pGetForegroundWnd.Call(); hw != 0 {
		pGetWndThreadPid.Call(hw, uintptr(unsafe.Pointer(&onPid)))
	}
	kendi := uint32(os.Getpid())

	pidler := make([]uint32, 4096)
	var donen uint32
	pEnumProcesses.Call(uintptr(unsafe.Pointer(&pidler[0])), uintptr(len(pidler)*4), uintptr(unsafe.Pointer(&donen)))
	say := 0
	for _, pid := range pidler[:donen/4] {
		if pid <= 4 || pid == onPid || pid == kendi || dokunma[strings.ToLower(surecAdi(pid))] {
			continue
		}
		h, _, _ := pOpenProcess.Call(0x0500 /* QUERY_INFORMATION | SET_QUOTA */, 0, uintptr(pid))
		if h == 0 {
			continue
		}
		if r, _, _ := pEmptyWorkingSet.Call(h); r != 0 {
			say++
		}
		pCloseHandle.Call(h)
	}

	agir := false
	if m := bellekDurumu(); m.TotalPhys > 0 && float64(m.AvailPhys)/float64(m.TotalPhys) < 0.15 && ayricalikAc("SeProfileSingleProcessPrivilege") {
		// SystemMemoryListInformation (0x50): 3 = değişmiş sayfaları diske yaz, 5 = önbelleğin düşük öncelikli kısmını boşalt
		for _, komut := range []uint32{3, 5} {
			k := komut
			if r, _, _ := pNtSetSystemInformation.Call(0x50, uintptr(unsafe.Pointer(&k)), 4); r == 0 {
				agir = true
			}
		}
	}
	time.Sleep(250 * time.Millisecond)
	m1 := bellekDurumu()
	sonra := float64(m1.AvailPhys) / (1 << 20)
	return map[string]any{"ok": true, "onceMB": once, "sonraMB": sonra, "kazancMB": sonra - once, "program": say, "agir": agir,
		"bosYuzde": float64(m1.AvailPhys) * 100 / float64(m1.TotalPhys)}
}
