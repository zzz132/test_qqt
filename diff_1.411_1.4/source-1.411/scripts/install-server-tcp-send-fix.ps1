[CmdletBinding()]
param(
    [Parameter(Mandatory = $true)][string] $ServerRoot,
    [string] $ServerRelativePath = 'runtime\bin\qqt-server-local.exe',
    [string] $ConfigRelativePath = 'configs\server-directory-local-ui.json',
    [switch] $CheckOnly
)

$ErrorActionPreference = 'Stop'
$root = (Resolve-Path -LiteralPath $ServerRoot).ProviderPath
$prefix = $root.TrimEnd('\', '/') + [IO.Path]::DirectorySeparatorChar
function Resolve-Contained([string] $relative) {
    if ([string]::IsNullOrWhiteSpace($relative) -or [IO.Path]::IsPathRooted($relative)) {
        throw 'Use a path relative to the selected server directory.'
    }
    $path = [IO.Path]::GetFullPath((Join-Path $root $relative))
    if (-not $path.StartsWith($prefix, [StringComparison]::OrdinalIgnoreCase)) {
        throw "Path escapes the selected server directory: $relative"
    }
    for ($ancestor = $path; $ancestor; $ancestor = [IO.Path]::GetDirectoryName($ancestor)) {
        if (Test-Path -LiteralPath $ancestor) {
            if ((Get-Item -LiteralPath $ancestor -Force).Attributes -band [IO.FileAttributes]::ReparsePoint) {
                throw 'Select a physical directory; junctions and symbolic links are not supported.'
            }
        }
    }
    return $path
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
    if ($matching.Count) { throw 'Stop the selected server with its launcher before applying this update.' }
}

$server = Resolve-Contained $ServerRelativePath
$config = Resolve-Contained $ConfigRelativePath
foreach ($path in @($server, $config)) {
    if (-not (Test-Path -LiteralPath $path -PathType Leaf)) { throw "Missing installed file: $path" }
}
$manifest = Get-Content -LiteralPath (Join-Path $PSScriptRoot 'manifest.json') -Raw -Encoding UTF8 | ConvertFrom-Json
if ($manifest.schema_version -ne 1 -or $manifest.server_sha256 -notmatch '^[a-f0-9]{64}$') {
    throw 'Update manifest is invalid.'
}
$payload = Join-Path $PSScriptRoot 'payload\qqt-server-local.exe'
if ((Get-SHA256 $payload) -ne $manifest.server_sha256) { throw 'Update payload hash mismatch.' }
$beforeServer = Get-SHA256 $server
$beforeConfig = Get-SHA256 $config
if ($CheckOnly) {
    [pscustomobject]@{
        status = 'checked'; server = $server; config = $config
        installed_sha256 = $beforeServer; update_sha256 = $manifest.server_sha256
        config_sha256 = $beforeConfig; config_fields_to_change = @()
    } | ConvertTo-Json -Depth 4
    return
}
Assert-ServerStopped
if ($beforeServer -eq $manifest.server_sha256) {
    Write-Host 'Update already installed.'
    return
}
$suffix = (Get-Date -Format 'yyyyMMdd-HHmmss') + '-' + [guid]::NewGuid().ToString('N').Substring(0, 8)
$backup = Resolve-Contained ('runtime\backups\tcp-send-fix-' + $suffix)
New-Item -ItemType Directory -Path $backup | Out-Null
$savedServer = Join-Path $backup 'qqt-server-local.exe'
$savedConfig = Join-Path $backup 'server-config.json'
Copy-Item -LiteralPath $server -Destination $savedServer
Copy-Item -LiteralPath $config -Destination $savedConfig
if ((Get-SHA256 $savedServer) -ne $beforeServer -or (Get-SHA256 $savedConfig) -ne $beforeConfig) {
    throw 'Rollback backup hash mismatch.'
}
$pending = Resolve-Contained ($ServerRelativePath + '.update-' + $suffix)
$replaced = $false
try {
    Copy-Item -LiteralPath $payload -Destination $pending
    if ((Get-SHA256 $pending) -ne $manifest.server_sha256) { throw 'Staged server hash mismatch.' }
    Assert-ServerStopped
    if ((Get-SHA256 $server) -ne $beforeServer -or (Get-SHA256 $config) -ne $beforeConfig) {
        throw 'Installed files changed while the update was being prepared.'
    }
    [IO.File]::Replace($pending, $server, $savedServer)
    $replaced = $true
    if ((Get-SHA256 $server) -ne $manifest.server_sha256 -or (Get-SHA256 $config) -ne $beforeConfig) {
        throw 'Installed file verification failed.'
    }
    [pscustomobject]@{
        server_path = $server; config_path = $config; source_revision = $manifest.source_revision
        before_server_sha256 = $beforeServer; after_server_sha256 = Get-SHA256 $server
        config_sha256 = $beforeConfig; changed_config_fields = @()
    } | ConvertTo-Json -Depth 4 | Set-Content -LiteralPath (Join-Path $backup 'receipt.json') -Encoding UTF8
} catch {
    if ($replaced) { Copy-Item -LiteralPath $savedServer -Destination $server -Force }
    throw
} finally {
    if (Test-Path -LiteralPath $pending -PathType Leaf) { Remove-Item -LiteralPath $pending }
}
Write-Host "Installed TCP send isolation update. Rollback files and receipt: $backup"
Write-Host 'Start the selected server with its usual launcher.'
