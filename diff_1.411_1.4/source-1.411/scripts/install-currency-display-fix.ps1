[CmdletBinding()]
param(
    [Parameter(Mandatory = $true)][string] $ClientRoot,
    [switch] $CheckOnly
)

$ErrorActionPreference = 'Stop'
$root = (Resolve-Path -LiteralPath $ClientRoot).ProviderPath
$prefix = $root.TrimEnd('\', '/') + [IO.Path]::DirectorySeparatorChar
function Resolve-ClientFile([string] $relative) {
    if ([string]::IsNullOrWhiteSpace($relative) -or [IO.Path]::IsPathRooted($relative)) {
        throw 'Use a path relative to the explicitly selected client root.'
    }
    $path = [IO.Path]::GetFullPath((Join-Path $root $relative))
    if (-not $path.StartsWith($prefix, [StringComparison]::OrdinalIgnoreCase)) {
        throw "Path escapes the selected client root: $relative"
    }
    for ($ancestor = $path; $ancestor; $ancestor = [IO.Path]::GetDirectoryName($ancestor)) {
        if (Test-Path -LiteralPath $ancestor) {
            if ((Get-Item -LiteralPath $ancestor -Force).Attributes -band [IO.FileAttributes]::ReparsePoint) {
                throw "Use the physical client directory; junctions and symbolic links are not accepted: $ancestor"
            }
        }
    }
    return $path
}
function Get-SHA256([string] $path) {
    return (Get-FileHash -LiteralPath $path -Algorithm SHA256).Hash.ToLowerInvariant()
}
function Assert-ClientStopped {
    $matching = @(Get-CimInstance Win32_Process | Where-Object {
        $_.Name -eq 'Client.exe' -and (-not $_.ExecutablePath -or
            $_.ExecutablePath.StartsWith($prefix, [StringComparison]::OrdinalIgnoreCase))
    })
    if ($matching.Count) {
        throw 'The selected client is running, or a client process path cannot be verified. Close that client before applying the patch.'
    }
}

$manifest = Get-Content -LiteralPath (Join-Path $PSScriptRoot 'manifest.json') -Raw -Encoding UTF8 | ConvertFrom-Json
if ($manifest.schema_version -ne 1 -or $manifest.resource -ne 'object/ui/common/numberMoney.img') {
    throw 'Currency patch manifest is invalid.'
}
$target = Resolve-ClientFile ([string] $manifest.resource)
$gameui = Resolve-ClientFile 'gameUI.dll'
$shop = Resolve-ClientFile 'res\uiRes\uiShop.pyc'
$client = Resolve-ClientFile 'Client.exe'
$payload = Join-Path $PSScriptRoot 'payload\object\ui\common\numberMoney.img'
foreach ($path in @($gameui, $shop, $client, $payload)) {
    if (-not (Test-Path -LiteralPath $path -PathType Leaf)) { throw "Missing patch input: $path" }
}
if ((Get-SHA256 $payload) -ne $manifest.sha256 -or
    (Get-SHA256 $gameui) -ne $manifest.gameui_sha256 -or
    (Get-SHA256 $shop) -ne $manifest.ui_shop_sha256) {
    throw 'The patch payload or client number-label baseline has changed.'
}
$existed = Test-Path -LiteralPath $target -PathType Leaf
$before = if ($existed) { Get-SHA256 $target } else { $null }
if ($existed -and $before -notin @($manifest.sha256, $manifest.previous_sha256)) {
    throw 'Installed currency artwork is not a recognized original or HD atlas.'
}
if ($CheckOnly) {
    [pscustomobject]@{
        status = 'checked'; client_root = $root; resource = $target
        installed_sha256 = $before; patch_sha256 = $manifest.sha256
        already_installed = ($before -eq $manifest.sha256)
        cell_width = 9; cell_height = 13
    } | ConvertTo-Json
    return
}
if ($before -eq $manifest.sha256) {
    Write-Host 'Currency atlas already matches the native 9x13 cells.'
    return
}
Assert-ClientStopped
$suffix = (Get-Date -Format 'yyyyMMdd-HHmmss') + '-' + [guid]::NewGuid().ToString('N').Substring(0, 8)
$backup = Resolve-ClientFile ('currency-fix-backup-' + $suffix)
New-Item -ItemType Directory -Path $backup | Out-Null
$saved = Join-Path $backup 'numberMoney.img'
$pending = Resolve-ClientFile ([string] $manifest.resource + '.update-' + $suffix)
if ($existed) { Copy-Item -LiteralPath $target -Destination $saved }
New-Item -ItemType Directory -Force -Path (Split-Path -Parent $target) | Out-Null
$changed = $false
try {
    Copy-Item -LiteralPath $payload -Destination $pending
    if ((Get-SHA256 $pending) -ne $manifest.sha256) { throw 'Staged currency atlas hash mismatch.' }
    Assert-ClientStopped
    if ($existed) { [IO.File]::Replace($pending, $target, $saved) }
    else { [IO.File]::Move($pending, $target) }
    $changed = $true
    if ((Get-SHA256 $target) -ne $manifest.sha256) { throw 'Installed currency atlas hash mismatch.' }
    [pscustomobject]@{
        resource_path = $target; source_revision = $manifest.source_revision
        before_sha256 = $before; after_sha256 = Get-SHA256 $target
        previously_existed = $existed
        gameui_sha256 = $manifest.gameui_sha256; ui_shop_sha256 = $manifest.ui_shop_sha256
    } | ConvertTo-Json | Set-Content -LiteralPath (Join-Path $backup 'receipt.json') -Encoding UTF8
} catch {
    if ($changed) {
        if ($existed) { Copy-Item -LiteralPath $saved -Destination $target -Force }
        else { Remove-Item -LiteralPath $target }
    }
    throw
} finally {
    if (Test-Path -LiteralPath $pending -PathType Leaf) { Remove-Item -LiteralPath $pending }
}
Write-Host 'Installed the original currency atlas for native 9x13 digit cells.'
Write-Host "Rollback artwork and receipt: $backup"
