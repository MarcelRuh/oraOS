#requires -Version 5.1
[CmdletBinding()]
param(
    [Parameter(Mandatory=$true)]
    [ValidateSet('create','start','stop','status','destroy','fail-disk','replace-disk','reset-disks','checkpoint','restore')]
    [string]$Action,
    [ValidateRange(1,5)][int]$Disk,
    [ValidatePattern('^[A-Za-z0-9][A-Za-z0-9_-]{0,62}$')][string]$VMName = 'oraos-dev',
    [string]$VMPath = (Join-Path $env:LOCALAPPDATA 'oraOS\VMs'),
    [string]$Switch = 'Default Switch',
    [string]$IsoPath,
    [ValidateRange(1,256)][int]$CpuCount = 2,
    [ValidateRange(1,1024)][int]$MemoryGB = 4,
    [ValidateRange(4,2048)][int]$SystemGB = 32,
    [ValidateCount(5,5)][int[]]$DataGB = @(10,10,10,10,20),
    [switch]$Yes
)
Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'
if ($Action -in @('fail-disk','replace-disk') -and !$PSBoundParameters.ContainsKey('Disk')) {
    throw 'Bitte -Disk 1 bis 5 angeben.'
}
foreach ($size in $DataGB) {
    if ($size -lt 1 -or $size -gt 2048) { throw 'Je Datenplatte sind 1 bis 2048 GiB möglich.' }
}

$who = New-Object Security.Principal.WindowsPrincipal([Security.Principal.WindowsIdentity]::GetCurrent())
$hyperVGroup = New-Object Security.Principal.SecurityIdentifier('S-1-5-32-578')
if (!(Get-Module -ListAvailable -Name Hyper-V) -or
    !($who.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator) -or $who.IsInRole($hyperVGroup))) {
    throw 'Hyper-V samt Verwaltungstools in „Windows-Features aktivieren oder deaktivieren“ einschalten und Windows neu starten. PowerShell als Administrator oder als Mitglied der Hyper-V-Administratoren öffnen (nach Gruppenänderung neu anmelden).'
}
Import-Module Hyper-V
$base = [IO.Path]::GetFullPath($ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($VMPath))
$root = Join-Path $base $VMName
$marker = Join-Path $root 'oraos-vm.json'
$diskDir = Join-Path $root 'Disks'
$systemPath = Join-Path $diskDir 'system.vhdx'
$bytesPerGiB = [int64]1073741824

function Test-PlainPath([string]$Path) {
    # Verzeichnisverbindungen dürfen insbesondere destroy nicht aus der VM herausführen.
    for ($p = $Path; $p; $p = [IO.Path]::GetDirectoryName($p)) {
        if ((Test-Path -LiteralPath $p) -and
            ((Get-Item -Force -LiteralPath $p).Attributes -band [IO.FileAttributes]::ReparsePoint)) {
            throw "Verknüpfung im VM-Pfad: $p"
        }
    }
}

function Save-Manifest($Manifest) {
    $json = $Manifest | ConvertTo-Json
    $temp = Join-Path $root 'oraos-vm.tmp'
    [IO.File]::WriteAllText($temp, $json)
    if ([IO.File]::Exists($marker)) { [IO.File]::Replace($temp, $marker, (Join-Path $root 'oraos-vm.bak')) }
    else { [IO.File]::Move($temp, $marker) }
}

