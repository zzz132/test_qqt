[CmdletBinding()]
param([string] $TestRoot = '')
$ErrorActionPreference = 'Stop'
if (-not $TestRoot) {
    $TestRoot = Join-Path (Split-Path $PSScriptRoot -Parent) ('.cache\installer-test-' + [guid]::NewGuid().ToString('N'))
}
if (Test-Path -LiteralPath $TestRoot) { throw 'Choose a fresh test directory.' }
New-Item -ItemType Directory -Path $TestRoot | Out-Null
function Sha([string] $path) { (Get-FileHash -LiteralPath $path -Algorithm SHA256).Hash.ToLowerInvariant() }
function Scenario([string] $name, [string] $before, [string] $alternate, [bool] $reject, [bool] $escape = $false) {
    $root = Join-Path $TestRoot $name
    $client = Join-Path $root 'client'
    $package = Join-Path $root 'patch'
    New-Item -ItemType Directory -Path $client,(Join-Path $package 'payload') -Force | Out-Null
    Set-Content -LiteralPath (Join-Path $client 'Client.exe') -Value 'fixture-client' -Encoding ascii
    Set-Content -LiteralPath (Join-Path $client 'QQTSection.dll') -Value 'fixture-section' -Encoding ascii
    if ($before) { Set-Content -LiteralPath (Join-Path $client 'sample.dat') -Value $before -Encoding ascii }
    Set-Content -LiteralPath (Join-Path $package 'payload\sample.dat') -Value 'replacement' -Encoding ascii
    Set-Content -LiteralPath (Join-Path $root 'old.dat') -Value 'original' -Encoding ascii
    $item = [ordered]@{ path = if($escape){'../escape.dat'}else{'sample.dat'}; sha256 = Sha (Join-Path $package 'payload\sample.dat'); previous_sha256 = if($before){Sha (Join-Path $root 'old.dat')}else{$null} }
    if ($alternate) {
        Set-Content -LiteralPath (Join-Path $root 'alternate.dat') -Value $alternate -Encoding ascii
        $item.previous_sha256_alternates = @(Sha (Join-Path $root 'alternate.dat'))
    }
    $manifest = [ordered]@{ schema_version = 1; anchor = [ordered]@{ client_exe_sha256=Sha (Join-Path $client 'Client.exe'); qqtsection_sha256=Sha (Join-Path $client 'QQTSection.dll') }; files=@($item) }
    $manifest | ConvertTo-Json -Depth 5 | Set-Content -LiteralPath (Join-Path $package 'manifest.json') -Encoding utf8
    Copy-Item -LiteralPath (Join-Path $PSScriptRoot 'install-incremental-client-patch.ps1') -Destination (Join-Path $package 'install.ps1')
    $prior = if($before){Sha (Join-Path $client 'sample.dat')}else{$null}
    $failed = $false
    try { & (Join-Path $package 'install.ps1') -ClientRoot $client } catch { $failed=$true }
    if ($failed -ne $reject) { throw "Unexpected installer result: $name" }
    if ($reject) {
        if ($before -and (Sha (Join-Path $client 'sample.dat')) -ne $prior) { throw 'Rejected install changed original data.' }
        if (@(Get-ChildItem -LiteralPath $package -Directory -Filter 'backup-*').Count) { throw 'Rejected install reached mutation phase.' }
    } else {
        if ((Sha (Join-Path $client 'sample.dat')) -ne $item.sha256) { throw 'Installed data differs from payload.' }
        $backups = @(Get-ChildItem -LiteralPath $package -Directory -Filter 'backup-*')
        if ($before -and $prior -ne $item.sha256) {
            if (-not $backups.Count -or (Sha (Join-Path $backups[0].FullName 'sample.dat')) -ne $prior) { throw 'Backup differs from original data.' }
        }
        & (Join-Path $package 'install.ps1') -ClientRoot $client
        if (@(Get-ChildItem -LiteralPath $package -Directory -Filter 'backup-*').Count -ne $backups.Count) { throw 'Repeat install created an unnecessary backup.' }
    }
    Write-Host "PASS: $name"
}
Scenario 'verified-before' 'original' '' $false
Scenario 'verified-alternate' 'alternate' 'alternate' $false
Scenario 'new-file' '' '' $false
Scenario 'already-present' 'replacement' '' $false
Scenario 'unknown-before' 'user-modified' '' $true
Scenario 'path-escape' 'original' '' $true $true
$executableRoot = Join-Path $TestRoot 'executable-update'
$executableClient = Join-Path $executableRoot 'client'
$executablePackage = Join-Path $executableRoot 'patch'
New-Item -ItemType Directory -Path $executableClient,(Join-Path $executablePackage 'payload') -Force | Out-Null
Set-Content -LiteralPath (Join-Path $executableClient 'Client.exe') -Value 'before-executable' -Encoding ascii
Set-Content -LiteralPath (Join-Path $executableClient 'QQTSection.dll') -Value 'fixture-section' -Encoding ascii
Set-Content -LiteralPath (Join-Path $executablePackage 'payload\Client.exe') -Value 'after-executable' -Encoding ascii
$beforeExe = Sha (Join-Path $executableClient 'Client.exe')
$afterExe = Sha (Join-Path $executablePackage 'payload\Client.exe')
$exeManifest = [ordered]@{ schema_version=1; anchor=[ordered]@{client_exe_sha256=$beforeExe; client_exe_sha256_alternates=@($afterExe); qqtsection_sha256=Sha (Join-Path $executableClient 'QQTSection.dll')}; files=@([ordered]@{path='Client.exe'; sha256=$afterExe; previous_sha256=$beforeExe}) }
$exeManifest | ConvertTo-Json -Depth 5 | Set-Content -LiteralPath (Join-Path $executablePackage 'manifest.json') -Encoding utf8
Copy-Item -LiteralPath (Join-Path $PSScriptRoot 'install-incremental-client-patch.ps1') -Destination (Join-Path $executablePackage 'install.ps1')
& (Join-Path $executablePackage 'install.ps1') -ClientRoot $executableClient
& (Join-Path $executablePackage 'install.ps1') -ClientRoot $executableClient
$exeBackups = @(Get-ChildItem -LiteralPath $executablePackage -Directory -Filter 'backup-*')
if ($exeBackups.Count -ne 1 -or (Sha (Join-Path $exeBackups[0].FullName 'Client.exe')) -ne $beforeExe -or (Sha (Join-Path $executableClient 'Client.exe')) -ne $afterExe) { throw 'Executable repeat installation or baseline backup failed.' }
Set-Content -LiteralPath (Join-Path $executableClient 'Client.exe') -Value 'unknown-executable' -Encoding ascii
$unknownRejected = $false
try { & (Join-Path $executablePackage 'install.ps1') -ClientRoot $executableClient } catch { $unknownRejected = $true }
if (-not $unknownRejected -or @(Get-ChildItem -LiteralPath $executablePackage -Directory -Filter 'backup-*').Count -ne 1) { throw 'Unknown executable was not rejected before mutation.' }
Write-Host 'PASS: executable update, repeat installation, original backup and unknown executable rejection'
Write-Host 'PASS: installer baselines, missing/identical files, repeated install, backups, changed-file rejection and path containment'
