# Sets up a new Windows guest, as SYSTEM through the QEMU guest agent. Its
# arguments are in $a. It answers with one line of JSON: what it did, what it
# could not do, and whether Windows is still setting itself up.
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
$done = New-Object Collections.ArrayList
$failed = New-Object Collections.ArrayList
function Answer($busy) { ConvertTo-Json -Compress -InputObject @{ busy = [bool]$busy; done = @($done); failed = @($failed); restarts = [bool]$script:restarts } }
# One part that fails does not keep the others from running.
function Part([string]$what, [scriptblock]$do) { try { $null = $done.Add([string](& $do)) } catch { $null = $failed.Add("${what}: $($_.Exception.Message)") } }
$script:restarts = $false

# A template made with Sysprep starts in the last part of Windows Setup,
# which restarts it: nothing that is done before then lasts.
$setup = Get-ItemProperty -LiteralPath 'HKLM:\SYSTEM\Setup' -ErrorAction SilentlyContinue
$image = Get-ItemProperty -LiteralPath 'HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\Setup\State' -ErrorAction SilentlyContinue
if ($setup.SystemSetupInProgress -eq 1 -or $setup.OOBEInProgress -eq 1 -or ($image.ImageState -and $image.ImageState -ne 'IMAGE_STATE_COMPLETE')) { return Answer $true }

if ($a.password) {
    Part 'The console password' {
        # By its number: its name is in the system's language.
        $u = Get-LocalUser | Where-Object { [string]$_.SID -like 'S-1-5-21-*-500' }
        Set-LocalUser -SID $u.SID -Password (ConvertTo-SecureString -String $a.password -AsPlainText -Force)
        Enable-LocalUser -SID $u.SID
        "Set the console password of $($u.Name)"
    }
}
if ($a.address) {
    Part 'The address' {
        $n = @(Get-NetAdapter -Physical | Sort-Object { $_.Status -ne 'Up' }, ifIndex)[0]
        if (-not $n) { throw 'Windows sees no network card: the template needs its driver' }
        Set-NetIPInterface -InterfaceIndex $n.ifIndex -Dhcp Disabled
        Get-NetIPAddress -InterfaceIndex $n.ifIndex -AddressFamily $a.family -ErrorAction SilentlyContinue | Where-Object { $_.PrefixOrigin -ne 'WellKnown' } | Remove-NetIPAddress -Confirm:$false
        Get-NetRoute -InterfaceIndex $n.ifIndex -DestinationPrefix $(if ($a.family -eq 'IPv6') { '::/0' } else { '0.0.0.0/0' }) -ErrorAction SilentlyContinue | Remove-NetRoute -Confirm:$false
        $with = @{ InterfaceIndex = $n.ifIndex; IPAddress = $a.address; PrefixLength = [int]$a.prefix; AddressFamily = $a.family }
        if ($a.gateway) { $with.DefaultGateway = $a.gateway }
        $null = New-NetIPAddress @with
        "Set the address $($a.address)/$($a.prefix)"
    }
}
if (@($a.dns).Count -gt 0) {
    Part 'The DNS servers' {
        $n = @(Get-NetAdapter -Physical | Sort-Object { $_.Status -ne 'Up' }, ifIndex)[0]
        Set-DnsClientServerAddress -InterfaceIndex $n.ifIndex -ServerAddresses @($a.dns)
        if ($a.search) { Set-DnsClient -InterfaceIndex $n.ifIndex -ConnectionSpecificSuffix $a.search }
        "Set the DNS servers $(@($a.dns) -join ', ')"
    }
}
Part 'The disk' {
    $c = Get-Partition -DriveLetter 'C'
    $most = (Get-PartitionSupportedSize -DiskNumber $c.DiskNumber -PartitionNumber $c.PartitionNumber).SizeMax
    if ($most - $c.Size -gt 64MB) { Resize-Partition -DiskNumber $c.DiskNumber -PartitionNumber $c.PartitionNumber -Size $most; "Drive C: now has $([Math]::Round($most / 1GB)) GiB" } else { 'Drive C: already has all it can get' }
}
if ($env:COMPUTERNAME -ne $a.name) {
    Part 'The name' { Rename-Computer -NewName $a.name -Force; $script:restarts = $true; "Named the computer $($a.name)" }
}
# The agent's key is for one use, and this can be the second time here.
if ($a.install -and -not (Get-Service -Name 'WeManageItAgent' -ErrorAction SilentlyContinue)) {
    Part 'The WeManageIt agent' {
        # In a PowerShell of its own, which the installer may end as it likes.
        # Its command holds a key, so it goes through the environment.
        $env:WMI_SETUP = $a.install
        # The address may take a moment to work.
        for ($i = 1; ; $i++) {
            $ErrorActionPreference = 'Continue'
            $said = @(& 'powershell.exe' -NoLogo -NoProfile -NonInteractive -ExecutionPolicy Bypass -Command '$c = $env:WMI_SETUP; $env:WMI_SETUP = $null; & ([scriptblock]::Create($c))' 2>&1 | ForEach-Object { "$_".Trim() } | Where-Object { $_ })
            $ErrorActionPreference = 'Stop'
            if (Get-Service -Name 'WeManageItAgent' -ErrorAction SilentlyContinue) { break }
            if ($i -ge 6) { throw "its installer said: $(@($said | Select-Object -Last 3) -join ' ')" }
            Start-Sleep -Seconds 10
        }
        $env:WMI_SETUP = $null
        'Installed the WeManageIt agent'
    }
}
if ($script:restarts) { & "$env:SystemRoot\System32\shutdown.exe" /r /t 20 /c 'WeManageIt finishes the setup of this computer' | Out-Null }
Answer $false
