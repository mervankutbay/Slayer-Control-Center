//go:build windows

// Hassasiyet Testi: en rahat fare hızını testle bulur, LoL / CS2 / PUBG ayarlarına çevirir.
package main

import (
	"crypto/rand"
	"embed"
	"encoding/hex"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"unsafe"
)

//go:embed web/index.html
var webFS embed.FS

func klasor() string {
	k := filepath.Join(os.Getenv("LOCALAPPDATA"), "HassasiyetTesti")
	os.MkdirAll(k, 0o755)
	return k
}

func veriYolu() string { return filepath.Join(klasor(), "veri.json") }

func jsonYaz(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	json.NewEncoder(w).Encode(v)
}

func main() {
	pSetProcessDpiAwareCtx.Call(^uintptr(3)) // PER_MONITOR_AWARE_V2
	ad, _ := syscall.UTF16PtrFromString("HassasiyetTestiTekKopya")
	pCreateMutexW.Call(0, 0, uintptr(unsafe.Pointer(ad)))
	if e := syscall.GetLastError(); e == syscall.Errno(183) { // zaten açık
		return
	}

	var t [16]byte
	rand.Read(t[:])
	anahtar := hex.EncodeToString(t[:])
	korumali := func(f http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("x-anahtar") != anahtar {
				http.Error(w, "yetkisiz", 403)
				return
			}
			f(w, r)
		}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		b, _ := webFS.ReadFile("web/index.html")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Write(b)
	})
	mux.HandleFunc("/api/durum", korumali(func(w http.ResponseWriter, r *http.Request) {
		var veri any
		if b, err := os.ReadFile(veriYolu()); err == nil {
			json.Unmarshal(b, &veri)
		}
		jsonYaz(w, map[string]any{"ayarlar": oyunAyarlari(), "veri": veri, "olcum": olcumDurumu()})
	}))
	mux.HandleFunc("/api/akis", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("a") != anahtar {
			http.Error(w, "yetkisiz", 403)
			return
		}
		akisIsle(w, r)
	})
	mux.HandleFunc("/api/kilit", korumali(func(w http.ResponseWriter, r *http.Request) {
		var g struct{ Ac bool }
		json.NewDecoder(r.Body).Decode(&g)
		kilitAyarla(g.Ac)
		jsonYaz(w, map[string]any{"ok": true})
	}))
	mux.HandleFunc("/api/olcum", korumali(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
			var g struct{ Islem string }
			json.NewDecoder(r.Body).Decode(&g)
			olcumIslem(g.Islem)
		}
		jsonYaz(w, olcumDurumu())
	}))
	// Veri: arayüz bütün kayıtları gönderir. Bir önceki hâli de saklanır (hiçbir ölçüm silinmez).
	mux.HandleFunc("/api/veri", korumali(func(w http.ResponseWriter, r *http.Request) {
		b, err := io.ReadAll(io.LimitReader(r.Body, 8<<20))
		if err != nil || !json.Valid(b) {
			http.Error(w, "geçersiz", 400)
			return
		}
		if eski, err := os.ReadFile(veriYolu()); err == nil {
			os.WriteFile(veriYolu()+".onceki", eski, 0o644)
		}
		gecici := veriYolu() + ".yeni"
		if os.WriteFile(gecici, b, 0o644) == nil {
			os.Rename(gecici, veriYolu())
		}
		jsonYaz(w, map[string]any{"ok": true})
	}))

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		mesaj("Hassasiyet Testi", "Başlatılamadı: "+err.Error())
		return
	}
	go http.Serve(ln, mux)
	olcumBaslat()
	go kilitDongusu()
	port := ln.Addr().(*net.TCPAddr).Port
	if err := pencereCalistir("http://127.0.0.1:" + strconv.Itoa(port) + "/#" + anahtar); err != nil {
		mesaj("Hassasiyet Testi", err.Error())
	}
}
