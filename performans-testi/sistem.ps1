$ErrorActionPreference='SilentlyContinue'
[Console]::OutputEncoding=[Text.Encoding]::UTF8
$r=[ordered]@{}
$c=Get-CimInstance Win32_Processor|Select-Object -First 1
$r.cpu=[ordered]@{ad=$c.Name.Trim();cekirdek=$c.NumberOfCores;izlek=$c.NumberOfLogicalProcessors;tabanMHz=$c.MaxClockSpeed}
$r.ram=@(Get-CimInstance Win32_PhysicalMemory|ForEach-Object{[ordered]@{gb=[math]::Round($_.Capacity/1GB);hiz=$_.Speed;ayarli=$_.ConfiguredClockSpeed;yuva=$_.DeviceLocator;banka=$_.BankLabel;uretici=$_.Manufacturer;tip=$_.SMBIOSMemoryType;form=$_.FormFactor;model=("$($_.PartNumber)").Trim()}})
$r.yuvaSayisi=(Get-CimInstance Win32_PhysicalMemoryArray|Measure-Object -Property MemoryDevices -Sum).Sum
$b=Get-CimInstance Win32_BaseBoard;$r.anakart="$($b.Manufacturer) $($b.Product)"
$bi=Get-CimInstance Win32_BIOS;$r.bios=$bi.SMBIOSBIOSVersion;$r.biosTarih=$bi.ReleaseDate.ToString('yyyy-MM-dd')
$o=Get-CimInstance Win32_OperatingSystem;$r.windows="$($o.Caption) ($($o.BuildNumber))"
$r.ekranKartlari=@(Get-CimInstance Win32_VideoController|ForEach-Object{[ordered]@{ad=$_.Name;surucu=$_.DriverVersion}})
$r.gucPlani=((powercfg /getactivescheme) -join ' ') -replace '^.*\(|\)\s*$',''
$c2=Get-Volume -DriveLetter C;$r.cBosGB=[math]::Round($c2.SizeRemaining/1GB);$r.cGB=[math]::Round($c2.Size/1GB)
$r.diskler=@(Get-PhysicalDisk|ForEach-Object{$g=$_|Get-StorageReliabilityCounter;[ordered]@{ad=$_.FriendlyName;tur="$($_.MediaType)";baglanti="$($_.BusType)";gb=[math]::Round($_.Size/1GB);saglik="$($_.HealthStatus)";yipranma=$g.Wear;isi=$g.Temperature;isiMax=$g.TemperatureMax;okumaHatasi=$g.ReadErrorsUncorrected}})
$t=(Get-Date).AddDays(-30)
$w=@(Get-WinEvent -FilterHashtable @{LogName='System';ProviderName='Microsoft-Windows-WHEA-Logger';StartTime=$t} -MaxEvents 500)
$r.whea=$w.Count;$r.wheaCpu=@($w|Where-Object{$_.Id -in 18,19,20}).Count;$r.wheaCpuOlumcul=@($w|Where-Object{$_.Id -eq 18}).Count;$r.wheaPcie=@($w|Where-Object{$_.Id -eq 17}).Count;$r.wheaBellek=@($w|Where-Object{$_.Id -in 46,47}).Count
$r.tdr=@(Get-WinEvent -FilterHashtable @{LogName='System';Id=4101;StartTime=$t} -MaxEvents 200).Count
$r.nvHata=@(Get-WinEvent -FilterHashtable @{LogName='System';ProviderName='nvlddmkm';StartTime=$t} -MaxEvents 200).Count
$sd=@(Get-CimInstance Win32_PnPSignedDriver | Where-Object { $_.DeviceName })
$tarih={param($x) if($x.DriverDate){$x.DriverDate.ToString('yyyy-MM-dd')}else{''}}
$r.suruculer=@($sd | Where-Object { $_.DeviceClass -in 'DISPLAY','NET','MEDIA' -or $_.DeviceName -match '^(AMD|Intel\(R\)) .*(PCI|SMBus|GPIO|I2C|PSP|PPM|Chipset|SFH|Power|Management Engine|Serial IO|Dynamic Tuning|Thermal|Platform|Root Complex)' } | Where-Object { $_.DeviceName -notmatch 'WAN Miniport|Virtual|Bluetooth Device \(Personal|Kernel Debug|Microsoft Kernel' } | ForEach-Object { [ordered]@{ad=$_.DeviceName;sinif="$($_.DeviceClass)";saglayici="$($_.DriverProviderName)";surum="$($_.DriverVersion)";tarih=(& $tarih $_)} } | Select-Object -First 60)
$r.sorunluAygitlar=@(Get-CimInstance Win32_PnPEntity | Where-Object { $_.ConfigManagerErrorCode -and $_.ConfigManagerErrorCode -notin 0,22,45 } | ForEach-Object { [ordered]@{ad="$($_.Name)";kod=[int]$_.ConfigManagerErrorCode} } | Select-Object -First 20)
function pcq($g){$q=(powercfg /qh SCHEME_CURRENT 54533251-82be-4824-96c1-47b60b740d00 $g) -join [Environment]::NewLine;$h=[regex]::Matches($q,':\s*0x([0-9a-fA-F]{8})\s*$','Multiline')|ForEach-Object{[Convert]::ToInt64($_.Groups[1].Value,16)};if($h.Count -ge 2){@($h[-2],$h[-1])}}
$r.islemciDurumu=@(pcq 'bc5038f7-23e0-4960-96da-33abaf5935ec');$r.islemciDurumuE=@(pcq 'bc5038f7-23e0-4960-96da-33abaf5935ed');$r.turboModu=@(pcq 'be337238-0d82-4146-a960-4f3749d470c7');$r.mhzSiniri=@(pcq '75b0ae3f-bce0-45a7-8c89-c9611c25e100')
$mc=(Get-ItemProperty 'HKLM:\HARDWARE\DESCRIPTION\System\CentralProcessor\0').'Update Revision';if($mc){$r.mikrokod=[BitConverter]::ToUInt32([byte[]]$mc,4)}
$kp=@(Get-WinEvent -FilterHashtable @{LogName='System';ProviderName='Microsoft-Windows-Kernel-Power';Id=41;StartTime=$t} -MaxEvents 200)
$r.anikapanma=$kp.Count;$r.anikapanmaMavi=0;$r.anikapanmaTus=0
foreach($e in $kp){$d=@{};foreach($x in ([xml]$e.ToXml()).Event.EventData.Data){$d[$x.Name]="$($x.'#text')"};if($d.BugcheckCode -and [uint64]$d.BugcheckCode -ne 0){$r.anikapanmaMavi++}elseif($d.PowerButtonTimestamp -and [uint64]$d.PowerButtonTimestamp -ne 0){$r.anikapanmaTus++}}
$g=Get-ItemProperty 'HKLM:\SYSTEM\CurrentControlSet\Control\GraphicsDrivers' -Name HwSchMode;$r.hags=($g.HwSchMode -eq 2)
$m=Get-ItemProperty 'HKCU:\Software\Microsoft\GameBar' -Name AutoGameModeEnabled;$r.oyunModu=($m.AutoGameModeEnabled -ne 0)
$r|ConvertTo-Json -Depth 4 -Compress