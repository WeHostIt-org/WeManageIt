# Windows Update through its own agent (the Microsoft.Update COM objects):
# search, install and history.
$session = New-Object -ComObject Microsoft.Update.Session
$session.ClientApplicationID = 'WeManageIt Agent'

# What the usual answers mean, for people.
$meanings = @{
    '0x8024402C' = 'the update server was not found'; '0x80072EE2' = 'the update server did not answer'; '0x80072EFD' = 'the update server was not reached'
    '0x80072EE7' = 'the update server was not found'; '0x8024401C' = 'the update server took too long'; '0x80244022' = 'the update server is busy'
    '0x80070422' = 'the Windows Update service is disabled'; '0x8024001E' = 'the Windows Update service was stopping'; '0x80240016' = 'another installation is running'
    '0x80240438' = 'there is no way to the update server'; '0x80070070' = 'the disk is full'; '0x800F0922' = 'the system partition is too full, or the update was undone'
    '0x80073712' = 'Windows component files are damaged'; '0x800F081F' = 'Windows component files are missing'; '0x80240009' = 'another Windows Update action is running'
    '0x80070005' = 'Windows denied it'; '0x80070643' = 'its installer failed'; '0x8024000B' = 'it was cancelled'
}
function Meaning([int]$code) {
    $hex = '0x{0:X8}' -f $code
    $(if ($meanings[$hex]) { "$($meanings[$hex]) ($hex)" } else { $hex })
}
function Asked([scriptblock]$do) {
    try { & $do } catch {
        $e = $_.Exception
        while ($e.InnerException) { $e = $e.InnerException }
        throw "Windows Update: $(Meaning $e.HResult)"
    }
}

$security = '0fa1201d-4330-4fa8-8ae9-b877473b6441'
$critical = 'e6cf1350-c01b-414d-a61f-263d14d133b4'
$definitions = 'e0789628-ce08-4437-be74-2495b842f43b'
$upgrades = '3689bdc8-b205-4af4-8d4a-a63924c5e9d5'

# An update is named by its KB number, and told apart by its identity.
function Name-Of($u) { $kb = @($u.KBArticleIDs | ForEach-Object { [string]$_ } | Where-Object { $_ }); $(if ($kb.Count) { "KB$($kb[0])" } else { "WU-$($u.Identity.UpdateID)" }) }
function Identity-Of($u) { "$($u.Identity.UpdateID).$($u.Identity.RevisionNumber)".ToLowerInvariant() }
function Kinds-Of($u) { @($u.Categories | ForEach-Object { ([string]$_.CategoryID).ToLowerInvariant() }) }

function Find-Updates {
    $searcher = $session.CreateUpdateSearcher()
    $found = Asked { $searcher.Search("IsInstalled=0 and IsHidden=0 and Type='Software'") }
    if ($found.ResultCode -notin 2, 3) { throw 'Windows Update did not finish its search' }
    @($found.Updates | ForEach-Object { $_ })
}