function Get-Installer {
    $ProgressPreference = 'SilentlyContinue'
    $url = 'https://cdimage.debian.org/debian-cd/current/amd64/iso-cd'
    [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12
    $sums = Join-Path $root 'SHA256SUMS'
    Invoke-WebRequest -UseBasicParsing -Uri "$url/SHA256SUMS" -OutFile $sums
    $pattern = '(?m)^([a-fA-F0-9]{64})[ \t]+\*?(debian-13\.\d+\.\d+-amd64-netinst\.iso)\r?$'
    $entries = [regex]::Matches([IO.File]::ReadAllText($sums), $pattern)
    if ($entries.Count -ne 1) { throw 'Kein eindeutiges Debian-13-amd64-Netinst in SHA256SUMS. Download abgebrochen.' }
    $name = $entries[0].Groups[2].Value
    $iso = Join-Path $root $name
    if ($IsoPath) { Copy-Item -LiteralPath $IsoPath -Destination $iso }
    else { Invoke-WebRequest -UseBasicParsing -Uri "$url/$name" -OutFile $iso }
    if ((Get-FileHash -Algorithm SHA256 -LiteralPath $iso).Hash -ne $entries[0].Groups[1].Value) {
        throw 'ISO-Prüfsumme falsch. Auch -IsoPath muss die aktuelle offizielle Debian-13-Netinst enthalten.'
    }
    return $iso
}

function New-BlankDisk([int]$Slot, [int]$SizeGB) {
    $name = 'data-{0}-{1}.vhdx' -f $Slot, [guid]::NewGuid().ToString('N')
    $file = Join-Path $diskDir $name
    New-VHD -Path $file -Dynamic -SizeBytes ($bytesPerGiB * $SizeGB) | Out-Null
    return $file
}

function Add-BlankDisk($Vm, [int]$Slot, [int]$SizeGB) {
    $file = New-BlankDisk $Slot $SizeGB
    Add-VMHardDiskDrive -VM $Vm -ControllerType SCSI -ControllerNumber 0 -ControllerLocation $Slot -Path $file
}

function Get-SlotDrive($Vm, [int]$Slot) {
    $drive = Get-VMHardDiskDrive -VM $Vm -ControllerType SCSI -ControllerNumber 0 -ControllerLocation $Slot
    if (!$drive) { return }
    if (!$drive.Path) { throw "Durchgereichte Platte an Platz $Slot. Abbruch." }
    # Nach Checkpoints kann das aktive Medium ein Differenzdatenträger sein.
    $vhd = Get-VHD -Path $drive.Path
    while ($vhd.ParentPath) { $vhd = Get-VHD -Path $vhd.ParentPath }
    if ([IO.Path]::GetDirectoryName($vhd.Path) -ne $diskDir -or
        [IO.Path]::GetFileName($vhd.Path) -notmatch "^data-$Slot-[a-f0-9]{32}\.vhdx$") {
        throw "Fremde Festplatte an SCSI 0:$Slot. Abbruch."
    }
    return $drive
}

function Assert-State($Vm, [string]$State) {
    if ($Vm.State.ToString() -ne $State) { throw "VM muss für diesen Befehl im Zustand $State sein." }
}
function Assert-PlainTree([string]$Dir) {
    foreach ($item in (Get-ChildItem -Force -LiteralPath $Dir)) {
        if ($item.Attributes -band [IO.FileAttributes]::ReparsePoint) { throw "Verknüpfung im VM-Ordner: $($item.FullName)" }
        if ($item.PSIsContainer) { Assert-PlainTree $item.FullName }
    }
}

# Alle Aufrufe für denselben Hyper-V-Namen serialisieren, auch aus zwei Konsolen.
$locked = $false
$mutex = New-Object Threading.Mutex($false, ('Global\oraOS-TestVM-' + $VMName.ToUpperInvariant()))
try {
    try { $locked = $mutex.WaitOne(0) } catch [Threading.AbandonedMutexException] { $locked = $true }
    if (!$locked) { throw 'Ein anderer VM-Befehl läuft.' }
    Test-PlainPath $root
    # Fehler des Hyper-V-Dienstes von einer tatsächlich fehlenden VM unterscheiden.
    $vm = Get-VM | Where-Object { $_.Name -eq $VMName }
    if (@($vm | Where-Object { $_ }).Count -gt 1) { throw 'VM-Name mehrdeutig.' }
    if ($Action -eq 'create') {
        if ($vm -or (Test-Path -LiteralPath $root)) { throw "VM oder Ordner existiert bereits: $root" }
        $null = Get-VMSwitch -Name $Switch
        if ($IsoPath -and !(Test-Path -LiteralPath $IsoPath -PathType Leaf)) { throw 'ISO-Datei nicht gefunden.' }
        $null = [IO.Directory]::CreateDirectory($base)
        $null = New-Item -ItemType Directory -Path $root
        $meta = [pscustomobject]@{ Format='oraos-hyperv-1'; Name=$VMName; Root=$root; Id=''; Ready=$false; Sizes=$DataGB }
        Save-Manifest $meta
        $iso = Get-Installer
        $null = New-Item -ItemType Directory -Path $diskDir
        $vm = New-VM -Name $VMName -Generation 2 -NoVHD -MemoryStartupBytes ($bytesPerGiB * $MemoryGB) -SwitchName $Switch -Path $root
        $meta.Id = $vm.Id.ToString()
        Save-Manifest $meta
        Set-VMProcessor -VM $vm -Count $CpuCount
        Set-VMMemory -VM $vm -DynamicMemoryEnabled $false
        Set-VM -VM $vm -CheckpointType Standard -AutomaticCheckpointsEnabled $false
        # Lokal gebaute zfs-dkms-Module haben vor der MOK-Einschreibung keine vertrauenswürdige Signatur.
        Set-VMFirmware -VM $vm -EnableSecureBoot Off
        if (!(Get-VMScsiController -VM $vm)) { Add-VMScsiController -VM $vm }
        Get-VMDvdDrive -VM $vm | Remove-VMDvdDrive
        New-VHD -Path $systemPath -Dynamic -SizeBytes ($bytesPerGiB * $SystemGB) | Out-Null
        Add-VMHardDiskDrive -VM $vm -ControllerType SCSI -ControllerNumber 0 -ControllerLocation 0 -Path $systemPath
        foreach ($n in 1..5) { Add-BlankDisk $vm $n $DataGB[($n-1)] }
        $dvd = Add-VMDvdDrive -VM $vm -ControllerNumber 0 -ControllerLocation 6 -Path $iso -Passthru
        Set-VMFirmware -VM $vm -FirstBootDevice $dvd
        $meta.Ready = $true
        Save-Manifest $meta
        Write-Host "VM angelegt. Debian nur auf SCSI 0:0 ($SystemGB GiB) installieren. Nur SSH-Server und Standard-Systemwerkzeuge wählen. Anschließend provision-guest.sh im Gast als root starten."
        return
    }

    if (!(Test-Path -LiteralPath $marker -PathType Leaf)) {
        if ($Action -eq 'status' -and !$vm) { Write-Host 'VM nicht angelegt.'; return }
        throw "Verwaltungsdatei fehlt: $marker. -VMName und -VMPath prüfen."
    }
    $meta = Get-Content -Raw -LiteralPath $marker | ConvertFrom-Json
    if ($meta.Format -ne 'oraos-hyperv-1' -or $meta.Root -ne $root -or $meta.Name -ne $VMName) {
        throw 'VM-Ordner gehört nicht zu dieser Konfiguration.'
    }
    if ($vm -and $meta.Id -ne $vm.Id.ToString()) { throw 'VM-Kennung passt nicht zum Ordner.' }
    if ($Action -eq 'destroy') {
        if ($vm) { Assert-State $vm Off }
        if (!$Yes -and (Read-Host "VM samt $root endgültig löschen? Zum Bestätigen ja eingeben") -cne 'ja') { throw 'Abgebrochen.' }
        Assert-PlainTree $root
        if ($vm) { Remove-VM -VM $vm -Force }
        Remove-Item -LiteralPath $root -Recurse -Force
        Write-Host 'Test-VM entfernt.'
        return
    }
    if (!$vm -or !$meta.Ready) { throw 'Anlage unvollständig. Mit -Action destroy entfernen und erneut anlegen.' }
    switch ($Action) {
        'start' { Start-VM -VM $vm }
        'stop' { if ($vm.State -ne 'Off') { Stop-VM -VM $vm } }
        'status' {
            $vm | Format-List -Property @('Name','State','CPUUsage','MemoryAssigned')
            Get-VMNetworkAdapter -VM $vm | Format-List -Property @('SwitchName','IPAddresses')
            Get-VMHardDiskDrive -VM $vm | Sort-Object ControllerLocation | Format-Table -Property @('ControllerNumber','ControllerLocation','Path')
        }
        'fail-disk' {
            Assert-State $vm Running
            $drive = Get-SlotDrive $vm $Disk
            if (!$drive) { throw 'Platz bereits leer.' }
            Remove-VMHardDiskDrive -VMHardDiskDrive $drive
            Write-Host "Datenplatte an SCSI 0:$Disk abgezogen."
        }
        'replace-disk' {
            Assert-State $vm Running
            if (Get-SlotDrive $vm $Disk) { throw 'Zuerst fail-disk für diesen Platz ausführen.' }
            Add-BlankDisk $vm $Disk $meta.Sizes[($Disk-1)]
            Write-Host "Leere Ersatzplatte an SCSI 0:$Disk angeschlossen."
        }
        'reset-disks' {
            Assert-State $vm Off
            $original = @{}
            $fresh = @{}
            foreach ($n in 1..5) { $original[$n] = Get-SlotDrive $vm $n }
            foreach ($n in 1..5) { $fresh[$n] = New-BlankDisk $n $meta.Sizes[($n-1)] }
            $changed = @()
            try {
                foreach ($n in 1..5) {
                    if ($original[$n]) {
                        Set-VMHardDiskDrive -VMHardDiskDrive $original[$n] -Path $fresh[$n]
                    } else {
                        Add-VMHardDiskDrive -VM $vm -ControllerType SCSI -ControllerNumber 0 -ControllerLocation $n -Path $fresh[$n]
                    }
                    $changed += $n
                }
            } catch {
                $failure = $_
                foreach ($n in $changed) {
                    $current = Get-SlotDrive $vm $n
                    if ($original[$n]) { Set-VMHardDiskDrive -VMHardDiskDrive $current -Path $original[$n].Path }
                    else { Remove-VMHardDiskDrive -VMHardDiskDrive $current }
                }
                throw $failure
            }
            Write-Host 'Fünf leere Datenplatten angeschlossen. Frühere VHDX bleiben für vorhandene Checkpoints im VM-Ordner.'
        }
        'checkpoint' {
            Assert-State $vm Off
            if (Get-VMSnapshot -VM $vm | Where-Object Name -eq 'clean') { throw 'Prüfpunkt clean existiert bereits.' }
            Checkpoint-VM -VM $vm -SnapshotName 'clean'
        }
        'restore' {
            Assert-State $vm Off
            $clean = @(Get-VMSnapshot -VM $vm | Where-Object Name -eq 'clean')
            if ($clean.Count -ne 1) { throw 'Kein eindeutiger Prüfpunkt clean gefunden.' }
            Restore-VMSnapshot -VMSnapshot $clean[0] -Confirm:$false
        }
    }
} finally {
    if ($locked) { $mutex.ReleaseMutex() }
    $mutex.Dispose()
}
