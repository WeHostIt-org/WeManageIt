# Functions the agent's scripts share. Every script gets its arguments in $a
# and answers with one object. They run in Windows PowerShell 5.1.

# A time as text, or $null for none (Windows uses 1899 and 1601 for never).
function Stamp($t) {
    if ($null -eq $t) { return $null }
    $d = [datetime]$t
    if ($d.Year -lt 1990) { return $null }
    return $d.ToUniversalTime().ToString('yyyy-MM-ddTHH:mm:ssZ', [Globalization.CultureInfo]::InvariantCulture)
}
# The first part that a command can give, or $null when it cannot.
function Try-Read([scriptblock]$read) { try { & $read } catch { $null } }
# A value of the registry, or $null.
function Reg([string]$path, [string]$name) {
    try { (Get-ItemProperty -LiteralPath "Registry::$path" -Name $name -ErrorAction Stop).$name } catch { $null }
}
function Has-Command([string]$name) { $null -ne (Get-Command $name -ErrorAction SilentlyContinue) }
# Why a restart is needed, by what Windows itself looks at.
function Restart-Reasons {
    $hklm = 'HKEY_LOCAL_MACHINE'
    if (Test-Path -LiteralPath "Registry::$hklm\SOFTWARE\Microsoft\Windows\CurrentVersion\Component Based Servicing\RebootPending") { 'Windows components' }
    if (Test-Path -LiteralPath "Registry::$hklm\SOFTWARE\Microsoft\Windows\CurrentVersion\WindowsUpdate\Auto Update\RebootRequired") { 'Windows Update' }
    $name = Reg "$hklm\SYSTEM\CurrentControlSet\Control\ComputerName\ActiveComputerName" 'ComputerName'
    $next = Reg "$hklm\SYSTEM\CurrentControlSet\Control\ComputerName\ComputerName" 'ComputerName'
    if ($name -and $next -and $name -ne $next) { 'A new computer name' }
}
# Who decides when updates install: WeManageIt (only by the switch that the
# updatepolicy script sets), Windows, or another manager of the computer.
function Update-Policy {
    $wu = 'HKEY_LOCAL_MACHINE\SOFTWARE\Policies\Microsoft\Windows\WindowsUpdate'
    $ours = (Reg 'HKEY_LOCAL_MACHINE\SOFTWARE\WeManageIt\UpdatePolicy' 'Active') -eq 1
    $by = @()
    $server = ''
    if ((Reg "$wu\AU" 'UseWUServer') -eq 1 -and (Reg $wu 'WUServer')) { $server = [string](Reg $wu 'WUServer'); $by += 'WSUS' }
    if (Get-Service -Name CcmExec -ErrorAction SilentlyContinue) { $by += 'Configuration Manager' }
    $mdm = Try-Read { Get-Item -LiteralPath 'Registry::HKEY_LOCAL_MACHINE\SOFTWARE\Microsoft\PolicyManager\current\device\Update' -ErrorAction Stop }
    if ($mdm -and @($mdm.Property | Where-Object { $_ -like '*_ProviderSet' }).Count -gt 0) { $by += 'Intune or another device manager' }
    if (-not $ours -and ($null -ne (Reg "$wu\AU" 'NoAutoUpdate') -or $null -ne (Reg "$wu\AU" 'AUOptions'))) { $by += 'Group Policy' }
    @{ decides = $(if ($ours) { 'core' } else { 'windows' }); managers = @($by); server = $server }
}
# The winget that is part of Windows, by its full path: it is installed per
# person, so SYSTEM has no short name for it. Empty without one.
function Winget-Path {
    $all = @(Get-ChildItem -Path "$env:ProgramFiles\WindowsApps\Microsoft.DesktopAppInstaller_*__8wekyb3d8bbwe\winget.exe" -ErrorAction SilentlyContinue)
    if ($all.Count) { return [string]($all | Sort-Object { [version](($_.Directory.Name -split '_')[1]) } | Select-Object -Last 1).FullName }
    ''
}
function Choco-Path {
    $p = if ($env:ChocolateyInstall) { "$env:ChocolateyInstall\bin\choco.exe" } else { "$env:ProgramData\chocolatey\bin\choco.exe" }
    if (Test-Path -LiteralPath $p) { return $p }
    ''
}
# A program of a package manager, its exit code in $global:LASTEXITCODE.
# PowerShell 5.1 would otherwise stop at the first line of its errors.
function Run-Program([string]$path, [string[]]$arguments) { $ErrorActionPreference = 'Continue'; & $path @arguments 2>$null }
# Rows of a query to an SQL Server of this computer, as the agent's account.
function Ask-Sql([string]$instance, [string]$query, [int]$seconds = 30) {
    $server = if ($instance -eq 'MSSQLSERVER') { '(local)' } else { "(local)\$instance" }
    $c = New-Object Data.SqlClient.SqlConnection "Server=$server;Integrated Security=true;Connect Timeout=10;Application Name=WeManageIt"
    try {
        $c.Open()
        $q = $c.CreateCommand(); $q.CommandText = $query; $q.CommandTimeout = $seconds
        $r = $q.ExecuteReader()
        while ($r.Read()) {
            $row = @{}
            for ($i = 0; $i -lt $r.FieldCount; $i++) { $row[$r.GetName($i)] = $(if ($r.IsDBNull($i)) { $null } else { $r.GetValue($i) }) }
            [pscustomobject]$row
        }
    }
    finally { $c.Dispose() }
}
function Domain-Controller { [int](Get-CimInstance Win32_ComputerSystem).DomainRole -ge 4 }
# The names of a server's SQL Server instances.
function Sql-Instances { @(Try-Read { (Get-Item -LiteralPath 'Registry::HKEY_LOCAL_MACHINE\SOFTWARE\Microsoft\Microsoft SQL Server\Instance Names\SQL' -ErrorAction Stop).Property }) | Where-Object { $_ } }
