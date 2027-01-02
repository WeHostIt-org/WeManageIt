# More stand-ins for the facts of a security baseline.
function Reg([string]$path, [string]$name) {
    @{ DisplayVersion = '25H2'; UBR = 4061; EnableLUA = 1; fDenyTSConnections = 0; UserAuthentication = 1; RunAsPPL = 2; LmCompatibilityLevel = 5; MaxSize = 20971520; Type = 'NTP'; NoDriveTypeAutoRun = 255 }[$name]
}
function Get-CimInstance($ClassName, $Namespace, $Filter) {
    $all = @{
        Win32_OperatingSystem = @(@{ Caption = 'Microsoft Windows Server 2025 Standard'; Version = '10.0.26100'; ProductType = 3 })
        Win32_UserAccount     = @(@{ Name = 'Administrator'; SID = 'S-1-5-21-1-2-3-500'; Disabled = $false; PasswordRequired = $true; PasswordExpires = $false }, @{ Name = 'Gast'; SID = 'S-1-5-21-1-2-3-501'; Disabled = $true; PasswordRequired = $false; PasswordExpires = $false })
        Win32_Group           = @(@{ Name = 'Administratoren' })
        Win32_Service         = @(@{ Name = 'Spooler'; State = 'Running'; StartMode = 'Auto' }, @{ Name = 'CDPUserSvc_4f3a1'; State = 'Running'; StartMode = 'Auto' }, @{ Name = 'w32time'; State = 'Stopped'; StartMode = 'Manual' })
    }
    foreach ($x in $all[$ClassName]) { if ($Filter -eq "Name='w32time'" -and $x.Name -ne 'w32time') { continue }; if ($ClassName -eq 'Win32_Group' -and $Filter -notlike '*-544*') { continue }; [pscustomobject]$x }
}
function Get-NetFirewallProfile($PolicyStore) { foreach ($n in 'Domain', 'Private', 'Public') { [pscustomobject]@{ Name = $n; Enabled = $(if ($n -eq 'Public') { 'False' } else { 'True' }); DefaultInboundAction = 'NotConfigured' } } }
function Get-SmbServerConfiguration { [pscustomobject]@{ EnableSMB1Protocol = $false; RequireSecuritySignature = $true } }
function Get-MpComputerStatus { [pscustomobject]@{ RealTimeProtectionEnabled = $true; IsTamperProtected = $true; AMRunningMode = 'Normal'; AntivirusSignatureAge = [uint32]1 } }
