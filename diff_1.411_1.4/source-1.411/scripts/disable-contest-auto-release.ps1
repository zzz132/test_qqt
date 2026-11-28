#Requires -Version 5.1
<#
.SYNOPSIS
Disables only the QQTang-Contest-Release scheduled task after strict identity checks.

.DESCRIPTION
The task QQTang-Contest-Release runs release_contest.py every 10 minutes and can
mark a legitimate long match as interrupted when only elapsed time is checked.
This script is a conservative, reviewable operational stop for that one task.

It does NOT contact the game server, execute release_contest.py, stop or restart
processes, read or write player data, or modify any other scheduled task. It reads
only the task definition and SHA-256 hashes of the two expected files. The
exported task XML and a hash-only state record are written only under
-EvidenceDirectory, which must not be inside a Git work tree.

.PARAMETER ToolsRoot
Absolute root of the deployed tools directory. The expected task action is
<ToolsRoot>\qqtang-contest-release\run_release.cmd. The expected files are
<ToolsRoot>\qqtang-contest-release\release_contest.py and config.json.

.PARAMETER EvidenceDirectory
Absolute directory for private operational evidence. It is created only when a
real disable is performed, never under -WhatIf.

.PARAMETER ExpectedScriptSha256
Expected SHA-256 of release_contest.py, 64 hexadecimal characters.

.PARAMETER ExpectedConfigSha256
Expected SHA-256 of config.json, 64 hexadecimal characters. The file content is
hashed only; it is never copied or printed.

.PARAMETER TaskPath
Scheduled task folder. Only the root path "\" is accepted.

.EXAMPLE
.\disable-contest-auto-release.ps1 -ToolsRoot C:\tools -EvidenceDirectory D:\ops-evidence\contest -ExpectedScriptSha256 REPLACE_WITH_SCRIPT_SHA256 -ExpectedConfigSha256 REPLACE_WITH_CONFIG_SHA256 -WhatIf

.EXAMPLE
.\disable-contest-auto-release.ps1 -ToolsRoot C:\tools -EvidenceDirectory D:\ops-evidence\contest -ExpectedScriptSha256 REPLACE_WITH_SCRIPT_SHA256 -ExpectedConfigSha256 REPLACE_WITH_CONFIG_SHA256 -Confirm:$false
#>
[CmdletBinding(SupportsShouldProcess = $true, ConfirmImpact = 'High')]
param(
    [Parameter(Mandatory = $true)]
    [ValidateNotNullOrEmpty()]
    [string]$ToolsRoot,

    [Parameter(Mandatory = $true)]
    [ValidateNotNullOrEmpty()]
    [string]$EvidenceDirectory,

    [Parameter(Mandatory = $true)]
    [ValidateNotNullOrEmpty()]
    [string]$ExpectedScriptSha256,

    [Parameter(Mandatory = $true)]
    [ValidateNotNullOrEmpty()]
    [string]$ExpectedConfigSha256,

    [string]$TaskPath = '\'
)

Set-StrictMode -Version 2.0
$ErrorActionPreference = 'Stop'

$script:TaskName = 'QQTang-Contest-Release'
$script:RootTaskPath = '\'
$script:ToolFolderName = 'qqtang-contest-release'
$script:ScriptFileName = 'release_contest.py'
$script:ConfigFileName = 'config.json'
$script:Utf8NoBom = New-Object System.Text.UTF8Encoding($false)

function Fail {
    param(
        [Parameter(Mandatory = $true)][string]$Code,
        [Parameter(Mandatory = $true)][string]$Message
    )
    throw ('[{0}] {1}' -f $Code, $Message)
}

function Get-ObjectProperty {
    param(
        [Parameter(Mandatory = $false)]$Object,
        [Parameter(Mandatory = $true)][string]$Name
    )
    if ($null -eq $Object) { return $null }
    $property = $Object.PSObject.Properties[$Name]
    if ($null -eq $property) { return $null }
    return $property.Value
}

