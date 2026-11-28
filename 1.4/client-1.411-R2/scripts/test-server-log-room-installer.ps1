param([Parameter(Mandatory=$true)][string]$SourceScript, [Parameter(Mandatory=$true)][string]$OutputDirectory)
$ErrorActionPreference = 'Stop'
$qaRoot = [IO.Path]::GetFullPath($OutputDirectory)
if (Test-Path -LiteralPath $qaRoot) { throw 'Choose a new isolated QA directory.' }
New-Item -ItemType Directory -Path $qaRoot | Out-Null
$package = Join-Path $qaRoot 'package'
New-Item -ItemType Directory -Path (Join-Path $package 'payload') | Out-Null
$installer = Join-Path $package 'install.ps1'
Copy-Item -LiteralPath $SourceScript -Destination $installer
$payload = Join-Path $package 'payload\qqt-server-local.exe'
[IO.File]::WriteAllText($payload, 'synthetic-update-binary')
function Hash([string]$path) { (Get-FileHash -LiteralPath $path -Algorithm SHA256).Hash.ToLowerInvariant() }
@{schema_version=1;source_revision='test-only';server_sha256=Hash $payload} | ConvertTo-Json | Set-Content -LiteralPath (Join-Path $package 'manifest.json') -Encoding UTF8
function Fixture([string]$name) {
    $path = Join-Path $qaRoot $name
    foreach ($relative in @('configs', 'runtime\bin', 'runtime\data', 'runtime\client-patched', 'runtime\captures\directory-local-ui\old-session', 'runtime\logs')) {
        New-Item -ItemType Directory -Path (Join-Path $path $relative) | Out-Null
    }
    [IO.File]::WriteAllText((Join-Path $path 'runtime\bin\qqt-server-local.exe'), 'synthetic-old-binary')
    $config = '{"player_profile":{"room_count":100,"minimum_room_id":1,"nickname":"keep-name","player_id":1,"section_id":1,"game_info":{"points":123}},"log_file":"runtime/logs/server-local.jsonl","capture_packets":true,"log_level":"debug","database_path":"../runtime/data/qqtang.sqlite","listeners":[{"name":"keep","address":"192.0.2.1:18000"}],"keep_string":"2026-10-01T01:02:03+09:00"}'
    [IO.File]::WriteAllText((Join-Path $path 'configs\server-directory-local-ui.json'), $config)
    foreach ($relative in @('runtime\data\qqtang.sqlite','runtime\client-patched\Client.exe','configs\network.json','configs\gm-auth.json','runtime\captures\directory-local-ui\old-session\capture.jsonl','runtime\logs\server-local.jsonl','runtime\logs\local-server.stdout')) {
        [IO.File]::WriteAllText((Join-Path $path $relative), "keep-$relative")
    }
    return $path
}
$installed = Fixture 'installed'
$before = @{}
Get-ChildItem -LiteralPath $installed -Recurse -File | ForEach-Object { $before[$_.FullName] = Hash $_.FullName }
$check = & $installer -ServerRoot $installed -CheckOnly | ConvertFrom-Json
if ($check.room_count -ne 400 -or $check.installed_config_room_count -ne 100 -or $check.config_fields_to_change.Count -ne 6) { throw 'Check-only plan differs.' }
foreach ($path in $before.Keys) { if ((Hash $path) -ne $before[$path]) { throw 'Check-only mutated a file.' } }
& $installer -ServerRoot $installed
foreach ($path in $before.Keys) {
    if ($path.EndsWith('\bin\qqt-server-local.exe') -or $path.EndsWith('\configs\server-directory-local-ui.json')) { continue }
    if ((Hash $path) -ne $before[$path]) { throw "Unrelated file changed: $path" }
}
$rawUpdated = Get-Content -LiteralPath (Join-Path $installed 'configs\server-directory-local-ui.json') -Raw -Encoding UTF8
$updated = if ((Get-Command ConvertFrom-Json).Parameters.ContainsKey('DateKind')) {
    ConvertFrom-Json -InputObject $rawUpdated -DateKind String
} else { ConvertFrom-Json -InputObject $rawUpdated }
if ($updated.player_profile.room_count -ne 400 -or $updated.player_profile.nickname -ne 'keep-name' -or $updated.player_profile.game_info.points -ne 123 -or $updated.listeners[0].address -ne '192.0.2.1:18000' -or $updated.keep_string -ne '2026-10-01T01:02:03+09:00' -or $updated.capture_packets -ne $false -or $updated.log_file_max_mb -ne 16 -or $updated.log_file_backups -ne 3) { throw 'Configuration merge failed.' }
$backupCount = @(Get-ChildItem -LiteralPath (Join-Path $installed 'runtime\backups') -Directory).Count
& $installer -ServerRoot $installed
if (@(Get-ChildItem -LiteralPath (Join-Path $installed 'runtime\backups') -Directory).Count -ne $backupCount) { throw 'Idempotent install created another backup.' }
$rejected = $false
try { & $installer -ServerRoot $installed -ConfigRelativePath '..\escape.json' -CheckOnly } catch { $rejected = $true }
if (-not $rejected) { throw 'Escaping path accepted.' }
$linked = Join-Path $qaRoot 'linked-server'
New-Item -ItemType Junction -Path $linked -Target $installed | Out-Null
$rejected = $false
try { & $installer -ServerRoot $linked -CheckOnly } catch { $rejected = $true }
if (-not $rejected) { throw 'Junction bypassed the physical process-path guard.' }

$rollback = Fixture 'rollback'
$rollbackExe = Join-Path $rollback 'runtime\bin\qqt-server-local.exe'
$rollbackConfig = Join-Path $rollback 'configs\server-directory-local-ui.json'
$rollbackHash = Hash $rollbackExe
[IO.File]::SetAttributes($rollbackConfig, [IO.FileAttributes]::ReadOnly)
$rejected = $false
try { & $installer -ServerRoot $rollback } catch { $rejected = $true }
finally { [IO.File]::SetAttributes($rollbackConfig, [IO.FileAttributes]::Normal) }
if (-not $rejected -or (Hash $rollbackExe) -ne $rollbackHash) { throw 'Failed configuration replacement did not restore the binary.' }

$running = Fixture 'running'
$runningExe = Join-Path $running 'runtime\bin\qqt-server-local.exe'
Copy-Item -LiteralPath (Join-Path $env:WINDIR 'System32\ping.exe') -Destination $runningExe -Force
$guardConfig = Hash (Join-Path $running 'configs\server-directory-local-ui.json')
$helper = Start-Process -FilePath $runningExe -ArgumentList '-n','30','127.0.0.1' -PassThru -WindowStyle Hidden
try {
    Start-Sleep -Milliseconds 200
    $rejected = $false
    try { & $installer -ServerRoot $running } catch { $rejected = $true }
    if (-not $rejected -or (Hash (Join-Path $running 'configs\server-directory-local-ui.json')) -ne $guardConfig -or $helper.HasExited) { throw 'Running server guard failed.' }
} finally {
    if (-not $helper.HasExited) { Stop-Process -Id $helper.Id }
}
[pscustomobject]@{ check_only=$true; config_merge=$true; unrelated_files_preserved=$true; idempotent=$true; path_guard=$true; junction_guard=$true; rollback=$true; running_guard=$true } | ConvertTo-Json | Set-Content -LiteralPath (Join-Path $qaRoot 'result.json') -Encoding UTF8
Write-Host 'Installer QA passed.'
