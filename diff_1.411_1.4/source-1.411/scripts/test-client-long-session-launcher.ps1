[CmdletBinding()]
param([Parameter(Mandatory=$true)][string]$OutputDirectory)
$ErrorActionPreference = 'Stop'
Set-StrictMode -Version 2
$sourcePath = Join-Path $PSScriptRoot 'client-long-session.ps1'
$sourceRaw = [IO.File]::ReadAllBytes($sourcePath)
$sourceHash = (Get-FileHash -LiteralPath $sourcePath -Algorithm SHA256).Hash.ToLowerInvariant()
if ($PSVersionTable.PSVersion.Major -ne 5 -or $PSVersionTable.PSVersion.Minor -ne 1) {
    throw 'Run this independent test with Windows PowerShell 5.1.'
}
if (Test-Path -LiteralPath $OutputDirectory) { throw 'Use a new, exclusively owned fixture directory.' }
$fixtureRoot = [IO.Path]::GetFullPath($OutputDirectory)
[IO.Directory]::CreateDirectory($fixtureRoot) | Out-Null
$parseTokens = $null
$parseErrors = $null
$ast = [Management.Automation.Language.Parser]::ParseFile($sourcePath,[ref]$parseTokens,[ref]$parseErrors)
if ($parseErrors.Count -ne 0) { throw ($parseErrors | Out-String) }
$typeStatement = @($ast.EndBlock.Statements | Where-Object { $_.Extent.Text.Contains('Add-Type -TypeDefinition') })[0]
Invoke-Expression $typeStatement.Extent.Text
foreach ($definition in @($ast.FindAll({param($node) $node -is [Management.Automation.Language.FunctionDefinitionAst]},$true))) {
    # AST extraction has no original script filename/automatic PSScriptRoot.
    # Bind only that automatic directory value to the explicit fake bundle.
    Invoke-Expression ($definition.Extent.Text.Replace('$PSScriptRoot','$script:FixtureToolRoot'))
}
$script:results = New-Object Collections.ArrayList
function Assert-True($Condition,[string]$Message) { if (-not $Condition) { throw $Message } }
function Assert-Throws([scriptblock]$Body) {
    $caught = $false
    try { & $Body | Out-Null } catch { $caught = $true }
    Assert-True $caught 'Expected rejection was absent.'
}
function Test-Case([string]$Name,[scriptblock]$Body) {
    try { & $Body | Out-Null; [void]$script:results.Add(@{name=$Name;status='PASS'}); Write-Output ('PASS '+$Name) }
    catch { [void]$script:results.Add(@{name=$Name;status='FAIL';error=$_.Exception.Message}); Write-Output ('FAIL '+$Name+' '+$_.Exception.Message) }
}
function Put([string]$Path,[string]$Text) {
    [IO.Directory]::CreateDirectory([IO.Path]::GetDirectoryName($Path)) | Out-Null
    [IO.File]::WriteAllText($Path,$Text,(New-Object Text.UTF8Encoding($false)))
}
function New-ObserverStub([bool]$Exited=$false) {
    $value = [pscustomobject]@{HasExited=$Exited;Refreshes=0}
    $value | Add-Member -MemberType ScriptMethod -Name Refresh -Value { $this.Refreshes += 1 }
    return $value
}
function New-ReadySession([string]$Name) {
    $directory = Join-Path $fixtureRoot $Name
    [IO.Directory]::CreateDirectory($directory) | Out-Null
    Write-Json (Join-Path $directory 'session.json') @{
        schema=1;root=$clientRoot;exact_executable=$clientPath;
        session_byte_limit=32MB;internal_byte_limit=4MB;max_identities=16;
        interval_seconds=5;duration_seconds=14400
    }
    Put (Join-Path $directory 'trace-0.jsonl') "{`"schema`":1,`"event`":`"start`"}`n"
    return $directory
}
$clientRoot = Join-Path $fixtureRoot 'independent-installed-152-fixture'
$toolRoot = Join-Path $fixtureRoot 'external-tool-bundle'
[IO.Directory]::CreateDirectory($toolRoot) | Out-Null
$script:FixtureToolRoot = $toolRoot
$uiPath = Join-Path $clientRoot 'runtime\client-patched\res\uiRes\uiMain.pyc'
$manifestPath = Join-Path $clientRoot 'release-manifest.json'
$clientPath = Join-Path $clientRoot 'runtime\client-patched\Client.exe'
$launcherPath = Join-Path $clientRoot 'QQTang-Client.exe'
$networkPath = Join-Path $clientRoot 'configs\network.json'
$networkText = '{"mode":"remote-host","server_ip":"152.136.174.65","client_server_ip":"152.136.174.65"}'
Put $uiPath 'SYNTHETIC BASE UI; NOT BYTECODE'
Put $manifestPath 'SYNTHETIC BASE MANIFEST'
Put $clientPath 'SYNTHETIC NEVER EXECUTED'
Put $launcherPath 'SYNTHETIC NEVER EXECUTED'
Put $networkPath $networkText
Put (Join-Path $toolRoot 'uiMain.monitor.pyc') 'SYNTHETIC PATCHED UI'
Put (Join-Path $toolRoot 'release-manifest.monitor.json') 'SYNTHETIC PATCHED MANIFEST'
$package = [pscustomobject]@{
    schema_version=1;server_ip='152.136.174.65';
    base_ui_sha256=(Get-Sha $uiPath);base_manifest_sha256=(Get-Sha $manifestPath);
    patched_ui_sha256=(Get-Sha (Join-Path $toolRoot 'uiMain.monitor.pyc'));
    patched_manifest_sha256=(Get-Sha (Join-Path $toolRoot 'release-manifest.monitor.json'));
    protected_files=@([pscustomobject]@{path='runtime/client-patched/Client.exe';sha256=(Get-Sha $clientPath)});
    bundle_files=@()
}
$script:ProcessFixture = @()
function Get-CimInstance { param($ClassName,$Filter) return $script:ProcessFixture }