function Get-NormalizedAbsolutePath {
    param(
        [Parameter(Mandatory = $true)][string]$Path,
        [Parameter(Mandatory = $true)][string]$Label
    )
    if ([string]::IsNullOrWhiteSpace($Path)) {
        Fail 'PATH_EMPTY' ($Label + ' is empty.')
    }
    $value = $Path.Trim()
    if ($value.Length -ge 2 -and $value.StartsWith('"') -and $value.EndsWith('"')) {
        $value = $value.Substring(1, $value.Length - 2).Trim()
    }
    $driveAbsolute = $value -match '^[A-Za-z]:[\\/]'
    $uncAbsolute = $value -match '^\\\\[^\\/]+[\\/][^\\/]+([\\/]|$)'
    if (-not ($driveAbsolute -or $uncAbsolute)) {
        Fail 'PATH_NOT_ABSOLUTE' ($Label + ' must be an absolute Windows path.')
    }
    try {
        return [IO.Path]::GetFullPath($value)
    }
    catch {
        Fail 'PATH_INVALID' ($Label + ' is not a valid Windows path.')
    }
}

function Get-ExpectedSha256 {
    param(
        [Parameter(Mandatory = $true)][string]$Value,
        [Parameter(Mandatory = $true)][string]$Label
    )
    $hash = $Value.Trim()
    if ($hash -notmatch '^[0-9a-fA-F]{64}$') {
        Fail 'HASH_FORMAT' ($Label + ' must be exactly 64 hexadecimal characters.')
    }
    return $hash.ToLowerInvariant()
}

function Test-InsideGitWorkTree {
    param([Parameter(Mandatory = $true)][string]$Path)
    $current = $Path
    while (-not [string]::IsNullOrWhiteSpace($current)) {
        $marker = [IO.Path]::Combine($current, '.git')
        if (Test-Path -LiteralPath $marker) { return $true }
        $parent = [IO.Path]::GetDirectoryName($current)
        if ([string]::IsNullOrWhiteSpace($parent)) { break }
        if ([string]::Equals($parent, $current, [StringComparison]::OrdinalIgnoreCase)) { break }
        $current = $parent
    }
    return $false
}

function Assert-EvidencePath {
    param([Parameter(Mandatory = $true)][string]$Path)
    $full = Get-NormalizedAbsolutePath $Path 'EvidenceDirectory'
    if (Test-Path -LiteralPath $full) {
        if (-not (Test-Path -LiteralPath $full -PathType Container)) {
            Fail 'EVIDENCE_NOT_DIRECTORY' ('EvidenceDirectory exists but is not a directory: ' + $full)
        }
    }
    if (Test-InsideGitWorkTree $full) {
        Fail 'EVIDENCE_IN_GIT' ('EvidenceDirectory must not be inside a Git work tree: ' + $full)
    }
    return $full
}

function Get-FileEvidence {
    param(
        [Parameter(Mandatory = $true)][string]$Path,
        [Parameter(Mandatory = $true)][string]$Label
    )
    if (-not (Test-Path -LiteralPath $Path -PathType Leaf)) {
        Fail 'FILE_MISSING' ($Label + ' file is missing: ' + $Path)
    }
    try {
        $item = Get-Item -LiteralPath $Path -ErrorAction Stop
        $hash = (Get-FileHash -LiteralPath $Path -Algorithm SHA256 -ErrorAction Stop).Hash
    }
    catch {
        Fail 'FILE_INACCESSIBLE' ($Label + ' file could not be hashed: ' + $Path)
    }
    return [ordered]@{
        path = $item.FullName
        bytes = [long]$item.Length
        last_write_utc = $item.LastWriteTimeUtc.ToString('o')
        sha256 = $hash.ToLowerInvariant()
    }
}

