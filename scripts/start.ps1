$ErrorActionPreference = 'Stop'
Set-Location (Join-Path $PSScriptRoot '..')
New-Item -ItemType Directory -Force -Path '.secrets' | Out-Null
if (-not (Test-Path -LiteralPath '.secrets/db_password')) {
    $secretBytes = New-Object byte[] 32
    $rng = [System.Security.Cryptography.RandomNumberGenerator]::Create()
    $rng.GetBytes($secretBytes)
    $rng.Dispose()
    $secretText = [BitConverter]::ToString($secretBytes).Replace('-', '').ToLowerInvariant()
    [System.IO.File]::WriteAllText((Join-Path (Get-Location) '.secrets/db_password'), $secretText)
}
docker compose up --build -d --wait
if ($LASTEXITCODE -ne 0) { throw 'Docker Compose startup failed' }
docker compose logs app
Write-Host 'Open http://localhost:8080 and use the setup token above.'
