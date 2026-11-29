# Checks that the desktop app exits after signing in with a web-view page
# open (Windows, debug builds). It signs in to a Core, or a stand-in that
# accepts the test session, with --test-core, opens the page, quits after
# -After seconds and fails if the process is still there -Grace seconds
# later (a debug build takes 2 to 5 s to end with a web view open: its
# browser processes close first). Run it again for each web-view page.
#
#   powershell -File desktop/tools/exit-check.ps1 -Exe target/debug/wemanageit-desktop.exe -Core http://127.0.0.1:5180
param(
  [Parameter(Mandatory = $true)][string]$Exe,
  [Parameter(Mandatory = $true)][string]$Core,
  [string]$Page = "/#Actions",
  [int]$After = 12,
  [int]$Grace = 10
)
$exe = (Resolve-Path $Exe).Path
$p = Start-Process -FilePath $exe -ArgumentList @('--test-core', $Core, '--web-page', "`"$Page`"", '--exit-after', "$After") -WorkingDirectory (Split-Path $exe) -PassThru
$deadline = (Get-Date).AddSeconds($After + $Grace)
while ((Get-Date) -lt $deadline) {
  Start-Sleep -Milliseconds 500
  if (-not (Get-CimInstance Win32_Process -Filter "ProcessId=$($p.Id)")) {
    Write-Output "exit ok: $Page (exit code $($p.ExitCode))"
    exit 0
  }
}
Write-Output "exit FAILED: $Page is still running $Grace s after it should have quit (pid $($p.Id))"
exit 1
