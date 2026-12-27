# Adds a folder to, or removes it from, the PATH in the registry, for
# project.nsi (NSIS strings are cut at 1024 characters, which would cut a
# long PATH short). The folder comes in $env:MORAINA_PATH_DIR, so that no
# quoting is needed on the command line.
#
#   -Action add     appends the folder unless PATH has it: exit 0 added, 2 there
#   -Action remove  removes every entry naming the folder: exit 0 removed, 2 none
#   -Scope user     HKCU\Environment
#   -Scope machine  HKLM\...\Session Manager\Environment (needs administrator)
#
# The value is read without expanding %VARIABLES% and written back with
# its kind (REG_EXPAND_SZ stays REG_EXPAND_SZ); other entries are kept as
# they are (empty ones are dropped). Exit 1 on errors. The caller
# broadcasts WM_SETTINGCHANGE. -Test <PATH> prints the new value for that
# PATH instead of touching the registry.
param(
    [Parameter(Mandatory = $true)][ValidateSet('add', 'remove')][string]$Action,
    [Parameter(Mandatory = $true)][ValidateSet('user', 'machine')][string]$Scope,
    [string]$Test
)
$ErrorActionPreference = 'Stop'
try {
    $dir = $env:MORAINA_PATH_DIR
    if ([string]::IsNullOrWhiteSpace($dir)) { exit 1 }
    $dir = $dir.Trim().TrimEnd('\')

    $key = $null
    if ($PSBoundParameters.ContainsKey('Test')) {
        $old = $Test
    } elseif ($Scope -eq 'user') {
        $key = [Microsoft.Win32.Registry]::CurrentUser.OpenSubKey('Environment', $true)
    } else {
        $key = [Microsoft.Win32.Registry]::LocalMachine.OpenSubKey(
            'SYSTEM\CurrentControlSet\Control\Session Manager\Environment', $true)
    }
    $kind = [Microsoft.Win32.RegistryValueKind]::ExpandString
    if ($null -ne $key) {
        $old = [string]$key.GetValue('Path', '', [Microsoft.Win32.RegistryValueOptions]::DoNotExpandEnvironmentNames)
    } elseif (-not $PSBoundParameters.ContainsKey('Test')) {
        exit 1
    }
    if ($null -ne $key -and $key.GetValueNames() -contains 'Path') {
        $kind = $key.GetValueKind('Path')
        if ($kind -ne [Microsoft.Win32.RegistryValueKind]::String) {
            $kind = [Microsoft.Win32.RegistryValueKind]::ExpandString
        }
    }

    # names: an entry names the folder, written as it is or with variables
    # (%LOCALAPPDATA%\Programs\Moraina), with or without a trailing \.
    function names([string]$entry) {
        $e = $entry.Trim().Trim('"').TrimEnd('\')
        if ($e -eq '') { return $false }
        if ([string]::Equals($e, $dir, [StringComparison]::OrdinalIgnoreCase)) { return $true }
        $x = [Environment]::ExpandEnvironmentVariables($e).TrimEnd('\')
        return [string]::Equals($x, $dir, [StringComparison]::OrdinalIgnoreCase)
    }

    $entries = @($old -split ';')
    $ours = @($entries | Where-Object { names $_ })

    if ($Action -eq 'add') {
        if ($ours.Count -gt 0) { exit 2 }
        $kept = @($entries | Where-Object { $_.Trim() -ne '' })
        $new = (@($kept) + $dir) -join ';'
    } else {
        if ($ours.Count -eq 0) { exit 2 }
        $new = (@($entries | Where-Object { $_.Trim() -ne '' -and -not (names $_) })) -join ';'
    }
    if ($null -eq $key) { Write-Output $new; exit 0 }
    $key.SetValue('Path', $new, $kind)
    $key.Close()
    exit 0
} catch {
    Write-Output $_.Exception.Message
    exit 1
}
