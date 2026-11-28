$ErrorActionPreference = 'Stop'
$packageRoot = [IO.Path]::GetFullPath('E:\用户数据\森\Downloads\QQTang-Local')
if (Get-CimInstance Win32_Process | Where-Object { $_.ExecutablePath -and $_.ExecutablePath.StartsWith($packageRoot + '\', [StringComparison]::OrdinalIgnoreCase) }) { throw 'Package still running' }
$targets = @(
 'runtime/bin/qqt-server-local.exe.before-pig-display.bak',
 'runtime/bin/qqt-server-local.exe.before-pig-zero.bak',
 'runtime/client-patched/Client.exe.before-frame16-7354f56364d6.bak',
 'runtime/client-patched/Client.exe.before-frame16-bac548c26d8e.bak',
 'runtime/client-patched/Client.exe.before-frame16-eac97cc7acdc.bak',
 'runtime/client-patched/Client.exe.v1.3.1.orig',
 'runtime/logs', 'runtime/captures', 'runtime/data/qqtang.sqlite',
 'runtime/data/qqtang.sqlite-wal', 'runtime/data/qqtang.sqlite-shm',
 'runtime/client-patched/TenioLog', 'runtime/client-patched/GFX.log',
 'runtime/client-patched/log.txt',
 'runtime/client-patched/DownTemp', 'runtime/client-patched/QQTDownloadTemp',
 'runtime/client-patched/QQTLiveUpdateTemp', 'runtime/client-patched/screen',
 'runtime/client-patched/profile/1000001.ini', 'runtime/client-patched/profile/1000001.tpf',
 'runtime/client-patched/profile/1000002.ini', 'runtime/client-patched/profile/1000002.tpf'
)
# Despite its suffix this file is mandatory update STATE, read at Client+0x3D6A2.
if ($targets -contains 'runtime/client-patched/QQTLiveUpdateLogFile.log') { throw 'Cannot delete required update state' }
$removedBytes = 0L
$removedFiles = 0
foreach ($relative in $targets) {
 $target = [IO.Path]::GetFullPath((Join-Path $packageRoot $relative))
 if (-not $target.StartsWith($packageRoot + '\', [StringComparison]::OrdinalIgnoreCase)) { throw "Unsafe path: $target" }
 if (Test-Path -LiteralPath $target) {
  $item = Get-Item -LiteralPath $target -Force
  if ($item.Attributes -band [IO.FileAttributes]::ReparsePoint) { throw "Link target: $target" }
  $files = @(if ($item.PSIsContainer) { Get-ChildItem -LiteralPath $target -File -Recurse -Force } else { $item })
  $removedBytes += ($files | Measure-Object Length -Sum).Sum
  $removedFiles += $files.Count
  Remove-Item -LiteralPath $target -Force -Recurse
 }
}
"Removed files=$removedFiles bytes=$removedBytes"
