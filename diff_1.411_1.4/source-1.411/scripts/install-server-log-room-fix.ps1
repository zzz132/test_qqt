[CmdletBinding()]
param(
    [Parameter(Mandatory = $true)][string] $ServerRoot,
    [string] $ConfigRelativePath = 'configs\server-directory-local-ui.json',
    [string] $ServerRelativePath = 'runtime\bin\qqt-server-local.exe',
    [switch] $CheckOnly
)

$ErrorActionPreference = 'Stop'
$root = (Resolve-Path -LiteralPath $ServerRoot).ProviderPath
$prefix = $root.TrimEnd('\', '/') + [IO.Path]::DirectorySeparatorChar
function Resolve-Contained([string] $relative) {
    if ([string]::IsNullOrWhiteSpace($relative) -or [IO.Path]::IsPathRooted($relative)) {
        throw 'Use a path relative to the explicitly selected server root.'
    }
    $path = [IO.Path]::GetFullPath((Join-Path $root $relative))
    if (-not $path.StartsWith($prefix, [StringComparison]::OrdinalIgnoreCase)) {
        throw "Path escapes the selected server root: $relative"
    }
    for ($ancestor = $path; $ancestor; $ancestor = [IO.Path]::GetDirectoryName($ancestor)) {
        if (Test-Path -LiteralPath $ancestor) {
            $item = Get-Item -LiteralPath $ancestor -Force
            if ($item.Attributes -band [IO.FileAttributes]::ReparsePoint) {
                throw "Use the physical server directory; junctions or symbolic links cannot be safely matched to running processes: $ancestor"
            }
        }
    }
    return $path
}
function Read-Json([string] $path) {
    $raw = Get-Content -LiteralPath $path -Raw -Encoding UTF8
    if ((Get-Command ConvertFrom-Json).Parameters.ContainsKey('DateKind')) {
        return ConvertFrom-Json -InputObject $raw -DateKind String
    }
    return ConvertFrom-Json -InputObject $raw
}
function Get-SHA256([string] $path) {
    return (Get-FileHash -LiteralPath $path -Algorithm SHA256).Hash.ToLowerInvariant()
}
function Assert-ServerStopped {
    $name = [IO.Path]::GetFileName($server)
    $matching = @(Get-CimInstance Win32_Process | Where-Object {
        $_.Name -eq $name -and (-not $_.ExecutablePath -or
            $_.ExecutablePath.Equals($server, [StringComparison]::OrdinalIgnoreCase))
    })
    if ($matching.Count) {
        throw 'The selected server is running, or its path cannot be verified. Stop that server with its launcher before applying the update.'
    }
}

$server = Resolve-Contained $ServerRelativePath
$configPath = Resolve-Contained $ConfigRelativePath
foreach ($path in @($server, $configPath)) {
    if (-not (Test-Path -LiteralPath $path -PathType Leaf)) { throw "Missing installed file: $path" }
}
$manifest = Read-Json (Join-Path $PSScriptRoot 'manifest.json')
if ($manifest.schema_version -ne 1 -or $manifest.server_sha256 -notmatch '^[a-f0-9]{64}$') {
    throw 'Update manifest is invalid.'
}
$payload = Join-Path $PSScriptRoot 'payload\qqt-server-local.exe'
if ((Get-SHA256 $payload) -ne $manifest.server_sha256) { throw 'Server payload hash does not match the manifest.' }
$beforeServer = Get-SHA256 $server
$beforeConfig = Get-SHA256 $configPath
$config = Read-Json $configPath
$installedRoomCount = if ($config.player_profile) { $config.player_profile.room_count } else { $null }
$changes = @()
foreach ($setting in @(
    @('capture_packets', $false), @('capture_max_mb', 64),
    @('log_level', 'info'), @('log_file_max_mb', 16), @('log_file_backups', 3)
)) {
    $name, $value = $setting
    $property = $config.PSObject.Properties[$name]
    if (-not $property -or $property.Value -cne $value) {
        $changes += $name
        $config | Add-Member -NotePropertyName $name -NotePropertyValue $value -Force
    }
}
if (-not $config.log_file) {
    $changes += 'log_file'
    $config | Add-Member -NotePropertyName 'log_file' -NotePropertyValue (Resolve-Contained 'runtime\logs\server-local.jsonl') -Force
}
if ($config.player_profile) {
    $first = [int]$config.player_profile.minimum_room_id
    if ($first -lt 1 -or $first + 399 -gt 65535) { throw 'The configured minimum_room_id cannot accommodate 400 rooms.' }
    if ($config.player_profile.room_count -ne 400) {
        $changes += 'player_profile.room_count'
        $config.player_profile | Add-Member -NotePropertyName 'room_count' -NotePropertyValue 400 -Force
    }
}
if ($CheckOnly) {
    [pscustomobject]@{
        status = 'checked'; server = $server; installed_sha256 = $beforeServer
        update_sha256 = $manifest.server_sha256; config_fields_to_change = $changes
        installed_config_room_count = $installedRoomCount
        room_count = 400; log_total_limit_mib = 64; capture_packets = $false
    } | ConvertTo-Json -Depth 4
    return
}
Assert-ServerStopped
if ($beforeServer -eq $manifest.server_sha256 -and -not $changes.Count) {
    Write-Host 'Update already installed: server hash and diagnostic/room settings verified.'
    return
}

# Keep only the former binary and configuration for rollback. Player data,
# network/GM credentials, clients, historical logs and captures are untouched.
$suffix = (Get-Date -Format 'yyyyMMdd-HHmmss') + '-' + [guid]::NewGuid().ToString('N').Substring(0, 8)
$backup = Resolve-Contained ('runtime\backups\log-room-fix-' + $suffix)
New-Item -ItemType Directory -Path $backup | Out-Null
$savedServer = Join-Path $backup 'qqt-server-local.exe'
$savedConfig = Join-Path $backup 'server-config.json'
Copy-Item -LiteralPath $server -Destination $savedServer
Copy-Item -LiteralPath $configPath -Destination $savedConfig
$pendingServer = Resolve-Contained ($ServerRelativePath + '.update-' + $suffix)
$pendingConfig = Resolve-Contained ($ConfigRelativePath + '.update-' + $suffix)
$serverChanged = $false
$configChanged = $false
try {
    Copy-Item -LiteralPath $payload -Destination $pendingServer
    if ((Get-SHA256 $pendingServer) -ne $manifest.server_sha256) { throw 'Staged server hash mismatch.' }
    [IO.File]::WriteAllText($pendingConfig, ($config | ConvertTo-Json -Depth 64) + [Environment]::NewLine,
        [Text.UTF8Encoding]::new($false))
    Assert-ServerStopped
    [IO.File]::Replace($pendingServer, $server, $savedServer)
    $serverChanged = $true
    [IO.File]::Replace($pendingConfig, $configPath, $savedConfig)
    $configChanged = $true
    if ((Get-SHA256 $server) -ne $manifest.server_sha256) { throw 'Installed server hash mismatch.' }
    [pscustomobject]@{
        server_path = $server; config_path = $configPath; source_revision = $manifest.source_revision
        before_server_sha256 = $beforeServer; after_server_sha256 = Get-SHA256 $server
        before_config_sha256 = $beforeConfig; after_config_sha256 = Get-SHA256 $configPath
        changed_config_fields = $changes
    } | ConvertTo-Json -Depth 4 | Set-Content -LiteralPath (Join-Path $backup 'receipt.json') -Encoding UTF8
} catch {
    if ($serverChanged) { Copy-Item -LiteralPath $savedServer -Destination $server -Force }
    if ($configChanged) { Copy-Item -LiteralPath $savedConfig -Destination $configPath -Force }
    throw
} finally {
    foreach ($pending in @($pendingServer, $pendingConfig)) {
        if (Test-Path -LiteralPath $pending -PathType Leaf) { Remove-Item -LiteralPath $pending }
    }
}
Write-Host 'Installed: capture disabled; logs limited to 64 MiB; 400 rooms. Start the selected server with its usual launcher.'
Write-Host "Rollback binary, configuration and receipt: $backup"