# Exercise the actual Start reservation statements, including the empty-array
# behavior under StrictMode 2; do not duplicate the accumulation algorithm.
$startReservationBlock = @($ast.EndBlock.Statements | Where-Object {
    $_ -is [Management.Automation.Language.IfStatementAst] -and
    $_.Clauses[0].Item2.Extent.Text.Contains('$records = @(Get-BoundedFiles $recordRoot)')
})[0].Clauses[0].Item2
$reservationStatements = @($startReservationBlock.Statements)
$reservationStart = -1
$reservationEnd = -1
for ($index = 0; $index -lt $reservationStatements.Count; $index++) {
    if ($reservationStatements[$index].Extent.Text.StartsWith('$records = ')) { $reservationStart = $index }
    if ($reservationStatements[$index].Extent.Text.StartsWith('$token = ')) { $reservationEnd = $index }
}
Assert-True ($reservationStart -ge 0 -and $reservationEnd -gt $reservationStart) 'Start reservation statements are missing.'
$script:StartRecordReservation = [scriptblock]::Create((@(
    for ($index = $reservationStart; $index -lt $reservationEnd; $index++) {
        $reservationStatements[$index].Extent.Text
    }
) -join "`n"))

Test-Case 'windows_ps51_parser_and_utf8_bom' {
    Assert-True ($sourceRaw.Length -gt 3 -and $sourceRaw[0] -eq 239 -and $sourceRaw[1] -eq 187 -and $sourceRaw[2] -eq 191) 'Source lacks UTF8 BOM.'
}
Test-Case 'start_reservation_accepts_empty_record_directory' {
    $recordRoot = Join-Path $fixtureRoot 'reservation-empty'
    [IO.Directory]::CreateDirectory($recordRoot) | Out-Null
    . $script:StartRecordReservation
    Assert-True ($records.Count -eq 0 -and $bytes -eq 0) 'An empty first-start directory must reserve zero existing bytes.'
}
Test-Case 'start_reservation_accepts_zero_length_file_array' {
    $recordRoot = Join-Path $fixtureRoot 'reservation-zero-files'
    Put (Join-Path $recordRoot 'one.jsonl') ''
    Put (Join-Path $recordRoot 'two.jsonl') ''
    . $script:StartRecordReservation
    Assert-True ($records.Count -eq 2 -and $bytes -eq 0) 'Zero-length file array has a nonzero reservation.'
}
Test-Case 'start_reservation_counts_small_files_and_rejects_existing_bytes' {
    $recordRoot = Join-Path $fixtureRoot 'reservation-small-files'
    Put (Join-Path $recordRoot 'one.jsonl') 'a'
    Put (Join-Path $recordRoot 'two.jsonl') 'bc'
    $rejected = $false
    try { . $script:StartRecordReservation } catch { $rejected = $true }
    Assert-True ($rejected -and $records.Count -eq 2 -and $bytes -eq 3) 'Start must count and reject the existing three bytes.'
}
Test-Case 'start_reservation_uses_long_for_cumulative_bytes' {
    # Synthetic Length values avoid creating multi-gigabyte test files.
    function Get-BoundedFiles { param([string]$Directory)
        return @([pscustomobject]@{Length=[long]2147483647},[pscustomobject]@{Length=[long]2147483647})
    }
    $recordRoot = Join-Path $fixtureRoot 'reservation-synthetic-lengths'
    $rejected = $false
    try { . $script:StartRecordReservation } catch { $rejected = $true }
    Assert-True ($rejected -and $bytes -eq [long]4294967294 -and $bytes -is [long]) 'Cumulative byte count is not the exact long value or existing bytes were accepted.'
}
Test-Case 'correct_152_baseline_is_readonly' {
    $before = Get-Sha $uiPath
    $v = Validate-Client $clientRoot $package
    Assert-True ($v.base -and -not $v.patched) 'Wrong baseline state.'
    Assert-True ((Get-Sha $uiPath) -eq $before) 'Validation wrote the input.'
}
Test-Case 'reject_non152' {
    try { Put $networkPath $networkText.Replace('152.136.174.65','180.188.24.87'); Assert-Throws { Validate-Client $clientRoot $package } }
    finally { Put $networkPath $networkText }
}
Test-Case 'reject_mixed_or_unknown_ui' {
    try { Put $uiPath 'DIFFERENT CLIENT'; Assert-Throws { Validate-Client $clientRoot $package } }
    finally { Put $uiPath 'SYNTHETIC BASE UI; NOT BYTECODE' }
}
Test-Case 'reject_tool_at_client_patched_root' {
    try { $script:FixtureToolRoot = Split-Path -Parent $clientPath; Assert-Throws { Validate-Client $clientRoot $package } }
    finally { $script:FixtureToolRoot = $toolRoot }
}
Test-Case 'reject_tool_below_client_patched_root' {
    $nested = Join-Path (Split-Path -Parent $clientPath) 'fixture-tool'
    [IO.Directory]::CreateDirectory($nested) | Out-Null
    try { $script:FixtureToolRoot = $nested; Assert-Throws { Validate-Client $clientRoot $package } }
    finally { $script:FixtureToolRoot = $toolRoot }
}
Test-Case 'freeze_stage_write_gate' {
    Assert-Throws { Assert-WritableInstallTarget (Join-Path $fixtureRoot 'stage-client\QQTang-Stage') }
    Assert-Throws { Assert-WritableInstallTarget (Join-Path $fixtureRoot 'installer-check-work\extracted') }
    Assert-WritableInstallTarget $clientRoot
}
Test-Case 'actual_check_entrypoint_on_synthetic_stage_is_readonly' {
    $stage = Join-Path $fixtureRoot 'stage-client\synthetic-frozen-input'
    foreach ($relative in @('QQTang-Client.exe','runtime\client-patched\Client.exe',
        'runtime\client-patched\res\uiRes\uiMain.pyc','release-manifest.json','configs\network.json')) {
        $target = Join-Path $stage $relative
        [IO.Directory]::CreateDirectory([IO.Path]::GetDirectoryName($target)) | Out-Null
        [IO.File]::Copy((Join-Path $clientRoot $relative),$target,$false)
    }
    $checkBundle = Join-Path $fixtureRoot 'actual-check-bundle'
    [IO.Directory]::CreateDirectory($checkBundle) | Out-Null
    [IO.File]::WriteAllBytes((Join-Path $checkBundle 'client-long-session.ps1'),$sourceRaw)
    Write-Json (Join-Path $checkBundle 'monitor-package.json') $package
    $before = Get-Sha (Join-Path $stage 'release-manifest.json')
    $text = & 'C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe' -NoProfile -NonInteractive -ExecutionPolicy Bypass -File (Join-Path $checkBundle 'client-long-session.ps1') -Action Check -ClientRoot $stage 2>&1
    Assert-True ($LASTEXITCODE -eq 0) ('Check failed: '+($text | Out-String))
    $state = ($text | Out-String) | ConvertFrom-Json
    Assert-True ($state.status -eq 'validated' -and -not $state.files_changed -and -not $state.game_started) 'Check was not read only.'
    Assert-True ((Get-Sha (Join-Path $stage 'release-manifest.json')) -eq $before) 'Check changed frozen input.'
    Assert-True (-not (Test-Path -LiteralPath (Join-Path $checkBundle 'selected-test-client.json'))) 'Check wrote selection state.'
}
Test-Case 'active_exact_client_refuses_write' {
    try {
        $script:ProcessFixture = @([pscustomobject]@{ExecutablePath=$clientPath;ProcessId=982341})
        Assert-Throws { Assert-ClientClosed $clientRoot }
    } finally { $script:ProcessFixture = @() }
}
Test-Case 'unresolved_named_process_fails_closed' {
    try {
        $script:ProcessFixture = @([pscustomobject]@{ExecutablePath=$null;ProcessId=982342})
        Assert-Throws { Assert-ClientClosed $clientRoot }
    } finally { $script:ProcessFixture = @() }
}
Test-Case 'other_installation_does_not_block' {
    $other = Join-Path $fixtureRoot 'different-install\Client.exe'
    Put $other 'SYNTHETIC NEVER EXECUTED'
    try { $script:ProcessFixture = @([pscustomobject]@{ExecutablePath=$other;ProcessId=982343}); Assert-ClientClosed $clientRoot }
    finally { $script:ProcessFixture = @() }
}
Test-Case 'observer_identity_rejects_exact_process_without_killing' {
    $self = [Diagnostics.Process]::GetCurrentProcess()
    $active = Join-Path $fixtureRoot 'observer-active.json'
    try {
        Write-Json $active @{observer_pid=$self.Id;observer_created_utc_ticks=$self.StartTime.ToUniversalTime().Ticks}
        Assert-Throws { Assert-ObserverStopped $active $self.MainModule.FileName }
        Assert-True (-not $self.HasExited) 'Observer guard killed a process.'
        Write-Json $active @{observer_pid=$self.Id;observer_created_utc_ticks=($self.StartTime.ToUniversalTime().Ticks-1)}
        Assert-ObserverStopped $active $self.MainModule.FileName
        Write-Json $active @{observer_pid=$self.Id;observer_created_utc_ticks=$self.StartTime.ToUniversalTime().Ticks}
        Assert-ObserverStopped $active $launcherPath
    } finally { $self.Dispose() }
}
Test-Case 'ready_requires_complete_json_not_file_presence' {
    $session = New-ReadySession 'ready-partial'
    $complete = [IO.File]::ReadAllText((Join-Path $session 'session.json'))
    Put (Join-Path $session 'session.json') ''
    $observer = New-ObserverStub
    Assert-True (-not (Test-ObserverReady $observer $session $clientRoot)) 'Zero-byte metadata was ready.'
    Put (Join-Path $session 'session.json') '{"schema":'
    Assert-True (-not (Test-ObserverReady $observer $session $clientRoot)) 'Partial JSON was ready.'
    Put (Join-Path $session 'session.json') $complete
    Put (Join-Path $session 'trace-0.jsonl') ''
    Assert-True (-not (Test-ObserverReady $observer $session $clientRoot)) 'Zero-byte start trace was ready.'
}
Test-Case 'ready_wrong_root_refused' {
    $session = New-ReadySession 'ready-wrong-root'
    $metadata = Read-Json (Join-Path $session 'session.json')
    $metadata.root = Join-Path $fixtureRoot 'another-installation'
    Write-Json (Join-Path $session 'session.json') $metadata
    $observer = New-ObserverStub
    Assert-Throws { Test-ObserverReady $observer $session $clientRoot }
}
Test-Case 'ready_exited_observer_refused_even_with_complete_files' {
    $session = New-ReadySession 'ready-exited'
    $observer = New-ObserverStub $true
    Assert-Throws { Test-ObserverReady $observer $session $clientRoot }
}
Test-Case 'ready_complete_contract_rechecks_process_liveness' {
    $session = New-ReadySession 'ready-valid'
    $observer = New-ObserverStub
    Assert-True (Test-ObserverReady $observer $session $clientRoot) 'Complete ready contract refused.'
    Assert-True ($observer.Refreshes -eq 2) 'Process was not rechecked after metadata read.'
}
Test-Case 'partial_summary_does_not_authorize_export' {
    $session = Join-Path $fixtureRoot 'summary-partial'
    Put (Join-Path $session 'summary.json') ''
    Assert-True (-not (Test-SummaryComplete $session)) 'Zero-byte summary was complete.'
    Put (Join-Path $session 'summary.json') '{"schema":1,"reason":'
    Assert-True (-not (Test-SummaryComplete $session)) 'Partial summary was complete.'
    Put (Join-Path $session 'summary.json') '{"schema":1,"reason":"fixture","elapsed_ms":1}'
    Assert-True (Test-SummaryComplete $session) 'Valid summary was rejected.'
}
Test-Case 'snapshot_lock_is_exclusive_and_keeps_unknown_lock' {
    $session = Join-Path $fixtureRoot 'snapshot-lock'
    [IO.Directory]::CreateDirectory((Join-Path $session 'ui')) | Out-Null
    $lock = Acquire-UiSnapshotLock $session
    Assert-True ([IO.Directory]::Exists($lock)) 'Owned snapshot lock not created.'
    try {
        Assert-True (-not [QqtLongSessionPath]::TryCreateLockDirectory($lock)) 'Existing lock was overwritten.'
        Assert-Throws { Acquire-UiSnapshotLock $session }
        Assert-True ([IO.Directory]::Exists($lock)) 'A competing caller removed an unknown lock.'
    } finally { [IO.Directory]::Delete($lock) }
}
Test-Case 'atomic_replace_does_not_mutate_existing_hardlink' {
    $target = Join-Path $fixtureRoot 'atomic\target.bin'
    $source = Join-Path $fixtureRoot 'atomic\source.bin'
    $alias = Join-Path $fixtureRoot 'atomic\other-link.bin'
    Put $target 'OLD'
    Put $source 'NEW'
    New-Item -ItemType HardLink -Path $alias -Target $target | Out-Null
    Set-BytesAtomic $target $source
    Assert-True ([IO.File]::ReadAllText($target) -eq 'NEW') 'Replace failed.'
    Assert-True ([IO.File]::ReadAllText($alias) -eq 'OLD') 'In-place write changed baseline hardlink.'
    Assert-True ([IO.File]::ReadAllText($source) -eq 'NEW') 'Source changed.'
}
Test-Case 'atomic_locked_target_retains_original' {
    $target = Join-Path $fixtureRoot 'locked\target.bin'
    $source = Join-Path $fixtureRoot 'locked\source.bin'
    Put $target 'ORIGINAL'
    Put $source 'REPLACEMENT'
    $lock = [IO.File]::Open($target,[IO.FileMode]::Open,[IO.FileAccess]::Read,[IO.FileShare]::Read)
    try { Assert-Throws { Set-BytesAtomic $target $source } }
    finally { $lock.Dispose() }
    Assert-True ([IO.File]::ReadAllText($target) -eq 'ORIGINAL') 'Original lost on failure.'
    Assert-True (@(Get-ChildItem -LiteralPath (Split-Path $target) -Filter '*.tmp').Count -eq 0) 'Atomic temporary leaked.'
}
Test-Case 'child_directory_traversal_refused' {
    Assert-Throws { Ensure-ChildDirectory $clientRoot '..\outside' }
    Assert-Throws { Ensure-ChildDirectory $clientRoot 'drive:escape' }
}
Test-Case 'directory_junction_refused_without_recursion' {
    $record = Join-Path $fixtureRoot 'record-tree'
    $outside = Join-Path $fixtureRoot 'unrelated-records'
    [IO.Directory]::CreateDirectory($record) | Out-Null
    Put (Join-Path $outside 'trace-0.jsonl') 'DO NOT VISIT THROUGH LINK'
    New-Item -ItemType Junction -Path (Join-Path $record 'redirect') -Target $outside | Out-Null
    Assert-Throws { Get-BoundedFiles $record }
    Assert-Throws { Ensure-ChildDirectory $fixtureRoot 'record-tree\redirect' }
}
Test-Case 'bounded_files_rejects_reparse_start_directory' {
    Assert-Throws { Get-BoundedFiles (Join-Path $fixtureRoot 'record-tree\redirect') }
}
Test-Case 'directory_and_file_traversal_have_hard_bounds' {
    & {
        $script:SimulatedVisits = 0
        function Get-Item { param($LiteralPath,[switch]$Force) [pscustomobject]@{PSIsContainer=$true;Attributes=16} }
        function Get-ChildItem {
            param($LiteralPath,[switch]$Force)
            $script:SimulatedVisits += 1
            $n = [int]$LiteralPath
            if ($n -lt 129) { [pscustomobject]@{Attributes=16;PSIsContainer=$true;FullName=[string]($n+1)} }
        }
        Assert-Throws { Get-BoundedFiles '0' }
        Assert-True ($script:SimulatedVisits -eq 128) 'Wrong error instead of real directory bound.'
    }
    & {
        $script:SimulatedFileEnumeration = 0
        function Get-Item { param($LiteralPath,[switch]$Force) [pscustomobject]@{PSIsContainer=$true;Attributes=16} }
        function Get-ChildItem {
            param($LiteralPath,[switch]$Force)
            for ($i=0;$i -lt 1025;$i++) {
                $script:SimulatedFileEnumeration += 1
                [pscustomobject]@{Attributes=0;PSIsContainer=$false;FullName=('f'+$i);Length=0}
            }
        }
        Assert-Throws { Get-BoundedFiles '0' }
        Assert-True ($script:SimulatedFileEnumeration -eq 1025) 'Wrong error instead of real file bound.'
    }
}
Test-Case 'restore_second_replace_failure_leaves_retryable_pair' {
    $backupRoot = Ensure-ChildDirectory $clientRoot 'monitor-tools\baseline-backup'
    Put (Join-Path $backupRoot 'uiMain.pyc') 'SYNTHETIC BASE UI; NOT BYTECODE'
    Put (Join-Path $backupRoot 'release-manifest.json') 'SYNTHETIC BASE MANIFEST'
    Set-BytesAtomic $uiPath (Join-Path $toolRoot 'uiMain.monitor.pyc')
    Set-BytesAtomic $manifestPath (Join-Path $toolRoot 'release-manifest.monitor.json')
    $client = @{patched=$true;base=$false;root=$clientRoot}
    $rootPath = $clientRoot
    $restoreIf = @($ast.FindAll({param($node)
        $node -is [Management.Automation.Language.IfStatementAst] -and
        $node.Clauses[0].Item1.Extent.Text -eq "`$Action -eq 'Restore'"
    },$true))[0]
    $statements = @($restoreIf.Clauses[0].Item2.Statements | Where-Object {
        $_ -isnot [Management.Automation.Language.ExitStatementAst]
    })
    $code = (($statements | ForEach-Object { $_.Extent.Text }) -join "`n").Replace('$PSScriptRoot','$script:FixtureToolRoot')
    $lock = [IO.File]::Open($manifestPath,[IO.FileMode]::Open,[IO.FileAccess]::Read,[IO.FileShare]::Read)
    try { Assert-Throws { & ([scriptblock]::Create($code)) } }
    finally { $lock.Dispose() }
    if ((Get-Sha $uiPath) -eq $package.base_ui_sha256 -and (Get-Sha $manifestPath) -eq $package.patched_manifest_sha256) {
        Assert-Throws { Validate-Client $clientRoot $package }
        $client = Validate-Client $clientRoot $package -AllowRecovery
        Assert-True $client.mixed_known 'Only Restore may accept a known interrupted pair.'
    }
    & ([scriptblock]::Create($code))
    $v = Validate-Client $clientRoot $package
    Assert-True $v.base 'Retry did not restore both files.'
}
Test-Case 'restore_recovery_never_accepts_unknown_content' {
    try {
        Put $uiPath 'UNKNOWN CORRUPT CONTENT'
        Assert-Throws { Validate-Client $clientRoot $package -AllowRecovery }
    } finally { Put $uiPath 'SYNTHETIC BASE UI; NOT BYTECODE' }
}
Test-Case 'limited_export_stream_is_bounded_and_create_new' {
    $file = Join-Path $fixtureRoot 'limited-export-fixture.bin'
    $stream = New-Object QqtLongSessionLimitedStream($file,64)
    try {
        $data = New-Object byte[] 64
        $stream.Write($data,0,64)
        Assert-Throws { $stream.Write($data,0,1) }
        Assert-True ($stream.Length -eq 64) 'Export grew beyond its cap.'
    } finally { $stream.Dispose() }
    Assert-Throws { $another = New-Object QqtLongSessionLimitedStream($file,64); $another.Dispose() }
    Assert-True ((Get-Item -LiteralPath $file).Length -eq 64) 'Existing export was overwritten.'
}
Test-Case 'actual_export_includes_numeric_ui_and_rejects_repeat' {
    $session = Join-Path $fixtureRoot 'export-records\session-fixture'
    Put (Join-Path $session 'summary.json') '{"schema":1,"reason":"synthetic","elapsed_ms":0}'
    Put (Join-Path $session 'session.json') '{"synthetic":true}'
    Put (Join-Path $session 'trace-0.jsonl') '{"synthetic":true}'
    Put (Join-Path $session 'ui\ui-123-123456789.tsv') "1`t2`n"
    Put (Join-Path $session 'excluded.txt') 'SYNTHETIC NEVER EXPORT'
    $Action = 'Export'
    $exportIf = @($ast.FindAll({param($node)
        $node -is [Management.Automation.Language.IfStatementAst] -and
        $node.Clauses[0].Item1.Extent.Text -eq "`$Action -eq 'Stop' -or `$Action -eq 'Export'"
    },$true))[0]
    $statements = @($exportIf.Clauses[0].Item2.Statements | Where-Object {
        $_ -isnot [Management.Automation.Language.ExitStatementAst]
    })
    $code = (($statements | ForEach-Object { $_.Extent.Text }) -join "`n").Replace('$PSScriptRoot','$script:FixtureToolRoot')
    & ([scriptblock]::Create($code))
    $zip = @(Get-ChildItem -LiteralPath $toolRoot -Filter '*.zip')
    Assert-True ($zip.Count -eq 1) 'Expected exactly one owned export.'
    $archive = [IO.Compression.ZipFile]::OpenRead($zip[0].FullName)
    try {
        $names = @($archive.Entries | ForEach-Object { $_.FullName })
        Assert-True ($names -contains 'ui/ui-123-123456789.tsv') 'Nested numeric UI was omitted.'
        Assert-True ($names.Count -eq 5 -and $names -notcontains 'excluded.txt' -and $names -notcontains 'stop.flag') 'Export allowlist changed.'
        $noteStream = $archive.GetEntry('export-status.json').Open()
        $reader = New-Object IO.StreamReader($noteStream)
        try { $note = $reader.ReadToEnd() | ConvertFrom-Json }
        finally { $reader.Dispose() }
        Assert-True ($note.ui_snapshot_locked -and -not $note.ui_final_stop_acknowledgement_checked -and $note.ui_tail_may_be_incomplete) 'Snapshot was misrepresented as a sealed UI tail.'
    } finally { $archive.Dispose() }
    Assert-True (-not (Test-Path -LiteralPath (Join-Path $session 'ui\ui-write.lock'))) 'Owned export lock leaked.'
    $before = Get-Sha $zip[0].FullName
    Assert-Throws { & ([scriptblock]::Create($code)) }
    Assert-True ((Get-Sha $zip[0].FullName) -eq $before) 'Repeated export overwrote the prior archive.'
}

$currentHash = (Get-FileHash -LiteralPath $sourcePath -Algorithm SHA256).Hash.ToLowerInvariant()
$failures = @($script:results | Where-Object { $_.status -eq 'FAIL' })
$receipt = @{schema=1;source=$sourcePath;source_sha256=$sourceHash;source_unchanged=($currentHash -eq $sourceHash);
    powershell=$PSVersionTable.PSVersion.ToString();tests=@($script:results);passed=($script:results.Count-$failures.Count);
    failed=$failures.Count;fixture_root=$fixtureRoot;game_started=$false;real_client_modified=$false;
    boundary='Extracted source functions; real WinPS5.1/File.Replace and own synthetic paths. No installed/stage writes.'}
Write-Json (Join-Path $fixtureRoot 'result.json') $receipt
Write-Output ('RESULT passed='+$receipt.passed+' failed='+$receipt.failed+' source_unchanged='+$receipt.source_unchanged)
if ($failures.Count -gt 0 -or -not $receipt.source_unchanged) { exit 1 }
