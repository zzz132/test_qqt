[CmdletBinding()]
param(
    [ValidateSet('Start','Check','Lag','Disconnect','Recovered','Stop','Export','Restore')]
    [string]$Action = 'Start',
    [string]$ClientRoot,
    [switch]$DeepObjects,
    [switch]$NoGameLaunch
)
$ErrorActionPreference = 'Stop'
Set-StrictMode -Version 2

# Run from the small reviewed bundle, outside runtime/client-patched. The
# ordinary game launcher remains responsible for admission and credentials.
if (-not ('QqtLongSessionPath' -as [type])) {
    Add-Type -TypeDefinition @'
using System;
using System.IO;
using System.Text;
using System.Runtime.InteropServices;
using Microsoft.Win32.SafeHandles;
public static class QqtLongSessionPath {
  [DllImport("kernel32.dll", CharSet=CharSet.Unicode, SetLastError=true)]
  static extern SafeFileHandle CreateFile(string path, uint access, uint share, IntPtr sec, uint mode, uint flags, IntPtr template);
  [DllImport("kernel32.dll", CharSet=CharSet.Unicode, SetLastError=true)]
  static extern uint GetFinalPathNameByHandle(SafeFileHandle handle, StringBuilder path, uint length, uint flags);
  [DllImport("kernel32.dll", CharSet=CharSet.Unicode, SetLastError=true)]
  static extern bool CreateDirectory(string path, IntPtr attributes);
  public static bool TryCreateLockDirectory(string path) {
    if(CreateDirectory(path,IntPtr.Zero)) return true;
    int error=Marshal.GetLastWin32Error();
    if(error==183) return false;
    throw new IOException("Cannot create UI snapshot lock: "+error);
  }
  public static void ReplaceFile(string source, string target) { File.Replace(source,target,null); }
  public static string Resolve(string path) {
    using (var h=CreateFile(Path.GetFullPath(path),0,7,IntPtr.Zero,3,0x02000000,IntPtr.Zero)) {
      if (h.IsInvalid) throw new IOException("Cannot resolve existing path: "+path);
      var b=new StringBuilder(32768); var n=GetFinalPathNameByHandle(h,b,(uint)b.Capacity,0);
      if(n==0 || n>=b.Capacity) throw new IOException("Cannot resolve final path: "+path);
      string s=b.ToString();
      if(s.StartsWith(@"\\?\UNC\")) return @"\\"+s.Substring(8);
      return s.StartsWith(@"\\?\") ? s.Substring(4) : s;
    }
  }
}
public sealed class QqtLongSessionLimitedStream : Stream {
  readonly FileStream stream;
  readonly long limit;
  public QqtLongSessionLimitedStream(string path, long maxBytes) {
    stream=new FileStream(path,FileMode.CreateNew,FileAccess.Write,FileShare.None); limit=maxBytes;
  }
  public override bool CanRead { get { return false; } }
  public override bool CanSeek { get { return false; } }
  public override bool CanWrite { get { return true; } }
  public override long Length { get { return stream.Length; } }
  public override long Position { get { return stream.Position; } set { throw new NotSupportedException(); } }
  public override void Flush() { stream.Flush(); }
  public override int Read(byte[] buffer,int offset,int count) { throw new NotSupportedException(); }
  public override long Seek(long offset,SeekOrigin origin) { throw new NotSupportedException(); }
  public override void SetLength(long value) { throw new NotSupportedException(); }
  public override void Write(byte[] buffer,int offset,int count) {
    if(count<0 || stream.Position>limit-count) throw new IOException("Monitoring export exceeds 16 MiB.");
    stream.Write(buffer,offset,count);
  }
  protected override void Dispose(bool disposing) { if(disposing) stream.Dispose(); base.Dispose(disposing); }
}
'@
}

function Get-Sha([string]$Path) {
    return (Get-FileHash -LiteralPath $Path -Algorithm SHA256).Hash.ToLowerInvariant()
}
function Read-Json([string]$Path) {
    return Get-Content -LiteralPath $Path -Raw -Encoding UTF8 | ConvertFrom-Json
}
function Write-Json([string]$Path, $Value) {
    $text = ($Value | ConvertTo-Json -Depth 12) + "`n"
    [IO.File]::WriteAllText($Path, $text, (New-Object Text.UTF8Encoding($false)))
}
function Is-Inside([string]$Path, [string]$Parent) {
    return $Path.StartsWith($Parent.TrimEnd('\') + '\', [StringComparison]::OrdinalIgnoreCase)
}
function Ensure-ChildDirectory([string]$Root, [string]$Relative) {
    $current = $Root
    foreach ($part in $Relative.Split('\')) {
        if (-not $part -or $part -eq '.' -or $part -eq '..' -or $part.Contains(':')) { throw '非法子目录。' }
        $current = Join-Path $current $part
        if (Test-Path -LiteralPath $current) {
            if ([QqtLongSessionPath]::Resolve($current) -ne [IO.Path]::GetFullPath($current)) { throw '监测目录存在兼容链接，停止写入。' }
        } else { [IO.Directory]::CreateDirectory($current) | Out-Null }
        if (-not (Is-Inside ([QqtLongSessionPath]::Resolve($current)) $Root)) { throw '监测目录指向客户端以外。' }
    }
    return $current
}
function Get-BoundedFiles([string]$Directory) {
    $rootEntry = Get-Item -LiteralPath $Directory -Force
    if (-not $rootEntry.PSIsContainer -or ($rootEntry.Attributes -band [IO.FileAttributes]::ReparsePoint) -ne 0) {
        throw '监测记录根目录不是普通目录，停止遍历。'
    }
    $pending = New-Object 'Collections.Generic.Queue[string]'
    $pending.Enqueue($Directory)
    $visited = 0
    $fileCount = 0
    while ($pending.Count -gt 0) {
        $parent = $pending.Dequeue()
        $visited += 1
        if ($visited -gt 128) { throw '监测记录目录数量超过上限。' }
        foreach ($entry in @(Get-ChildItem -LiteralPath $parent -Force)) {
            if (($entry.Attributes -band [IO.FileAttributes]::ReparsePoint) -ne 0) { throw '监测记录中存在链接，停止遍历。' }
            if ($entry.PSIsContainer) { $pending.Enqueue($entry.FullName) }
            else {
                $fileCount += 1
                if ($fileCount -gt 1024) { throw '监测记录文件数量超过上限。' }
                Write-Output $entry
            }
        }
    }
}
function Require-Hash([string]$Path, [string]$Expected) {
    if ($Expected -notmatch '^[0-9a-f]{64}$' -or (Get-Sha $Path) -ne $Expected) {
        throw "文件校验不匹配，未修改客户端：$Path"
    }
}
function Set-BytesAtomic([string]$Target, [string]$Source) {
    $temporary = $Target + '.monitor-' + [Guid]::NewGuid().ToString('N') + '.tmp'
    try {
        [IO.File]::Copy($Source, $temporary, $false)
        [QqtLongSessionPath]::ReplaceFile($temporary, $Target)
    } finally {
        if ([IO.File]::Exists($temporary)) { [IO.File]::Delete($temporary) }
    }
}
function Select-ClientRoot {
    if ($ClientRoot) { return $ClientRoot }
    $candidates = New-Object 'Collections.Generic.List[string]'
    $selection = Join-Path $PSScriptRoot 'selected-test-client.json'
    if (Test-Path -LiteralPath $selection) {
        try { $candidates.Add([string](Read-Json $selection).client_root) } catch { }
    }
    $keys = @(
        'HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall\{BE5DAFD0-08FA-56B4-AB62-AA2561F3B0D2}_is1',
        'HKLM:\Software\Microsoft\Windows\CurrentVersion\Uninstall\{BE5DAFD0-08FA-56B4-AB62-AA2561F3B0D2}_is1'
    )
    foreach ($key in $keys) {
        $entry = Get-ItemProperty -LiteralPath $key -ErrorAction SilentlyContinue
        if ($entry -and $entry.PSObject.Properties['InstallLocation']) { $candidates.Add([string]$entry.InstallLocation) }
    }
    foreach ($candidate in $candidates) {
        try {
            $valid = Validate-Client $candidate $package -AllowRecovery:($Action -eq 'Restore')
            if ($Action -eq 'Start' -or $Action -eq 'Restore') { Assert-WritableInstallTarget $valid.root }
            return $valid.root
        } catch { }
    }
    if ($Action -eq 'Check') { throw 'Check需要显式指定-ClientRoot。' }
    Add-Type -AssemblyName System.Windows.Forms
    $dialog = New-Object Windows.Forms.FolderBrowserDialog
    $dialog.Description = '请选择已安装的152测试服客户端目录，目录内应有QQTang-Client.exe。'
    $dialog.ShowNewFolderButton = $false
    try {
        if ($dialog.ShowDialog() -ne [Windows.Forms.DialogResult]::OK) { throw '已取消，未修改客户端。' }
        return $dialog.SelectedPath
    } finally { $dialog.Dispose() }
}
function Assert-ClientClosed([string]$Root) {
    $names = "Name='Client.exe' OR Name='QQTang-Client.exe' OR Name='qqt-launcher-core.exe' OR Name='qqt-login-immediate.exe'"
    foreach ($process in @(Get-CimInstance Win32_Process -Filter $names)) {
        if (-not $process.ExecutablePath) { throw "无法核对客户端进程路径，停止写入。PID=$($process.ProcessId)" }
        $path = [QqtLongSessionPath]::Resolve($process.ExecutablePath)
        if (Is-Inside $path $Root) { throw "请先退出此测试客户端和启动器，再重试。PID=$($process.ProcessId)" }
    }
}
function Assert-WritableInstallTarget([string]$Root) {
    # Frozen public build inputs may be read by Check, never patched or used as
    # a running installation. The deployment window selects an isolated copy.
    if ($Root -match '(?i)(^|\\)(stage-client|stage-server|installer-check-work|base-validation-inputs|feature-ui-inputs|打包批次)(\\|$)') {
        throw '这是冻结构建或发行目录，只能只读检查。请选择独立测试安装目录。'
    }
}
function Assert-ObserverStopped([string]$ActivePath, [string]$MonitorPath) {
    if (-not (Test-Path -LiteralPath $ActivePath)) { return }
    $active = Read-Json $ActivePath
    if (-not $active.PSObject.Properties['observer_created_utc_ticks'] -or
        -not $active.PSObject.Properties['observer_pid']) { throw '监测会话身份记录不完整，请先结束原采集。' }
    try { $running = [Diagnostics.Process]::GetProcessById([int]$active.observer_pid) }
    catch [ArgumentException] { return }
    try {
        if ($running.HasExited) { return }
        if ($running.StartTime.ToUniversalTime().Ticks -ne [long]$active.observer_created_utc_ticks) { return }
        $actual = [QqtLongSessionPath]::Resolve($running.MainModule.FileName)
        if ($actual.Equals([QqtLongSessionPath]::Resolve($MonitorPath),[StringComparison]::OrdinalIgnoreCase)) {
            throw '已有采集正在运行，请先使用“结束并导出”，再开始新采集或恢复界面。'
        }
    } finally { $running.Dispose() }
}
function Test-ObserverReady($Observer, [string]$Session, [string]$Root) {
    $Observer.Refresh()
    if ($Observer.HasExited) { throw '监测器已退出，未启动游戏。' }
    $metadataPath = Join-Path $Session 'session.json'
    $tracePath = Join-Path $Session 'trace-0.jsonl'
    if (-not (Test-Path -LiteralPath $metadataPath) -or -not (Test-Path -LiteralPath $tracePath)) { return $false }
    try {
        $metadata = Read-Json $metadataPath
        $first = Get-Content -LiteralPath $tracePath -Encoding UTF8 -TotalCount 1 | ConvertFrom-Json
    } catch { return $false } # A file may still be in its first write.
    if ($null -eq $metadata -or $null -eq $first) { return $false }
    if ($metadata.schema -ne 1 -or $metadata.root -ne $Root -or
        $metadata.exact_executable -ne (Join-Path $Root 'runtime\client-patched\Client.exe') -or
        $metadata.session_byte_limit -ne 32MB -or $metadata.internal_byte_limit -ne 4MB -or
        $metadata.max_identities -ne 16 -or $metadata.interval_seconds -ne 5 -or
        $metadata.duration_seconds -ne 14400 -or $first.schema -ne 1 -or $first.event -ne 'start') {
        throw '监测器就绪信息不匹配，未启动游戏。'
    }
    $Observer.Refresh()
    if ($Observer.HasExited) { throw '监测器已退出，未启动游戏。' }
    return $true
}
function Test-SummaryComplete([string]$Session) {
    $path = Join-Path $Session 'summary.json'
    if (-not (Test-Path -LiteralPath $path)) { return $false }
    try { $summary = Read-Json $path } catch { return $false }
    if ($null -eq $summary) { return $false }
    return ($summary.PSObject.Properties['schema'] -and $summary.schema -eq 1 -and
            $summary.PSObject.Properties['reason'] -and [bool]$summary.reason -and
            $summary.PSObject.Properties['elapsed_ms'] -and $summary.elapsed_ms -ge 0)
}
function Acquire-UiSnapshotLock([string]$Session) {
    $directory = Join-Path $Session 'ui'
    if (-not (Test-Path -LiteralPath $directory)) { return $null }
    if ([QqtLongSessionPath]::Resolve($directory) -ne [IO.Path]::GetFullPath($directory)) { throw 'UI监测目录包含兼容链接。' }
    $path = Join-Path $directory 'ui-write.lock'
    $deadline = [DateTime]::UtcNow.AddSeconds(2)
    do {
        if ([QqtLongSessionPath]::TryCreateLockDirectory($path)) { return $path }
        Start-Sleep -Milliseconds 100
    } while ([DateTime]::UtcNow -lt $deadline)
    throw 'UI记录尚在写入或有未知锁，稍后重试导出；不会删除已有锁。'
}
function Validate-Client([string]$Root, $Package, [switch]$AllowRecovery) {
    $rootPath = [QqtLongSessionPath]::Resolve($Root)
    $clientDirectory = Join-Path $rootPath 'runtime\client-patched'
    $toolDirectory = [QqtLongSessionPath]::Resolve($PSScriptRoot)
    if ($toolDirectory.Equals($clientDirectory,[StringComparison]::OrdinalIgnoreCase) -or
        (Is-Inside $toolDirectory $clientDirectory)) {
        throw '监测工具不能放在runtime\client-patched内，请移到安装目录外。'
    }
    foreach ($relative in @('QQTang-Client.exe','runtime\client-patched\Client.exe',
                            'runtime\client-patched\res\uiRes\uiMain.pyc','release-manifest.json','configs\network.json')) {
        $path = [QqtLongSessionPath]::Resolve((Join-Path $rootPath $relative))
        if (-not (Is-Inside $path $rootPath)) { throw "客户端文件指向目录外，停止：$relative" }
    }
    $network = Read-Json (Join-Path $rootPath 'configs\network.json')
    if ($network.mode -ne 'remote-host' -or $network.server_ip -ne '152.136.174.65' -or
        $network.client_server_ip -ne '152.136.174.65') { throw '只支持152测试服，不修改正式服客户端。' }
    foreach ($entry in $Package.protected_files) {
        $protected = [QqtLongSessionPath]::Resolve((Join-Path $rootPath $entry.path))
        if (-not (Is-Inside $protected $rootPath)) { throw '受保护组件指向目录外。' }
        Require-Hash $protected $entry.sha256
    }
    $ui = Get-Sha (Join-Path $rootPath 'runtime\client-patched\res\uiRes\uiMain.pyc')
    $manifest = Get-Sha (Join-Path $rootPath 'release-manifest.json')
    $base = $ui -eq $Package.base_ui_sha256 -and $manifest -eq $Package.base_manifest_sha256
    $patched = $ui -eq $Package.patched_ui_sha256 -and $manifest -eq $Package.patched_manifest_sha256
    $known = $ui -in @($Package.base_ui_sha256,$Package.patched_ui_sha256) -and
             $manifest -in @($Package.base_manifest_sha256,$Package.patched_manifest_sha256)
    if (-not ($base -or $patched) -and -not ($AllowRecovery -and $known)) {
        throw '客户端组件与已验证测试版不匹配，请使用配套152完整安装器；已知中断状态可用恢复入口。'
    }
    return @{root=$rootPath; base=$base; patched=$patched; mixed_known=($known -and -not ($base -or $patched))}
}

$packagePath = Join-Path $PSScriptRoot 'monitor-package.json'
$package = Read-Json $packagePath
if ($package.schema_version -ne 1 -or $package.server_ip -ne '152.136.174.65') { throw '监测包版本或地址不匹配。' }
foreach ($entry in $package.bundle_files) {
    if ($entry.path -match '(^[\\/]|:|(^|[\\/])\.\.([\\/]|$))') { throw '非法监测包路径。' }
    Require-Hash (Join-Path $PSScriptRoot $entry.path) $entry.sha256
}
$selected = Select-ClientRoot
$client = Validate-Client $selected $package -AllowRecovery:($Action -eq 'Restore')
$rootPath = $client.root
$uiPath = Join-Path $rootPath 'runtime\client-patched\res\uiRes\uiMain.pyc'
$manifestPath = Join-Path $rootPath 'release-manifest.json'
$recordRoot = Join-Path $rootPath 'monitor-records'
$backupRoot = Join-Path $rootPath 'monitor-tools\baseline-backup'
$activePath = Join-Path $PSScriptRoot 'active-session.json'

if ($Action -eq 'Check') {
    @{status='validated'; client_root=$rootPath; base=$client.base; monitoring_layer=$client.patched;
      server_ip='152.136.174.65'; files_changed=$false; game_started=$false} | ConvertTo-Json -Compress
    exit 0
}
if ($Action -eq 'Start' -or $Action -eq 'Restore') {
    Assert-WritableInstallTarget $rootPath
    Assert-ClientClosed $rootPath
    Assert-ObserverStopped $activePath (Join-Path $PSScriptRoot 'qqt-client-monitor.exe')
    if ($Action -eq 'Start' -and (Test-Path -LiteralPath $recordRoot)) {
        $oldRecords = @(Get-BoundedFiles $recordRoot)
        if ($oldRecords.Count -gt 0) { throw '请先导出并移走旧监测记录，再开始新一轮；本目录只保留一轮32MiB以内的记录。' }
    }
}
Write-Json (Join-Path $PSScriptRoot 'selected-test-client.json') @{client_root=$rootPath}

if ($Action -eq 'Start' -or $Action -eq 'Restore') {
    if ($Action -eq 'Start' -and $client.base) {
        $backupRoot = Ensure-ChildDirectory $rootPath 'monitor-tools\baseline-backup'
        foreach ($pair in @(@($uiPath,'uiMain.pyc',$package.base_ui_sha256),
                            @($manifestPath,'release-manifest.json',$package.base_manifest_sha256))) {
            $backup = Join-Path $backupRoot $pair[1]
            if (-not [IO.File]::Exists($backup)) { [IO.File]::Copy($pair[0],$backup,$false) }
            Require-Hash $backup $pair[2]
        }
        try {
            Set-BytesAtomic $uiPath (Join-Path $PSScriptRoot 'uiMain.monitor.pyc')
            Set-BytesAtomic $manifestPath (Join-Path $PSScriptRoot 'release-manifest.monitor.json')
            $client = Validate-Client $rootPath $package
        } catch {
            Set-BytesAtomic $uiPath (Join-Path $backupRoot 'uiMain.pyc')
            Set-BytesAtomic $manifestPath (Join-Path $backupRoot 'release-manifest.json')
            throw
        }
    }
    if ($Action -eq 'Restore') {
        if (-not $client.base) {
            Require-Hash (Join-Path $backupRoot 'uiMain.pyc') $package.base_ui_sha256
            Require-Hash (Join-Path $backupRoot 'release-manifest.json') $package.base_manifest_sha256
            Set-BytesAtomic $uiPath (Join-Path $backupRoot 'uiMain.pyc')
            Set-BytesAtomic $manifestPath (Join-Path $backupRoot 'release-manifest.json')
        }
        Write-Host '已恢复原测试版界面，账号和原生组件未改。'
        exit 0
    }
    $recordRoot = Ensure-ChildDirectory $rootPath 'monitor-records'
    $records = @(Get-BoundedFiles $recordRoot)
    [long]$bytes = 0
    foreach ($record in $records) { $bytes += [long]$record.Length }
    # Reserve the entire next session before starting. A session is bounded at
    # 32 MiB, including shared UI records. Do not accumulate sessions silently.
    if ($bytes -gt 0) { throw '请先导出并移走旧监测记录，再开始新一轮；本目录只保留一轮32MiB以内的记录。' }
    $token = [Guid]::NewGuid().ToString('N')
    $session = Join-Path $recordRoot ((Get-Date).ToUniversalTime().ToString('yyyyMMddTHHmmssZ')+'-'+$token.Substring(0,8))
    $monitor = Join-Path $PSScriptRoot 'qqt-client-monitor.exe'
    $arguments = @('--root',('"'+$rootPath+'"'),'--output',('"'+$session+'"'),
                   '--internal-dir',('"'+(Join-Path $session 'ui')+'"'),'--session-token',$token,
                   '--duration','4h','--interval','5s','--native-counter')
    $observer = Start-Process -FilePath $monitor -ArgumentList $arguments -WindowStyle Hidden -PassThru
    try {
        $deadline = [DateTime]::UtcNow.AddSeconds(10)
        while (-not (Test-ObserverReady $observer $session $rootPath)) {
            if ([DateTime]::UtcNow -gt $deadline) { throw '监测器未正常就绪，未启动游戏。' }
            Start-Sleep -Milliseconds 200
        }
        Write-Json $activePath @{client_root=$rootPath; session=$session; observer_pid=$observer.Id;
                               observer_created_utc_ticks=$observer.StartTime.ToUniversalTime().Ticks}
        $env:QQT_LONG_SESSION_MONITOR = '1'
        $env:QQT_LONG_SESSION_DIR = Join-Path $session 'ui'
        $env:QQT_LONG_SESSION_TOKEN = $token
        $env:QQT_LONG_SESSION_GC = $(if ($DeepObjects) {'1'} else {'0'})
        if (-not $NoGameLaunch) {
            # Only reached when the user manually runs this entry point.
            Start-Process -FilePath (Join-Path $rootPath 'QQTang-Client.exe') -WorkingDirectory $rootPath
        }
        Write-Host '监测已就绪。发生卡顿时双击“03-标记卡顿”，结束后双击“06-停止并导出”。'
    } catch {
        # Only this newly spawned observer is owned here. Failed readiness or
        # launcher startup must not leave a hidden four-hour observer behind.
        try {
            if (Test-Path -LiteralPath $session) {
                [IO.File]::WriteAllText((Join-Path $session 'stop.flag'),'startup_failed',[Text.Encoding]::ASCII)
            }
            $observer.Refresh()
            if (-not $observer.HasExited -and -not $observer.WaitForExit(6000)) { $observer.Kill() }
        } catch { Write-Warning '监测器启动失败后的收尾未完成，请保留现场记录。' }
        throw
    } finally { $observer.Dispose() }
    exit 0
}

if (-not (Test-Path -LiteralPath $activePath)) { throw '尚无本监测包启动的采集会话。' }
$active = Read-Json $activePath
if ([QqtLongSessionPath]::Resolve($active.client_root) -ne $rootPath) { throw '采集会话与所选测试客户端不同。' }
$session = [QqtLongSessionPath]::Resolve($active.session)
if (-not (Is-Inside $session ([QqtLongSessionPath]::Resolve($recordRoot)))) { throw '采集目录不在本客户端监测目录内。' }
if ($Action -in @('Lag','Disconnect','Recovered')) {
    [IO.File]::WriteAllText((Join-Path $session 'mark.flag'),$Action.ToLowerInvariant(),[Text.Encoding]::ASCII)
    Write-Host '已标记当前现象。'
    exit 0
}
if ($Action -eq 'Stop' -or $Action -eq 'Export') {
    [IO.File]::WriteAllText((Join-Path $session 'stop.flag'),'operator_stop',[Text.Encoding]::ASCII)
    $deadline = [DateTime]::UtcNow.AddSeconds(8)
    while (-not (Test-SummaryComplete $session) -and [DateTime]::UtcNow -lt $deadline) {
        Start-Sleep -Milliseconds 200
    }
    if ($Action -eq 'Export') {
        if (-not (Test-SummaryComplete $session)) { throw '监测器尚未完整收尾，请稍后再导出。' }
        Add-Type -AssemblyName System.IO.Compression
        Add-Type -AssemblyName System.IO.Compression.FileSystem
        $snapshotLock = Acquire-UiSnapshotLock $session
        $export = Join-Path $PSScriptRoot ('监测记录-'+[IO.Path]::GetFileName($session)+'.zip')
        $stream = $null
        try {
            if (Test-Path -LiteralPath $export) { throw "本轮已导出，请保留已有记录：$export" }
            $stream = New-Object QqtLongSessionLimitedStream($export,16MB)
            $archive = New-Object IO.Compression.ZipArchive($stream,[IO.Compression.ZipArchiveMode]::Create,$true)
            try {
                # A locked snapshot is consistent even when the UI has not
                # acknowledged its final callback. Do not claim a sealed tail.
                $note = $archive.CreateEntry('export-status.json')
                $noteStream = $note.Open()
                try {
                    $noteText = @{schema=1;ui_snapshot_locked=[bool]$snapshotLock;
                                  ui_final_stop_acknowledgement_checked=$false;ui_tail_may_be_incomplete=$true} | ConvertTo-Json -Compress
                    $noteBytes = [Text.Encoding]::UTF8.GetBytes($noteText)
                    $noteStream.Write($noteBytes,0,$noteBytes.Length)
                } finally { $noteStream.Dispose() }
                foreach ($file in @(Get-BoundedFiles $session)) {
                    $real = [QqtLongSessionPath]::Resolve($file.FullName)
                    if (-not (Is-Inside $real $session)) { throw '监测文件指向会话目录外，停止导出。' }
                    $relative = $real.Substring($session.Length+1).Replace('\','/')
                    if ($relative -match '^(trace-[0-3]\.jsonl|summary\.json|session\.json|ui/ui-[0-9]+-[0-9]+(-2)?\.tsv)$') {
                        [IO.Compression.ZipFileExtensions]::CreateEntryFromFile($archive,$real,$relative) | Out-Null
                    }
                }
            } finally { $archive.Dispose() }
        } catch {
            if ($stream) {
                $stream.Dispose()
                if ([IO.File]::Exists($export)) { [IO.File]::Delete($export) }
            }
            throw
        } finally {
            if ($stream) { $stream.Dispose() }
            if ($snapshotLock) { [IO.Directory]::Delete($snapshotLock) }
        }
        Write-Host ('记录已导出：'+$export)
    }
    exit 0
}
