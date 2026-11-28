[CmdletBinding()]
param(
    [Parameter(Mandatory = $true)][string] $ServerRoot,
    [string] $ServerRelativePath = 'runtime\bin\qqt-server-local.exe',
    [string] $ClientRelativePath = 'runtime\client-patched',
    [switch] $CheckOnly
)
$ErrorActionPreference = 'Stop'
$root = (Resolve-Path -LiteralPath $ServerRoot).ProviderPath
$prefix = $root.TrimEnd('\', '/') + [IO.Path]::DirectorySeparatorChar
function Resolve-Contained([string] $relative) {
    if ([string]::IsNullOrWhiteSpace($relative) -or [IO.Path]::IsPathRooted($relative)) {
        throw 'Use a path relative to the selected server root.'
    }
    $path = [IO.Path]::GetFullPath((Join-Path $root $relative))
    if (-not $path.StartsWith($prefix, [StringComparison]::OrdinalIgnoreCase)) { throw 'Path escapes the server root.' }
    for ($ancestor = $path; $ancestor; $ancestor = [IO.Path]::GetDirectoryName($ancestor)) {
        if ((Test-Path -LiteralPath $ancestor) -and ((Get-Item -LiteralPath $ancestor -Force).Attributes -band [IO.FileAttributes]::ReparsePoint)) {
            throw "Use the physical directory rather than a junction or symbolic link: $ancestor"
        }
    }
    return $path
}
function Get-SHA256([string] $path) {
    $stream = [IO.File]::OpenRead($path)
    $hasher = [Security.Cryptography.SHA256]::Create()
    try { return [BitConverter]::ToString($hasher.ComputeHash($stream)).Replace('-', '').ToLowerInvariant() }
    finally { $stream.Dispose(); $hasher.Dispose() }
}
function Assert-ServerStopped {
    if (-not (Get-Command Get-CimInstance -ErrorAction SilentlyContinue)) {
        Import-Module (Join-Path $PSHOME 'Modules\CimCmdlets\CimCmdlets.psd1') -ErrorAction Stop
    }
    $name = [IO.Path]::GetFileName($server)
    $running = @(Get-CimInstance Win32_Process | Where-Object {
        $_.Name -eq $name -and (-not $_.ExecutablePath -or $_.ExecutablePath.Equals($server, [StringComparison]::OrdinalIgnoreCase))
    })
    if ($running.Count) { throw 'Stop the selected server using its launcher before updating; no process will be stopped by this script.' }
}
$server = Resolve-Contained $ServerRelativePath
$catalog = Resolve-Contained (Join-Path $ClientRelativePath 'config\Commodity.ini')
$manifest = Get-Content -LiteralPath (Join-Path $PSScriptRoot 'manifest.json') -Raw -Encoding UTF8 | ConvertFrom-Json
if ($manifest.schema_version -ne 1 -or $manifest.server_sha256 -notmatch '^[a-f0-9]{64}$' -or $manifest.commodity_sha256 -notmatch '^[a-f0-9]{64}$') {
    throw 'Invalid update manifest.'
}
$serverPayload = Join-Path $PSScriptRoot 'payload\qqt-server-local.exe'
$catalogPayload = Join-Path $PSScriptRoot 'payload\Commodity.ini'
if ((Get-SHA256 $serverPayload) -ne $manifest.server_sha256 -or (Get-SHA256 $catalogPayload) -ne $manifest.commodity_sha256) { throw 'Update payload hash mismatch.' }
foreach ($registry in $manifest.registry_files) {
    $path = Resolve-Contained (Join-Path $ClientRelativePath $registry.path)
    if ($registry.sha256 -notmatch '^[a-f0-9]{64}$' -or (Get-SHA256 $path) -ne $registry.sha256) {
        throw "Installed catalog source differs from the verified release: $($registry.path)"
    }
}
$beforeServer = Get-SHA256 $server
$beforeCatalog = Get-SHA256 $catalog
if ($CheckOnly) {
    [pscustomobject]@{status='checked'; server=$server; catalog=$catalog; before_server_sha256=$beforeServer; update_server_sha256=$manifest.server_sha256; update_catalog_sha256=$manifest.commodity_sha256} | ConvertTo-Json
    return
}
Assert-ServerStopped
if ($beforeServer -eq $manifest.server_sha256 -and $beforeCatalog -eq $manifest.commodity_sha256) { Write-Host 'Already installed.'; return }
$suffix = (Get-Date -Format 'yyyyMMdd-HHmmss') + '-' + [guid]::NewGuid().ToString('N').Substring(0, 8)
$backup = Resolve-Contained ('runtime\backups\boss-coin-fix-' + $suffix)
New-Item -ItemType Directory -Path $backup | Out-Null
Copy-Item -LiteralPath $server -Destination (Join-Path $backup 'qqt-server-local.exe')
Copy-Item -LiteralPath $catalog -Destination (Join-Path $backup 'Commodity.ini')
$receipt = [ordered]@{status='prepared'; server=$server; catalog=$catalog; backup=$backup; before_server_sha256=$beforeServer; before_catalog_sha256=$beforeCatalog; after_server_sha256=$manifest.server_sha256; after_catalog_sha256=$manifest.commodity_sha256}
$receiptPath = Join-Path $backup 'receipt.json'
$receipt | ConvertTo-Json | Set-Content -LiteralPath $receiptPath -Encoding UTF8
$pendingServer = Resolve-Contained ($ServerRelativePath + '.update-' + $suffix)
$pendingCatalog = Resolve-Contained (Join-Path $ClientRelativePath ('config\Commodity.ini.update-' + $suffix))
try {
    Copy-Item -LiteralPath $serverPayload -Destination $pendingServer
    Copy-Item -LiteralPath $catalogPayload -Destination $pendingCatalog
    if ((Get-SHA256 $pendingServer) -ne $manifest.server_sha256 -or (Get-SHA256 $pendingCatalog) -ne $manifest.commodity_sha256) { throw 'Copied payload hash mismatch.' }
    Assert-ServerStopped
    [IO.File]::Replace($pendingServer, $server, [NullString]::Value)
    [IO.File]::Replace($pendingCatalog, $catalog, [NullString]::Value)
    $receipt.status = 'installed'
} catch {
    $installError = $_
    Assert-ServerStopped
    Copy-Item -LiteralPath (Join-Path $backup 'qqt-server-local.exe') -Destination $server -Force
    Copy-Item -LiteralPath (Join-Path $backup 'Commodity.ini') -Destination $catalog -Force
    $receipt.status = 'rolled_back_after_error'
    $receipt | ConvertTo-Json | Set-Content -LiteralPath $receiptPath -Encoding UTF8
    throw $installError
} finally {
    foreach ($path in @($pendingServer, $pendingCatalog)) {
        if (Test-Path -LiteralPath $path -PathType Leaf) { Remove-Item -LiteralPath $path }
    }
}
$receipt | ConvertTo-Json | Set-Content -LiteralPath $receiptPath -Encoding UTF8
Write-Host "Installed. Rollback files: $backup"
Write-Host 'Start the server using its existing launcher. Account data, IP, GM settings, reward limits, and client/TAS files were not replaced.'
