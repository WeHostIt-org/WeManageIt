# Stand-ins for what runs on a Windows server.
$env:COMPUTERNAME = 'FILES'
function Did($s) { $global:did = [string]$s }
function Get-CimInstance($ClassName, $Filter) {
    if ($ClassName -eq 'Win32_Service') {
        [pscustomobject]@{ Name = 'Spooler'; DisplayName = 'Print Spooler'; Description = $null; State = 'Running'; StartMode = 'Auto'; DelayedAutoStart = $true; StartName = 'FILES\printer'; ProcessId = 900 }
        return
    }
    $script:reads++
    $list = @(
        [pscustomobject]@{ ProcessId = 0; Name = 'System Idle Process'; ParentProcessId = 0; CreationDate = $null; KernelModeTime = 99999999999 * $script:reads; UserModeTime = 0; WorkingSetSize = 8; SessionId = 0; ExecutablePath = $null },
        [pscustomobject]@{ ProcessId = 700; Name = 'lsass.exe'; ParentProcessId = 4; CreationDate = [datetime]'2027-01-01T08:00:00Z'; KernelModeTime = 0; UserModeTime = 0; WorkingSetSize = 20; SessionId = 0; ExecutablePath = $null },
        [pscustomobject]@{ ProcessId = 900; Name = 'report.exe'; ParentProcessId = 700; CreationDate = [datetime]'2027-01-01T09:00:00Z'; KernelModeTime = 0; UserModeTime = 99999999999 * $script:reads; WorkingSetSize = 4096; SessionId = 1; ExecutablePath = 'C:\report.exe' })
    if ($Filter) { $list | Where-Object { "ProcessId=$($_.ProcessId)" -eq $Filter } } else { $list }
}
function Get-Process([switch]$IncludeUserName) { [pscustomobject]@{ Id = 900; UserName = 'FILES\ada' } }
function Stop-Process($Id) { if ($Id -ne 900) { throw "stopped $Id" } }
function Get-ScheduledTask($TaskPath) {
    $trigger = [pscustomobject]@{ CimClass = [pscustomobject]@{ CimClassName = 'MSFT_TaskDailyTrigger' } }
    [pscustomobject]@{ TaskPath = '\Backups\'; TaskName = 'Nightly'; Description = 'Copies'; State = 'Ready'; Principal = [pscustomobject]@{ UserId = 'SYSTEM'; RunLevel = 'Highest' }
        Actions = @([pscustomobject]@{ Execute = 'robocopy'; Arguments = 'D:\ E:\' }); Triggers = @($trigger) }
}
function Get-ScheduledTaskInfo { process { [pscustomobject]@{ LastRunTime = [datetime]'2027-01-01T02:00:00Z'; LastTaskResult = 2147942402; NextRunTime = [datetime]'2027-01-02T02:00:00Z' } } }
function Start-ScheduledTask { process { if ($_.TaskName -ne 'Nightly') { throw 'another' } } }
function Get-WinEvent($LogName, $FilterXPath, $MaxEvents, $ListLog) {
    if ($ListLog) { [pscustomobject]@{ LogName = 'System'; RecordCount = 9 }; [pscustomobject]@{ LogName = 'Empty'; RecordCount = 0 }; return }
    if ($FilterXPath -like '*EventID=4*') { $e = New-Object Management.Automation.ErrorRecord ((New-Object Exception 'none'), 'NoMatchingEventsFound,Get', 'ObjectNotFound', $null); throw $e }
    for ($i = 1; $i -le [Math]::Min(150, $MaxEvents); $i++) {
        [pscustomobject]@{ RecordId = 1000 - $i; Message = $(if ($i -eq 2) { $null } else { "Event $i of $FilterXPath" }); ProviderName = 'disk'; Level = 2; Keywords = $(if ($i -eq 1) { 0x10000000000000 } else { 0 })
            TimeCreated = [datetime]'2027-01-01T10:00:00Z'; Id = 7; Properties = @([pscustomobject]@{ Value = 'D:' }, [pscustomobject]@{ Value = 3 }) }
    }
}
function Get-Service($Name) { [pscustomobject]@{ Name = $Name; Status = 'Stopped'; DependentServices = @() } }
function Start-Service($InputObject) { if ($InputObject.Name -ne 'Spooler') { throw 'another' } }
