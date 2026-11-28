[CmdletBinding()]
param([string]$GameRoot = '', [string]$PackageDirectory = '')
$ErrorActionPreference = 'Stop'
if (-not $PackageDirectory) { $PackageDirectory = [IO.Path]::GetDirectoryName($MyInvocation.MyCommand.Path) }
function Hash([string]$Path) { (Get-FileHash -LiteralPath $Path -Algorithm SHA256).Hash.ToLowerInvariant() }
function ClientRoot([string]$Path) {
    if (Test-Path -LiteralPath (Join-Path $Path 'runtime\client-patched\Client.exe') -PathType Leaf) {
        return [IO.Path]::GetFullPath((Join-Path $Path 'runtime\client-patched'))
    }
    if (Test-Path -LiteralPath (Join-Path $Path 'Client.exe') -PathType Leaf) { return [IO.Path]::GetFullPath($Path) }
    return ''
}
if (-not $GameRoot) {
    $qqtCandidate = [IO.Path]::GetFullPath($PackageDirectory)
    while ($qqtCandidate) {
        if (ClientRoot $qqtCandidate) { $GameRoot = $qqtCandidate; break }
        $qqtCandidate = Split-Path -Parent $qqtCandidate
    }
    if (-not $GameRoot) {
        Add-Type -AssemblyName System.Windows.Forms
        $qqtPicker = New-Object System.Windows.Forms.FolderBrowserDialog
        $qqtPicker.Description = '请选择 QQ堂游戏文件夹（里面有 QQTang-Client.exe）'
        if ($qqtPicker.ShowDialog() -ne [Windows.Forms.DialogResult]::OK) { throw '已取消安装。' }
        $GameRoot = $qqtPicker.SelectedPath
    }
}
$qqtClient = ClientRoot $GameRoot
if (-not $qqtClient -or -not (Test-Path -LiteralPath (Join-Path $qqtClient 'res\uiRes\uiMain.pyc'))) {
    throw '没有找到游戏组件，请选择正确的游戏文件夹。'
}
$qqtManifest = Get-Content -LiteralPath (Join-Path $PackageDirectory 'manifest.json') -Raw -Encoding UTF8 | ConvertFrom-Json
if ((Hash (Join-Path $qqtClient 'Client.exe')) -ne $qqtManifest.client_sha256) { throw '客户端版本不对应，保留原文件。' }
$qqtRunning = @(Get-CimInstance Win32_Process -Filter "Name='Client.exe'" | Where-Object {
    $_.ExecutablePath -and [IO.Path]::GetFullPath($_.ExecutablePath) -eq (Join-Path $qqtClient 'Client.exe')
})
if ($qqtRunning.Count) { throw '请先关闭这个目录的游戏窗口，然后重新安装。服务器不需要关闭。' }
foreach ($qqtItem in $qqtManifest.payload) {
    if ((Hash (Join-Path $PackageDirectory ('payload\' + $qqtItem.name))) -ne $qqtItem.sha256) { throw '补丁校验失败，请重新解压。' }
}
foreach ($qqtBinary in @('d3d8.dll','qqtfeatures.pyd')) {
    $qqtAllowed = @($qqtManifest.allowed_preimages.$qqtBinary) + @(($qqtManifest.payload | Where-Object name -eq $qqtBinary).sha256)
    if ((Hash (Join-Path $qqtClient $qqtBinary)) -notin $qqtAllowed) { throw ($qqtBinary + ' 含有其他修改，保留原文件，请把版本信息告知海豚。') }
}
# Replace one existing marshal string. Never regenerate the full feature UI:
# the prefix contains installed health-slider, countdown and other UI fixes.
$qqtUIPath = Join-Path $qqtClient 'res\uiRes\uiMain.pyc'
$qqtOldUI = [IO.File]::ReadAllBytes($qqtUIPath)
$qqtASCII = [Text.Encoding]::ASCII
$qqtText = $qqtASCII.GetString($qqtOldUI)
$qqtFeature = $qqtText.IndexOf('# QQT_FEATURE_UI_V1')
$qqtStart = if ($qqtFeature -ge 0) { $qqtText.LastIndexOf('# coding:', $qqtFeature) } else { -1 }
if ($qqtStart -lt 5 -or $qqtOldUI[$qqtStart-5] -ne 115) { throw '无法识别现有 UI，保留原文件。' }
$qqtSize = [BitConverter]::ToInt32($qqtOldUI, $qqtStart-4)
if ($qqtSize -lt 1 -or $qqtSize -gt 1048576 -or $qqtStart + $qqtSize -gt $qqtOldUI.Length) { throw 'UI 长度无效。' }
$qqtOldPayload = $qqtText.Substring($qqtStart, $qqtSize)
for ($qqtByte = $qqtStart; $qqtByte -lt $qqtStart + $qqtSize; $qqtByte++) {
    if ($qqtOldUI[$qqtByte] -gt 127) { throw '现有 UI 源码编码不同，保留原文件。' }
}
$qqtMarker = '# Native 800x600 coordinates follow the renderer''s existing input transform.'
$qqtAt = $qqtOldPayload.IndexOf($qqtMarker)
if ($qqtAt -lt 0 -or $qqtOldPayload.LastIndexOf($qqtMarker) -ne $qqtAt -or
    -not $qqtOldPayload.TrimEnd().EndsWith('UI.children.qqtSpectator = QQTSpectator')) { throw '旁观 UI 已有其他修改，保留原文件。' }
$qqtFragmentStart = $qqtOldPayload.LastIndexOf('# coding:', $qqtAt)
if ($qqtFragmentStart -lt 0) { throw '旁观 UI 边界无效。' }
$qqtFragment = [IO.File]::ReadAllBytes((Join-Path $PackageDirectory 'payload\spectator_fragment.py'))
$qqtPrefix = $qqtASCII.GetBytes($qqtOldPayload.Substring(0, $qqtFragmentStart))
$qqtNewPayload = [byte[]]($qqtPrefix + $qqtFragment)
$qqtNewUI = [byte[]]::new($qqtOldUI.Length + $qqtNewPayload.Length - $qqtSize)
[Array]::Copy($qqtOldUI, 0, $qqtNewUI, 0, $qqtStart-4)
[Array]::Copy([BitConverter]::GetBytes([int]$qqtNewPayload.Length), 0, $qqtNewUI, $qqtStart-4, 4)
[Array]::Copy($qqtNewPayload, 0, $qqtNewUI, $qqtStart, $qqtNewPayload.Length)
[Array]::Copy($qqtOldUI, $qqtStart+$qqtSize, $qqtNewUI, $qqtStart+$qqtNewPayload.Length, $qqtOldUI.Length-$qqtStart-$qqtSize)
$qqtBackup = Join-Path $qqtClient ('spectator-roster-backup-' + [DateTime]::UtcNow.ToString('yyyyMMdd-HHmmss') + '-' + [Guid]::NewGuid().ToString('N').Substring(0,8))
$qqtTargets = @('res\uiRes\uiMain.pyc','d3d8.dll','qqtfeatures.pyd')
New-Item -ItemType Directory -Path (Join-Path $qqtBackup 'res\uiRes') -Force | Out-Null
$qqtBefore = @{}
foreach ($qqtName in $qqtTargets) {
    $qqtBefore[$qqtName] = Hash (Join-Path $qqtClient $qqtName)
    Copy-Item -LiteralPath (Join-Path $qqtClient $qqtName) -Destination (Join-Path $qqtBackup $qqtName)
}
try {
    [IO.File]::WriteAllBytes($qqtUIPath, $qqtNewUI)
    foreach ($qqtBinary in @('d3d8.dll','qqtfeatures.pyd')) {
        Copy-Item -LiteralPath (Join-Path $PackageDirectory ('payload\' + $qqtBinary)) -Destination (Join-Path $qqtClient $qqtBinary) -Force
        $qqtExpected = ($qqtManifest.payload | Where-Object name -eq $qqtBinary).sha256
        if ((Hash (Join-Path $qqtClient $qqtBinary)) -ne $qqtExpected) { throw '安装后文件校验失败。' }
    }
    $qqtAfter = @{}
    foreach ($qqtName in $qqtTargets) { $qqtAfter[$qqtName] = Hash (Join-Path $qqtClient $qqtName) }
    @{ kind='spectator-side-roster-client-only'; installed_utc=[DateTime]::UtcNow.ToString('o'); client_root=$qqtClient;
       source_commit=$qqtManifest.source_commit; backup=$qqtBackup; before=$qqtBefore; after=$qqtAfter;
       server_changed=$false; version_changed=$false; other_ui_features_preserved=$true; restart_client_required=$true } |
        ConvertTo-Json -Depth 8 | Set-Content -LiteralPath (Join-Path $qqtClient 'spectator-roster-installation.json') -Encoding UTF8
} catch {
    foreach ($qqtName in $qqtTargets) { Copy-Item -LiteralPath (Join-Path $qqtBackup $qqtName) -Destination (Join-Path $qqtClient $qqtName) -Force }
    throw
}
Write-Output '安装完成：旁观右侧显示昵称和 ID。参战玩家和巡查都需安装此补丁。版本号未改，服务器无需更新。'
