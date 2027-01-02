# Stand-ins for a Windows server with every role that the agent knows, and
# for what it is asked to change, which goes to a file.
$env:COMPUTERNAME = 'FILES'
function Did { Add-Content -LiteralPath $env:WMI_TEST_DID -Value ($args -join ' ') }
function Domain-Controller { [bool]$env:WMI_TEST_DC }
function Import-Module { }
function Fake([hashtable]$h) { [pscustomobject]$h }
function Secret-Text($s) { [Net.NetworkCredential]::new('', $s).Password }
function Get-CimInstance($ClassName, $Filter) {
    switch ($ClassName) {
        'Win32_UserAccount' { Fake @{ Name = 'ada'; Lockout = $true }; Fake @{ Name = 'Administrator'; Lockout = $false } }
        'Win32_Group' { Fake @{ Name = 'Users' } }
    }
}
function Get-CimAssociatedInstance { Fake @{ Domain = 'FILES'; Name = 'ada' } }
function Get-LocalUser {
    Fake @{ Name = 'Administrator'; SID = 'S-1-5-21-1-2-3-500'; Enabled = $true; FullName = ''; LastLogon = $null; PasswordLastSet = [datetime]'2026-01-01Z' }
    Fake @{ Name = 'ada'; SID = 'S-1-5-21-1-2-3-1001'; Enabled = $true; FullName = 'Ada L'; LastLogon = [datetime]'2027-01-01T08:00:00Z'; PasswordLastSet = $null }
}
function Get-LocalGroup($SID) {
    $all = @((Fake @{ Name = 'Administrators'; SID = 'S-1-5-32-544'; Description = 'All rights' }), (Fake @{ Name = 'Users'; SID = 'S-1-5-32-545'; Description = '' }))
    if ($SID) { $all | Where-Object { $_.SID -eq $SID } } else { $all }
}
function Get-LocalGroupMember($SID) {
    if ($SID -eq 'S-1-5-32-545') { throw 'Failed to compare two elements in the array.' }
    Fake @{ Name = 'FILES\Administrator'; SID = 'S-1-5-21-1-2-3-500'; ObjectClass = 'User' }
}
function New-LocalUser($Name, $Password, $FullName) { Did create $Name (Secret-Text $Password) $FullName; Fake @{ Name = $Name } }
function Add-LocalGroupMember($Group, $Member) { Did join $Group.Name $(if ($Member.Name) { $Member.Name } else { $Member }) }
function Remove-LocalGroupMember($Group, $Member) { Did leave $Group.Name $Member }
function Enable-LocalUser($SID) { Did enable $SID }
function Disable-LocalUser($SID) { Did disable $SID }
function Remove-LocalUser($SID) { Did delete $SID }
function Set-LocalUser($SID, $Password) { Did password $SID (Secret-Text $Password) }

function Get-Service($Name) { Fake @{ Name = $Name; Status = $(if ($Name -eq 'MSSQL$OLD') { 'Stopped' } else { 'Running' }) } }
function Sql-Instances { 'MSSQLSERVER'; 'OLD' }
function Get-WindowsFeature {
    Fake @{ Name = 'Web-Server'; DisplayName = 'Web Server (IIS)'; Description = 'Sites'; FeatureType = 'Role'; Installed = $true; InstallState = 'Installed' }
    Fake @{ Name = 'Web-Asp-Net45'; DisplayName = 'ASP.NET 4.8'; Description = ''; FeatureType = 'Role Service'; Installed = $false; InstallState = 'InstallPending' }
    Fake @{ Name = 'AD-Domain-Services'; DisplayName = 'AD DS'; Description = ''; FeatureType = 'Role'; Installed = $true; InstallState = 'Installed' }
}
function Install-WindowsFeature($Name, [switch]$IncludeManagementTools) { Did install $Name $IncludeManagementTools; Fake @{ Success = $true; RestartNeeded = 'Yes' } }
function Uninstall-WindowsFeature($Name) { Did remove $Name; Fake @{ Success = $false; ExitCode = 'Failed' } }

function Winget-Path { 'winget' }
function Choco-Path { 'choco' }
function Run-Program([string]$path, [string[]]$arguments) {
    $global:LASTEXITCODE = 0
    if ($arguments -contains 'upgrade' -and ($path -eq 'choco' -or $arguments -contains '--id')) {
        Did $path @arguments
        if ($arguments -contains 'Broken.App') { $global:LASTEXITCODE = -1978335189; 'Kein passendes Upgrade gefunden.'; '  ' }
        return
    }
    if ($path -eq 'choco') { 'git|2.40.0|2.47.1|false'; 'nodejs|20.1.0|22.0.0|true'; return }
    'Name                  ID                   Version      Verfuegbar  '
    '--------------------------------------------------------------------'
    '7-Zip 23.01 (x64)     7zip.7zip            23.01        24.09       '
    'Visual Studio Code    Microsoft.VSCode     < 1.90.0     1.96.2      '
    "A very long program   Some.Very.Long.Na$([char]0x2026) 1.0          2.0         "
    '2 Upgrades verfuegbar.'
}

