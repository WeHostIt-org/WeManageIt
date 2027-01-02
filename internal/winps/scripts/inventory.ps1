# What the computer is, for Devices. It changes nothing.
$errors = @{}
function Section([string]$name, [scriptblock]$read) {
    try { & $read } catch { $errors[$name] = [string]$_.Exception.Message; $null }
}
$nt = 'HKEY_LOCAL_MACHINE\SOFTWARE\Microsoft\Windows NT\CurrentVersion'
$os = Section 'system' { Get-CimInstance Win32_OperatingSystem }
$cs = Section 'system' { Get-CimInstance Win32_ComputerSystem }
$bios = Try-Read { Get-CimInstance Win32_BIOS }
$box = Try-Read { Get-CimInstance Win32_SystemEnclosure | Select-Object -First 1 }
$cpu = @(Try-Read { Get-CimInstance Win32_Processor })

$board = Try-Read { Get-CimInstance Win32_BaseBoard | Select-Object -First 1 }
$uuid = Try-Read { (Get-CimInstance Win32_ComputerSystemProduct).UUID }
$macs = @(Try-Read { Get-CimInstance Win32_NetworkAdapter -Filter 'PhysicalAdapter=true' | Where-Object { $_.MACAddress -and [string]$_.PNPDeviceID -notlike 'ROOT\*' } | ForEach-Object { ([string]$_.MACAddress).ToLowerInvariant() } | Sort-Object -Unique })

$why = @(Restart-Reasons)

$disks = @(Section 'disks' {
        Get-CimInstance Win32_DiskDrive | Sort-Object Index | ForEach-Object {
            @{ name = "Disk $($_.Index)"; model = [string]$_.Model; sizeBytes = [long]$_.Size; removable = ([string]$_.MediaType -like 'Removable*' -or [string]$_.InterfaceType -eq 'USB') }
        }
    })
$volumes = @(Try-Read {
        Get-CimInstance Win32_LogicalDisk -Filter 'DriveType=3' | ForEach-Object {
            @{ drive = [string]$_.DeviceID; label = [string]$_.VolumeName; fileSystem = [string]$_.FileSystem; sizeBytes = [long]$_.Size; freeBytes = [long]$_.FreeSpace }
        }
    })

$battery = Try-Read { Get-CimInstance Win32_Battery | Select-Object -First 1 }
$power = $null
if ($battery) {
    $full = [long](Try-Read { (Get-CimInstance -Namespace root/wmi BatteryFullChargedCapacity | Select-Object -First 1).FullChargedCapacity })
    $design = [long](Try-Read { (Get-CimInstance -Namespace root/wmi BatteryStaticData | Select-Object -First 1).DesignedCapacity })
    $power = @{
        percent = [int]$battery.EstimatedChargeRemaining
        state = $(if ($battery.BatteryStatus -eq 1) { 'discharging' } elseif ($battery.BatteryStatus -in 3, 6, 7, 8, 9) { 'charging' } else { 'full' })
        healthPercent = $(if ($full -gt 0 -and $design -gt 0) { [int][Math]::Min(100, $full * 100 / $design) } else { 0 })
    }
}

# Security. BitLocker's own cmdlets are not on every edition, its CIM class is.
$bitlocker = @(Try-Read {
        Get-CimInstance -Namespace root/cimv2/Security/MicrosoftVolumeEncryption Win32_EncryptableVolume | Where-Object { $_.DriveLetter } | ForEach-Object {
            # 0 off, 1 on, 2 locked. Without a recovery key somebody would lose the disk.
            $v = $_
            $keys = Try-Read { (Invoke-CimMethod -InputObject $v -MethodName GetKeyProtectors -Arguments @{ KeyProtectorType = [uint32]3 }).VolumeKeyProtectorID }
            @{ drive = [string]$v.DriveLetter; state = $(switch ([int]$v.ProtectionStatus) { 0 { 'off' } 1 { 'on' } default { 'unknown' } }); recoveryKey = @($keys | Where-Object { $_ }).Count -gt 0 }
        }
    })