function Assert-Sha256 {
    param(
        [Parameter(Mandatory = $true)][string]$Actual,
        [Parameter(Mandatory = $true)][string]$Expected,
        [Parameter(Mandatory = $true)][string]$Label
    )
    if (-not [string]::Equals($Actual, $Expected, [StringComparison]::OrdinalIgnoreCase)) {
        Fail 'HASH_MISMATCH' ($Label + ' SHA-256 mismatch. actual=' + $Actual + ' expected=' + $Expected)
    }
}

function Get-ContestTask {
    try {
        $tasks = @(Get-ScheduledTask -TaskName $script:TaskName -TaskPath $script:RootTaskPath -ErrorAction Stop)
    }
    catch {
        Fail 'TASK_LOOKUP' ('Unable to read scheduled task ' + $script:TaskName + ': ' + $_.Exception.Message)
    }
    if ($tasks.Count -ne 1) {
        Fail 'TASK_NOT_UNIQUE' ('Expected exactly one scheduled task named ' + $script:TaskName + ' at the root task path; found ' + $tasks.Count + '.')
    }
    $task = $tasks[0]
    $actualName = [string](Get-ObjectProperty $task 'TaskName')
    $actualPath = [string](Get-ObjectProperty $task 'TaskPath')
    if (-not [string]::Equals($actualName, $script:TaskName, [StringComparison]::OrdinalIgnoreCase)) {
        Fail 'TASK_NAME' ('Scheduled task name is not exactly ' + $script:TaskName + '.')
    }
    if (-not [string]::Equals($actualPath, $script:RootTaskPath, [StringComparison]::Ordinal)) {
        Fail 'TASK_LOCATION' ('Scheduled task is not at the root task path. actual=' + $actualPath)
    }
    return $task
}

function Assert-TaskAction {
    param(
        [Parameter(Mandatory = $true)]$Task,
        [Parameter(Mandatory = $true)][string]$ExpectedActionPath
    )
    $actions = @(Get-ObjectProperty $Task 'Actions')
    if ($actions.Count -ne 1) {
        Fail 'ACTION_COUNT' ('Expected exactly one task action; found ' + $actions.Count + '.')
    }
    $action = $actions[0]
    $execute = [string](Get-ObjectProperty $action 'Execute')
    if ([string]::IsNullOrWhiteSpace($execute)) {
        Fail 'ACTION_TYPE' 'The single task action does not expose an executable path.'
    }
    $normalized = Get-NormalizedAbsolutePath $execute 'Task action executable'
    if (-not [string]::Equals($normalized, $ExpectedActionPath, [StringComparison]::OrdinalIgnoreCase)) {
        Fail 'ACTION_PATH' ('Task action is not the expected run_release.cmd. expected=' + $ExpectedActionPath + ' actual=' + $normalized)
    }
    $arguments = [string](Get-ObjectProperty $action 'Arguments')
    if (-not [string]::IsNullOrWhiteSpace($arguments)) {
        Fail 'ACTION_ARGUMENTS' 'Task action must not pass arguments.'
    }
    $workingDirectory = [string](Get-ObjectProperty $action 'WorkingDirectory')
    return [ordered]@{
        execute = $normalized
        arguments_empty = $true
        working_directory = $workingDirectory
    }
}

function Format-TimeValue {
    param([Parameter(Mandatory = $false)]$Value)
    if ($null -eq $Value) { return $null }
    if ($Value -is [DateTime]) { return $Value.ToUniversalTime().ToString('o') }
    return [string]$Value
}

