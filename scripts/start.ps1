$ErrorActionPreference = 'Stop'
Set-Location (Join-Path $PSScriptRoot '..')
New-Item -ItemType Directory -Force -Path '.secrets' | Out-Null
foreach ($secret in 'db_password', 'valkey_password') {
    if (-not (Test-Path -LiteralPath ".secrets/$secret")) {
        $secretBytes = New-Object byte[] 32
        $rng = [System.Security.Cryptography.RandomNumberGenerator]::Create()
        $rng.GetBytes($secretBytes)
        $rng.Dispose()
        $secretText = [BitConverter]::ToString($secretBytes).Replace('-', '').ToLowerInvariant()
        [System.IO.File]::WriteAllText((Join-Path (Get-Location) ".secrets/$secret"), $secretText)
    }
}
# compose.yaml names no registry: .env does.
$named = $env:WMI_REGISTRY -or ((Test-Path -LiteralPath '.env') -and (Select-String -LiteralPath '.env' -Pattern '^WMI_REGISTRY=.' -Quiet))
if (-not $named) { throw 'Set WMI_REGISTRY in a .env file here to the registry that publishes WeManageIt (see compose.yaml)' }
docker compose pull
if ($LASTEXITCODE -ne 0) { throw 'Docker Compose pull failed; if the registry is private, run docker login first' }
docker compose up -d --wait
if ($LASTEXITCODE -ne 0) { throw 'Docker Compose startup failed' }
docker compose logs app
Write-Host 'Open https://localhost:9387 and use the setup token above.'
Write-Host 'Core serves HTTPS with its own certificate authority: download it in Settings > HTTPS'
Write-Host "and trust it on your devices once, or set TLS_ACME_DOMAINS for a certificate from Let's Encrypt."
