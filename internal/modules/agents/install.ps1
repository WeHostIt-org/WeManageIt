# WeManageIt agent installer for Windows 10, 11 and Windows Server 2019 and
# newer. Core serves this script at /agent/v1/install.ps1; Connect
# Environment in Core gives the command that runs it, with Core's address
# and a single-use onboarding key in $env:WMI_ONBOARDING_KEY.
#
# It downloads the agent from Core, checks it against the signed release, and
# runs "wemanageit-agent.exe service", which does the rest.
#
#   --core URL       Core's HTTPS address (required)
#   --name NAME      server name in Core (default: this computer's name)
#   --ca-sha256 HASH the SHA-256 digest of Core's certificate authority, when
#                    Windows does not trust Core's certificate
#   --update-options change the options of an agent that is installed, to
#                    exactly the ones given
#   --uninstall      remove the agent; its data is kept
#   --insecure-skip-signature
#                    when Core has no signed release (a development build),
#                    check the agent only against the checksums this script
#                    carries
# Everything else goes to the agent's installer. See docs/AGENT-SETUP.md.
#
# It works in Windows PowerShell 5.1, which every supported Windows has, and
# is plain ASCII, because 5.1 reads other text by the computer's language.
& {
    $ErrorActionPreference = 'Stop'
    $ProgressPreference = 'SilentlyContinue'

    # The WeManageIt release signing key; Core puts a fork's own here.
    $releaseKey = '-----BEGIN PUBLIC KEY-----
MFkwEwYHKoZIzj0CAQYIKoZIzj0DAQcDQgAExFd0/dMt93mwN2Vbab0QzHgeKT/0
YOy6MUiKVs75lsF+XgQ/Q96KEzsB1zQM2JGtv2X5F9h4EqYBrGa0odKNqQ==
-----END PUBLIC KEY-----'
    # The checksums of the agents Core has; Core fills them in.
    $checksums = @{}

    function Say([string]$text) { Write-Host "==> $text" }

    function Get-Sha256([byte[]]$bytes) {
        $sha = [Security.Cryptography.SHA256]::Create()
        try { -join ($sha.ComputeHash($bytes) | ForEach-Object { $_.ToString('x2') }) } finally { $sha.Dispose() }
    }

    # Reads one DER integer at $at as 32 bytes; returns them and what follows.
    function Read-DerInteger([byte[]]$der, [int]$at) {
        if ($at + 2 -gt $der.Length -or $der[$at] -ne 2) { throw 'The release signature is not valid' }
        $length = [int]$der[$at + 1]
        $start = $at + 2
        $next = $start + $length
        if ($length -lt 1 -or $length -gt 33 -or $next -gt $der.Length) { throw 'The release signature is not valid' }
        while ($length -gt 32) {
            if ($der[$start] -ne 0) { throw 'The release signature is not valid' }
            $start++; $length--
        }
        $out = New-Object byte[] 32
        [Array]::Copy($der, $start, $out, 32 - $length, $length)
        return @{ Value = $out; Next = $next }
    }

    # Checks an ECDSA P-256 signature (DER) over the SHA-256 of $data.
    function Test-Signature([byte[]]$data, [byte[]]$der, [string]$pem) {
        $spki = [Convert]::FromBase64String(($pem -replace '-----[A-Z ]+-----', '' -replace '\s', ''))
        # A P-256 key is a fixed 27 bytes, then its two 32-byte coordinates.
        $prefix = '3059301306072a8648ce3d020106082a8648ce3d03010703420004'
        $head = if ($spki.Length -eq 91) { -join ($spki[0..26] | ForEach-Object { $_.ToString('x2') }) } else { '' }
        if ($head -ne $prefix) { throw 'The release key is not an ECDSA P-256 key, which is the only kind this installer can check' }
        # Nested structures are copies in PowerShell: fill each, then assign.
        $point = New-Object Security.Cryptography.ECPoint
        $point.X = [byte[]]$spki[27..58]
        $point.Y = [byte[]]$spki[59..90]
        $parameters = New-Object Security.Cryptography.ECParameters
        $parameters.Curve = [Security.Cryptography.ECCurve]::CreateFromFriendlyName('nistP256')
        $parameters.Q = $point
        if ($der.Length -lt 8 -or $der[0] -ne 0x30 -or $der[1] -ne $der.Length - 2) { return $false }
        $r = Read-DerInteger $der 2
        $s = Read-DerInteger $der $r.Next
        if ($s.Next -ne $der.Length) { return $false }
        $ecdsa = [Security.Cryptography.ECDsa]::Create($parameters)
        try {
            return $ecdsa.VerifyData($data, [byte[]]($r.Value + $s.Value), [Security.Cryptography.HashAlgorithmName]::SHA256)
        } finally { $ecdsa.Dispose() }
    }

    # Options for this script; the rest is for the agent's installer.
    $core = ''; $caHash = ''; $mode = 'install'; $skip = $false; $pass = @()
    for ($i = 0; $i -lt $args.Count; $i++) {
        $a = [string]$args[$i]
        switch ($a) {
            '--core' { $i++; $core = ([string]$args[$i]).TrimEnd('/') }
            '--ca-sha256' { $i++; $caHash = ([string]$args[$i]).ToLowerInvariant() }
            '--update-options' { $mode = 'options' }
            '--uninstall' { $mode = 'uninstall' }
            '--insecure-skip-signature' { $skip = $true }
            default { $pass += $a }
        }
    }
    $key = $env:WMI_ONBOARDING_KEY
    Remove-Item Env:WMI_ONBOARDING_KEY -ErrorAction SilentlyContinue

    $identity = [Security.Principal.WindowsIdentity]::GetCurrent()
    if (-not (New-Object Security.Principal.WindowsPrincipal $identity).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) {
        throw 'Open PowerShell with Run as administrator, and run the command there.'
    }
    if ([Environment]::OSVersion.Version.Build -lt 17763) {
        throw 'The agent needs Windows 10 version 1809, Windows Server 2019, or newer.'
    }
    $installed = Join-Path ([Environment]::GetFolderPath('ProgramFiles')) 'WeManageIt Agent\wemanageit-agent.exe'
    if ($mode -ne 'install') {
        if (-not (Test-Path -LiteralPath $installed)) { throw 'The agent is not installed on this computer.' }
        if ($mode -eq 'options') { & $installed service options @pass } else { & $installed service uninstall }
        if ($LASTEXITCODE -ne 0) { throw 'The agent was not changed. The reason is above.' }
        if ($mode -eq 'uninstall') { Remove-Item -Recurse -Force -LiteralPath (Split-Path $installed) -ErrorAction SilentlyContinue }
        return
    }
    if ($core -notmatch '^https://[^/\s]+$') { throw '--core must be an https address such as https://core.example.org' }
    if (-not $key) { throw 'The onboarding key is missing. Use the whole command from Connect Environment in Core.' }

    $arch = switch ([string][Runtime.InteropServices.RuntimeInformation]::OSArchitecture) { 'X64' { 'amd64' } 'Arm64' { 'arm64' } default { throw "There is no agent for $_ computers." } }
    $platform = "windows-$arch"

    # Only administrators may write here, so nobody can swap the agent
    # between its check and its start.
    $work = Join-Path ([Environment]::GetFolderPath('Windows')) ('Temp\wemanageit-' + [Guid]::NewGuid().ToString('N'))
    $acl = New-Object Security.AccessControl.DirectorySecurity
    $acl.SetSecurityDescriptorSddlForm('O:BAD:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)')
    New-Item -ItemType Directory -Path $work | Out-Null
    Set-Acl -LiteralPath $work -AclObject $acl
    if (@(Get-ChildItem -Force -LiteralPath $work).Count -ne 0) { throw 'The temporary folder is not empty.' }

    # curl.exe is part of every supported Windows. With Core's own authority
    # Windows cannot verify the connection, so what is downloaded is checked
    # instead: the authority by its digest in the command, the agent by the
    # release signature or this script's checksums, which the command's
    # digest of this script covers.
    function Get-FromCore([string]$path, [string]$file) {
        $options = @('-fsSL', '--retry', '3', '-o', $file)
        if ($caHash) { $options += '-k' }
        & "$env:SystemRoot\System32\curl.exe" @options "$core$path"
        return $LASTEXITCODE -eq 0
    }

    try {
        if ($caHash) {
            $ca = Join-Path $work 'core-ca.pem'
            if (-not (Get-FromCore '/agent/v1/ca.pem' $ca)) { throw "Core's certificate authority could not be downloaded from $core." }
            if ((Get-Sha256 ([IO.File]::ReadAllBytes($ca))) -ne $caHash) { throw "Core's certificate authority is not the one this command names. Nothing was installed." }
            $pass += @('--ca-file', $ca)
        }
        Say "Downloading the agent for $platform from $core"
        $agent = Join-Path $work 'wemanageit-agent.exe'
        if (-not (Get-FromCore "/agent/v1/download/$platform" $agent)) { throw 'The agent could not be downloaded from Core.' }
        $got = Get-Sha256 ([IO.File]::ReadAllBytes($agent))

        $manifestFile = Join-Path $work 'manifest.json'
        $signatureFile = Join-Path $work 'manifest.sig'
        $signed = (Get-FromCore '/agent/v1/download/manifest.json' $manifestFile) -and (Get-FromCore '/agent/v1/download/manifest.sig' $signatureFile)
        if ($signed) {
            $raw = [IO.File]::ReadAllBytes($manifestFile)
            $signature = [Convert]::FromBase64String(([IO.File]::ReadAllText($signatureFile) -replace '\s', ''))
            if (-not (Test-Signature $raw $signature $releaseKey)) { throw 'The release Core serves is not signed with the WeManageIt release key. Nothing was installed.' }
            $manifest = [Text.Encoding]::UTF8.GetString($raw) | ConvertFrom-Json
            $want = [string]$manifest.binaries.$platform
            if (-not $want) { throw "The signed release $($manifest.version) names no agent for $platform. Nothing was installed." }
            if ($want -ne "sha256:$got") { throw "The downloaded agent is not the one release $($manifest.version) signed. Nothing was installed." }
            Say "The agent matches the signed release $($manifest.version)"
        } elseif ($skip) {
            if (-not $checksums[$platform] -or $checksums[$platform] -ne $got) { throw "The downloaded agent does not match Core's checksum. Nothing was installed." }
            Write-Warning "The agent was checked only against Core's checksum (--insecure-skip-signature)."
        } else {
            throw 'Core serves no signed release (a development build, or Core has not found its release yet), so nothing was installed. --insecure-skip-signature checks the agent only against Core''s checksum (not recommended).'
        }

        $env:WMI_ONBOARDING_KEY = $key
        try { & $agent service install --core $core @pass } finally { Remove-Item Env:WMI_ONBOARDING_KEY -ErrorAction SilentlyContinue }
        if ($LASTEXITCODE -ne 0) { throw 'The agent was not installed. The reason is above.' }
    } finally {
        Remove-Item -Recurse -Force -LiteralPath $work -ErrorAction SilentlyContinue
    }
} @args
