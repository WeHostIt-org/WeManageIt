# Read-only facts for security baselines: the families in $a.families. What
# cannot be read is missing, and the check about it then does not apply.
$families = @($a.families)
$facts = @{}
$errors = @{}
function Family([string]$name, [scriptblock]$read) {
    if ($families -notcontains $name) { return }
    try { $facts[$name] = & $read } catch { $errors[$name] = [string]$_.Exception.Message }
}
# Keeps only what has a value, so that a check can ask whether it is there.
function Known([hashtable]$h) { $o = @{}; foreach ($k in $h.Keys) { if ($null -ne $h[$k]) { $o[$k] = $h[$k] } }; $o }
$hklm = 'HKEY_LOCAL_MACHINE'
$policies = "$hklm\SOFTWARE\Policies\Microsoft"
$control = "$hklm\SYSTEM\CurrentControlSet"

Family 'os' {
    $nt = "$hklm\SOFTWARE\Microsoft\Windows NT\CurrentVersion"
    $os = Get-CimInstance Win32_OperatingSystem
    @{ id = 'windows'; idLike = ''; version = [string](Reg $nt 'DisplayVersion'); pretty = ([string]$os.Caption).Trim(); kernel = "$($os.Version).$(Reg $nt 'UBR')"; cmdline = ''
        server = ([int]$os.ProductType -ne 1); domainController = ([int]$os.ProductType -eq 2) }
}
Family 'packages' {
    $out = @{}
    foreach ($k in 'SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall', 'SOFTWARE\WOW6432Node\Microsoft\Windows\CurrentVersion\Uninstall') {
        Get-ChildItem -LiteralPath "Registry::$hklm\$k" -ErrorAction SilentlyContinue | ForEach-Object {
            $p = Try-Read { Get-ItemProperty -LiteralPath $_.PSPath }
            if ($p -and $p.DisplayName -and $p.SystemComponent -ne 1 -and -not $p.ParentKeyName) { $out[[string]$p.DisplayName] = [string]$p.DisplayVersion }
        }
    }
    $out
}
Family 'users' {
    , @(Get-CimInstance Win32_UserAccount -Filter 'LocalAccount=true' | Select-Object -First 2000 | ForEach-Object {
            @{ name = [string]$_.Name; uid = [long](([string]$_.SID -split '-')[-1]); gid = 0; home = ''; shell = $(if ($_.Disabled) { 'disabled' } else { 'enabled' })
                passwordState = $(if ($_.Disabled) { 'locked' } elseif (-not $_.PasswordRequired) { 'not-required' } else { 'password' }); passwordExpires = [bool]$_.PasswordExpires }
        })
}
# The groups that matter, by number: their names are in the system's language.
Family 'groups' {
    $out = @{}
    $wanted = @{ 'S-1-5-32-544' = 'Administrators'; 'S-1-5-32-551' = 'Backup Operators'; 'S-1-5-32-555' = 'Remote Desktop Users'; 'S-1-5-32-578' = 'Hyper-V Administrators'; 'S-1-5-32-580' = 'Remote Management Users' }
    foreach ($sid in $wanted.Keys) {
        $group = Get-CimInstance Win32_Group -Filter "LocalAccount=true AND SID='$sid'"
        if ($group) { $out[$wanted[$sid]] = @(Get-CimAssociatedInstance -InputObject $group -Association Win32_GroupUser | ForEach-Object { "$($_.Domain)\$($_.Name)" } | Sort-Object) }
    }
    $out
}
Family 'units' {
    $all = @(Get-CimInstance Win32_Service)
    # Services for one person have a random end: it is not a change.
    @{ enabled = @($all | Where-Object { $_.StartMode -eq 'Auto' } | ForEach-Object { [string]$_.Name -replace '_[0-9a-f]{4,8}$', '' } | Sort-Object -Unique)
        active = @($all | Where-Object { $_.State -eq 'Running' } | ForEach-Object { [string]$_.Name -replace '_[0-9a-f]{4,8}$', '' } | Sort-Object -Unique) }
}
Family 'firewall' {
    $profiles = @(Get-NetFirewallProfile -PolicyStore ActiveStore)
    @{ backend = 'windows'; inputRules = 0; off = @($profiles | Where-Object { [string]$_.Enabled -ne 'True' } | ForEach-Object { [string]$_.Name })
        chains = @($profiles | ForEach-Object {
                @{ table = [string]$_.Name; chain = 'incoming'; hook = 'input'; policy = $(if ([string]$_.Enabled -ne 'True') { 'off' } elseif ([string]$_.DefaultInboundAction -eq 'Allow') { 'accept' } else { 'drop' }) }
            }) }
}
Family 'time' {
    $type = [string](Reg "$control\Services\W32Time\Parameters" 'Type')
    $service = Get-CimInstance Win32_Service -Filter "Name='w32time'"
    # A workgroup computer starts the service on a trigger, so its start
    # mode says more than whether it runs now.
    Known @{ ntp = ($type -and $type -ne 'NoSync' -and $service -and $service.StartMode -ne 'Disabled') }
}
Family 'windows' {
    $lsa = "$control\Control\Lsa"
    $sys = "$hklm\SOFTWARE\Microsoft\Windows\CurrentVersion\Policies\System"
    $smbServer = "$control\Services\LanmanServer\Parameters"
    $smbClient = "$control\Services\LanmanWorkstation\Parameters"
    $rdp = "$control\Control\Terminal Server"
    $tls = "$control\Control\SecurityProviders\SCHANNEL\Protocols"
    $insecure = Reg "$policies\Windows\LanmanWorkstation" 'AllowInsecureGuestAuth'
    if ($null -eq $insecure) { $insecure = Reg $smbClient 'AllowInsecureGuestAuth' }
    $nla = Reg "$policies\Windows NT\Terminal Services" 'UserAuthentication'
    if ($null -eq $nla) { $nla = Reg "$rdp\WinStations\RDP-Tcp" 'UserAuthentication' }
    $smb = Try-Read { Get-SmbServerConfiguration }
    $out = @{
        lsaProtection = [int](Reg $lsa 'RunAsPPL'); lmCompatibility = Reg $lsa 'LmCompatibilityLevel'; blankPasswordsLocalOnly = (Reg $lsa 'LimitBlankPasswordUse') -ne 0
        anonymousSam = (Reg $lsa 'RestrictAnonymousSAM') -ne 0; smbServerSigning = $(if ($smb) { [bool]$smb.RequireSecuritySignature } else { (Reg $smbServer 'RequireSecuritySignature') -eq 1 })
        smbClientSigning = $(if ($null -eq (Reg $smbClient 'RequireSecuritySignature')) { $null } else { (Reg $smbClient 'RequireSecuritySignature') -eq 1 }); smb1 = $(if ($smb) { [bool]$smb.EnableSMB1Protocol } else { $null })
        insecureGuest = $insecure -eq 1; llmnr = (Reg "$policies\Windows NT\DNSClient" 'EnableMulticast') -ne 0; wdigest = (Reg "$control\Control\SecurityProviders\WDigest" 'UseLogonCredential') -eq 1
        autorun = Reg "$hklm\SOFTWARE\Microsoft\Windows\CurrentVersion\Policies\Explorer" 'NoDriveTypeAutoRun'; scriptBlockLogging = (Reg "$policies\Windows\PowerShell\ScriptBlockLogging" 'EnableScriptBlockLogging') -eq 1
        alwaysInstallElevated = (Reg "$policies\Windows\Installer" 'AlwaysInstallElevated') -eq 1; uac = (Reg $sys 'EnableLUA') -ne 0; uacPrompt = Reg $sys 'ConsentPromptBehaviorAdmin'
        remoteDesktop = (Reg $rdp 'fDenyTSConnections') -eq 0; remoteDesktopNla = $nla -ne 0; autoLogon = [string](Reg "$hklm\SOFTWARE\Microsoft\Windows NT\CurrentVersion\Winlogon" 'AutoAdminLogon') -eq '1'
        lockAfterSeconds = Reg $sys 'InactivityTimeoutSecs'; securityLogBytes = Reg "$control\Services\EventLog\Security" 'MaxSize'
        oldTls = @('TLS 1.0', 'TLS 1.1' | Where-Object { (Reg "$tls\$_\Server" 'Enabled') -ne 0 -and (Reg "$tls\$_\Server" 'DisabledByDefault') -ne 1 })
    }
    $d = Try-Read { Get-MpComputerStatus }
    if ($d -and [string]$d.AMRunningMode -eq 'Normal') {
        $out.defender = Known @{ realTime = [bool]$d.RealTimeProtectionEnabled; tamper = [bool]$d.IsTamperProtected; definitionsAgeDays = [long]$d.AntivirusSignatureAge }
    }
    # Password rules, as Windows exports them: the other tools answer in the
    # system's language.
    $file = [IO.Path]::GetTempFileName()
    try {
        & "$env:SystemRoot\System32\secedit.exe" /export /cfg $file /areas SECURITYPOLICY /quiet | Out-Null
        $rules = @{}
        foreach ($line in (Get-Content -LiteralPath $file)) { if ($line -match '^\s*(\w+)\s*=\s*(-?\d+)\s*$') { $rules[$Matches[1]] = [long]$Matches[2] } }
        foreach ($p in @{ passwordLength = 'MinimumPasswordLength'; passwordComplexity = 'PasswordComplexity'; passwordHistory = 'PasswordHistorySize'; passwordReversible = 'ClearTextPassword'; lockoutThreshold = 'LockoutBadCount'; lockoutMinutes = 'LockoutDuration'; guestEnabled = 'EnableGuestAccount' }.GetEnumerator()) {
            if ($rules.ContainsKey($p.Value)) { $out[$p.Key] = $rules[$p.Value] }
        }
    } catch { $null = $_ } finally { Remove-Item -LiteralPath $file -Force -ErrorAction SilentlyContinue }
    # What the Security log records: 1 success, 2 failure, 3 both.
    $file = [IO.Path]::GetTempFileName()
    try {
        & "$env:SystemRoot\System32\auditpol.exe" /backup "/file:$file" | Out-Null
        $names = @{ '0CCE9215' = 'logon'; '0CCE9217' = 'lockout'; '0CCE9235' = 'userManagement'; '0CCE9237' = 'groupManagement'; '0CCE922B' = 'processCreation'; '0CCE922F' = 'policyChange'; '0CCE921B' = 'specialLogon'; '0CCE923F' = 'credentialValidation' }
        $audit = @{}
        foreach ($line in (Get-Content -LiteralPath $file)) { if ($line -match '\{([0-9A-Fa-f]{8})-69AE-11D9-BED3-505054503030\}.*,(\d)\s*$' -and $names[$Matches[1]]) { $audit[$names[$Matches[1]]] = [int]$Matches[2] } }
        if ($audit.Count) { $out.audit = $audit }
    } catch { $null = $_ } finally { Remove-Item -LiteralPath $file -Force -ErrorAction SilentlyContinue }
    Known $out
}
@{ facts = $facts; errors = $errors }
