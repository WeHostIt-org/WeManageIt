# What listens on this computer, with the program of each socket, the port of
# Remote Desktop and whether it is on, and the DNS servers.
$names = @{}
Get-Process | ForEach-Object { $names[[int]$_.Id] = [string]$_.ProcessName }
$sockets = @(Get-NetTCPConnection -State Listen -ErrorAction SilentlyContinue | ForEach-Object {
        @{ proto = 'tcp'; address = ([string]$_.LocalAddress -replace '%.*$', ''); port = [int]$_.LocalPort; process = $names[[int]$_.OwningProcess] }
    })
# The ports from 49152 are the ones programs are given for a moment.
$sockets += @(Get-NetUDPEndpoint -ErrorAction SilentlyContinue | Where-Object { $_.LocalPort -lt 49152 } | ForEach-Object {
        @{ proto = 'udp'; address = ([string]$_.LocalAddress -replace '%.*$', ''); port = [int]$_.LocalPort; process = $names[[int]$_.OwningProcess] }
    })
$server = 'HKEY_LOCAL_MACHINE\SYSTEM\CurrentControlSet\Control\Terminal Server'
$port = Reg "$server\WinStations\RDP-Tcp" 'PortNumber'
@{ sockets = @($sockets); desktop = $(if ((Reg $server 'fDenyTSConnections') -eq 0) { $(if ($port) { [int]$port } else { 3389 }) } else { 0 })
    dns = @(Get-DnsClientServerAddress -ErrorAction SilentlyContinue | ForEach-Object { $_.ServerAddresses } | Select-Object -Unique) }
