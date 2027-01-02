# Changes an account, a website or pool, or a virtual machine.
function Secret { if (-not $a.secret) { throw 'A password is needed' }; ConvertTo-SecureString -String $a.secret -AsPlainText -Force }
switch ($a.what) {
    'users' {
        if (Domain-Controller) { throw 'A domain controller has no accounts of its own: change those of the domain' }
        if ($a.action -eq 'create') {
            # Windows refuses a password that breaks its rules, and then
            # there is no account either.
            $u = New-LocalUser -Name $a.name -Password (Secret) -FullName ([string]$a.value) -ErrorAction Stop
            $users = Get-LocalGroup -SID 'S-1-5-32-545'
            Add-LocalGroupMember -Group $users -Member $u -ErrorAction Stop
            return @{}
        }
        $u = @(Get-LocalUser | Where-Object { $_.Name -eq $a.name })
        if ($a.action -in 'join', 'leave') {
            $g = @(Get-LocalGroup | Where-Object { $_.Name -eq $a.value })
            if (-not $g) { throw 'The computer has no such group' }
        }
        $admins = {
            $left = @(Get-LocalGroupMember -SID 'S-1-5-32-544' -ErrorAction Stop | Where-Object { $_.ObjectClass -eq 'User' -or [string]$_.SID -like 'S-1-5-21-*' } | ForEach-Object { [string]$_.SID })
            $on = @(Get-LocalUser | Where-Object { $_.Enabled -and $left -contains [string]$_.SID -and [string]$_.SID -ne [string]$u[0].SID })
            # Somebody of a domain counts too: their accounts are not local.
            $mine = @(Get-LocalUser | ForEach-Object { [string]$_.SID })
            if ($left -contains [string]$u[0].SID -and -not $on -and -not @($left | Where-Object { $mine -notcontains $_ })) { throw 'This is the last administrator of the computer' }
        }
        if ($a.action -ne 'leave' -and $a.action -ne 'join' -and -not $u) { throw 'The computer has no such account' }
        switch ($a.action) {
            'enable' { Enable-LocalUser -SID $u[0].SID -ErrorAction Stop }
            'disable' { & $admins; Disable-LocalUser -SID $u[0].SID -ErrorAction Stop }
            'delete' {
                if ([int64](([string]$u[0].SID -split '-')[-1]) -lt 1000) { throw 'Windows cannot delete its own accounts: turn it off instead' }
                & $admins
                Remove-LocalUser -SID $u[0].SID -ErrorAction Stop
            }
            'password' { Set-LocalUser -SID $u[0].SID -Password (Secret) -ErrorAction Stop }
            'unlock' { $x = [ADSI]"WinNT://$env:COMPUTERNAME/$($u[0].Name),user"; $x.InvokeSet('IsAccountLocked', $false); $x.CommitChanges() }
            # A name may also be one of the domain, such as CORP\ada.
            'join' { Add-LocalGroupMember -Group $g[0] -Member $a.name -ErrorAction Stop }
            'leave' { if ($u -and [string]$g[0].SID -eq 'S-1-5-32-544') { & $admins }; Remove-LocalGroupMember -Group $g[0] -Member $a.name -ErrorAction Stop }
        }
        return @{}
    }
    'iis' {
        Import-Module WebAdministration -ErrorAction Stop
        $kind, $name = $a.name -split ':', 2
        # By comparing: these commands read wildcards in a name.
        if ($kind -eq 'site') {
            $s = @(Get-Website | Where-Object { $_.name -eq $name })
            if (-not $s) { throw 'IIS has no such site' }
            $path = "IIS:\Sites\$([Management.Automation.WildcardPattern]::Escape($name))"
        }
        else {
            $s = @(Get-ChildItem -Path 'IIS:\AppPools' | Where-Object { $_.name -eq $name })
            if ($kind -ne 'pool' -or -not $s) { throw 'IIS has no such application pool' }
            $path = "IIS:\AppPools\$([Management.Automation.WildcardPattern]::Escape($name))"
        }
        if ($a.action -eq 'recycle' -and ($kind -ne 'pool' -or [string]$s[0].state -ne 'Started')) { throw 'Only an application pool that runs can be recycled' }
        switch ("$kind $($a.action)") {
            'site start' { $null = Start-WebItem -PSPath $path -ErrorAction Stop }
            'site stop' { $null = Stop-WebItem -PSPath $path -ErrorAction Stop }
            'pool start' { $null = Start-WebItem -PSPath $path -ErrorAction Stop }
            'pool stop' { $null = Stop-WebItem -PSPath $path -ErrorAction Stop }
            'pool recycle' { $null = Restart-WebItem -PSPath $path -ErrorAction Stop }
        }
        return @{}
    }
    'hyperv' {
        $v = Get-VM -Id ([guid]$a.name) -ErrorAction Stop
        switch ($a.action) {
            'start' { Start-VM -VM $v -ErrorAction Stop }
            'shutdown' { Stop-VM -VM $v -Force -ErrorAction Stop }
            'off' { Stop-VM -VM $v -TurnOff -Force -ErrorAction Stop }
            'restart' { Restart-VM -VM $v -Type Reboot -Force -ErrorAction Stop }
            'save' { Save-VM -VM $v -ErrorAction Stop }
            'pause' { Suspend-VM -VM $v -ErrorAction Stop }
            'resume' { Resume-VM -VM $v -ErrorAction Stop }
            'checkpoint' { Checkpoint-VM -VM $v -SnapshotName "WeManageIt $((Get-Date).ToString('yyyy-MM-dd HH:mm', [Globalization.CultureInfo]::InvariantCulture))" -ErrorAction Stop }
        }
        return @{}
    }
    'ad' {
        if (-not (Domain-Controller)) { throw 'This server is not a domain controller' }
        Import-Module ActiveDirectory -ErrorAction Stop
        $u = Get-ADUser -Identity $a.name -ErrorAction Stop
        if ([string]$u.SID -like '*-502') { throw 'The domain signs its tickets with this account: WeManageIt does not change it' }
        if ($a.action -eq 'disable' -and [string]$u.SID -like '*-500') { throw 'This is the built-in administrator of the domain' }
        switch ($a.action) {
            'enable' { Enable-ADAccount -Identity $u -ErrorAction Stop }
            'disable' { Disable-ADAccount -Identity $u -ErrorAction Stop }
            'unlock' { Unlock-ADAccount -Identity $u -ErrorAction Stop }
            'password' {
                Set-ADAccountPassword -Identity $u -Reset -NewPassword (Secret) -ErrorAction Stop
                try { Set-ADUser -Identity $u -ChangePasswordAtLogon $true -ErrorAction Stop } catch { throw 'The password is changed, but the person is not asked for a new one at the next sign-in' }
            }
            'join' { Add-ADGroupMember -Identity $a.value -Members $u -ErrorAction Stop }
            'leave' { Remove-ADGroupMember -Identity $a.value -Members $u -Confirm:$false -ErrorAction Stop }
        }
        return @{}
    }
}
throw 'The agent does not know this'
