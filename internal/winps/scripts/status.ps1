# When the computer started and whether it needs a restart.
$os = Get-CimInstance Win32_OperatingSystem
@{ kernel = [string]$os.Version; bootTime = Stamp $os.LastBootUpTime; restartWhy = @(Restart-Reasons) }