switch ($a.action) {
    'search' {
        $list = @(); $left = @(); $waiting = $false
        foreach ($u in (Find-Updates)) {
            $kinds = Kinds-Of $u
            # Installed, and only waiting for its restart.
            if ($u.RebootRequired) { $waiting = $true; continue }
            # Antivirus definitions install by themselves several times a day.
            if ($kinds -contains $definitions) { continue }
            if ($kinds -contains $upgrades -or $u.BrowseOnly) { $left += [string]$u.Title; continue }
            $severity = [string]$u.MsrcSeverity
            $list += @{
                name = Name-Of $u; available = Identity-Of $u; title = [string]$u.Title
                security = [bool]($kinds -contains $security -or $kinds -contains $critical -or $severity)
                severity = $severity; sizeBytes = [long]$u.MaxDownloadSize
                restart = $(switch ([int]$u.InstallationBehavior.RebootBehavior) { 0 { 'never' } 1 { 'always' } default { 'maybe' } })
                cves = @($u.CveIDs | ForEach-Object { [string]$_ } | Where-Object { $_ })
                published = Stamp $u.LastDeploymentChangeTime; repository = [string](@($u.Categories | Where-Object { $_.Type -eq 'UpdateClassification' } | ForEach-Object { $_.Name }) | Select-Object -First 1)
            }
        }
        $policy = Update-Policy
        $info = Try-Read { (New-Object -ComObject Microsoft.Update.SystemInfo).RebootRequired }
        $why = @(Restart-Reasons)
        if (($waiting -or $info) -and $why -notcontains 'Windows Update') { $why += 'Windows Update' }
        @{ updates = @($list); leftOut = @($left); restartWhy = @($why); source = $(if ($policy.server) { "WSUS at $($policy.server)" } else { 'Windows Update' })
            system = ([string](Get-CimInstance Win32_OperatingSystem).Caption).Trim() }
    }
    'install' {
        $info = Try-Read { (New-Object -ComObject Microsoft.Update.SystemInfo).RebootRequired }
        if ($info) { throw 'The computer needs a restart before it installs anything else' }
        $offered = @(Find-Updates)
        $chosen = @(); $missing = @()
        foreach ($want in $a.updates) {
            $one = @($offered | Where-Object { (Name-Of $_) -eq $want.name -and (-not $want.identity -or (Identity-Of $_) -eq $want.identity) -and -not $_.RebootRequired })
            if ($one.Count) { $chosen += $one } else { $missing += $want.name }
        }
        if ($missing.Count) { throw "$($missing -join ', ') is no longer offered as it was reviewed. Check the updates again" }
        $failed = @(); $restart = $false; $n = 0
        foreach ($u in $chosen) {
            $n++
            $title = [string]$u.Title
            if (-not $u.EulaAccepted) { $u.AcceptEula() }
            $these = New-Object -ComObject Microsoft.Update.UpdateColl
            $null = $these.Add($u)
            if (-not $u.IsDownloaded) {
                Write-Host "Downloading $n of $($chosen.Count): $title"
                $downloader = $session.CreateUpdateDownloader()
                $downloader.Updates = $these
                $got = Asked { $downloader.Download() }
                if ($got.ResultCode -ne 2) {
                    $why = Meaning $got.GetUpdateResult(0).HResult
                    Write-Host "Not downloaded: $why"
                    $failed += "$(Name-Of $u): $why"
                    continue
                }
            }
            Write-Host "Installing $n of $($chosen.Count): $title"
            $installer = $session.CreateUpdateInstaller()
            if ($installer.IsBusy) { throw 'Windows is installing something else. Try again later' }
            $installer.Updates = $these
            $installer.AllowSourcePrompts = $false
            Try-Read { $installer.ForceQuiet = $true }
            $done = Asked { $installer.Install() }
            $one = $done.GetUpdateResult(0)
            if ($one.RebootRequired -or $done.RebootRequired) { $restart = $true }
            if ($one.ResultCode -eq 2) { Write-Host "Installed$(if ($one.RebootRequired) { ', and waits for a restart' })." }
            else { $why = Meaning $one.HResult; Write-Host "Failed: $why"; $failed += "$(Name-Of $u): $why" }
        }
        @{ failed = @($failed); restart = $restart }
    }
    'history' {
        $searcher = $session.CreateUpdateSearcher()
        $n = [int](Asked { $searcher.GetTotalHistoryCount() })
        $list = @()
        if ($n -gt 0) {
            $list = @($searcher.QueryHistory(0, [Math]::Min($n, 400)) | Where-Object { $_.Title -and [string]$_.Title -notmatch 'KB2267602|Security Intelligence' } | Select-Object -First 100 | ForEach-Object {
                    @{ title = [string]$_.Title; at = Stamp $_.Date; removed = ($_.Operation -eq 2); state = $(switch ([int]$_.ResultCode) { 2 { 'installed' } 3 { 'partly' } 1 { 'running' } 5 { 'cancelled' } default { 'failed' } })
                        why = $(if ($_.ResultCode -eq 4) { Meaning $_.HResult } else { '' }) }
                })
        }
        @{ history = @($list); policy = (Update-Policy) }
    }
    default { throw 'Unknown update action' }
}