function Get-TaskStateSnapshot {
    param([Parameter(Mandatory = $true)]$Task)
    try {
        $info = Get-ScheduledTaskInfo -TaskName $script:TaskName -TaskPath $script:RootTaskPath -ErrorAction Stop
    }
    catch {
        Fail 'TASK_INFO' ('Unable to read scheduled task state: ' + $_.Exception.Message)
    }
    $settings = Get-ObjectProperty $Task 'Settings'
    $enabled = Get-ObjectProperty $settings 'Enabled'
    return [ordered]@{
        name = $script:TaskName
        path = $script:RootTaskPath
        state = [string](Get-ObjectProperty $Task 'State')
        enabled_setting = $enabled
        last_run_time = Format-TimeValue (Get-ObjectProperty $info 'LastRunTime')
        last_task_result = Get-ObjectProperty $info 'LastTaskResult'
        next_run_time = Format-TimeValue (Get-ObjectProperty $info 'NextRunTime')
        number_of_missed_runs = Get-ObjectProperty $info 'NumberOfMissedRuns'
    }
}

function Test-DisabledReadback {
    param([Parameter(Mandatory = $true)]$Task)
    $state = [string](Get-ObjectProperty $Task 'State')
    $settings = Get-ObjectProperty $Task 'Settings'
    $enabled = Get-ObjectProperty $settings 'Enabled'
    $isDisabledState = [string]::Equals($state, 'Disabled', [StringComparison]::OrdinalIgnoreCase)
    $isDisabledSetting = ($null -ne $enabled -and [bool]$enabled -eq $false)
    return [ordered]@{
        state = $state
        enabled_setting = $enabled
        disabled = ($isDisabledState -and $isDisabledSetting)
    }
}

function Write-EvidenceFile {
    param(
        [Parameter(Mandatory = $true)][string]$Path,
        [Parameter(Mandatory = $true)][string]$Content,
        [Parameter(Mandatory = $false)][System.Text.Encoding]$Encoding = $script:Utf8NoBom
    )
    if (Test-Path -LiteralPath $Path) {
        Fail 'EVIDENCE_EXISTS' ('Refusing to overwrite existing evidence file: ' + $Path)
    }
    [IO.File]::WriteAllText($Path, $Content, $Encoding)
}

function Write-EvidenceJson {
    param(
        [Parameter(Mandatory = $true)][string]$Path,
        [Parameter(Mandatory = $true)]$Object
    )
    $json = $Object | ConvertTo-Json -Depth 6
    Write-EvidenceFile $Path ($json + [Environment]::NewLine)
}

function Get-XmlTextEncoding {
    param([Parameter(Mandatory = $true)][string]$Xml)
    $match = [regex]::Match($Xml, '^\s*<\?xml[^>]*encoding\s*=\s*["'']([^"'']+)["'']')
    if (-not $match.Success) { return $script:Utf8NoBom }
    $name = $match.Groups[1].Value.ToUpperInvariant()
    if ($name -eq 'UTF-16') { return [System.Text.Encoding]::Unicode }
    if ($name -eq 'UTF-8') { return $script:Utf8NoBom }
    Fail 'TASK_EXPORT_ENCODING' ('Unsupported exported XML encoding: ' + $name)
}

# Validate inputs before touching any task state.
if (-not [string]::Equals($TaskPath, $script:RootTaskPath, [StringComparison]::Ordinal)) {
    Fail 'TASK_PATH' 'Only the root TaskPath "\" is supported.'
}
$expectedScript = Get-ExpectedSha256 $ExpectedScriptSha256 'ExpectedScriptSha256'
$expectedConfig = Get-ExpectedSha256 $ExpectedConfigSha256 'ExpectedConfigSha256'
$toolsBase = Get-NormalizedAbsolutePath $ToolsRoot 'ToolsRoot'
if (-not (Test-Path -LiteralPath $toolsBase -PathType Container)) {
    Fail 'TOOLS_ROOT' ('ToolsRoot directory is missing: ' + $toolsBase)
}
$evidenceFull = Assert-EvidencePath $EvidenceDirectory

