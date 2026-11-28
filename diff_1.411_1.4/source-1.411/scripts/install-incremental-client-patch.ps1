[CmdletBinding()]
param([string] $ClientRoot = 'E:\Games\QQTang\runtime\client-patched')

$ErrorActionPreference = 'Stop'
$package = $PSScriptRoot
$payload = Join-Path $package 'payload'
$manifest = Get-Content -LiteralPath (Join-Path $package 'manifest.json') -Raw -Encoding UTF8 | ConvertFrom-Json
if ($manifest.schema_version -ne 1 -or -not $manifest.files -or -not $manifest.anchor) {
    throw 'Incremental patch manifest is incomplete.'
}
$client = (Resolve-Path -LiteralPath $ClientRoot).Path
$clientPrefix = $client.TrimEnd([IO.Path]::DirectorySeparatorChar) + [IO.Path]::DirectorySeparatorChar
$payloadPrefix = $payload.TrimEnd([IO.Path]::DirectorySeparatorChar) + [IO.Path]::DirectorySeparatorChar

function Resolve-ContainedFile([string] $root, [string] $prefix, [string] $relative) {
    if ([string]::IsNullOrWhiteSpace($relative) -or [IO.Path]::IsPathRooted($relative)) {
        throw "Invalid patch path: $relative"
    }
    $resolved = [IO.Path]::GetFullPath((Join-Path $root $relative))
    if (-not $resolved.StartsWith($prefix, [StringComparison]::OrdinalIgnoreCase)) {
        throw "Patch path escapes its root: $relative"
    }
    return $resolved
}

$running = @(Get-Process -Name Client -ErrorAction SilentlyContinue | Where-Object {
    $_.Path -and $_.Path.Equals((Join-Path $client 'Client.exe'), [StringComparison]::OrdinalIgnoreCase)
})
if ($running.Count) {
    throw "Close the $($running.Count) running client process(es) before installing this patch."
}
$allowedExecutableHashes = @($manifest.anchor.client_exe_sha256) + @($manifest.anchor.client_exe_sha256_alternates) |
    Where-Object { -not [string]::IsNullOrWhiteSpace([string]$_) }
if ((Get-FileHash -LiteralPath (Join-Path $client 'Client.exe') -Algorithm SHA256).Hash.ToLowerInvariant() -notin
        $allowedExecutableHashes -or
    (Get-FileHash -LiteralPath (Join-Path $client 'QQTSection.dll') -Algorithm SHA256).Hash.ToLowerInvariant() -ne
        $manifest.anchor.qqtsection_sha256) {
    throw 'The installed client executable or QQTSection.dll differs from this patch baseline.'
}

$entries = @()
$alreadyInstalled = 0
foreach ($item in $manifest.files) {
    $source = Resolve-ContainedFile $payload $payloadPrefix ([string]$item.path)
    $target = Resolve-ContainedFile $client $clientPrefix ([string]$item.path)
    if (-not (Test-Path -LiteralPath $source -PathType Leaf) -or
        (Get-FileHash -LiteralPath $source -Algorithm SHA256).Hash.ToLowerInvariant() -ne $item.sha256) {
        throw "Patch payload is missing or changed: $($item.path)"
    }
    $exists = Test-Path -LiteralPath $target -PathType Leaf
    $currentHash = if ($exists) { (Get-FileHash -LiteralPath $target -Algorithm SHA256).Hash.ToLowerInvariant() } else { $null }
    if ($exists -and $currentHash -eq $item.sha256) {
        $alreadyInstalled++
        continue
    }
    $allowedBefore = @($item.previous_sha256) + @($item.previous_sha256_alternates) |
        Where-Object { -not [string]::IsNullOrWhiteSpace([string]$_) }
    if ($exists -ne (@($allowedBefore).Count -gt 0)) {
        throw "Installed file presence changed: $($item.path)"
    }
    if ($exists -and $currentHash -notin $allowedBefore) {
        throw "Installed file changed since patch packaging: $($item.path)"
    }
    $entries += [pscustomobject]@{ source = $source; target = $target; relative = [string]$item.path; existed = $exists; sha256 = [string]$item.sha256 }
}
if (-not $entries.Count) {
    Write-Host "Patch already installed: $alreadyInstalled files verified."
    return
}

$backup = Join-Path $package ('backup-' + (Get-Date -Format 'yyyyMMdd-HHmmss') + '-' + [guid]::NewGuid().ToString('N').Substring(0, 8))
New-Item -ItemType Directory -Path $backup | Out-Null
foreach ($entry in $entries) {
    if (-not $entry.existed) { continue }
    $saved = Resolve-ContainedFile $backup ($backup.TrimEnd('\') + '\') $entry.relative
    New-Item -ItemType Directory -Force -Path (Split-Path -Parent $saved) | Out-Null
    Copy-Item -LiteralPath $entry.target -Destination $saved
}

try {
    foreach ($entry in $entries) {
        New-Item -ItemType Directory -Force -Path (Split-Path -Parent $entry.target) | Out-Null
        Copy-Item -LiteralPath $entry.source -Destination $entry.target -Force
        if ((Get-FileHash -LiteralPath $entry.target -Algorithm SHA256).Hash.ToLowerInvariant() -ne $entry.sha256) {
            throw "Installed patch file failed verification: $($entry.relative)"
        }
    }
} catch {
    $installError = $_
    foreach ($entry in $entries) {
        $saved = Resolve-ContainedFile $backup ($backup.TrimEnd('\') + '\') $entry.relative
        if ($entry.existed) {
            Copy-Item -LiteralPath $saved -Destination $entry.target -Force
        } elseif (Test-Path -LiteralPath $entry.target -PathType Leaf) {
            Remove-Item -LiteralPath $entry.target -Force
        }
    }
    throw $installError
}
Write-Host "Installed $($entries.Count) client patch files. Backup: $backup"
