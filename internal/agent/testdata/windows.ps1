# Stand-ins for a Windows 11 laptop.
function Reg([string]$path, [string]$name) {
    @{ EditionID = 'Professional'; DisplayVersion = '25H2'; UBR = 4061; InstallationType = 'Client'; UEFISecureBootEnabled = 1; EnableLUA = 1; fDenyTSConnections = 1
        UserAuthentication = 1; MachineGuid = '1F0E-22AA'; ActiveComputerName = 'A' }[$name]
}
function Test-Path([string]$LiteralPath) { $LiteralPath -like '*WindowsUpdate*' }
function Get-ChildItem([string]$LiteralPath) {
    if ($LiteralPath -like '*WOW6432Node*') { [pscustomobject]@{ PSPath = 'hidden' } }
    elseif ($LiteralPath -like '*Uninstall') { [pscustomobject]@{ PSPath = 'app' } }
}
function Get-ItemProperty([string]$LiteralPath) {
    if ($LiteralPath -eq 'app') { [pscustomobject]@{ DisplayName = 'Zeitplan für Büro'; DisplayVersion = '2.1'; Publisher = 'Example' } }
    else { [pscustomobject]@{ DisplayName = 'Hidden'; SystemComponent = 1 } }
}
function Get-CimInstance($ClassName, $Namespace, $Filter) {
    $o = switch ($ClassName) {
        'Win32_OperatingSystem' { @{ Caption = 'Microsoft Windows 11 Pro '; Version = '10.0.26200'; BuildNumber = '26200'; ProductType = 1; LastBootUpTime = [datetime]'2027-01-01T08:00:00Z' } }
        'Win32_ComputerSystem' { @{ Manufacturer = 'Dell Inc.'; Model = 'Latitude 5450'; PartOfDomain = $false; Domain = 'WORKGROUP'; NumberOfLogicalProcessors = 12; TotalPhysicalMemory = 17179869184 } }
        'Win32_BIOS' { @{ SerialNumber = '7XK2P4'; SMBIOSBIOSVersion = '1.9.0' } }
        'Win32_ComputerSystemProduct' { @{ UUID = '4C4C4544-0058-4B10-8032-B7C04F503432' } }
        'Win32_SystemEnclosure' { @{ ChassisTypes = @(10) } }
        'Win32_Processor' { @{ Name = 'Intel Core Ultra 5' } }
        'Win32_DiskDrive' { @{ Index = 0; Model = 'NVMe 512'; Size = 512110190592; MediaType = 'Fixed hard disk media'; InterfaceType = 'SCSI' } }
        'Win32_LogicalDisk' { @{ DeviceID = 'C:'; VolumeName = 'Windows'; FileSystem = 'NTFS'; Size = 500000000000; FreeSpace = 200000000000 } }
        'Win32_Battery' { @{ EstimatedChargeRemaining = 81; BatteryStatus = 1 } }
        'BatteryFullChargedCapacity' { @{ FullChargedCapacity = 45000 } }
        'BatteryStaticData' { @{ DesignedCapacity = 50000 } }
        'Win32_EncryptableVolume' { @{ DriveLetter = 'C:'; ProtectionStatus = 1 } }
        'Win32_Tpm' { @{ IsEnabled_InitialValue = $true; IsActivated_InitialValue = $true; SpecVersion = '2.0, 0, 1.38' } }
        'AntiVirusProduct' { @{ displayName = 'Windows Defender'; productState = 397568 } }
        'Win32_Group' { @{ Name = 'Administrators' } }
        'Win32_Service' { @{ Name = 'Spooler'; DisplayName = 'Print Spooler'; State = 'Running'; StartMode = 'Auto'; StartName = 'LocalSystem' } }
        'Win32_NetworkAdapter' { @{ MACAddress = 'AA:BB:CC:00:11:22'; PNPDeviceID = 'PCI\VEN_8086' } }
        default { throw "No $ClassName here" }
    }
    [pscustomobject]$o
}
function Invoke-CimMethod($InputObject, $MethodName, $Arguments) { [pscustomobject]@{ VolumeKeyProtectorID = @('{1}') } }
function Get-CimAssociatedInstance($InputObject, $Association) { [pscustomobject]@{ Domain = 'FRONT'; Name = 'Administrator' } }
function Get-MpComputerStatus {
    [pscustomobject]@{ AntivirusEnabled = $true; RealTimeProtectionEnabled = $true; IsTamperProtected = $true; AMRunningMode = 'Normal'; AntivirusSignatureVersion = '1.421.3'
        AntivirusSignatureLastUpdated = [datetime]'2027-01-01T05:00:00Z'; QuickScanEndTime = $null }
}
function Get-NetFirewallProfile($PolicyStore) { foreach ($n in 'Domain', 'Private', 'Public') { [pscustomobject]@{ Name = $n; Enabled = [int]($n -ne 'Public'); DefaultInboundAction = 'Block' } } }
function Get-SmbServerConfiguration { [pscustomobject]@{ EnableSMB1Protocol = $false } }