$contestBase = [IO.Path]::GetFullPath([IO.Path]::Combine($toolsBase, $script:ToolFolderName))
$expectedAction = [IO.Path]::GetFullPath([IO.Path]::Combine($contestBase, 'run_release.cmd'))
$scriptPath = [IO.Path]::GetFullPath([IO.Path]::Combine($contestBase, $script:ScriptFileName))
$configPath = [IO.Path]::GetFullPath([IO.Path]::Combine($contestBase, $script:ConfigFileName))

$task = Get-ContestTask
$actionEvidence = Assert-TaskAction $task $expectedAction
$stateBefore = Get-TaskStateSnapshot $task
$scriptEvidence = Get-FileEvidence $scriptPath 'release_contest.py'
$configEvidence = Get-FileEvidence $configPath 'config.json'
Assert-Sha256 $scriptEvidence.sha256 $expectedScript 'release_contest.py'
Assert-Sha256 $configEvidence.sha256 $expectedConfig 'config.json'

$currentState = [string]$stateBefore.state
if ($currentState -eq 'Disabled') {
    [ordered]@{
        status = 'already_disabled'
        task_name = $script:TaskName
        task_path = $script:RootTaskPath
        state = $currentState
        enabled_setting = $stateBefore.enabled_setting
        action_verified = $true
        script_sha256 = $scriptEvidence.sha256
        config_sha256 = $configEvidence.sha256
        evidence_written = $false
    } | ConvertTo-Json -Depth 5
    return
}
if ($currentState -eq 'Running') {
    Fail 'TASK_RUNNING' 'The scheduled task is currently Running; refusing to change it. Wait for it to finish and re-run the checks.'
}
if ($currentState -ne 'Ready') {
    Fail 'TASK_STATE_UNEXPECTED' ('Scheduled task state must be Ready before disabling; actual=' + $currentState)
}
if ($null -ne $stateBefore.enabled_setting -and [bool]$stateBefore.enabled_setting -eq $false) {
    Fail 'TASK_STATE_UNEXPECTED' 'Scheduled task reports Ready but its enabled setting is false; refusing to proceed.'
}

$target = $script:TaskName + ' (TaskPath ' + $script:RootTaskPath + ')'
if (-not $PSCmdlet.ShouldProcess($target, 'Disable contest auto-release scheduled task after verifying its action and file hashes')) {
    $status = 'declined'
    if ($WhatIfPreference) { $status = 'whatif' }
    [ordered]@{
        status = $status
        task_name = $script:TaskName
        task_path = $script:RootTaskPath
        state = $currentState
        action_verified = $true
        script_sha256 = $scriptEvidence.sha256
        config_sha256 = $configEvidence.sha256
        evidence_written = $false
        would_disable = ($status -eq 'whatif')
    } | ConvertTo-Json -Depth 5
    return
}

# A real change was approved. Create the private evidence directory only now.
if (-not (Test-Path -LiteralPath $evidenceFull -PathType Container)) {
    try {
        [void][IO.Directory]::CreateDirectory($evidenceFull)
    }
    catch {
        Fail 'EVIDENCE_CREATE' ('Unable to create EvidenceDirectory: ' + $evidenceFull)
    }
}
if (Test-InsideGitWorkTree $evidenceFull) {
    Fail 'EVIDENCE_IN_GIT' ('EvidenceDirectory must not be inside a Git work tree: ' + $evidenceFull)
}

$stamp = [DateTimeOffset]::UtcNow.ToString('yyyyMMddTHHmmssfffZ')
$prefix = [IO.Path]::Combine($evidenceFull, ($stamp + '-' + $script:TaskName))
$xmlPath = $prefix + '.xml'
$prePath = $prefix + '-prechange.json'
$readbackPath = $prefix + '-readback.json'

