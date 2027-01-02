# Stand-ins for the Windows Update Agent, with three updates on offer.
function Get-Service { }
function Get-Item { throw 'none' }
function Collection($name, $type, $id) { [pscustomobject]@{ Name = $name; Type = $type; CategoryID = $id } }
function Update($kb, $id, $title, $category, $more) {
    $u = [pscustomobject]@{ KBArticleIDs = @($kb); Identity = [pscustomobject]@{ UpdateID = $id; RevisionNumber = 201 }; Title = $title; Categories = @($category); RebootRequired = $false
        BrowseOnly = $false; MsrcSeverity = ''; MaxDownloadSize = 1048576; InstallationBehavior = [pscustomobject]@{ RebootBehavior = 2 }; CveIDs = @(); LastDeploymentChangeTime = [datetime]'2026-12-08T00:00:00Z'
        EulaAccepted = $true; IsDownloaded = $false }
    foreach ($k in $more.Keys) { $u.$k = $more[$k] }
    $u
}
$secure = Collection 'Security Updates' 'UpdateClassification' '0FA1201D-4330-4FA8-8AE9-B877473B6441'
$script:offered = @(
    (Update '5091234' 'AAAAAAAA-0000-4000-8000-000000000001' '2026-12 Cumulative Update (KB5091234)' $secure @{ MsrcSeverity = 'Critical'; CveIDs = @('CVE-2026-90111') }),
    (Update '890830' 'AAAAAAAA-0000-4000-8000-000000000002' 'Malicious Software Removal Tool' (Collection 'Update Rollups' 'UpdateClassification' '28BC880E-0592-4CBF-8F95-C79B17911D5F') @{}),
    (Update '5050505' 'AAAAAAAA-0000-4000-8000-000000000003' 'Feature update to Windows 11, version 26H2' (Collection 'Upgrades' 'UpdateClassification' '3689BDC8-B205-4AF4-8D4A-A63924C5E9D5') @{}),
    (Update '2267602' 'AAAAAAAA-0000-4000-8000-000000000004' 'Security Intelligence Update' (Collection 'Definition Updates' 'UpdateClassification' 'E0789628-CE08-4437-BE74-2495B842F43B') @{})
)
function Method($o, $name, $do) { $o | Add-Member -MemberType ScriptMethod -Name $name -Value $do }
function New-Object($TypeName, $ComObject) {
    if (-not $ComObject) { return Microsoft.PowerShell.Utility\New-Object $TypeName }
    $o = [pscustomobject]@{ ClientApplicationID = ''; RebootRequired = $false; Updates = $null; IsBusy = $false; AllowSourcePrompts = $true; ForceQuiet = $false }
    if ($ComObject -eq 'Microsoft.Update.UpdateColl') {
        $list = Microsoft.PowerShell.Utility\New-Object Collections.ArrayList
        return , $list
    }
    Method $o 'CreateUpdateSearcher' { $this }
    Method $o 'CreateUpdateDownloader' { $this }
    Method $o 'CreateUpdateInstaller' { $this }
    Method $o 'Search' { [pscustomobject]@{ ResultCode = 2; Updates = $script:offered } }
    Method $o 'GetTotalHistoryCount' { 1 }
    Method $o 'QueryHistory' { [pscustomobject]@{ Title = 'KB5089712'; Date = [datetime]'2026-11-16T10:00:00Z'; Operation = 1; ResultCode = 4; HResult = -2145124329 } }
    $result = {
        $r = [pscustomobject]@{ ResultCode = 2; HResult = 0; RebootRequired = $true }
        Method $r 'GetUpdateResult' { $this }
        $r
    }
    Method $o 'Download' $result
    Method $o 'Install' {
        $r = [pscustomobject]@{ ResultCode = 2; HResult = 0; RebootRequired = $true }
        if ($this.Updates[0].KBArticleIDs[0] -eq '890830') { $r.ResultCode = 4; $r.HResult = -2147023293; $r.RebootRequired = $false }
        Method $r 'GetUpdateResult' { $this }
        $r
    }
    $o
}
