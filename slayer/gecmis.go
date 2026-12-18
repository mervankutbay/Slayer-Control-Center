//go:build windows

package main

// Tarayıcı geçmişi temizliği: Chrome/Edge/Brave "History" veritabanından ziyaret geçmişi, arama terimleri
// ve indirme listesi silinir. KALANLAR: adres çubuğuna yazıp girdiğin siteler (T yazınca Twitter çıkması
// bunlardan gelir), şifreler (Login Data), çerezler/oturumlar, yer imleri, adres çubuğu kısayolları.
// Windows'un kendi winsqlite3.dll'i kullanılır. Tarayıcı açıkken veritabanı kilitli olduğundan o tarayıcı atlanır.

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

var (
	sqliteDll      = syscall.NewLazyDLL("winsqlite3.dll")
	pSqlOpen       = sqliteDll.NewProc("sqlite3_open_v2")
	pSqlClose      = sqliteDll.NewProc("sqlite3_close")
	pSqlExec       = sqliteDll.NewProc("sqlite3_exec")
	pSqlPrepare    = sqliteDll.NewProc("sqlite3_prepare_v2")
	pSqlStep       = sqliteDll.NewProc("sqlite3_step")
	pSqlColumn     = sqliteDll.NewProc("sqlite3_column_int64")
	pSqlFinalize   = sqliteDll.NewProc("sqlite3_finalize")
	pSqlBusyTimout = sqliteDll.NewProc("sqlite3_busy_timeout")
)

func cstr(s string) *byte { b := append([]byte(s), 0); return &b[0] }

func sqlAc(yol string) uintptr {
	var db uintptr
	if r, _, _ := pSqlOpen.Call(uintptr(unsafe.Pointer(cstr(yol))), uintptr(unsafe.Pointer(&db)), 2 /*READWRITE*/, 0); r != 0 {
		if db != 0 {
			pSqlClose.Call(db)
		}
		return 0
	}
	pSqlBusyTimout.Call(db, 2000)
	return db
}

func sqlSay(db uintptr, sorgu string) int64 {
	var st uintptr
	if r, _, _ := pSqlPrepare.Call(db, uintptr(unsafe.Pointer(cstr(sorgu))), ^uintptr(0), uintptr(unsafe.Pointer(&st)), 0); r != 0 || st == 0 {
		return -1
	}
	defer pSqlFinalize.Call(st)
	if r, _, _ := pSqlStep.Call(st); r != 100 /*ROW*/ {
		return -1
	}
	v, _, _ := pSqlColumn.Call(st, 0)
	return int64(v)
}

func sqlCalistir(db uintptr, sorgu string) bool {
	r, _, _ := pSqlExec.Call(db, uintptr(unsafe.Pointer(cstr(sorgu))), 0, 0, 0)
	return r == 0
}

type tarayici struct{ ad, surec, kok string }

func tarayicilar() []tarayici {
	la := os.Getenv("LOCALAPPDATA")
	return []tarayici{
		{"Chrome", "chrome", filepath.Join(la, `Google\Chrome\User Data`)},
		{"Edge", "msedge", filepath.Join(la, `Microsoft\Edge\User Data`)},
		{"Brave", "brave", filepath.Join(la, `BraveSoftware\Brave-Browser\User Data`)},
	}
}

