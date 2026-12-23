//go:build windows

// 🎮 Oyun profilleri: profili olan oyun açılınca mod, prizdeki Windows güç modu ve ısı sınırı kendiliğinden
// profile geçer; oyun kapanınca (10 sn sonra) önceki hâline döner.
//   - Isı sınırı ve güç modu geçici uygulanır (ayarlardaki seçimin değişmez).
//   - Mod kontrol çipine yazılır; önceki mod ayar.json'a not edilir: oyun sırasında uygulama/bilgisayar
//     kapanırsa bir sonraki açılışta geri alınır.
//   - Oyun sırasında elle başka mod seçersen, oyun kapanınca senin seçimine dokunulmaz.
package main

import (
	"strings"
	"syscall"
	"time"
	"unsafe"
)

type OyunProfili struct {
	Exe      string `json:"exe"`               // tslgame.exe
	Ad       string `json:"ad"`                // PUBG
	Mod      string `json:"mod"`               // performans/dengeli/silent/pil, "" = dokunma
	GucPriz  string `json:"gucPriz"`           // verimli/dengeli/performans, "" = dokunma (sadece prize takılıyken)
	IsiHedef int    `json:"isiHedef"`          // 70/75/80/85; 0 = dokunma, -1 = ısı sınırı kapalı
	MaxMHz   int    `json:"maxMHz"`            // sabit hız tavanı (P çekirdekler, MHz); 0 = dokunma
	TsW      int    `json:"tsW"`               // ThrottleStop güç sınırı PL1 = PL2 (W); 0 = dokunma
	TsSonra  string `json:"tsSonra"`           // oyun bitince: "" = ThrottleStop'un kendi ayarına dön, "kaldir" = sınırı kaldır
	Kapali   bool   `json:"kapali"`            // profil devre dışı
	OtoAyar  bool   `json:"otoAyar,omitempty"` // akıllı güç: maç başında kalibrasyona ve arka plan yüküne göre ThrottleStop watt'ı (akilli.go)
}

// Profil eklenirken seçilebilecek bilinen oyunlar (exe → ad)
var bilinenOyunlar = [][2]string{
	{"tslgame.exe", "PUBG"}, {"leagueclient.exe", "League of Legends"}, {"cs2.exe", "Counter-Strike 2"},
	{"valorant-win64-shipping.exe", "Valorant"}, {"fortniteclient-win64-shipping.exe", "Fortnite"},
	{"r5apex.exe", "Apex Legends"}, {"r5apex_dx12.exe", "Apex Legends (DX12)"}, {"gta5.exe", "GTA V"},
	{"gta5_enhanced.exe", "GTA V Enhanced"}, {"cod.exe", "Call of Duty"}, {"overwatch.exe", "Overwatch 2"},
	{"rocketleague.exe", "Rocket League"}, {"eldenring.exe", "Elden Ring"}, {"cyberpunk2077.exe", "Cyberpunk 2077"},
	{"rdr2.exe", "Red Dead Redemption 2"}, {"dota2.exe", "Dota 2"}, {"minecraft.windows.exe", "Minecraft"},
	{"javaw.exe", "Minecraft (Java)"}, {"fc25.exe", "EA FC 25"}, {"fc26.exe", "EA FC 26"},
}

var (
	profAktif     *OyunProfili // şu an uygulanan profil (kopya)
	profOncekiGuc string       // profilden önce prizdeki güç modu
	profBitis     time.Time    // oyun kapandığı an (geri dönüş için bekleme)
)

func profilBul(exe string) (int, *OyunProfili) {
	for i := range ayar.Profiller {
		if strings.EqualFold(ayar.Profiller[i].Exe, exe) {
			return i, &ayar.Profiller[i]
		}
	}
	return -1, nil
}

// Çalışan programların adları (küçük harf)
func calisanlar() map[string]bool {
	m := map[string]bool{}
	h, _, _ := pCreateToolhelp32.Call(2, 0)
	if h == ^uintptr(0) {
		return m
	}
	defer pCloseHandle.Call(h)
	var e processEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	for r, _, _ := pProcess32FirstW.Call(h, uintptr(unsafe.Pointer(&e))); r != 0; r, _, _ = pProcess32NextW.Call(h, uintptr(unsafe.Pointer(&e))) {
		m[strings.ToLower(syscall.UTF16ToString(e.ExeFile[:]))] = true
	}
	return m
}

func simdikiMod() string {
	ec, err := yard.sor("durum", "tam")
	if err != nil {
		return ""
	}
	return modBul(ec)
}

// Profilin ısı hedefi: 0 = profil yok/dokunma, -1 = kapalı, >0 hedef
func profilIsi() int {
	ayarMu.Lock()
	defer ayarMu.Unlock()
	if profAktif == nil {
		return 0
	}
	return profAktif.IsiHedef
}

// Profilin sabit hız tavanı (MHz); 0 = yok
func profilTavan() int {
	ayarMu.Lock()
	defer ayarMu.Unlock()
	if profAktif == nil {
		return 0
	}
	return profAktif.MaxMHz
}

