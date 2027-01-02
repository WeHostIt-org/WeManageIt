# Sets who decides when updates install. With core, Windows stops installing
# by itself; what was set before is kept and goes back with windows.
$au = 'HKEY_LOCAL_MACHINE\SOFTWARE\Policies\Microsoft\Windows\WindowsUpdate\AU'
$own = 'HKEY_LOCAL_MACHINE\SOFTWARE\WeManageIt\UpdatePolicy'
$now = Update-Policy
if ($a.decides -eq 'core') {
    if ($now.decides -ne 'core') {
        if ($now.managers.Count -gt 0) { throw "$($now.managers -join ' and ') already decides when this computer updates" }
        foreach ($k in $au, $own) { if (-not (Test-Path -LiteralPath "Registry::$k")) { $null = New-Item -Path "Registry::$k" -Force } }
        $null = New-ItemProperty -LiteralPath "Registry::$au" -Name NoAutoUpdate -Value 1 -PropertyType DWord -Force
        $null = New-ItemProperty -LiteralPath "Registry::$own" -Name Active -Value 1 -PropertyType DWord -Force
    }
}
elseif ($now.decides -eq 'core') {
    # It was not set before: core is refused when somebody else set it.
    Remove-ItemProperty -LiteralPath "Registry::$au" -Name NoAutoUpdate -ErrorAction SilentlyContinue
    Remove-Item -LiteralPath "Registry::$own" -Recurse -Force
}
Update-Policy
