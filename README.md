# Slayer Control Center

Game Garaj Slayer 4 (MSI gövdeli dizüstü) için kendi kontrol merkezim ve ondan türeyen araçlar. Hepsi Windows için, Go ile yazıldı, dış kütüphane kullanmaz.

| Klasör | Ne |
|---|---|
| `slayer/` | **Slayer Control Center**: modlar (Yüksek Performans / Dengeli / Silent / Süper Pil), sıcaklık ve fanlar, ısı sınırlayıcı, özet ekranı, FPS ve oyun kaydı raporu, ThrottleStop, Windows güç modu |
| `performans-testi/` | **Performans Testi**: oyunda FPS'in neden düştüğünü bulan kayıt + rapor aracı (Ctrl+Shift+R) |
| `uygulama-etkisi/` | **Uygulama Etkisi**: bir programın sisteme etkisini ölçen küçük araç |

Derleme her klasördeki `DERLE.txt` içinde:

```
set GOOS=windows
set GOARCH=amd64
go build -ldflags="-H windowsgui -s -w" -o Program.exe
```

Not: `slayer/` ve `performans-testi/` kaynakları 2 Aralık 2026'da kaynak kod kaybolduktan sonra son exe'lerden yeniden kuruldu.