$boot = 'unknown'
$flag = Reg 'HKEY_LOCAL_MACHINE\SYSTEM\CurrentControlSet\Control\SecureBoot\State' 'UEFISecureBootEnabled'
if ($null -ne $flag) { $boot = $(if ($flag -eq 1) { 'on' } else { 'off' }) } elseif ($env:firmware_type -eq 'Legacy' -or -not (Test-Path -LiteralPath 'Registry::HKEY_LOCAL_MACHINE\SYSTEM\CurrentControlSet\Control\SecureBoot')) { $boot = 'off' }
$tpm = Try-Read {
    $t = Get-CimInstance -Namespace root/cimv2/Security/MicrosoftTpm Win32_Tpm
    if ($t) { @{ present = $true; ready = [bool]($t.IsEnabled_InitialValue -and $t.IsActivated_InitialValue); version = ([string]$t.SpecVersion -split ',')[0].Trim() } } else { @{ present = $false; ready = $false; version = '' } }
}
$defender = Try-Read {
    $m = Get-MpComputerStatus
    @{ enabled = [bool]$m.AntivirusEnabled; realTime = [bool]$m.RealTimeProtectionEnabled; tamper = [bool]$m.IsTamperProtected; mode = [string]$m.AMRunningMode
        definitions = [string]$m.AntivirusSignatureVersion; definitionsAt = Stamp $m.AntivirusSignatureLastUpdated; lastScanAt = Stamp $m.QuickScanEndTime }
}
# Another maker's antivirus. Windows Server has no Security Center.
$antivirus = @(Try-Read {
        Get-CimInstance -Namespace root/SecurityCenter2 AntiVirusProduct | ForEach-Object {
            @{ name = [string]$_.displayName; enabled = ((([int]$_.productState -shr 12) -band 0xF) -eq 1); current = ((([int]$_.productState -shr 4) -band 0xF) -eq 0) }
        }
    })
$firewall = Try-Read {
    $out = @{}
    Get-NetFirewallProfile -PolicyStore ActiveStore | ForEach-Object { $out[([string]$_.Name).ToLowerInvariant()] = @{ enabled = ([int]$_.Enabled -eq 1); inbound = [string]$_.DefaultInboundAction } }
    $out
}
$admins = @(Try-Read {
        $group = Get-CimInstance Win32_Group -Filter "LocalAccount=true AND SID='S-1-5-32-544'"
        Get-CimAssociatedInstance -InputObject $group -Association Win32_GroupUser | ForEach-Object { "$($_.Domain)\$($_.Name)" }
    })
$uac = Reg 'HKEY_LOCAL_MACHINE\SOFTWARE\Microsoft\Windows\CurrentVersion\Policies\System' 'EnableLUA'
$rdp = Reg 'HKEY_LOCAL_MACHINE\SYSTEM\CurrentControlSet\Control\Terminal Server' 'fDenyTSConnections'
$nla = Reg 'HKEY_LOCAL_MACHINE\SYSTEM\CurrentControlSet\Control\Terminal Server\WinStations\RDP-Tcp' 'UserAuthentication'
$smb1 = Try-Read { [bool](Get-SmbServerConfiguration).EnableSMB1Protocol }

# Extended Security Updates: what the licence service knows, or the consumer
# enrolment of Windows 10.
$esu = [bool](Try-Read { @(Get-CimInstance SoftwareLicensingProduct -Filter "PartialProductKey IS NOT NULL AND LicenseStatus=1" | Where-Object { $_.Name -like '*ESU*' }).Count -gt 0 })
if (-not $esu) {
    $esu = [bool](Try-Read { (Get-ChildItem -LiteralPath 'Registry::HKEY_USERS' | ForEach-Object { Reg "$($_.Name)\SOFTWARE\Microsoft\Windows NT\CurrentVersion\Windows\ConsumerESU" 'ESUEligibilityResult' } | Where-Object { $_ -eq 1 }) })
}

