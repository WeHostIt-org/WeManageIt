# A stand-in for Windows Firewall that keeps its rules in a file, as JSON.
$global:fakeFile = $env:WMI_TEST_FIREWALL
class FakeRules : System.Collections.Generic.List[object] {
    [void] Remove([string]$name) { $this.RemoveAll([Predicate[object]] { param($r) $r.Name -eq $name }) | Out-Null; Save-Fake }
    [void] Add([object]$r) {
        if ($r.Description -like '*refuse me*') { throw 'The parameter is incorrect.' }
        ([System.Collections.Generic.List[object]]$this).Insert($this.Count, $r); Save-Fake
    }
}
$global:fields = 'Name', 'Description', 'ApplicationName', 'ServiceName', 'Protocol', 'LocalPorts', 'RemotePorts', 'LocalAddresses', 'RemoteAddresses', 'Direction', 'Action', 'Profiles', 'InterfaceTypes', 'Grouping', 'On'
function Save-Fake { ConvertTo-Json -InputObject @($global:fakeRules | Select-Object $fields) | Set-Content -LiteralPath $fakeFile }
function Fake-Rule($from) {
    $r = [pscustomobject]@{ Name = ''; Description = ''; ApplicationName = ''; ServiceName = ''; Protocol = 256; LocalPorts = '*'; RemotePorts = '*'; LocalAddresses = '*'; RemoteAddresses = '*'
        Direction = 1; Action = 1; Profiles = 0; InterfaceTypes = 'All'; Grouping = ''; On = $false }
    if ($from) { foreach ($f in $fields) { $r.$f = $from.$f } }
    $r | Add-Member ScriptProperty Enabled { $this.On } { $this.On = [bool]$args[0]; Save-Fake } -PassThru
}
$global:fakeRules = [FakeRules]::new()
foreach ($x in (Get-Content -Raw -LiteralPath $fakeFile | ConvertFrom-Json)) { ([System.Collections.Generic.List[object]]$fakeRules).Insert($fakeRules.Count, (Fake-Rule $x)) }
function New-Object($ComObject) {
    if ($ComObject -eq 'HNetCfg.FWRule') { return Fake-Rule }
    $fw = [pscustomobject]@{ CurrentProfileTypes = 2 }
    $fw | Add-Member ScriptProperty Rules { , $global:fakeRules } -PassThru
}
function Get-Service { [pscustomobject]@{ Status = 'Running' } }
function Get-NetFirewallProfile {
    foreach ($n in 'Domain', 'Private', 'Public') {
        [pscustomobject]@{ Name = $n; Enabled = $(if ($env:WMI_TEST_FIREWALL_OFF) { 'False' } else { 'True' }); DefaultInboundAction = 'Block'; DefaultOutboundAction = 'Allow'; AllowLocalFirewallRules = 'NotConfigured'; LogBlocked = 'False'; LogFileName = 'C:\x.log' }
    }
}
function Get-Item { throw 'No such key' }
function Get-Process { [pscustomobject]@{ Id = 1000; ProcessName = 'svchost' }; [pscustomobject]@{ Id = 1001; ProcessName = 'sshd' } }
function Get-NetTCPConnection {
    [pscustomobject]@{ LocalAddress = '::'; LocalPort = 3390; OwningProcess = 1000 }
    [pscustomobject]@{ LocalAddress = 'fe80::1%4'; LocalPort = 22; OwningProcess = 1001 }
}
function Get-NetUDPEndpoint { [pscustomobject]@{ LocalAddress = '0.0.0.0'; LocalPort = 123; OwningProcess = 1000 }; [pscustomobject]@{ LocalAddress = '0.0.0.0'; LocalPort = 50000; OwningProcess = 1000 } }
function Reg([string]$path, [string]$name) { @{ fDenyTSConnections = 0; PortNumber = 3390 }[$name] }
function Get-DnsClientServerAddress { [pscustomobject]@{ ServerAddresses = @('10.0.0.2', 'fec0:0:0:ffff::1') } }
