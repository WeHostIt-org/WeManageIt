# Restarts the computer in a while, planned, for its operating system.
& "$env:SystemRoot\System32\shutdown.exe" /r /t ([int]$a.seconds) /d p:2:17 /c ([string]$a.message) | Out-Null
if ($LASTEXITCODE -eq 1190) { throw 'A restart is already planned' }
if ($LASTEXITCODE -ne 0) { throw "Windows did not take the restart ($LASTEXITCODE)" }
@{}
