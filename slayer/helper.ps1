# Slayer Control Center yardimcisi: Go uygulamasindan satir satir komut alir, tek satir JSON doner.
$ErrorActionPreference = 'Stop'
[Console]::OutputEncoding = [Text.Encoding]::UTF8
$acpi = Get-CimInstance -Namespace root\wmi -ClassName MSI_ACPI | Select-Object -First 1
function Paket([byte[]]$b) { $p = New-Object byte[] 32; for ($i = 0; $i -lt $b.Length; $i++) { $p[$i] = $b[$i] }; New-CimInstance -Namespace root\wmi -ClassName Package_32 -ClientOnly -Property @{ Bytes = $p } }
function Cagir($m, [byte[]]$b) { (Invoke-CimMethod -InputObject $acpi -MethodName $m -Arguments @{ Data = (Paket $b) }).Data.Bytes }
function Oku([int]$a) { [int](Cagir 'Get_Data' ([byte[]]($a)))[1] }
function EcYaz([int]$a, [int]$v) { $null = Cagir 'Set_Data' ([byte[]]($a, $v)); Start-Sleep -Milliseconds 120; return (Oku $a) }
function Cik($o) { [Console]::Out.WriteLine(($o | ConvertTo-Json -Compress -Depth 5)); [Console]::Out.Flush() }