try {
    $taskXml = Export-ScheduledTask -TaskName $script:TaskName -TaskPath $script:RootTaskPath -ErrorAction Stop
}
catch {
    Fail 'TASK_EXPORT' ('Unable to export the scheduled task definition: ' + $_.Exception.Message)
}
if ([string]::IsNullOrWhiteSpace($taskXml)) {
    Fail 'TASK_EXPORT_EMPTY' 'Export-ScheduledTask returned no XML; refusing to change the task without evidence.'
}
# Preserve the encoding declared by Export-ScheduledTask (UTF-16 on Windows PowerShell 5.1).
$xmlEncoding = Get-XmlTextEncoding ([string]$taskXml)
Write-EvidenceFile $xmlPath ([string]$taskXml) -Encoding $xmlEncoding
$xmlEvidence = Get-FileEvidence $xmlPath 'Exported task XML'

$preRecord = [ordered]@{
    schema_version = 1
    tool = 'scripts/disable-contest-auto-release.ps1'
    recorded_at_utc = [DateTimeOffset]::UtcNow.ToString('o')
    task = $stateBefore
    action = $actionEvidence
    files = @($scriptEvidence, $configEvidence)
    exported_task_xml = $xmlEvidence
    expected_sha256 = [ordered]@{
        release_contest_py = $expectedScript
        config_json = $expectedConfig
    }
    notes = @(
        'Hash-only file record; config.json content, player data, logs and credentials are not copied.',
        'The exported task XML may contain the local task principal and is private operational evidence.'
    )
}
Write-EvidenceJson $prePath $preRecord

# Re-verify immediately before the only state-changing call.
$taskRecheck = Get-ContestTask
[void](Assert-TaskAction $taskRecheck $expectedAction)
$recheckState = [string](Get-ObjectProperty $taskRecheck 'State')
if ($recheckState -ne 'Ready') {
    Fail 'TASK_STATE_CHANGED' ('Scheduled task state changed after evidence was exported; actual=' + $recheckState)
}
$scriptRecheck = Get-FileEvidence $scriptPath 'release_contest.py'
$configRecheck = Get-FileEvidence $configPath 'config.json'
Assert-Sha256 $scriptRecheck.sha256 $expectedScript 'release_contest.py'
Assert-Sha256 $configRecheck.sha256 $expectedConfig 'config.json'

try {
    Disable-ScheduledTask -TaskName $script:TaskName -TaskPath $script:RootTaskPath -ErrorAction Stop | Out-Null
}
catch {
    Fail 'TASK_DISABLE' ('Disable-ScheduledTask failed: ' + $_.Exception.Message)
}

$taskAfter = Get-ContestTask
$readback = Test-DisabledReadback $taskAfter
$readbackRecord = [ordered]@{
    schema_version = 1
    recorded_at_utc = [DateTimeOffset]::UtcNow.ToString('o')
    task = [ordered]@{
        name = $script:TaskName
        path = $script:RootTaskPath
        state = $readback.state
        enabled_setting = $readback.enabled_setting
    }
    disabled_confirmed = [bool]$readback.disabled
    action_reverified = $true
    script_sha256_reverified = $scriptRecheck.sha256
    config_sha256_reverified = $configRecheck.sha256
    evidence = [ordered]@{
        task_xml = $xmlPath
        prechange = $prePath
    }
}
Write-EvidenceJson $readbackPath $readbackRecord

if (-not $readback.disabled) {
    Fail 'TASK_READBACK' ('Task readback did not confirm Enabled=false. state=' + $readback.state + ' enabled=' + [string]$readback.enabled_setting + '. Verify manually before retrying.')
}

[ordered]@{
    status = 'disabled'
    task_name = $script:TaskName
    task_path = $script:RootTaskPath
    state_before = $currentState
    state_after = $readback.state
    enabled_after = $readback.enabled_setting
    action_verified = $true
    script_sha256 = $scriptRecheck.sha256
    config_sha256 = $configRecheck.sha256
    evidence_directory = $evidenceFull
    evidence_files = @([IO.Path]::GetFileName($xmlPath), [IO.Path]::GetFileName($prePath), [IO.Path]::GetFileName($readbackPath))
} | ConvertTo-Json -Depth 5