// silinecek ziyaret sayısı (tarama) ya da silme; not: atlanan tarayıcılar
func gecmisIsle(sil bool) (bayt int64, adet int, not string) {
	surecler := surecAdlari()
	var atlanan []string
	for _, t := range tarayicilar() {
		profiller, _ := os.ReadDir(t.kok)
		var dbler []string
		for _, p := range profiller {
			if p.IsDir() && (p.Name() == "Default" || strings.HasPrefix(p.Name(), "Profile ")) {
				if _, err := os.Stat(filepath.Join(t.kok, p.Name(), "History")); err == nil {
					dbler = append(dbler, filepath.Join(t.kok, p.Name(), "History"))
				}
			}
		}
		if len(dbler) == 0 {
			continue
		}
		if surecler[t.surec] {
			atlanan = append(atlanan, t.ad)
			if sil {
				continue
			}
		}
		for _, yol := range dbler {
			once := dosyaBoy(yol)
			db := sqlAc(yol)
			if db == 0 {
				continue
			}
			n := sqlSay(db, "SELECT count(*) FROM visits WHERE url IN (SELECT id FROM urls WHERE typed_count = 0)")
			if n > 0 {
				adet += int(n)
			}
			if sil && n >= 0 {
				pSqlClose.Call(db)
				// önce yedek: tarayıcı veritabanını beğenmezse geri koymak için
				if veri, err := os.ReadFile(yol); err == nil {
					os.WriteFile(yol+".slayer-yedek", veri, 0o600)
				}
				db = sqlAc(yol)
				if db == 0 {
					continue
				}
				// ziyaretler tek işlemde; başarısızsa hiçbir şey değişmez
				ok := sqlCalistir(db, "BEGIN; DELETE FROM visits WHERE url IN (SELECT id FROM urls WHERE typed_count = 0); DELETE FROM urls WHERE typed_count = 0; COMMIT;")
				if !ok {
					sqlCalistir(db, "ROLLBACK;")
				} else {
					// sürüme göre olan/olmayan yan tablolar: tek tek, olmayan tablo hatası önemsiz
					for _, q := range []string{
						"DELETE FROM keyword_search_terms",
						"DELETE FROM downloads", "DELETE FROM downloads_url_chains", "DELETE FROM downloads_slices",
						"DELETE FROM segment_usage", "DELETE FROM segments",
						"DELETE FROM visit_source WHERE id NOT IN (SELECT id FROM visits)",
						"DELETE FROM content_annotations WHERE visit_id NOT IN (SELECT id FROM visits)",
						"DELETE FROM context_annotations WHERE visit_id NOT IN (SELECT id FROM visits)",
						"DELETE FROM cluster_visits WHERE visit_id NOT IN (SELECT id FROM visits)",
						"DELETE FROM clusters_and_visits WHERE visit_id NOT IN (SELECT id FROM visits)",
						"DELETE FROM visited_links WHERE link_url_id NOT IN (SELECT id FROM urls)",
					} {
						sqlCalistir(db, q)
					}
					sqlCalistir(db, "VACUUM;")
				}
				if sqlSay(db, "SELECT count(*) FROM urls WHERE typed_count > 0") < 0 { // okunamıyorsa yedeği geri koy
					pSqlClose.Call(db)
					db = 0
					if veri, err := os.ReadFile(yol + ".slayer-yedek"); err == nil {
						os.WriteFile(yol, veri, 0o600)
					}
				}
			}
			if db != 0 {
				pSqlClose.Call(db)
			}
			if sil {
				os.Remove(filepath.Join(filepath.Dir(yol), "Visited Links")) // mor bağlantı izleri, tarayıcı yeniden oluşturur
				if s := once - dosyaBoy(yol); s > 0 {
					bayt += s
				}
			} else {
				bayt += once / 2 // kabaca: ziyaretler veritabanının büyük kısmı
			}
		}
	}
	if len(atlanan) > 0 {
		not = strings.Join(atlanan, ", ") + " açık: kapatıp tekrar temizle"
	}
	return
}

// Tarayıcıları kapat: önce normal kapatma (sekmeler kaydedilir, sonra "geri yükle" ile açılır),
// 8 sn içinde kapanmayan zorla kapatılır.
func tarayicilariKapat() {
	acik := surecAdlari()
	var kapat []string
	for _, t := range tarayicilar() {
		if acik[t.surec] {
			kapat = append(kapat, t.surec+".exe")
			gizliKomut("taskkill", "/IM", t.surec+".exe").Run()
		}
	}
	if len(kapat) == 0 {
		return
	}
	for i := 0; i < 16; i++ {
		time.Sleep(500 * time.Millisecond)
		a := surecAdlari()
		kalan := false
		for _, t := range tarayicilar() {
			kalan = kalan || a[t.surec]
		}
		if !kalan {
			return
		}
	}
	for _, k := range kapat {
		gizliKomut("taskkill", "/F", "/IM", k).Run()
	}
	time.Sleep(time.Second)
}

func dosyaBoy(p string) int64 {
	if b, err := os.Stat(p); err == nil {
		return b.Size()
	}
	return 0
}
