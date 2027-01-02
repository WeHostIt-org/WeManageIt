# Accounts, roles, program updates, and what the roles of a server serve.
switch ($a.what) {
    'users' {
        if (Domain-Controller) { return @{ users = @(); groups = @() } }
        $locked = @{}
        foreach ($u in Get-CimInstance Win32_UserAccount -Filter 'LocalAccount=true') { $locked[[string]$u.Name] = [bool]$u.Lockout }
        $of = @{}
        $groups = foreach ($g in Get-LocalGroup) {
            # Get-LocalGroupMember fails for a group with a deleted account.
            $members = @(try { Get-LocalGroupMember -SID $g.SID -ErrorAction Stop | ForEach-Object { [string]$_.Name } }
                catch { $x = Get-CimInstance Win32_Group -Filter "LocalAccount=true AND SID='$($g.SID)'"; if ($x) { Get-CimAssociatedInstance -InputObject $x -Association Win32_GroupUser | ForEach-Object { "$($_.Domain)\$($_.Name)" } } })
            $members = @($members | ForEach-Object { $_ -replace "^$([regex]::Escape([string]$env:COMPUTERNAME))\\", '' })
            foreach ($m in $members) { if (-not $of[$m]) { $of[$m] = @() }; $of[$m] += [string]$g.Name }
            @{ name = [string]$g.Name; description = [string]$g.Description; members = $members }
        }
        $users = foreach ($u in Get-LocalUser) {
            $rid = [int64](([string]$u.SID -split '-')[-1])
            @{ name = [string]$u.Name; fullName = [string]$u.FullName; description = [string]$u.Description; enabled = [bool]$u.Enabled; locked = [bool]$locked[[string]$u.Name]; builtIn = ($rid -lt 1000)
                lastSignIn = Stamp $u.LastLogon; passwordSet = Stamp $u.PasswordLastSet; groups = @($of[[string]$u.Name] | Where-Object { $_ }) }
        }
        return @{ users = @($users); groups = @($groups) }
    }
    'roles' {
        $has = @()
        if (Get-Service -Name W3SVC -ErrorAction SilentlyContinue) { $has += 'iis' }
        if (Get-Service -Name vmms -ErrorAction SilentlyContinue) { $has += 'hyperv' }
        if (Domain-Controller) { $has += 'ad' }
        if (@(Sql-Instances).Count) { $has += 'sql' }
        $roles = @()
        if (Has-Command 'Get-WindowsFeature') {
            $roles = foreach ($f in Get-WindowsFeature) {
                $kind = switch ([string]$f.FeatureType) { 'Role' { 'role' } 'Role Service' { 'service' } default { 'feature' } }
                @{ name = [string]$f.Name; title = [string]$f.DisplayName; description = [string]$f.Description; kind = $kind; installed = [bool]$f.Installed; pending = ([string]$f.InstallState -like '*Pending') }
            }
        }
        return @{ has = @($has); roles = @($roles) }
    }
    'programs' {
        $list = New-Object Collections.ArrayList
        $managers = @()
        $winget = Winget-Path
        if ($winget) {
            $managers += 'winget'
            # A row ends with an ID, two versions and the source. Its name is
            # what comes before; the headings are in the system's language.
            foreach ($line in @(Run-Program $winget @('upgrade', '--source', 'winget', '--accept-source-agreements', '--disable-interactivity'))) {
                if ([string]$line -match '^(?<name>\S.*?)\s+(?<id>[^\s.]+\.\S+)\s+(?<version>(?:[<>] )?\S+)\s+(?<newer>\d\S*)(?:\s+winget)?\s*$') {
                    $m = $Matches
                    # Too long for winget's table: it cannot be named exactly.
                    if ($m.id -like "*$([char]0x2026)") { continue }
                    $null = $list.Add(@{ id = $m.id; name = $m.name; version = $m.version; newer = $m.newer; from = 'winget'; pinned = $false })
                }
            }
        }
        $choco = Choco-Path
        if ($choco) {
            $managers += 'chocolatey'
            foreach ($line in @(Run-Program $choco @('outdated', '--limit-output', '--no-color'))) {
                $p = ([string]$line).Split('|')
                if ($p.Count -ge 4) { $null = $list.Add(@{ id = $p[0]; name = $p[0]; version = $p[1]; newer = $p[2]; from = 'chocolatey'; pinned = ($p[3] -eq 'true') }) }
            }
        }
        return @{ programs = @($list); managers = @($managers) }
    }
    'iis' {
        Import-Module WebAdministration -ErrorAction Stop
        $sites = foreach ($s in @(Get-Website)) {
            $bindings = foreach ($b in @($s.bindings.Collection)) {
                $info = [string]$b.bindingInformation
                $one = @{ address = "$($b.protocol) $info" }
                if ($info -match '^(?<ip>.*):(?<port>\d+):(?<name>[^:]*)$' -and $b.protocol -like 'http*') {
                    $m = $Matches
                    $name = if ($m.name) { $m.name } elseif ($m.ip -and $m.ip -ne '*') { $m.ip } else { '*' }
                    $plain = @{ http = '80'; https = '443' }[[string]$b.protocol]
                    $one.address = "$($b.protocol)://$name" + $(if ($m.port -ne $plain) { ":$($m.port)" })
                }
                if ($b.certificateHash) {
                    $store = if ($b.certificateStoreName) { $b.certificateStoreName } else { 'My' }
                    $cert = Try-Read { Get-Item -LiteralPath "Cert:\LocalMachine\$store\$($b.certificateHash)" -ErrorAction Stop }
                    if ($cert) { $one.certificate = [string]$cert.GetNameInfo('SimpleName', $false); $one.until = Stamp $cert.NotAfter }
                }
                $one
            }
            @{ name = [string]$s.name; running = ([string]$s.state -eq 'Started'); path = [string]$s.physicalPath; pool = [string]$s.applicationPool; bindings = @($bindings) }
        }
        $pools = foreach ($p in @(Get-ChildItem -Path 'IIS:\AppPools')) {
            $who = if ([string]$p.processModel.identityType -eq 'SpecificUser') { [string]$p.processModel.userName } else { [string]$p.processModel.identityType }
            @{ name = [string]$p.name; running = ([string]$p.state -eq 'Started'); runtime = $(if ($p.managedRuntimeVersion) { '.NET CLR ' + $p.managedRuntimeVersion } else { 'No managed code' }); account = $who }
        }
        return @{ sites = @($sites); pools = @($pools) }
    }
    'hyperv' {
        $vms = foreach ($v in @(Get-VM -ErrorAction Stop)) {
            $state = switch ([string]$v.State) { 'Running' { 'running' } 'Off' { 'off' } 'Saved' { 'saved' } 'Paused' { 'paused' } default { 'changing' } }
            $nets = @(Try-Read { $v.NetworkAdapters })
            $health = switch ([string]$v.ReplicationHealth) { 'Normal' { 'normal' } 'Warning' { 'warning' } 'Critical' { 'critical' } default { '' } }
            @{ id = [string]$v.Id; name = [string]$v.Name; state = $state; cpu = [int]$v.CPUUsage; processors = [int]$v.ProcessorCount; memoryBytes = $(if ($state -eq 'running') { [int64]$v.MemoryAssigned } else { [int64]$v.MemoryStartup })
                started = $(if ($state -eq 'running') { Stamp ((Get-Date) - [TimeSpan]$v.Uptime) } else { $null }); generation = [int]$v.Generation; checkpoints = @(Try-Read { Get-VMSnapshot -VM $v -ErrorAction Stop } | Where-Object { $_ }).Count
                addresses = @($nets | ForEach-Object { $_.IPAddresses } | Where-Object { $_ }); switches = @($nets | ForEach-Object { [string]$_.SwitchName } | Where-Object { $_ } | Sort-Object -Unique); replication = $health }
        }
        return @{ vms = @($vms) }
    }
    'ad' {
        if (-not (Domain-Controller)) { throw 'This server is not a domain controller' }
        Import-Module ActiveDirectory -ErrorAction Stop
        $most = 200
        $d = Get-ADDomain
        $jobs = @{}
        foreach ($j in @(@('Schema', (Get-ADForest).SchemaMaster), @('Domain naming', (Get-ADForest).DomainNamingMaster), @('PDC', $d.PDCEmulator), @('RID', $d.RIDMaster), @('Infrastructure', $d.InfrastructureMaster))) { $jobs[[string]$j[1]] = @($jobs[[string]$j[1]]) + $j[0] }
        $controllers = foreach ($c in @(Get-ADDomainController -Filter *)) {
            @{ name = [string]$c.HostName; system = [string]$c.OperatingSystem; site = [string]$c.Site; readOnly = [bool]$c.IsReadOnly; jobs = @($jobs[[string]$c.HostName] | Where-Object { $_ }) }
        }
        $partners = @(Try-Read { Get-ADReplicationPartnerMetadata -Target $env:COMPUTERNAME -ErrorAction Stop } | Where-Object { $_ } | Group-Object Partner | ForEach-Object {
                $worst = $_.Group | Sort-Object ConsecutiveReplicationFailures | Select-Object -Last 1
                @{ name = (([string]$_.Name -split ',')[1] -replace '^CN=', ''); lastSuccess = Stamp $worst.LastReplicationSuccess; failures = [int]$worst.ConsecutiveReplicationFailures }
            })
        $filter = '(&(objectCategory=person)(objectClass=user))'
        if ($a.text) {
            # The characters that mean something in such a filter.
            $text = -join ($a.text.ToCharArray() | ForEach-Object { if ('\*()'.Contains([string]$_) -or [int]$_ -eq 0) { '\{0:x2}' -f [int]$_ } else { $_ } })
            $filter = "(&(objectCategory=person)(objectClass=user)(anr=$text))"
        }
        $found = @(Get-ADUser -LDAPFilter $filter -ResultSetSize ($most + 1) -Properties DisplayName, LockedOut, PasswordExpired, LastLogonDate, PasswordLastSet, MemberOf, AdminCount)
        $users = foreach ($u in ($found | Select-Object -First $most)) {
            @{ name = [string]$u.SamAccountName; fullName = [string]$(if ($u.DisplayName) { $u.DisplayName } else { $u.Name }); path = ([string]$u.DistinguishedName -replace '^CN=(\\.|[^,])+,', ''); enabled = [bool]$u.Enabled; locked = [bool]$u.LockedOut
                passwordExpired = [bool]$u.PasswordExpired; protected = ([int]$u.AdminCount -eq 1); lastSignIn = Stamp $u.LastLogonDate; passwordSet = Stamp $u.PasswordLastSet
                groups = @($u.MemberOf | ForEach-Object { if ([string]$_ -match '^CN=((?:\\.|[^,])+)') { $Matches[1] -replace '\\(.)', '$1' } } | Sort-Object) }
        }
        return @{ domain = @{ name = [string]$d.DNSRoot; forest = [string]$d.Forest; level = ([string]$d.DomainMode -replace '^Windows(\d+)(R2)?Domain$', 'Windows Server $1 $2').Trim(); controllers = @($controllers); partners = $partners
                locked = @(Search-ADAccount -LockedOut -UsersOnly -ResultSetSize 1000).Count; inactive = @(Search-ADAccount -AccountInactive -TimeSpan (New-TimeSpan -Days 90) -UsersOnly -ResultSetSize 1000 | Where-Object { $_.Enabled }).Count
                users = @($users); more = ($found.Count -gt $most) } }
    }
    'sql' {
        $list = foreach ($name in @(Sql-Instances)) {
            $service = Get-Service -Name $(if ($name -eq 'MSSQLSERVER') { $name } else { "MSSQL`$$name" }) -ErrorAction SilentlyContinue
            $one = @{ name = $name; running = ([string]$service.Status -eq 'Running'); version = ''; edition = ''; problem = ''; history = $true; databases = @() }
            if ($one.running) {
                try {
                    $about = Ask-Sql $name "SELECT CAST(SERVERPROPERTY('ProductVersion') AS nvarchar(64)) AS version, CAST(SERVERPROPERTY('Edition') AS nvarchar(128)) AS edition"
                    $one.version = [string]$about.version; $one.edition = [string]$about.edition
                    $last = @{}
                    try { foreach ($b in @(Ask-Sql $name "SELECT database_name AS name, type, DATEDIFF(minute, '19700101', DATEADD(minute, DATEDIFF(minute, GETDATE(), GETUTCDATE()), MAX(backup_finish_date))) AS at FROM msdb.dbo.backupset WHERE type IN ('D','L') GROUP BY database_name, type")) { $last["$($b.type) $($b.name)"] = ([datetime]'1970-01-01Z').ToUniversalTime().AddMinutes([double]$b.at) } }
                    catch { $one.history = $false }
                    $one.databases = @(foreach ($d in @(Ask-Sql $name 'SELECT d.name, d.state_desc AS state, d.recovery_model_desc AS recovery, (SELECT SUM(CAST(f.size AS bigint)) * 8192 FROM sys.master_files f WHERE f.database_id = d.database_id) AS size FROM sys.databases d WHERE d.source_database_id IS NULL ORDER BY d.name')) {
                            @{ name = [string]$d.name; state = [string]$d.state; recovery = [string]$d.recovery; sizeBytes = [int64]$d.size; lastBackup = Stamp $last["D $($d.name)"]; lastLog = Stamp $last["L $($d.name)"] }
                        })
                }
                catch { $one.problem = [string]$_.Exception.Message }
            }
            $one
        }
        return @{ instances = @($list) }
    }
}
throw 'The agent does not know this'
