# What takes minutes: roles, newer programs and copies of a database.
switch ($a.what) {
    'roles' {
        $f = @(Get-WindowsFeature | Where-Object { $_.Name -eq $a.name })
        if (-not $f) { throw 'Windows has no such role or feature' }
        if ($a.action -eq 'install') {
            Write-Host "Installing $($f[0].DisplayName)"
            $r = Install-WindowsFeature -Name $a.name -IncludeManagementTools -ErrorAction Stop
        }
        else {
            if ($a.name -eq 'AD-Domain-Services' -and (Domain-Controller)) { throw 'This server is a domain controller: demote it first' }
            Write-Host "Removing $($f[0].DisplayName)"
            $r = Uninstall-WindowsFeature -Name $a.name -ErrorAction Stop
        }
        if (-not $r.Success) { throw "Windows did not finish: $($r.ExitCode)" }
        return @{ text = $(if ([string]$r.RestartNeeded -eq 'Yes') { 'The computer must restart to finish' } else { '' }) }
    }
    'programs' {
        $from, $id = $a.name -split ':', 2
        # Both programs would read such a name as an option or a list.
        if ($id -notmatch '^[A-Za-z0-9][A-Za-z0-9._+-]*$') { throw 'This is not the ID of a program' }
        Write-Host "Updating $id"
        if ($from -eq 'winget') {
            $path = Winget-Path
            if (-not $path) { throw 'This computer has no winget' }
            $said = @(Run-Program $path @('upgrade', '--id', $id, '--exact', '--source', 'winget', '--silent', '--accept-package-agreements', '--accept-source-agreements', '--disable-interactivity'))
            $restart = @(-1978334967, -1978334966)
        }
        elseif ($from -eq 'chocolatey') {
            $path = Choco-Path
            if (-not $path) { throw 'This computer has no Chocolatey' }
            $said = @(Run-Program $path @('upgrade', $id, '--yes', '--no-progress', '--limit-output', '--no-color'))
            $restart = @(1641, 3010)
        }
        else { throw 'The agent does not know this' }
        $code = $global:LASTEXITCODE
        if ($restart -contains $code) { return @{ text = 'The computer must restart to finish' } }
        if ($code -ne 0) {
            $last = @($said | ForEach-Object { ([string]$_).Trim() } | Where-Object { $_ -match '\w' }) | Select-Object -Last 1
            throw "The program was not updated ($code): $last"
        }
        return @{ text = '' }
    }
    'sql' {
        $instance, $db = $a.name -split '/', 2
        if (@(Sql-Instances) -notcontains $instance) { throw 'The server has no such SQL Server instance' }
        $known = @(Ask-Sql $instance 'SELECT name, state_desc AS state FROM sys.databases' | Where-Object { $_.name -eq $db })
        if (-not $known) { throw 'SQL Server has no such database' }
        if ($db -eq 'tempdb') { throw 'SQL Server makes tempdb again at each start: it cannot be copied' }
        $id = Reg 'HKEY_LOCAL_MACHINE\SOFTWARE\Microsoft\Microsoft SQL Server\Instance Names\SQL' $instance
        $folder = [string](Reg "HKEY_LOCAL_MACHINE\SOFTWARE\Microsoft\Microsoft SQL Server\$id\MSSQLServer" 'BackupDirectory')
        if (-not $folder) { throw 'SQL Server does not say where its backups go' }
        # One file for each database, which a backup policy keeps the older
        # versions of. The last good one stays until the new one is checked.
        $safe = $db -replace '[^A-Za-z0-9.-]', '_'
        if ($safe -cne $db) {
            # Two names may come out the same.
            $hash = [Security.Cryptography.SHA256]::Create().ComputeHash([Text.Encoding]::UTF8.GetBytes($db))
            $safe += '-' + (-join ($hash[0..3] | ForEach-Object { $_.ToString('x2') }))
        }
        $file = Join-Path $folder "WeManageIt-$safe.bak"
        $to = ($file + '.new').Replace("'", "''")
        Write-Host "Backing up $db"
        $null = Ask-Sql $instance ("BACKUP DATABASE [" + $db.Replace(']', ']]') + "] TO DISK = N'$to' WITH COPY_ONLY, CHECKSUM, FORMAT, INIT") 7000
        Write-Host "Checking the copy of $db"
        $null = Ask-Sql $instance "RESTORE VERIFYONLY FROM DISK = N'$to' WITH CHECKSUM" 7000
        Move-Item -LiteralPath ($file + '.new') -Destination $file -Force -ErrorAction Stop
        return @{ text = "Saved as $file" }
    }
}
throw 'The agent does not know this'
