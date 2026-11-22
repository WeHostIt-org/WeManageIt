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
# The bundled runner's worker group token, which Core enrolls it with.
if (-not (Test-Path -LiteralPath '.secrets/runner_token')) {
    $tokenBytes = New-Object byte[] 24
    $rng = [System.Security.Cryptography.RandomNumberGenerator]::Create()
    $rng.GetBytes($tokenBytes)
    $rng.Dispose()
    $tokenText = 'wmw_' + [BitConverter]::ToString($tokenBytes).Replace('-', '').ToLowerInvariant()
    [System.IO.File]::WriteAllText((Join-Path (Get-Location) '.secrets/runner_token'), $tokenText)
}
docker compose pull
if ($LASTEXITCODE -ne 0) { throw 'Docker Compose pull failed; run docker login registry.wehostit.org first' }
docker compose up -d --wait
if ($LASTEXITCODE -ne 0) { throw 'Docker Compose startup failed' }
docker compose logs app
Write-Host 'Open https://localhost:9387 and use the setup token above.'
Write-Host 'Core serves HTTPS with its own certificate authority: download it in Settings > HTTPS'
Write-Host "and trust it on your devices once, or set TLS_ACME_DOMAINS for a certificate from Let's Encrypt."
