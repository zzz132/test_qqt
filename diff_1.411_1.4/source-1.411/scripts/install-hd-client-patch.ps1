[CmdletBinding()]
param(
    [Parameter(Mandatory = $true)][string] $ClientRoot,
    [switch] $CheckOnly,
    [string] $RollbackDirectory = ''
)
$ErrorActionPreference = 'Stop'
if (-not ('QQTHDPhysicalPath' -as [type])) {
    Add-Type -TypeDefinition @'
using System;
using System.ComponentModel;
using System.Runtime.InteropServices;
using System.Text;
using Microsoft.Win32.SafeHandles;
public static class QQTHDPhysicalPath {
    [DllImport("kernel32.dll", CharSet = CharSet.Unicode, SetLastError = true)]
    static extern SafeFileHandle CreateFile(string path, uint access, uint share, IntPtr security, uint creation, uint flags, IntPtr template);
    [DllImport("kernel32.dll", CharSet = CharSet.Unicode, SetLastError = true)]
    static extern uint GetFinalPathNameByHandle(SafeFileHandle handle, StringBuilder buffer, uint length, uint flags);
    public static string Resolve(string path) {
        using (var handle = CreateFile(path, 0, 7, IntPtr.Zero, 3, 0x02000000, IntPtr.Zero)) {
            if (handle.IsInvalid) throw new Win32Exception(Marshal.GetLastWin32Error());
            var buffer = new StringBuilder(32768);
            uint length = GetFinalPathNameByHandle(handle, buffer, 32768, 0);
            if (length == 0 || length >= 32768) throw new Win32Exception(Marshal.GetLastWin32Error());
            string result = buffer.ToString();
            if (result.StartsWith(@"\\?\UNC\")) return @"\\" + result.Substring(8);
            return result.StartsWith(@"\\?\") ? result.Substring(4) : result;
        }
    }
}
'@
}
# Windows Documents/WeChat roots can legitimately be aliases. Resolve the
# explicitly selected roots first; still reject links inside the patch/client.
$client = [QQTHDPhysicalPath]::Resolve((Resolve-Path -LiteralPath $ClientRoot).ProviderPath)
$package = [QQTHDPhysicalPath]::Resolve($PSScriptRoot)

function Resolve-SafeFile([string] $root, [string] $relative) {
    if ([string]::IsNullOrWhiteSpace($relative) -or [IO.Path]::IsPathRooted($relative) -or $relative.Contains(':')) {
        throw "Invalid relative patch path: $relative"
    }
    $prefix = [IO.Path]::GetFullPath($root).TrimEnd('\', '/') + [IO.Path]::DirectorySeparatorChar
    $path = [IO.Path]::GetFullPath((Join-Path $root $relative))
    if (-not $path.StartsWith($prefix, [StringComparison]::OrdinalIgnoreCase)) { throw "Path escapes root: $relative" }
    for ($ancestor = $path; $ancestor; $ancestor = [IO.Path]::GetDirectoryName($ancestor)) {
        if ((Test-Path -LiteralPath $ancestor) -and
            ((Get-Item -LiteralPath $ancestor -Force).Attributes -band [IO.FileAttributes]::ReparsePoint)) {
            throw "Use physical directories without junctions or symbolic links: $ancestor"
        }
    }
    return $path
}
function Get-SHA256([string] $path) { return (Get-FileHash -LiteralPath $path -Algorithm SHA256).Hash.ToLowerInvariant() }
function Assert-Stopped {
    $selected = Join-Path $client 'Client.exe'
    $running = @(Get-CimInstance Win32_Process | Where-Object { $_.Name -eq 'Client.exe' } | Where-Object {
        if (-not $_.ExecutablePath) { return $true }
        try { return [QQTHDPhysicalPath]::Resolve($_.ExecutablePath).Equals($selected, [StringComparison]::OrdinalIgnoreCase) }
        catch { return $true }
    })
    if ($running.Count) { throw 'Close the selected client before changing its renderer or artwork.' }
}
function Write-Json([string] $path, [object] $value) {
    [IO.File]::WriteAllText($path, ($value | ConvertTo-Json -Depth 8) + [Environment]::NewLine, [Text.UTF8Encoding]::new($false))
}

if ($RollbackDirectory) {
    if ($CheckOnly) { throw 'Select checking or rollback.' }
    $backup = (Resolve-Path -LiteralPath $RollbackDirectory).ProviderPath
    $receipt = Get-Content -LiteralPath (Join-Path $backup 'receipt.json') -Raw -Encoding UTF8 | ConvertFrom-Json
    if ($receipt.schema_version -ne 1 -or $receipt.client_root -ne $client -or $receipt.patch_type -ne 'qqt-dot-hd') {
        throw 'Rollback receipt belongs to a different client or patch.'
    }
    $entries = @()
    foreach ($item in $receipt.files) {
        $target = Resolve-SafeFile $client ([string] $item.path)
        if (-not (Test-Path -LiteralPath $target -PathType Leaf) -or (Get-SHA256 $target) -ne $item.sha256) {
            throw "Installed file changed after patching; preserve it: $($item.path)"
        }
        $saved = Resolve-SafeFile $backup ([string] $item.path)
        if ($item.previously_existed -and
            (-not (Test-Path -LiteralPath $saved -PathType Leaf) -or (Get-SHA256 $saved) -ne $item.before_sha256)) {
            throw "Rollback copy is missing or changed: $($item.path)"
        }
        $entries += [pscustomobject]@{ target = $target; saved = $saved; existed = $item.previously_existed }
    }
    Assert-Stopped
    foreach ($entry in $entries) {
        if ($entry.existed) { Copy-Item -LiteralPath $entry.saved -Destination $entry.target -Force }
        else { Remove-Item -LiteralPath $entry.target -Force }
    }
    Write-Host "Restored $($entries.Count) patched files."
    return
}

$manifest = Get-Content -LiteralPath (Join-Path $package 'manifest.json') -Raw -Encoding UTF8 | ConvertFrom-Json
if ($manifest.schema_version -ne 1 -or $manifest.patch_type -ne 'qqt-dot-hd' -or -not $manifest.files -or -not $manifest.anchors) {
    throw 'HD patch manifest is invalid.'
}
foreach ($anchor in $manifest.anchors) {
    $path = Resolve-SafeFile $client ([string] $anchor.path)
    if (-not (Test-Path -LiteralPath $path -PathType Leaf) -or (Get-SHA256 $path) -ne $anchor.sha256) {
        throw "Client version differs from the verified HD patch: $($anchor.path)"
    }
}
$payload = Join-Path $package 'payload'
$entries = @()
$seen = @{}
$alreadyInstalled = 0
foreach ($item in $manifest.files) {
    $relative = [string] $item.path
    if ($seen.ContainsKey($relative)) { throw "Duplicate patch file: $relative" }
    $seen[$relative] = $true
    $source = Resolve-SafeFile $payload $relative
    $target = Resolve-SafeFile $client $relative
    if (-not (Test-Path -LiteralPath $source -PathType Leaf) -or (Get-SHA256 $source) -ne $item.sha256) {
        throw "Patch payload is missing or changed: $relative"
    }
    $exists = Test-Path -LiteralPath $target -PathType Leaf
    $before = if ($exists) { Get-SHA256 $target } else { $null }
    if ($exists -and $before -eq $item.sha256) { $alreadyInstalled++; continue }
    if ($exists -and $before -notin @($item.previous_sha256, $item.previous_sha256_alternates)) {
        throw "Installed file changed since packaging: $relative"
    }
    if (-not $exists -and $item.previous_sha256 -and -not $item.allow_missing) {
        throw "Required installed file is missing: $relative"
    }
    if (Test-Path -LiteralPath $target -PathType Container) { throw "File path is occupied by a directory: $relative" }
    $entries += [pscustomobject]@{
        source = $source; target = $target; path = $relative; previously_existed = $exists
        before_sha256 = $before; sha256 = [string] $item.sha256
    }
}
if ($CheckOnly) {
    [pscustomobject]@{ status = 'checked'; install_files = $entries.Count; verified_existing_files = $alreadyInstalled;
        reviewed_frames = $manifest.reviewed_frames; hd_frames = $manifest.hd_frames } | ConvertTo-Json
    return
}
if (-not $entries.Count) { Write-Host "HD patch already installed: $alreadyInstalled files verified."; return }
Assert-Stopped
$suffix = (Get-Date -Format 'yyyyMMdd-HHmmss') + '-' + [guid]::NewGuid().ToString('N').Substring(0, 8)
$backup = Resolve-SafeFile $package ('backup-' + $suffix)
New-Item -ItemType Directory -Path $backup | Out-Null
foreach ($entry in $entries) {
    if ($entry.previously_existed) {
        $saved = Resolve-SafeFile $backup $entry.path
        New-Item -ItemType Directory -Force -Path (Split-Path -Parent $saved) | Out-Null
        Copy-Item -LiteralPath $entry.target -Destination $saved
    }
}
$receipt = [pscustomobject]@{ schema_version = 1; patch_type = 'qqt-dot-hd'; client_root = $client;
    source_revision = $manifest.source_revision; files = @($entries | Select-Object path,previously_existed,before_sha256,sha256) }
Write-Json (Join-Path $backup 'receipt.json') $receipt
try {
    Assert-Stopped
    # Activate the index only after all textures and the renderer are present.
    foreach ($entry in @($entries | Sort-Object @{ Expression = { $_.path -eq 'config/HDUI.ini' } }, path)) {
        New-Item -ItemType Directory -Force -Path (Split-Path -Parent $entry.target) | Out-Null
        Copy-Item -LiteralPath $entry.source -Destination $entry.target -Force
        if ((Get-SHA256 $entry.target) -ne $entry.sha256) { throw "Installed file failed verification: $($entry.path)" }
    }
} catch {
    $errorRecord = $_
    foreach ($entry in $entries) {
        if ($entry.previously_existed) {
            Copy-Item -LiteralPath (Resolve-SafeFile $backup $entry.path) -Destination $entry.target -Force
        } elseif (Test-Path -LiteralPath $entry.target -PathType Leaf) { Remove-Item -LiteralPath $entry.target -Force }
    }
    throw $errorRecord
}
Write-Host "Installed $($entries.Count) HD patch files; retained $alreadyInstalled verified files."
Write-Host "Rollback files and receipt: $backup"
