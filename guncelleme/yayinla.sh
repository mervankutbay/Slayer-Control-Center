#!/bin/bash
# Slayer + Performans Testi yeni sürüm yayını.
# exe'ler ana dalın geçmişine girmez: "surumler" dalında sadece son 3 Slayer sürümü + güncel Performans Testi
# tutulur (dal her yayında tek commit olarak yeniden yazılır, eski exe'ler depodan düşer).
# Ana dalda sadece guncelleme/slayer.json (sürüm bilgisi) değişir.
# Kullanım: guncelleme/yayinla.sh "notlar"   (sürüm no/adı slayer/guncelle.go'dan okunur)
set -euo pipefail
KOK=$(git rev-parse --show-toplevel); cd "$KOK"
DEPO=mervankutbay/Slayer-Control-Center
NO=$(grep -oP 'surumNo\s*=\s*\K[0-9]+' slayer/guncelle.go)
AD=$(grep -oP 'surumAd\s*=\s*"\K[^"]+' slayer/guncelle.go)
NOT="${1:-}"
IS=$(mktemp -d); mkdir -p "$IS/guncelleme"
(cd slayer && GOOS=windows GOARCH=amd64 go build -trimpath -buildvcs=false -ldflags="-H windowsgui -s -w" -o "$IS/guncelleme/SlayerControlCenter-$NO.exe" .)
(cd performans-testi && GOOS=windows GOARCH=amd64 go build -trimpath -buildvcs=false -ldflags="-H windowsgui -s -w" -o "$IS/pt.exe" .)
PTSHA=$(sha256sum "$IS/pt.exe" | cut -d' ' -f1); mv "$IS/pt.exe" "$IS/guncelleme/PerformansTesti-${PTSHA:0:8}.exe"
# önceki 2 Slayer sürümünü surumler dalından al
for i in 1 2 3; do git fetch -q origin +refs/heads/surumler:refs/remotes/origin/surumler 2>/dev/null && break; sleep 2; done
git rev-parse -q --verify origin/surumler >/dev/null && for f in $(git ls-tree --name-only origin/surumler guncelleme/ | grep -E 'SlayerControlCenter-[0-9]+\.exe' | sort -t- -k2 -n | grep -v "$NO" | tail -2); do git show "origin/surumler:$f" > "$IS/$f"; done || true
SHA=$(sha256sum "$IS/guncelleme/SlayerControlCenter-$NO.exe" | cut -d' ' -f1); BOY=$(stat -c%s "$IS/guncelleme/SlayerControlCenter-$NO.exe")
PTBOY=$(stat -c%s "$IS/guncelleme/PerformansTesti-${PTSHA:0:8}.exe")
# surumler dalı: tek commit, zorla gönder. alternates sayesinde sunucuda zaten olan eski exe'ler yeniden yüklenmez,
# sadece yeni exe gider (~30 MB yerine ~3 MB).
( cd "$IS" && git init -q && echo "$KOK/.git/objects" > .git/objects/info/alternates && git checkout -q -b surumler && git add -A && \
  git -c user.name="$(git -C "$KOK" config user.name)" -c user.email="$(git -C "$KOK" config user.email)" commit -qm "Sürümler: Slayer $NO" && \
  git push -q -f "$(git -C "$KOK" remote get-url origin)" surumler )
HAM=https://raw.githubusercontent.com/$DEPO/surumler/guncelleme
python3 - "$NO" "$AD" "$HAM/SlayerControlCenter-$NO.exe" "$SHA" "$BOY" "$NOT" "$HAM/PerformansTesti-${PTSHA:0:8}.exe" "$PTSHA" "$PTBOY" > guncelleme/slayer.json <<'P'
import json,sys
a=sys.argv
print(json.dumps({"surum":int(a[1]),"ad":a[2],"url":a[3],"sha256":a[4],"boyut":int(a[5]),"notlar":a[6],
 "pt":{"surum":0,"ad":"Performans Testi","url":a[7],"sha256":a[8],"boyut":int(a[9])}},ensure_ascii=False,indent=2))
P
ls -la "$IS/guncelleme"; rm -rf "$IS"
echo "slayer.json hazır: commit + push et"
