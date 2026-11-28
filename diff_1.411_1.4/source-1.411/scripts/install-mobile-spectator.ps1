[CmdletBinding()]
param(
    [Parameter(Mandatory=$true)][ValidateSet('Server','PC')][string]$Component,
    [Parameter(Mandatory=$true)][string]$TargetRoot,
    [Parameter(Mandatory=$true)][ValidatePattern('^[0-9a-fA-F]{64}$')][string]$ExpectedCurrentSHA256,
    [ValidateSet('Check','Install')][string]$Action='Check',
    [string]$PackageRoot=''
)
$ErrorActionPreference='Stop'
if (-not $PackageRoot) { $PackageRoot=$PSScriptRoot }
$root=(Resolve-Path -LiteralPath $TargetRoot).Path
$package=(Resolve-Path -LiteralPath $PackageRoot).Path
$manifest=Get-Content -LiteralPath (Join-Path $package 'manifest.json') -Raw -Encoding UTF8 | ConvertFrom-Json
function ChildPath([string]$relative) {
    $candidate=[IO.Path]::GetFullPath((Join-Path $root $relative))
    if (-not $candidate.StartsWith($root.TrimEnd('\')+'\',[StringComparison]::OrdinalIgnoreCase)) { throw 'Target path escapes selected installation.' }
    return $candidate
}
function Hash([string]$path) { return (Get-FileHash -LiteralPath $path -Algorithm SHA256).Hash.ToLowerInvariant() }
if ($Component -eq 'PC') {
    if (-not (Test-Path -LiteralPath (ChildPath 'Client.exe') -PathType Leaf)) { throw 'Choose the inner client folder containing Client.exe.' }
    $relative='qqtfeatures.pyd';$payload=Join-Path $package 'pc\qqtfeatures.pyd';$newHash=$manifest.pc_sha256
} else {
    $relative='runtime\bin\qqt-server-local.exe';$payload=Join-Path $package 'server\qqt-server-local.exe';$newHash=$manifest.server_sha256
}
$installed=ChildPath $relative
if ($Component -eq 'PC') { $supported=$manifest.supported_pc_sha256 } else { $supported=$manifest.supported_server_sha256 }
if ($ExpectedCurrentSHA256.ToLowerInvariant() -notin $supported) { throw 'This package does not support the reviewed baseline. Rebuild from its current source instead of downgrading it.' }
if ((Hash $installed) -ne $ExpectedCurrentSHA256.ToLowerInvariant()) { throw 'Installed version differs from the explicitly reviewed baseline; nothing was installed.' }
if ((Hash $payload) -ne $newHash) { throw 'Package payload checksum mismatch.' }
$changes=@($relative)
$configPath=$null;$configBytes=$null;$updatedConfig=$null;$databaseFiles=@()
if ($Component -eq 'Server') {
    $configPath=ChildPath 'configs\server-directory-local-ui.json'
    $configBytes=[IO.File]::ReadAllBytes($configPath)
    $settings=Get-Content -LiteralPath $configPath -Raw -Encoding UTF8 | ConvertFrom-Json
    $binding=[ordered]@{address='0.0.0.0:18444';certificate='../runtime/mobile-spectator/mobile-cert.pem';private_key='../runtime/mobile-spectator/mobile-key.pem'}
    if ($settings.PSObject.Properties.Name -contains 'mobile_spectator') { throw 'Mobile spectator is already configured. Keep its existing certificate/APK pairing and integrate deliberately.' }
    $settings | Add-Member -NotePropertyName mobile_spectator -NotePropertyValue $binding
    $updatedConfig=$settings | ConvertTo-Json -Depth 100
    $changes+=@('configs\server-directory-local-ui.json','runtime\mobile-spectator\mobile-cert.pem','runtime\mobile-spectator\mobile-key.pem')
    foreach ($name in @('mobile-cert.pem','mobile-key.pem')) {
        $source=Join-Path $package ('server\'+$name)
        if ((Hash $source) -ne $manifest.PSObject.Properties[($name.Replace('-','_').Replace('.','_')+'_sha256')].Value) { throw 'TLS payload checksum mismatch.' }
        if (Test-Path -LiteralPath (ChildPath ('runtime\mobile-spectator\'+$name))) { throw 'An existing mobile TLS file would be overwritten; no changes made.' }
    }
    if ($settings.database_path) {
        $db=[IO.Path]::GetFullPath((Join-Path (Split-Path $configPath -Parent) $settings.database_path))
        if (-not $db.StartsWith($root.TrimEnd('\')+'\',[StringComparison]::OrdinalIgnoreCase)) { throw 'External player database: use the established deployment workflow instead of this local installer.' }
        foreach ($file in @($db,($db+'-wal'),($db+'-shm'))) { if (Test-Path -LiteralPath $file -PathType Leaf) { $databaseFiles+=$file } }
    }
}
[PSCustomObject]@{Component=$Component;Action=$Action;Target=$root;Before=$ExpectedCurrentSHA256;After=$newHash;Changes=$changes;GameBuild='Build2 unchanged';Source=$manifest.source_revision}
if ($Action -eq 'Check') { return }

# The installer never kills/restarts a game or a public service. Refuse while
# any matching engine is running, including launch paths through junctions.
if (-not ('QqtMobileInstallPaths' -as [type])) {
    Add-Type -TypeDefinition @'
using System;
using System.IO;
using System.Text;
using System.Runtime.InteropServices;
public static class QqtMobileInstallPaths {
    [DllImport("kernel32.dll", CharSet=CharSet.Unicode)] static extern uint GetFinalPathNameByHandle(IntPtr h, StringBuilder b, uint n, uint flags);
    public static string Canonical(string path) {
        using(var stream=new FileStream(path,FileMode.Open,FileAccess.Read,FileShare.ReadWrite|FileShare.Delete)) {
            var b=new StringBuilder(32768);uint n=GetFinalPathNameByHandle(stream.SafeFileHandle.DangerousGetHandle(),b,(uint)b.Capacity,0);
            if(n==0||n>=b.Capacity)throw new IOException("Unable to verify process path");
            return b.ToString();
        }
    }
}
'@
}
$engine=if($Component -eq 'PC'){ChildPath 'Client.exe'}else{$installed}
$canonical=[QqtMobileInstallPaths]::Canonical($engine)
foreach ($running in Get-CimInstance Win32_Process | Where-Object {$_.Name -in @('Client.exe','qqt-server-local.exe','qqt-server.exe')}) {
    if (-not $running.ExecutablePath) { throw 'Cannot verify a running engine path. Run as administrator or stop it first.' }
    if ([QqtMobileInstallPaths]::Canonical($running.ExecutablePath) -eq $canonical) { throw 'Target engine is running; close it before installing this reviewed package.' }
}
$backup=ChildPath ('updates\mobile-spectator-15fps-backup-'+[DateTime]::UtcNow.ToString('yyyyMMdd-HHmmss-fff'))
New-Item -ItemType Directory -Force -Path $backup | Out-Null
foreach ($relativeChange in $changes) {
    $old=ChildPath $relativeChange
    if (Test-Path -LiteralPath $old -PathType Leaf) {
        $copy=Join-Path $backup $relativeChange;New-Item -ItemType Directory -Force -Path (Split-Path $copy -Parent) | Out-Null
        Copy-Item -LiteralPath $old -Destination $copy
        if ((Hash $old) -ne (Hash $copy)) { throw 'Backup verification failed; installation has not started.' }
    }
}
foreach ($file in $databaseFiles) {
    $dbBackup=Join-Path $backup ('database\'+[IO.Path]::GetFileName($file));New-Item -ItemType Directory -Force -Path (Split-Path $dbBackup -Parent) | Out-Null
    Copy-Item -LiteralPath $file -Destination $dbBackup
    if ((Hash $file) -ne (Hash $dbBackup)) { throw 'Player database backup verification failed.' }
}
try {
    # Check once again immediately before the first replacement.
    if ((Hash $installed) -ne $ExpectedCurrentSHA256.ToLowerInvariant()) { throw 'Installed engine changed during review.' }
    Copy-Item -LiteralPath $payload -Destination $installed -Force
    if ($Component -eq 'Server') {
        New-Item -ItemType Directory -Force -Path (ChildPath 'runtime\mobile-spectator') | Out-Null
        foreach ($name in @('mobile-cert.pem','mobile-key.pem')) { Copy-Item -LiteralPath (Join-Path $package ('server\'+$name)) -Destination (ChildPath ('runtime\mobile-spectator\'+$name)) }
        [IO.File]::WriteAllText($configPath,$updatedConfig,(New-Object Text.UTF8Encoding($false)))
    }
    if ((Hash $installed) -ne $newHash) { throw 'Installed payload did not match the package.' }
    [PSCustomObject]@{Installed=$true;Backup=$backup;Source=$manifest.source_revision;Target=$root} | ConvertTo-Json | Set-Content -LiteralPath (Join-Path $backup 'install-receipt.json') -Encoding UTF8
    Write-Output "Installed. Verified backup: $backup"
} catch {
    foreach ($relativeChange in $changes) {
        $copy=Join-Path $backup $relativeChange
        if (Test-Path -LiteralPath $copy -PathType Leaf) { Copy-Item -LiteralPath $copy -Destination (ChildPath $relativeChange) -Force }
        elseif ($relativeChange -like 'runtime\mobile-spectator\*') { Remove-Item -LiteralPath (ChildPath $relativeChange) -Force -ErrorAction SilentlyContinue }
    }
    throw
}
