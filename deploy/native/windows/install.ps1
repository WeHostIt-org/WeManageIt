# Installs WeManageIt Core as a Windows service. Run from the unpacked
# release archive in an elevated PowerShell. See docs/NATIVE.md#windows.
#
#   .\install.ps1                    # installs into C:\Program Files\WeManageIt
#   .\install.ps1 -Uninstall         # removes the service, keeps the data
#
# Core runs as its own virtual account (NT SERVICE\WeManageIt), with its
# settings in C:\ProgramData\WeManageIt\core.env and its data beside it;
# only that account, SYSTEM and Administrators can read them.
[CmdletBinding()]
param(
    [string]$InstallDir = "$env:ProgramFiles\WeManageIt",
    [string]$DataRoot = "$env:ProgramData\WeManageIt",
    [switch]$Uninstall
)
$ErrorActionPreference = 'Stop'
$name = 'WeManageIt'
$account = "NT SERVICE\$name"

if (-not ([Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) {
    throw 'Run this script in an elevated PowerShell (Run as administrator).'
}

if ($Uninstall) {
    if (Get-Service $name -ErrorAction SilentlyContinue) {
        Stop-Service $name -ErrorAction SilentlyContinue
        sc.exe delete $name | Out-Null
    }
    Write-Host "Removed the $name service. $InstallDir and $DataRoot are kept."
    return
}

$here = Split-Path -Parent $MyInvocation.MyCommand.Path
$source = if (Test-Path (Join-Path $here 'wemanageit.exe')) { $here } else { Split-Path -Parent (Split-Path -Parent $here) }
if (-not (Test-Path (Join-Path $source 'wemanageit.exe'))) {
    throw "wemanageit.exe was not found next to this script or in the archive's root ($source)."
}

New-Item -ItemType Directory -Force -Path $InstallDir | Out-Null
foreach ($item in 'wemanageit.exe', 'wmi.exe', 'web') {
    if (Test-Path (Join-Path $source $item)) {
        Copy-Item -Recurse -Force (Join-Path $source $item) $InstallDir
    }
}

$data = Join-Path $DataRoot 'data'
New-Item -ItemType Directory -Force -Path $data | Out-Null
$envFile = Join-Path $DataRoot 'core.env'
if (-not (Test-Path $envFile)) {
    $example = Join-Path $source 'core.env.example'
    (Get-Content $example) -replace '^DATA_DIR=.*', "DATA_DIR=$data" | Set-Content -Encoding utf8 $envFile
    Write-Host "Wrote $envFile from the example: set DATABASE_URL, VALKEY_ADDR, VALKEY_PASSWORD and TLS_HOSTNAMES in it before starting."
}

if (-not (Get-Service $name -ErrorAction SilentlyContinue)) {
    $binary = '"' + (Join-Path $InstallDir 'wemanageit.exe') + '" --env-file "' + $envFile + '"'
    New-Service -Name $name -BinaryPathName $binary -DisplayName 'WeManageIt' -Description 'WeManageIt Core: infrastructure, automation and backups' -StartupType Automatic | Out-Null
}
# Its own virtual account, a delayed automatic start (after the network and
# PostgreSQL), and restarts after a failure.
sc.exe config $name obj= $account start= delayed-auto | Out-Null
sc.exe failure $name reset= 86400 actions= restart/5000/restart/5000/restart/60000 | Out-Null
sc.exe failureflag $name 1 | Out-Null

# Only the service, SYSTEM and Administrators may read the settings (the
# database password) and the data (the vault's master key).
icacls $DataRoot /inheritance:r /grant:r "SYSTEM:(OI)(CI)F" "Administrators:(OI)(CI)F" "${account}:(OI)(CI)M" /T /Q | Out-Null

Write-Host "Installed the $name service. Edit $envFile, then: Start-Service $name"
Write-Host "Core's log is $data\core.log; the first-run setup token is printed there."
