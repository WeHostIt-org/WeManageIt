# Services, scheduled tasks, processes and event logs, as they are now.
function Times { $t = @{}; foreach ($p in Get-CimInstance Win32_Process) { $t[[int]$p.ProcessId] = $p }; $t }
# An account as Windows names it, without the computer's own name.
function Account($n) { ([string]$n) -replace "^($([regex]::Escape([string]$env:COMPUTERNAME))|\.)\\", '' }
# Names that a query takes between quotes.
function Plain([string]$s) { if ($s -match "['""<>&]") { throw 'A name has characters that event logs do not have' }; $s }

switch ($a.what) {
    'services' {
        $list = foreach ($s in Get-CimInstance Win32_Service) {
            $start = switch ($s.StartMode) { 'Auto' { if ($s.DelayedAutoStart) { 'delayed' } else { 'automatic' } } 'Disabled' { 'disabled' } default { 'manual' } }
            $state = switch ($s.State) { 'Running' { 'running' } 'Paused' { 'paused' } 'Start Pending' { 'starting' } 'Stop Pending' { 'stopping' } default { 'stopped' } }
            @{ name = $s.Name; title = [string]$s.DisplayName; description = [string]$s.Description; state = $state; start = $start; account = Account $s.StartName; pid = [int]$s.ProcessId }
        }
        return @{ services = @($list) }
    }
    'tasks' {
        $list = foreach ($t in Get-ScheduledTask) {
            $i = Try-Read { $t | Get-ScheduledTaskInfo -ErrorAction Stop }
            $who = if ($t.Principal.UserId) { $t.Principal.UserId } else { $t.Principal.GroupId }
            @{ path = [string]$t.TaskPath + $t.TaskName; description = [string]$t.Description; state = ([string]$t.State).ToLowerInvariant(); account = Account $who; highest = ([string]$t.Principal.RunLevel -eq 'Highest')
                does = @($t.Actions | ForEach-Object { if ($_.Execute) { ("$($_.Execute) $($_.Arguments)").Trim() } else { 'A component of Windows' } })
                when = @($t.Triggers | Where-Object { $_ } | ForEach-Object { ([string]$_.CimClass.CimClassName) -replace '^MSFT_Task', '' -replace 'Trigger$', '' })
                lastRun = Stamp $i.LastRunTime; result = [int64]$i.LastTaskResult; nextRun = Stamp $i.NextRunTime }
        }
        return @{ tasks = @($list) }
    }
    'processes' {
        $who = @{}
        foreach ($p in @(Try-Read { Get-Process -IncludeUserName -ErrorAction SilentlyContinue })) { if ($p) { $who[[int]$p.Id] = $p.UserName } }
        $cores = [Math]::Max(1, [Environment]::ProcessorCount)
        $first = Times
        $clock = [Diagnostics.Stopwatch]::StartNew()
        Start-Sleep -Milliseconds 1000
        $now = Times
        $ticks = [double]$clock.Elapsed.Ticks * $cores
        $list = foreach ($id in $now.Keys) {
            # The idle process counts the time nothing else took.
            if ($id -eq 0) { continue }
            $p = $now[$id]; $b = $first[$id]; $cpu = 0.0
            if ($b -and $b.CreationDate -eq $p.CreationDate) { $cpu = 100.0 * (([double]$p.KernelModeTime + $p.UserModeTime) - ([double]$b.KernelModeTime + $b.UserModeTime)) / $ticks }
            @{ pid = $id; parent = [int]$p.ParentProcessId; name = [string]$p.Name; path = [string]$p.ExecutablePath; account = Account $who[$id]; started = Stamp $p.CreationDate
                cpu = [Math]::Round([Math]::Min(100, [Math]::Max(0, $cpu)), 1); memoryBytes = [int64]$p.WorkingSetSize; session = [int]$p.SessionId }
        }
        return @{ processes = @($list) }
    }
    'events' {
        $most = 100
        $log = Plain $(if ($a.log) { $a.log } else { 'System' })
        $if = @()
        $levels = @($a.levels | Where-Object { $_ } | ForEach-Object { switch ($_) { 'critical' { 1 } 'error' { 2 } 'warning' { 3 } 'information' { 0; 4 } } })
        if ($levels.Count) { $if += '(' + (($levels | ForEach-Object { "Level=$_" }) -join ' or ') + ')' }
        if ($a.source) { $if += "Provider[@Name='$(Plain $a.source)']" }
        if ($a.id) { $if += "EventID=$([int]$a.id)" }
        if ($a.hours) { $if += "TimeCreated[timediff(@SystemTime) <= $([int64]$a.hours * 3600000)]" }
        if ($a.before) { $if += "EventRecordID<$([int64]$a.before)" }
        $query = if ($if.Count) { '*[System[' + ($if -join ' and ') + ']]' } else { '*' }
        $read = if ($a.text) { 3000 } else { $most + 1 }
        $out = New-Object Collections.ArrayList
        $seen = 0; $older = 0; $last = 0
        try {
            Get-WinEvent -LogName $log -FilterXPath $query -MaxEvents $read -ErrorAction Stop | ForEach-Object {
                if ($out.Count -ge $most) { $older = $last; return }
                $seen++; $last = [int64]$_.RecordId
                $text = [string]$_.Message
                if (-not $text) { $text = (@($_.Properties | ForEach-Object { [string]$_.Value }) -join '; ') }
                if ($a.text -and ($text + ' ' + $_.ProviderName).IndexOf($a.text, [StringComparison]::OrdinalIgnoreCase) -lt 0) { return }
                if ($text.Length -gt 4000) { $text = $text.Substring(0, 4000) + '...' }
                $level = switch ([int]$_.Level) { 1 { 'critical' } 2 { 'error' } 3 { 'warning' } 5 { 'verbose' } default { 'information' } }
                $keys = [int64]$_.Keywords
                $audit = if ($keys -band 0x10000000000000) { 'failure' } elseif ($keys -band 0x20000000000000) { 'success' } else { '' }
                $null = $out.Add(@{ record = [int64]$_.RecordId; at = Stamp $_.TimeCreated; level = $level; source = [string]$_.ProviderName; id = [int]$_.Id; text = $text; audit = $audit })
            }
        }
        catch { if ($_.FullyQualifiedErrorId -notlike 'NoMatchingEventsFound*') { throw } }
        # A search stopped where it had read enough; it goes on from there.
        if (-not $older -and $a.text -and $seen -ge $read) { $older = $last }
        $logs = @(Try-Read { Get-WinEvent -ListLog * -ErrorAction SilentlyContinue | Where-Object { $_.RecordCount -gt 0 } | ForEach-Object { $_.LogName } | Sort-Object })
        return @{ events = @($out); searched = $(if ($a.text) { $seen } else { 0 }); older = $older; logs = $logs }
    }
}
throw 'The agent does not know this'