# Baslangic programlari: Run anahtarlari + baslangic klasorleri; acik/kapali durumu Windows'un kendi "StartupApproved" kaydinda
$kaynaklar = @(
  @{ tur = 'kayit'; yol = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Run'; onay = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Explorer\StartupApproved\Run'; yer = 'Kullanici' },
  @{ tur = 'kayit'; yol = 'HKLM:\Software\Microsoft\Windows\CurrentVersion\Run'; onay = 'HKLM:\Software\Microsoft\Windows\CurrentVersion\Explorer\StartupApproved\Run'; yer = 'Tum kullanicilar' },
  @{ tur = 'kayit'; yol = 'HKLM:\Software\WOW6432Node\Microsoft\Windows\CurrentVersion\Run'; onay = 'HKLM:\Software\Microsoft\Windows\CurrentVersion\Explorer\StartupApproved\Run32'; yer = 'Tum kullanicilar (32 bit)' },
  @{ tur = 'klasor'; yol = [Environment]::GetFolderPath('Startup'); onay = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Explorer\StartupApproved\StartupFolder'; yer = 'Baslangic klasoru' },
  @{ tur = 'klasor'; yol = [Environment]::GetFolderPath('CommonStartup'); onay = 'HKLM:\Software\Microsoft\Windows\CurrentVersion\Explorer\StartupApproved\StartupFolder'; yer = 'Ortak baslangic klasoru' }
)
function AcikMi($onay, $ad) {
  try { $v = (Get-ItemProperty -Path $onay -Name $ad -ErrorAction Stop).$ad; return (($v[0] % 2) -eq 0) } catch { return $true }
}
function Baslangic {
  $l = @()
  for ($i = 0; $i -lt $kaynaklar.Count; $i++) {
    $k = $kaynaklar[$i]
    if ($k.tur -eq 'kayit') {
      if (-not (Test-Path $k.yol)) { continue }
      $o = Get-ItemProperty -Path $k.yol
      foreach ($p in $o.PSObject.Properties) { if ($p.Name -like 'PS*') { continue }; $l += @{ k = $i; ad = $p.Name; komut = [string]$p.Value; yer = $k.yer; acik = (AcikMi $k.onay $p.Name) } }
    } else {
      if (-not $k.yol -or -not (Test-Path $k.yol)) { continue }
      foreach ($f in Get-ChildItem -Path $k.yol -File) { if ($f.Name -eq 'desktop.ini') { continue }; $l += @{ k = $i; ad = $f.Name; komut = $f.FullName; yer = $k.yer; acik = (AcikMi $k.onay $f.Name) } }
    }
  }
  # Gorev Zamanlayici: oturum acilisinda/acilista calisan, Microsoft'a ait olmayan gorevler (Feature Manager gibi programlar buradan acilir)
  try {
    foreach ($g in (Get-ScheduledTask -ErrorAction Stop | Where-Object { $_.TaskPath -notlike '\Microsoft\*' -and ($_.Triggers | Where-Object { $_.CimClass.CimClassName -in 'MSFT_TaskLogonTrigger', 'MSFT_TaskBootTrigger' }) })) {
      if ($g.TaskName -in 'Slayer Control Center', 'ThrottleStop (Slayer)', 'GG Feature Manager') { continue }
      $komut = (@($g.Actions | ForEach-Object { $_.Execute }) -join ' ')
      $l += @{ k = 99; ad = ($g.TaskPath + $g.TaskName); komut = $komut; yer = 'Gorev Zamanlayici'; acik = ($g.State -ne 'Disabled') }
    }
  } catch { }
  return ,$l
}
function BaslangicAyarla([int]$i, [string]$ad, [bool]$acik) {
  if ($i -eq 99) {
    $yol = $ad.Substring(0, $ad.LastIndexOf('\') + 1); $isim = $ad.Substring($ad.LastIndexOf('\') + 1)
    if ($acik) { $g = Enable-ScheduledTask -TaskPath $yol -TaskName $isim -ErrorAction Stop } else { $g = Disable-ScheduledTask -TaskPath $yol -TaskName $isim -ErrorAction Stop }
    return ($g.State -ne 'Disabled')
  }
  $k = $kaynaklar[$i]
  if (-not (Test-Path $k.onay)) { New-Item -Path $k.onay -Force | Out-Null }
  $b = New-Object byte[] 12; $b[0] = $(if ($acik) { 2 } else { 3 })
  if (-not $acik) { [BitConverter]::GetBytes([DateTime]::Now.ToFileTimeUtc()).CopyTo($b, 4) }
  New-ItemProperty -Path $k.onay -Name $ad -PropertyType Binary -Value $b -Force | Out-Null
  return (AcikMi $k.onay $ad)
}

$sonNet = $null
while ($null -ne ($satir = [Console]::In.ReadLine())) {
  try {
    $p = $satir.Split("`t")
    switch ($p[0]) {
      'durum' {
        $f = Cagir 'Get_Fan' ([byte[]](0)); $t = Cagir 'Get_Temperature' ([byte[]](0)); $ap = Cagir 'Get_AP' ([byte[]](0))
        # Fan devri: Feature Manager'in kullandigi cip adresleri (C8-C9 fan 1, CA-CB fan 2); devir = 480000 / deger
        $fan = @(); foreach ($a in 0xC8, 0xCA) { $v = ((Oku $a) -shl 8) + (Oku ($a + 1)); $fan += $(if ($v) { [int](480000 / $v) } else { 0 }) }
        $fanW = @(); foreach ($j in 0, 1) { $v = ([int]$f[1 + 2 * $j] -shl 8) + [int]$f[2 + 2 * $j]; $fanW += $(if ($v) { [int](480000 / $v) } else { 0 }) }
        $o = @{ ok = $true; fan = $fan; fanW = $fanW; cpuIsi = [int]$t[1]; gpuIsi = [int]$t[2]; d2 = [int]$ap[3]; d3 = [int]$ap[4]; d7 = [int]$ap[5]; }
        # mod adresleri sadece istenince (Go 5 sn'de bir ve her yazmadan sonra ister): saniyede 4 WMI cagrisi az
        if ($p.Count -gt 1 -and $p[1] -eq 'tam') { $o.d4 = (Oku 0xD4); $o.d6 = (Oku 0xD6); $o.eb = (Oku 0xEB); $o.e8 = (Oku 0xE8); $o.b98 = (Oku 0x98) }
        Cik $o
      }
      'yaz' {
        # yaz <adres> <deger> [<adres> <deger> ...] -> sirayla yazar, her birini geri okuyup dogrular
        $sonuc = @(); $tamam = $true
        for ($j = 1; $j + 1 -lt $p.Count; $j += 2) { $a = [Convert]::ToInt32($p[$j], 16); $v = [Convert]::ToInt32($p[$j + 1], 16); $o = EcYaz $a $v; $sonuc += ('{0:X2}={1:X2}' -f $a, $o); if ($o -ne $v) { $tamam = $false } }
        Cik @{ ok = $tamam; sonuc = $sonuc }
      }
      'oku' { Cik @{ ok = $true; v = (Oku ([Convert]::ToInt32($p[1], 16))) } }
      'isi' {
        # Isi sinirlayici icin hafif okuma: islemci/ekran karti sicakligi + mod (D2)
        $t = Cagir 'Get_Temperature' ([byte[]](0)); $ap = Cagir 'Get_AP' ([byte[]](0))
        Cik @{ ok = $true; cpu = [int]$t[1]; gpu = [int]$t[2]; d2 = [int]$ap[3] }
      }
      'dokum' {
        # Teshis: kontrol cipinin 256 adresinin tamami + Feature Manager'in sicaklik kaynagi (MSI_CPU) + bizim kaynak (Get_Temperature)
        $ec = @(); for ($a = 0; $a -lt 256; $a++) { try { $ec += (Oku $a) } catch { $ec += -1 } }
        $t = Cagir 'Get_Temperature' ([byte[]](0))
        $mc = @(); try { foreach ($o in (Get-CimInstance -Namespace root\wmi -ClassName MSI_CPU)) { $h = @{}; foreach ($pp in $o.CimInstanceProperties) { $v = $pp.Value; if ($v -is [array]) { $v = @($v | ForEach-Object { [int]$_ }) }; $h[$pp.Name] = $v }; $mc += $h } } catch { $mc = @(@{ hata = $_.Exception.Message }) }
        Cik @{ ok = $true; ec = $ec; tempWmi = @([int]$t[1], [int]$t[2], [int]$t[3], [int]$t[4]); msiCpu = $mc }
      }
      'baslangic' { Cik @{ ok = $true; liste = (Baslangic) } }
      'baslangicAyarla' { $r = BaslangicAyarla ([int]$p[1]) $p[2] ($p[3] -eq '1'); Cik @{ ok = $true; acik = $r } }
      default { Cik @{ ok = $false; hata = 'bilinmeyen komut' } }
    }
  } catch { Cik @{ ok = $false; hata = $_.Exception.Message } }
}