function Get-Website {
    $b = @((Fake @{ protocol = 'https'; bindingInformation = '*:443:shop.example.com'; certificateHash = 'AB'; certificateStoreName = 'WebHosting' }), (Fake @{ protocol = 'http'; bindingInformation = '[::1]:8080:'; certificateHash = '' }), (Fake @{ protocol = 'net.tcp'; bindingInformation = '808:*' }))
    Fake @{ name = 'Shop [new]'; state = 'Started'; physicalPath = 'D:\Shop'; applicationPool = 'Shop'; bindings = (Fake @{ Collection = $b }) }
}
function Get-Item($LiteralPath) {
    if ($LiteralPath -ne 'Cert:\LocalMachine\WebHosting\AB') { throw "no $LiteralPath" }
    $c = Fake @{ NotAfter = [datetime]'2027-03-30T00:00:00Z' }
    $c | Add-Member ScriptMethod GetNameInfo { 'shop.example.com' } -PassThru
}
function Get-ChildItem($Path) { Fake @{ name = 'Shop'; state = 'Started'; managedRuntimeVersion = ''; processModel = (Fake @{ identityType = 'SpecificUser'; userName = 'CORP\web' }) } }
function Start-WebItem($PSPath) { Did start $PSPath }
function Stop-WebItem($PSPath) { Did stop $PSPath }
function Restart-WebItem($PSPath) { Did recycle $PSPath }

function Get-VM($Id) {
    Fake @{ Id = [guid]'11111111-2222-3333-4444-555555555555'; Name = 'db-01'; State = 'Running'; CPUUsage = 12; ProcessorCount = 4; MemoryAssigned = 4294967296; MemoryStartup = 1; Uptime = [TimeSpan]'1.00:00:00'; Generation = 2; ReplicationHealth = 'NotApplicable'
        NetworkAdapters = @(Fake @{ IPAddresses = @('10.0.0.9', 'fe80::1'); SwitchName = 'LAN' }) }
}
function Get-VMSnapshot { Fake @{ Name = 'a' }; Fake @{ Name = 'b' } }
function Stop-VM($VM, [switch]$TurnOff, [switch]$Force) { Did $(if ($TurnOff) { 'off' } else { 'shutdown' }) $VM.Name }
function Checkpoint-VM($VM, $SnapshotName) { Did checkpoint $VM.Name }

function Get-ADDomain { Fake @{ DNSRoot = 'corp.example.com'; Forest = 'corp.example.com'; DomainMode = 'Windows2016Domain'; PDCEmulator = 'DC1.corp.example.com'; RIDMaster = 'DC1.corp.example.com'; InfrastructureMaster = 'DC2.corp.example.com' } }
function Get-ADForest { Fake @{ SchemaMaster = 'DC1.corp.example.com'; DomainNamingMaster = 'DC1.corp.example.com' } }
function Get-ADDomainController($Filter) { foreach ($n in 'DC1', 'DC2') { Fake @{ HostName = "$n.corp.example.com"; OperatingSystem = 'Windows Server 2025'; Site = 'Main'; IsReadOnly = $false } } }
function Get-ADReplicationPartnerMetadata($Target) {
    foreach ($f in 0, 3) { Fake @{ Partner = 'CN=NTDS Settings,CN=DC2,CN=Servers,CN=Main,DC=corp'; LastReplicationSuccess = [datetime]'2027-01-01T08:00:00Z'; ConsecutiveReplicationFailures = $f } }
}
function Get-ADUser($Identity, $LDAPFilter, $ResultSetSize, $Properties) {
    if ($Identity) { return Fake @{ SID = @{ krbtgt = 'S-1-5-21-9-502'; Administrator = 'S-1-5-21-9-500'; eve = 'S-1-5-21-9-1105' }[$Identity]; SamAccountName = $Identity } }
    Fake @{ SamAccountName = 'eve'; Name = 'Eve'; DisplayName = $LDAPFilter; DistinguishedName = 'CN=Eve\, E,OU=Sales,DC=corp'; Enabled = $true; LockedOut = $true; PasswordExpired = $false; AdminCount = 1; LastLogonDate = $null; PasswordLastSet = [datetime]'2026-01-01Z'; MemberOf = @('CN=Sales\, EU,OU=x', 'CN=All,OU=x') }
}
function Search-ADAccount([switch]$LockedOut, [switch]$AccountInactive) { if ($LockedOut) { Fake @{ Enabled = $true } } else { Fake @{ Enabled = $true }; Fake @{ Enabled = $false }; Fake @{ Enabled = $true } } }
function Unlock-ADAccount($Identity) { Did unlock $Identity.SamAccountName }
function Disable-ADAccount($Identity) { Did disable $Identity.SamAccountName }
function Set-ADAccountPassword($Identity, $NewPassword, [switch]$Reset) { Did password $Identity.SamAccountName (Secret-Text $NewPassword) $Reset }
function Set-ADUser($Identity, $ChangePasswordAtLogon) { Did change-at-logon $Identity.SamAccountName $ChangePasswordAtLogon }

function Ask-Sql([string]$instance, [string]$query) {
    if ($query -like '*ProductVersion*') { return Fake @{ version = '16.0.4165.4'; edition = 'Standard Edition (64-bit)' } }
    if ($query -like '*backupset*') { Fake @{ name = 'Shop'; type = 'D'; at = 29979360 }; return }
    if ($query -like 'SELECT d.name*' -or $query -like 'SELECT name*') { Fake @{ name = 'Shop'; state = 'ONLINE'; recovery = 'FULL'; size = 8192 }; Fake @{ name = "it's [x]"; state = 'ONLINE'; recovery = 'SIMPLE'; size = $null }; return }
    Did $query
    if ($query -match "TO DISK = N'(.+\.new)'") { Set-Content -LiteralPath $Matches[1].Replace("''", "'") -Value 'copy' }
}
function Reg([string]$path, [string]$name) { if ($name -eq 'BackupDirectory' -and $path -like '*MSSQL16.X\MSSQLServer') { $env:WMI_TEST_FOLDER } elseif ($name -eq 'MSSQLSERVER') { 'MSSQL16.X' } }
