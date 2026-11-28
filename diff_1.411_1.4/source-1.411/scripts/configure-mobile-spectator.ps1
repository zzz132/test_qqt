# Requires Windows PowerShell 5.1 or PowerShell 7. Does not stop/start the game service.
[CmdletBinding()]
param(
    [Parameter(Mandatory=$true)][string]$ServerRoot,
    [ValidateSet('Check','Enable','Rollback')][string]$Action='Check',
    [string]$ConfigRelativePath='configs\server-directory-local-ui.json',
    [string]$PackageRoot='',
    [string]$RollbackReceipt='',
    [switch]$LoopbackOnly,
    [switch]$OpenFirewall
)
$ErrorActionPreference='Stop'
if (-not $PackageRoot) { $PackageRoot=$PSScriptRoot }
$root=(Resolve-Path -LiteralPath $ServerRoot).Path.TrimEnd('\')
$package=(Resolve-Path -LiteralPath $PackageRoot).Path
$utf8=New-Object Text.UTF8Encoding($false)
function Child([string]$relative) {
    $path=[IO.Path]::GetFullPath((Join-Path $root $relative))
    if (-not $path.StartsWith($root+'\',[StringComparison]::OrdinalIgnoreCase)) { throw 'Path leaves the selected server directory.' }
    $ancestor=Split-Path -Parent $path
    while ($ancestor.Length -ge $root.Length -and -not (Test-Path -LiteralPath $ancestor)) { $ancestor=Split-Path -Parent $ancestor }
    $cursor=Get-Item -LiteralPath $ancestor -ErrorAction SilentlyContinue
    while ($cursor -and $cursor.FullName.Length -ge $root.Length) {
        if ($cursor.Attributes -band [IO.FileAttributes]::ReparsePoint) { throw 'Server paths must not traverse junctions or symlinks.' }
        $cursor=$cursor.Parent
    }
    if ((Test-Path -LiteralPath $path) -and ((Get-Item -LiteralPath $path).Attributes -band [IO.FileAttributes]::ReparsePoint)) { throw 'Target is a junction or symlink.' }
    return $path
}
function Hash([string]$path) { return (Get-FileHash -LiteralPath $path -Algorithm SHA256).Hash.ToLowerInvariant() }
if (-not ('QqtMobileDeploymentPaths' -as [type])) {
    Add-Type -TypeDefinition @'
using System;
using System.IO;
using System.Text;
using System.Runtime.InteropServices;
public static class QqtMobileDeploymentPaths {
    [DllImport("kernel32.dll", CharSet=CharSet.Unicode)] static extern uint GetFinalPathNameByHandle(IntPtr handle,StringBuilder path,uint length,uint flags);
    public static string Canonical(string path) {
        using(var file=new FileStream(path,FileMode.Open,FileAccess.Read,FileShare.ReadWrite|FileShare.Delete)) {
            var result=new StringBuilder(32768);
            uint n=GetFinalPathNameByHandle(file.SafeFileHandle.DangerousGetHandle(),result,(uint)result.Capacity,0);
            if(n==0||n>=result.Capacity)throw new IOException("Unable to resolve server process path.");
            return result.ToString();
        }
    }
}
'@
}
function ProtectDirectory([string]$path) {
    $acl=New-Object Security.AccessControl.DirectorySecurity
    $acl.SetAccessRuleProtection($true,$false)
    $inherit=[Security.AccessControl.InheritanceFlags]'ContainerInherit,ObjectInherit'
    foreach ($sid in @([Security.Principal.WindowsIdentity]::GetCurrent().User,(New-Object Security.Principal.SecurityIdentifier('S-1-5-18')),(New-Object Security.Principal.SecurityIdentifier('S-1-5-32-544')))) {
        $rule=New-Object Security.AccessControl.FileSystemAccessRule($sid,[Security.AccessControl.FileSystemRights]::FullControl,$inherit,[Security.AccessControl.PropagationFlags]::None,[Security.AccessControl.AccessControlType]::Allow)
        $acl.AddAccessRule($rule)
    }
    Set-Acl -LiteralPath $path -AclObject $acl
}
if ($ConfigRelativePath -notmatch '^configs[\\/][^\\/]+\.json$') { throw 'Choose a JSON file directly inside the server configs directory.' }
$exe=Child 'runtime\bin\qqt-server-local.exe'
$configPath=Child $ConfigRelativePath
$manifest=Get-Content -LiteralPath (Join-Path $package 'android-spectator-admin.json') -Raw -Encoding UTF8 | ConvertFrom-Json
if ($manifest.schema -ne 'qqt-mobile-admin/v1' -or (Hash $exe) -notin @($manifest.supported_server_sha256)) { throw 'This package does not match the reviewed server binary; nothing changed.' }
$before=[IO.File]::ReadAllBytes($configPath)
$beforeHash=Hash $configPath
$config=Get-Content -LiteralPath $configPath -Raw -Encoding UTF8 | ConvertFrom-Json
$canonicalExe=[QqtMobileDeploymentPaths]::Canonical($exe)
$running=@(Get-CimInstance Win32_Process -Filter "Name='qqt-server-local.exe'" | Where-Object {
    if (-not $_.ExecutablePath) { throw 'Cannot verify a running server path; run as administrator.' }
    [QqtMobileDeploymentPaths]::Canonical($_.ExecutablePath).Equals($canonicalExe,[StringComparison]::OrdinalIgnoreCase)
})
$tlsRelative='runtime\mobile-spectator'
$certificate=Child ($tlsRelative+'\mobile-cert.pem')
$privateKey=Child ($tlsRelative+'\mobile-key.pem')
if ($LoopbackOnly -and $OpenFirewall) { throw 'Loopback verification must not open an inbound firewall rule.' }
$listenAddress=if ($LoopbackOnly) { '127.0.0.1:18444' } else { '0.0.0.0:18444' }
$desired=[ordered]@{address=$listenAddress;certificate='../runtime/mobile-spectator/mobile-cert.pem';private_key='../runtime/mobile-spectator/mobile-key.pem'}
$alreadyConfigured=$false
if ($config.PSObject.Properties.Name -contains 'mobile_spectator' -and $null -ne $config.mobile_spectator) {
    foreach ($name in $desired.Keys) { if ($config.mobile_spectator.$name -ne $desired[$name]) { throw 'An existing mobile spectator configuration uses another pairing or address. Integrate it without replacing its certificate.' } }
    $alreadyConfigured=$true
}
foreach ($name in @('mobile-cert.pem','mobile-key.pem')) {
    $source=Join-Path $package ('tls\'+$name)
    $expected=$manifest.tls_sha256.PSObject.Properties[$name].Value
    if (-not $expected -or (Hash $source) -ne $expected) { throw 'Paired TLS package checksum mismatch.' }
    $destination=Child ($tlsRelative+'\'+$name)
    if ((Test-Path -LiteralPath $destination) -and (Hash $destination) -ne $expected) { throw 'Another TLS file already exists; keep its APK pairing.' }
    if ($alreadyConfigured -and -not (Test-Path -LiteralPath $destination)) { throw 'Mobile configuration exists without its paired TLS file.' }
}
$check=[ordered]@{action=$Action;server_root=$root;server_sha256=(Hash $exe);configuration_sha256=$beforeHash;running_pids=@($running | ForEach-Object {$_.ProcessId});already_configured=$alreadyConfigured;port=18444;certificate_sha256_der=$manifest.certificate_sha256_der;database_changed=$false;server_binary_changed=$false;server_restarted=$false}
if ($Action -eq 'Check') { $check | ConvertTo-Json -Depth 6; return }
if ($running.Count) { throw 'Server is running. Apply during the agreed maintenance stop; this script never terminates players or restarts a server.' }
$firewallName='QQTang-Android-Spectator-18444'
if ($Action -eq 'Rollback') {
    if (-not $RollbackReceipt) { throw 'Specify the receipt created by Enable.' }
    $receiptPath=[IO.Path]::GetFullPath($RollbackReceipt)
    if (-not $receiptPath.StartsWith((Child 'updates\mobile-spectator')+'\',[StringComparison]::OrdinalIgnoreCase)) { throw 'Receipt must belong to this server mobile-spectator backup directory.' }
    $receipt=Get-Content -LiteralPath $receiptPath -Raw -Encoding UTF8 | ConvertFrom-Json
    if ($receipt.schema -ne 'qqt-mobile-enable/v1') { throw 'Unrecognized rollback receipt.' }
    if ($receipt.server_root -ne $root -or $receipt.config_relative -ne $ConfigRelativePath -or $beforeHash -ne $receipt.config_after_sha256) { throw 'Configuration changed since Enable; refusing to overwrite concurrent edits.' }
    $backup=Join-Path (Split-Path -Parent $receiptPath) 'configuration-before.json'
    if ((Hash $backup) -ne $receipt.config_before_sha256) { throw 'Rollback configuration checksum mismatch.' }
    $rollbackFirewallRule=$null
    if ($receipt.firewall_created) {
        $rollbackFirewallRule=Get-NetFirewallRule -Name $firewallName -ErrorAction SilentlyContinue
        if ($rollbackFirewallRule) {
            $filter=$rollbackFirewallRule | Get-NetFirewallPortFilter
            if ($filter.Protocol -ne 'TCP' -or $filter.LocalPort -ne '18444' -or $rollbackFirewallRule.Group -ne 'QQTang Android spectator') { throw 'Firewall rule changed; inspect it manually.' }
        }
    }
    $temp=$configPath+'.mobile-rollback-'+[guid]::NewGuid().ToString('N')
    [IO.File]::WriteAllBytes($temp,[IO.File]::ReadAllBytes($backup))
    if ((Hash $configPath) -ne $beforeHash) { Remove-Item -LiteralPath $temp; throw 'Concurrent configuration edit detected.' }
    [IO.File]::Replace($temp,$configPath,(Join-Path (Split-Path -Parent $receiptPath) ('configuration-after-rollback-'+[guid]::NewGuid().ToString('N')+'.json')))
    if ($rollbackFirewallRule) { $rollbackFirewallRule | Remove-NetFirewallRule }
    $check.configuration_sha256=Hash $configPath
    $check['rolled_back']=$true
    $check['tls_pair_retained']=$true
    $check | ConvertTo-Json -Depth 6
    return
}
if ($alreadyConfigured -and -not $OpenFirewall) { $check['no_changes']=$true; $check | ConvertTo-Json -Depth 6; return }
$backupDir=Child ('updates\mobile-spectator\'+[DateTime]::UtcNow.ToString('yyyyMMdd-HHmmss')+'-'+[guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $backupDir -Force | Out-Null
ProtectDirectory $backupDir
[IO.File]::WriteAllBytes((Join-Path $backupDir 'configuration-before.json'),$before)
$text=[IO.File]::ReadAllText($configPath)
if (-not $alreadyConfigured -and $config.PSObject.Properties.Name -contains 'mobile_spectator') { throw 'Remove the existing null mobile_spectator property deliberately before enabling.' }
$end=$text.LastIndexOf('}')
if ($end -lt 0) { throw 'Expected a JSON configuration object.' }
$comma=if (@($config.PSObject.Properties).Count) { ',' } else { '' }
$newText=if ($alreadyConfigured) { $text } else { $text.Substring(0,$end).TrimEnd()+$comma+"`r`n  `"mobile_spectator`": "+($desired | ConvertTo-Json -Compress)+"`r`n}"+$text.Substring($end+1) }
$newConfig=$newText | ConvertFrom-Json
if ($newConfig.mobile_spectator.address -ne $listenAddress) { throw 'Configuration preparation failed.' }
$created=New-Object 'Collections.Generic.List[string]'
$firewallCreated=$false
$applied=$false
$temp=$configPath+'.mobile-new-'+[guid]::NewGuid().ToString('N')
try {
    $tlsDir=Child $tlsRelative
    if (-not (Test-Path -LiteralPath $tlsDir)) { New-Item -ItemType Directory -Path $tlsDir | Out-Null; ProtectDirectory $tlsDir }
    foreach ($name in @('mobile-cert.pem','mobile-key.pem')) {
        $destination=Child ($tlsRelative+'\'+$name)
        if (-not (Test-Path -LiteralPath $destination)) {
            $stream=[IO.File]::Open($destination,[IO.FileMode]::CreateNew,[IO.FileAccess]::Write,[IO.FileShare]::None)
            try { $bytes=[IO.File]::ReadAllBytes((Join-Path $package ('tls\'+$name))); $stream.Write($bytes,0,$bytes.Length) } finally { $stream.Dispose() }
            $created.Add($destination)
        }
        if ((Hash $destination) -ne $manifest.tls_sha256.PSObject.Properties[$name].Value) { throw 'Installed TLS pairing checksum mismatch.' }
    }
    if ($OpenFirewall) {
        $rule=Get-NetFirewallRule -Name $firewallName -ErrorAction SilentlyContinue
        if ($rule) {
            $filter=$rule | Get-NetFirewallPortFilter
            if ($filter.Protocol -ne 'TCP' -or $filter.LocalPort -ne '18444' -or $rule.Action -ne 'Allow' -or $rule.Direction -ne 'Inbound' -or $rule.Enabled -ne 'True') { throw 'Existing firewall rule does not match the required inbound TCP permission.' }
        } else {
            New-NetFirewallRule -Name $firewallName -DisplayName 'QQ堂安卓旁观 TCP18444' -Group 'QQTang Android spectator' -Direction Inbound -Action Allow -Protocol TCP -LocalPort 18444 -Profile Any | Out-Null
            $firewallCreated=$true
        }
    }
    [IO.File]::WriteAllText($temp,$newText,$utf8)
    $plannedHash=Hash $temp
    $receipt=[ordered]@{schema='qqt-mobile-enable/v1';phase='prepared';server_root=$root;config_relative=$ConfigRelativePath;config_before_sha256=$beforeHash;config_after_sha256=$plannedHash;certificate_sha256_der=$manifest.certificate_sha256_der;firewall_created=$firewallCreated;database_changed=$false;server_binary_changed=$false;server_restarted=$false}
    $receiptFile=Join-Path $backupDir 'receipt.json'
    [IO.File]::WriteAllText($receiptFile,($receipt | ConvertTo-Json -Depth 6),$utf8)
    if ((Hash $configPath) -ne $beforeHash) { throw 'Concurrent configuration edit detected; nothing was replaced.' }
    [IO.File]::Replace($temp,$configPath,(Join-Path $backupDir 'configuration-replaced.json'))
    $applied=$true
    $receipt.phase='applied'
    [IO.File]::WriteAllText($receiptFile,($receipt | ConvertTo-Json -Depth 6),$utf8)
    $check['receipt']=$receiptFile
    $check['configuration_sha256']=Hash $configPath
    $check['configuration_enabled']=$true
    $check['start_required']=$true
    $check | ConvertTo-Json -Depth 6
} finally {
    if (Test-Path -LiteralPath $temp) { Remove-Item -LiteralPath $temp }
    if (-not $applied) {
        foreach ($path in $created) { Remove-Item -LiteralPath $path }
        if ($firewallCreated) { Remove-NetFirewallRule -Name $firewallName }
    }
}
