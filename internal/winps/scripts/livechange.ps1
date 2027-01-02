# Changes a service, a scheduled task or a process.
$wait = [TimeSpan]'00:01:00'
switch ($a.what) {
    'services' {
        $s = Get-Service -Name ([Management.Automation.WildcardPattern]::Escape($a.name)) -ErrorAction Stop
        if ($s.Name -eq 'WeManageItAgent') { throw 'This is the agent itself: nobody could start it again from here' }
        switch ($a.action) {
            'start' { Start-Service -InputObject $s -ErrorAction Stop }
            { $_ -in 'stop', 'restart' } {
                # What depends on it stops too, and starts again with it.
                $with = @($s.DependentServices | Where-Object { $_.Status -eq 'Running' })
                if ($s.Status -ne 'Stopped') {
                    Stop-Service -InputObject $s -Force -NoWait -ErrorAction Stop
                    try { $s.WaitForStatus('Stopped', $wait) } catch { throw 'The service did not stop within a minute' }
                }
                if ($a.action -eq 'restart') {
                    Start-Service -InputObject $s -ErrorAction Stop
                    foreach ($d in $with) { Start-Service -InputObject $d -ErrorAction Stop }
                }
            }
            default {
                # Set-Service of PowerShell 5.1 has no delayed start.
                $to = @{ automatic = 'auto'; delayed = 'delayed-auto'; manual = 'demand'; disabled = 'disabled' }[$a.action]
                $said = & "$env:SystemRoot\System32\sc.exe" config $s.Name start= $to
                if ($LASTEXITCODE -ne 0) { throw "Windows did not change the service: $(($said | Out-String).Trim())" }
            }
        }
        return @{}
    }
    'tasks' {
        $cut = $a.name.LastIndexOf('\') + 1
        $t = Get-ScheduledTask -TaskPath $a.name.Substring(0, $cut) -ErrorAction Stop | Where-Object { $_.TaskName -eq $a.name.Substring($cut) }
        if (-not $t) { throw 'The computer has no such task' }
        switch ($a.action) {
            'run' { $null = $t | Start-ScheduledTask -ErrorAction Stop }
            'stop' { $null = $t | Stop-ScheduledTask -ErrorAction Stop }
            'enable' { $null = $t | Enable-ScheduledTask -ErrorAction Stop }
            'disable' { $null = $t | Disable-ScheduledTask -ErrorAction Stop }
        }
        return @{}
    }
    'processes' {
        $p = Get-CimInstance Win32_Process -Filter "ProcessId=$([int]$a.name)"
        if (-not $p -or (Stamp $p.CreationDate) -ne (Stamp $a.started)) { throw 'This process has already ended' }
        if ([int]$p.ProcessId -le 4 -or $p.Name -in 'smss.exe', 'csrss.exe', 'wininit.exe', 'winlogon.exe', 'services.exe', 'lsass.exe', 'lsaiso.exe', 'Registry', 'Memory Compression', 'Secure System') { throw 'Windows cannot run without this process' }
        if ($p.Name -eq 'svchost.exe') { throw 'This process runs services of Windows: stop the service instead' }
        if ([int]$p.ProcessId -eq [int]$a.agent) { throw 'This is the agent itself: nobody could start it again from here' }
        Stop-Process -Id ([int]$p.ProcessId) -Force -ErrorAction Stop
        return @{}
    }
}
throw 'The agent does not know this'