$packages = @()
if ($a.packages) {
    $packages = @(Section 'packages' {
            'HKEY_LOCAL_MACHINE\SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall', 'HKEY_LOCAL_MACHINE\SOFTWARE\WOW6432Node\Microsoft\Windows\CurrentVersion\Uninstall' | ForEach-Object {
                Get-ChildItem -LiteralPath "Registry::$_" -ErrorAction SilentlyContinue | ForEach-Object {
                    $p = Try-Read { Get-ItemProperty -LiteralPath $_.PSPath }
                    if ($p -and $p.DisplayName -and $p.SystemComponent -ne 1 -and -not $p.ParentKeyName) {
                        @{ name = [string]$p.DisplayName; version = [string]$p.DisplayVersion; publisher = [string]$p.Publisher }
                    }
                }
            } | Sort-Object { $_.name }, { $_.version } -Unique
        })
}
$services = @()
if ($a.services) {
    $services = @(Section 'services' {
            Get-CimInstance Win32_Service | Sort-Object Name | ForEach-Object {
                @{ name = [string]$_.Name; title = [string]$_.DisplayName; active = ($_.State -eq 'Running'); enabled = ($_.StartMode -eq 'Auto'); account = [string]$_.StartName }
            }
        })
}
$roles = @()
if ($os -and [int]$os.ProductType -ne 1) {
    $roles = @(Section 'roles' { Get-CimInstance Win32_ServerFeature | Where-Object { $_.ParentID -eq 0 } | Sort-Object Name | ForEach-Object { [string]$_.Name } })
}

@{
    system = @{
        name = ([string]$os.Caption).Trim(); kernel = [string]$os.Version; bootTime = Stamp $os.LastBootUpTime
        restartWhy = $why
    }
    hardware = @{
        vendor = [string]$cs.Manufacturer; model = [string]$cs.Model; serial = [string]$bios.SerialNumber; firmware = [string]$bios.SMBIOSBIOSVersion
        chassis = [int](@($box.ChassisTypes) | Select-Object -First 1); cpu = [string](@($cpu)[0].Name); cpus = [int]$cs.NumberOfLogicalProcessors
        memoryBytes = [long]$cs.TotalPhysicalMemory; disks = $disks; battery = $power
        uuid = ([string]$uuid).ToLowerInvariant(); boardVendor = [string]$board.Manufacturer; boardName = [string]$board.Product; macs = $macs
        machineId = ([string](Reg 'HKEY_LOCAL_MACHINE\SOFTWARE\Microsoft\Cryptography' 'MachineGuid')).Replace('-', '').ToLowerInvariant()
    }
    windows = @{
        edition = [string](Reg $nt 'EditionID'); release = [string](Reg $nt 'DisplayVersion'); build = [int]$os.BuildNumber; revision = [int](Reg $nt 'UBR')
        server = ([int]$os.ProductType -ne 1); core = ([string](Reg $nt 'InstallationType') -eq 'Server Core'); domainController = ([int]$os.ProductType -eq 2)
        domain = $(if ($cs.PartOfDomain) { [string]$cs.Domain } else { '' }); extendedUpdates = $esu
        volumes = $volumes; bitlocker = $bitlocker; secureBoot = $boot; tpm = $tpm; defender = $defender; antivirus = $antivirus; firewall = $firewall
        administrators = $admins; accountControl = $(if ($null -eq $uac) { $null } else { $uac -eq 1 })
        remoteDesktop = $(if ($null -eq $rdp) { $null } else { $rdp -eq 0 }); remoteDesktopNla = $(if ($null -eq $nla) { $null } else { $nla -eq 1 }); smb1 = $smb1
        roles = $roles; updates = (Try-Read { Update-Policy })
    }
    packages = $packages
    services = $services
    errors = $errors
}
