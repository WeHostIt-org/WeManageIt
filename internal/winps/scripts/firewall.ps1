# Windows Defender Firewall: what it allows, and WeManageIt's own rules,
# which are the ones of the group of that name. Nothing else is changed.
# action read: profiles and rules; own: only the group's; load: replaces
# the group's rules by $a.rules, all of them or none.
$group = 'WeManageIt'
$fw = New-Object -ComObject HNetCfg.FwPolicy2

function Own-Rules { @($fw.Rules | Where-Object { $_.Grouping -eq $group }) }
function Show-Rule($r) {
    @{ name = [string]$r.Name; description = [string]$r.Description; app = [string]$r.ApplicationName; service = [string]$r.ServiceName; protocol = [int]$r.Protocol
        localPorts = [string]$r.LocalPorts; remotePorts = [string]$r.RemotePorts; local = [string]$r.LocalAddresses; remote = [string]$r.RemoteAddresses
        incoming = ([int]$r.Direction -eq 1); allow = ([int]$r.Action -eq 1); enabled = [bool]$r.Enabled; profiles = [int]$r.Profiles
        interfaces = [string]$r.InterfaceTypes; group = [string]$r.Grouping }
}
function Remove-Own($names) { foreach ($n in $names) { $fw.Rules.Remove($n) } }

if ($a.action -eq 'load') {
    $old = @(Own-Rules | ForEach-Object { [string]$_.Name })
    $made = @()
    try {
        $new = @()
        foreach ($x in @($a.rules)) {
            if ($null -eq $x) { continue }
            if ($old -contains $x.name) { throw "The rule $($x.name) is there already" }
            $r = New-Object -ComObject HNetCfg.FWRule
            $r.Name = [string]$x.name
            $r.Description = [string]$x.description
            $r.Grouping = $group
            $r.Protocol = [int]$x.protocol
            $r.Direction = $(if ($x.direction -eq 'in') { 1 } else { 2 })
            if ($x.ports) { if ($x.direction -eq 'in') { $r.LocalPorts = [string]$x.ports } else { $r.RemotePorts = [string]$x.ports } }
            if ($x.remote) { $r.RemoteAddresses = [string]$x.remote }
            $r.Action = $(if ($x.allow) { 1 } else { 0 })
            $r.Profiles = 2147483647
            # Off until every rule is in, so half a rule set never counts.
            $r.Enabled = $false
            $fw.Rules.Add($r)
            $made += $r.Name
        }
        # Those that allow first: nothing is cut off in between that stays open
        # in the end.
        $new = @(Own-Rules | Where-Object { $made -contains $_.Name })
        foreach ($r in @($new | Where-Object { [int]$_.Action -eq 1 }) + @($new | Where-Object { [int]$_.Action -ne 1 })) { $r.Enabled = $true }
        Remove-Own $old
    } catch {
        $why = $_.Exception.Message
        Try-Read { Remove-Own $made } | Out-Null
        throw $why
    }
    return @{ ok = $true }
}

$service = Get-Service -Name MpsSvc -ErrorAction SilentlyContinue
$out = @{ running = ($service -and [string]$service.Status -eq 'Running'); rules = @() }
if ($a.action -eq 'own') {
    $out.rules = @(Own-Rules | ForEach-Object { Show-Rule $_ })
    return $out
}
$now = [int]$fw.CurrentProfileTypes
$out.profiles = @(Get-NetFirewallProfile -PolicyStore ActiveStore | ForEach-Object {
        @{ name = [string]$_.Name; enabled = ([string]$_.Enabled -eq 'True'); inbound = [string]$_.DefaultInboundAction; outbound = [string]$_.DefaultOutboundAction
            localRules = ([string]$_.AllowLocalFirewallRules -ne 'False'); logBlocked = ([string]$_.LogBlocked -eq 'True'); log = [Environment]::ExpandEnvironmentVariables([string]$_.LogFileName)
            active = (($now -band @{ Domain = 1; Private = 2; Public = 4 }[[string]$_.Name]) -ne 0) }
    })
if ($a.action -eq 'profiles') { return $out }
$out.rules = @($fw.Rules | Where-Object { $_.Enabled } | ForEach-Object { Show-Rule $_ })
# Rules of Group Policy are not among them; they are kept as text.
$key = Try-Read { Get-Item -LiteralPath 'Registry::HKEY_LOCAL_MACHINE\SOFTWARE\Policies\Microsoft\WindowsFirewall\FirewallRules' -ErrorAction Stop }
$out.policy = @(if ($key) { foreach ($n in $key.Property) { [string]$key.GetValue($n) } })
$out
