//go:build windows

package main

// Olay günlüğü: pencerenin neden kapandığı, profil açılıp kapanmaları, çöküşler.
// %LOCALAPPDATA%\SlayerControlCenter\olaylar.log; 256 KB'ı geçince eskisi .1 olur.

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
	"sync"
	"time"
)

var olayMu sync.Mutex

func olay(s string) {
	olayMu.Lock()
	defer olayMu.Unlock()
	yol := filepath.Join(klasor(), "olaylar.log")
	if st, err := os.Stat(yol); err == nil && st.Size() > 256<<10 {
		os.Rename(yol, yol+".1")
	}
	f, err := os.OpenFile(yol, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	f.WriteString(time.Now().Format("2006-01-02 15:04:05") + "  " + s + "\r\n")
	f.Close()
}

// Go çöküşlerinin (panic, fatal error) çıktısı dosyaya yazılsın; pencereli uygulamada aksi hâlde kaybolur
func cokusKaydiKur() {
	f, err := os.OpenFile(filepath.Join(klasor(), "cokus.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	debug.SetCrashOutput(f, debug.CrashOptions{})
	f.Close()
}

// Yan işlerdeki bir hata bütün uygulamayı düşürmesin: yakala, kaydet, devam et
func guvenli(ad string, f func()) {
	defer func() {
		if r := recover(); r != nil {
			olay(fmt.Sprintf("hata (%s): %v", ad, r))
		}
	}()
	f()
}