// Profil açıkken prizdeki güç modu (gucKaynagiIzle kablo takılınca bunu uygular)
func profilGucPriz() string {
	ayarMu.Lock()
	defer ayarMu.Unlock()
	if profAktif == nil {
		return ""
	}
	return profAktif.GucPriz
}

var profBasZ time.Time // profilin açıldığı an (ayarMu)

func profilUygula(p OyunProfili) {
	onceki := simdikiMod()
	ayarMu.Lock()
	ilk := profAktif == nil // başka bir profilden geçiyorsak oyundan önceki hâli koru
	profAktif = &p
	if ilk {
		profBasZ = time.Now()
	}
	go olay("profil açıldı: " + p.Ad)
	if ilk {
		profOncekiGuc = ayar.GucPriz
		if p.Mod != "" && onceki != "" && onceki != p.Mod {
			ayar.ProfilOncekiMod = onceki
		} else {
			ayar.ProfilOncekiMod = ""
		}
		ayarKaydet()
	}
	ayarMu.Unlock()
	if p.Mod != "" && onceki != p.Mod {
		modUygula(p.Mod)
	}
	if g, ok := gucModlari[p.GucPriz]; ok && prizde() {
		overlayUygula(g)
	}
	taze()
	trayIpucu()
	ayarMu.Lock()
	tsKalan := ayar.ProfilTsOnceki != nil
	ayarMu.Unlock()
	if p.TsW > 0 {
		tsProfilUygula(p.TsW, p.TsSonra == "kaldir")
	} else if tsKalan { // önceki profilin ThrottleStop sınırı kalmasın
		tsProfilGeriAl()
	}
}

func profilBitir() {
	ayarMu.Lock()
	p := profAktif
	onceki, oncekiGuc := ayar.ProfilOncekiMod, profOncekiGuc
	profAktif = nil
	if p != nil {
		go olay("profil kapandı: " + p.Ad)
		if time.Since(profBasZ) >= 10*time.Minute {
			go boostBaslat(p.Ad + " kapandı")
		}
	}
	ayar.ProfilOncekiMod = ""
	ayarKaydet()
	ayarMu.Unlock()
	if p == nil {
		return
	}
	// Oyun sırasında elle mod değiştirildiyse dokunma
	if onceki != "" && simdikiMod() == p.Mod {
		modUygula(onceki)
	}
	if p.GucPriz != "" && prizde() {
		if oncekiGuc == "" {
			oncekiGuc = gucModuAdi(regOku("ActiveOverlayAcPowerScheme"))
		}
		if g, ok := gucModlari[oncekiGuc]; ok {
			overlayUygula(g)
		}
	}
	taze()
	trayIpucu()
	tsProfilGeriAl() // profilde ThrottleStop sınırı yoksa bir şey yapmaz
}

func profilIzle() {
	// Önceki çalışma oyun sırasında kapandıysa modu geri al
	ayarMu.Lock()
	kalan := ayar.ProfilOncekiMod
	ayarMu.Unlock()
	go tsProfilGeriAl() // ThrottleStop sınırı yarıda kaldıysa geri al
	if kalan != "" {
		time.Sleep(3 * time.Second)
		modUygula(kalan)
		ayarMu.Lock()
		ayar.ProfilOncekiMod = ""
		ayarKaydet()
		ayarMu.Unlock()
	}
	for {
		ayarMu.Lock()
		var acik []OyunProfili
		for _, p := range ayar.Profiller {
			if !p.Kapali {
				acik = append(acik, p)
			}
		}
		aktif := profAktif
		ayarMu.Unlock()
		if len(acik) > 0 || aktif != nil {
			cal := calisanlar()
			var bulunan *OyunProfili
			for i := range acik {
				if cal[strings.ToLower(acik[i].Exe)] {
					bulunan = &acik[i]
					break
				}
			}
			switch {
			case bulunan != nil && aktif == nil:
				profilUygula(*bulunan)
				profBitis = time.Time{}
			case bulunan != nil && aktif != nil && *bulunan != *aktif: // profil değişti/düzenlendi
				profilUygula(*bulunan)
				profBitis = time.Time{}
			case bulunan != nil:
				profBitis = time.Time{}
			case aktif != nil:
				// Oyun kapandı: 10 sn bekle (yeniden başlatma, lobiye dönüş vb.)
				if profBitis.IsZero() {
					profBitis = time.Now()
				} else if time.Since(profBitis) > 10*time.Second {
					profilBitir()
					profBitis = time.Time{}
				}
			}
		}
		time.Sleep(3 * time.Second)
	}
}

func profilDurumu() map[string]any {
	ts := tsGenelSinir() // ayarMu'yu kendisi kilitler: aşağıdaki kilitten önce
	ayarMu.Lock()
	defer ayarMu.Unlock()
	liste := append([]OyunProfili{}, ayar.Profiller...)
	d := map[string]any{"liste": liste, "bilinen": bilinenOyunlar, "ts": ts}
	if profAktif != nil {
		d["aktif"] = profAktif.Ad
	}
	return d
}
