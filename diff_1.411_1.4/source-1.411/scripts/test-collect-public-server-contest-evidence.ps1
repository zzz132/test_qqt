# Regression for collect-public-server-evidence.ps1 -IncludeContestEvents.
# Runs only against a synthetic temporary ServerRoot; no network, service, DB or player data.
# Windows PowerShell 5.1+.
param(
    [Parameter(Mandatory = $true)][string]$SourceScript,
    [Parameter(Mandatory = $true)][string]$OutputDirectory
)
$ErrorActionPreference = 'Stop'
$utf8 = New-Object System.Text.UTF8Encoding($false)
$collector = (Resolve-Path -LiteralPath $SourceScript).ProviderPath
$qaRoot = [IO.Path]::GetFullPath($OutputDirectory)
if (Test-Path -LiteralPath $qaRoot) { throw 'Choose a new isolated QA directory.' }
New-Item -ItemType Directory -Path $qaRoot | Out-Null
$server = Join-Path $qaRoot 'server-root'
$logs = Join-Path $server 'runtime\logs'
New-Item -ItemType Directory -Path $logs -Force | Out-Null
New-Item -ItemType Directory -Path (Join-Path $server 'configs') -Force | Out-Null
$configPath = Join-Path $server 'configs\server.json'
$logPath = Join-Path $logs 'server.jsonl'
$since = '2026-11-09T05:00:00Z'
$until = '2026-11-09T06:30:00Z'

function Assert([bool]$Condition, [string]$Message) { if (-not $Condition) { throw ('Assertion failed: ' + $Message) } }
function Hash([string]$Path) { (Get-FileHash -LiteralPath $Path -Algorithm SHA256).Hash.ToLowerInvariant() }

$config = [ordered]@{
    log_file = 'runtime/logs/server.jsonl'; log_level = 'info'; log_file_max_mb = 16; log_file_backups = 3
    capture_packets = $false
    listeners = @(@{ name = 'game'; network = 'udp'; address = '0.0.0.0:18000' })
    directory_hall = @{ server_ip = '0.0.0.0'; server_port = 18000 }
}
[IO.File]::WriteAllText($configPath, ($config | ConvertTo-Json -Depth 6), $utf8)

$lines = New-Object 'System.Collections.Generic.List[string]'
function Add-Event($Fields) { $lines.Add(($Fields | ConvertTo-Json -Compress -Depth 5)) }
Add-Event ([ordered]@{ time = '2026-11-09T04:00:00Z'; level = 'info'; event = 'contest_started'; account_id = '111111111'; room_id = '3'; game_id = 9; result = 'lowtier_map_9999_client_9999' })
Add-Event ([ordered]@{ time = '2026-11-09T05:10:00Z'; level = 'info'; event = 'contest_started'; account_id = '987654321'; room_id = '12'; game_id = 7; result = 'lowtier_map_1616_client_1616' })
Add-Event ([ordered]@{ time = '2026-11-09T05:11:00Z'; level = 'info'; event = 'legacy_udp_datagram_received'; room_id = '12'; result = 'accepted'; remote_address = '198.51.100.23:4444' })
Add-Event ([ordered]@{ time = '2026-11-09T05:12:00Z'; level = 'info'; event = 'listener_started'; network = 'udp'; result = 'game'; local_address = '0.0.0.0:18000' })
Add-Event ([ordered]@{ time = '2026-11-09T05:12:30Z'; level = 'info'; event = 'server_ready' })
$lines.Add('{"event":"server_ready","session_path":"synthetic-only","addresses":[]}')
Add-Event ([ordered]@{ time = '2026-11-09T05:20:00Z'; level = 'info'; event = 'contest_runtime_reconciled'; account_id = '987654321'; room_id = '12'; game_id = 7; result = 'durable_running_scene_2' })
$lines.Add('{not valid json at 05:30')
Add-Event ([ordered]@{ time = '2026-11-09T06:05:00Z'; level = 'error'; event = 'contest_finish_failed'; account_id = '987654321'; remote_address = '203.0.113.77:5555'; error_context = 'save contest result: database is locked (5) (SQLITE_BUSY)' })
Add-Event ([ordered]@{ time = '2026-11-09T06:06:00Z'; level = 'info'; event = 'contest_finished'; account_id = '987654321'; room_id = '12'; game_id = 7; result = 'lowtier_cleared_elapsed_1200001_damage_0_info_true_video_true' })
Add-Event ([ordered]@{ time = '2026-11-09T06:07:00Z'; level = 'error'; event = 'contest_finish_failed'; account_id = '987654321'; error_context = 'contest recording checksum mismatch' })
Add-Event ([ordered]@{ time = '2026-11-09T06:08:00Z'; level = 'error'; event = 'contest_finish_failed'; account_id = '987654321'; error_context = 'verify server-data attestation failed' })
Add-Event ([ordered]@{ time = '2026-11-09T06:09:00Z'; level = 'error'; event = 'contest_finish_failed'; account_id = '987654321'; error_context = 'invalid challenge clock' })
Add-Event ([ordered]@{ time = '2026-11-09T06:10:00Z'; level = 'error'; event = 'contest_finish_failed'; account_id = '987654321'; error_context = 'write contest archive: no space left on device' })
Add-Event ([ordered]@{ time = '2026-11-09T07:00:00Z'; level = 'info'; event = 'contest_finished'; account_id = '111111111'; room_id = '3'; game_id = 9; result = 'lowtier_cleared_elapsed_9999999_damage_1_info_false_video_false' })
[IO.File]::WriteAllText($logPath, (($lines -join "`n") + "`n"), $utf8)
$rotated = [ordered]@{ time = '2026-11-09T05:05:00Z'; level = 'info'; event = 'contest_finished'; account_id = '987654321'; room_id = '12'; game_id = 7; result = 'lowtier_interrupted_elapsed_300000_damage_0_info_false_video_false' }
[IO.File]::WriteAllText($logPath + '.1', (($rotated | ConvertTo-Json -Compress -Depth 5) + "`n"), $utf8)

$inputFiles = @(Get-ChildItem -LiteralPath $server -Recurse -File | Sort-Object FullName)
$inputHashes = @{}
foreach ($file in $inputFiles) { $inputHashes[$file.FullName] = Hash $file.FullName }

function Invoke-Collector([string]$Name, [bool]$Contest) {
    $parameters = @{ ServerRoot = $server; ConfigPath = $configPath; OutputDirectory = (Join-Path $qaRoot $Name); LogPath = $logPath; Since = $since; Until = $until; TailMiB = 1; MaxOutputMiB = 4 }
    if ($Contest) { $parameters['IncludeContestEvents'] = $true }
    $null = & $collector @parameters
    $dir = Join-Path $qaRoot $Name
    Assert (Test-Path -LiteralPath ($dir + '.zip')) "$Name produced a ZIP bundle"
    $events = New-Object 'System.Collections.Generic.List[object]'
    foreach ($line in [IO.File]::ReadAllLines((Join-Path $dir 'events.redacted.jsonl'), $utf8)) {
        if (-not [string]::IsNullOrWhiteSpace($line)) { $events.Add(($line | ConvertFrom-Json)) }
    }
    return [pscustomobject]@{ dir = $dir; raw = [IO.File]::ReadAllText((Join-Path $dir 'events.redacted.jsonl'), $utf8); events = $events; metadata = [IO.File]::ReadAllText((Join-Path $dir 'metadata.json'), $utf8) | ConvertFrom-Json }
}

$default = Invoke-Collector 'default' $false
$defaultNames = @($default.events | ForEach-Object { $_.event })
Assert ($defaultNames -contains 'listener_started') 'Default bundle keeps listener_started'
Assert ($defaultNames -contains 'legacy_udp_datagram_received') 'Default bundle keeps ordinary network events'
Assert (-not ($defaultNames -contains 'contest_started')) 'Default bundle excludes contest_started'
Assert (-not ($defaultNames -contains 'server_ready')) 'Default bundle excludes server_ready'
Assert ($default.metadata.contest_events.include_contest_events -eq $false) 'Default metadata records the switch as off'
Assert ($default.metadata.contest_events.collected_event_count -eq 0) 'Default metadata reports no contest events'

$contest = Invoke-Collector 'contest' $true
$contestNames = @($contest.events | ForEach-Object { $_.event })
foreach ($expected in @('contest_started', 'contest_finished', 'contest_finish_failed', 'contest_runtime_reconciled', 'server_ready', 'listener_started', 'legacy_udp_datagram_received')) {
    Assert ($contestNames -contains $expected) "Contest bundle keeps $expected"
}
$started = @($contest.events | Where-Object { $_.event -eq 'contest_started' })
Assert ($started.Count -eq 1 -and $started[0].result -eq 'lowtier_map_1616_client_1616') 'contest_started keeps the non-sensitive low-tier map result'
$finished = @($contest.events | Where-Object { $_.event -eq 'contest_finished' })
Assert (@($finished | Where-Object { $_.result -eq 'lowtier_cleared_elapsed_1200001_damage_0_info_true_video_true' }).Count -eq 1) 'contest_finished keeps status and elapsed result'
Assert (@($finished | Where-Object { $_.result -eq 'lowtier_interrupted_elapsed_300000_damage_0_info_false_video_false' -and $_.source_file -eq 'server.jsonl.1' }).Count -eq 1) 'Rotated log tail is scanned for contest events'
Assert (-not (($contest.events | ForEach-Object { $_.result }) -match '9999')) 'Out-of-window contest records are filtered'
$categories = @($contest.events | Where-Object { $_.event -eq 'contest_finish_failed' } | ForEach-Object { $_.error_category })
foreach ($expected in @('sqlite_busy', 'checksum', 'verify_server_data', 'invalid_clock', 'disk_space')) {
    Assert ($categories -contains $expected) "Error category $expected is distinguished"
}
Assert (@($contest.events | Where-Object { $_.event -eq 'contest_finish_failed' -and $_.error_context_omitted -eq $true }).Count -eq $categories.Count) 'Every contest error omits free-form error_context'
foreach ($event in $contest.events) {
    Assert ($event.source_file -match '^server\.jsonl(\.\d+)?$' -and $event.source_tail_line -ge 1) 'Each kept record carries source_file and source_tail_line'
}
Assert (-not ($contest.raw -match '987654321')) 'Raw account id is absent'
Assert (-not ($contest.raw -match '203\.0\.113\.77')) 'Raw IP is absent'
foreach ($secret in @('database is locked', 'checksum mismatch', 'no space left', 'verify server-data')) {
    Assert (-not ($contest.raw -match [regex]::Escape($secret))) "Free-form error text is absent: $secret"
}
Assert (@($contest.events | Where-Object { $_.PSObject.Properties['error_context'] }).Count -eq 0) 'error_context field is never emitted'
Assert (@($contest.events | Where-Object { $_.account_id } | ForEach-Object { $_.account_id } | Select-Object -Unique | Where-Object { $_ -match '^account-\d{4}$' }).Count -ge 1) 'Account ids are bundle-local aliases'
Assert (@($contest.events | Where-Object { $_.remote_address } | ForEach-Object { $_.remote_address } | Where-Object { $_ -match '^ip-\d{4}:\d+$' }).Count -ge 1) 'Remote addresses are bundle-local aliases'
$expectedContestKept = @($contest.events | Where-Object { $_.event -match '^contest_' -or $_.event -eq 'server_ready' }).Count
Assert ($contest.metadata.contest_events.include_contest_events -eq $true) 'Contest metadata records the switch as on'
Assert ($contest.metadata.contest_events.collected_event_count -eq $expectedContestKept) 'Contest metadata reports the collected event count'
Assert ($contest.metadata.contest_events.event_counts.server_ready -eq 1) 'Contest metadata counts server_ready'
Assert ($contest.metadata.contest_events.untimed_server_ready.count -eq 1) 'Actual untimed server_ready stdout is indexed separately'
Assert ($contest.metadata.contest_events.untimed_server_ready.sources.Count -eq 1) 'Untimed startup has a bounded source locator'
Assert ($contest.metadata.contest_events.untimed_server_ready.scope -match 'unknown') 'Untimed startup is not attributed to the requested time window'
Assert (@($contest.events | Where-Object { $_.event -eq 'server_ready' }).Count -eq 1) 'Untimed startup is excluded from time-filtered events'
Assert ($contest.metadata.contest_events.coverage -match 'TailMiB') 'Contest metadata states coverage limits'
Assert (($contest.metadata.limitations -join ' ') -match 'IncludeContestEvents') 'Limitations mention the optional switch'
Assert ((($contest.metadata.log_files | Measure-Object -Property invalid_records -Sum).Sum) -eq 1) 'Malformed JSON lines are counted as invalid'
Assert ((($contest.metadata.log_files | Measure-Object -Property scanned_records -Sum).Sum) -ge 12) 'In-window scan covers rotated tail records'

$afterFiles = @(Get-ChildItem -LiteralPath $server -Recurse -File | Sort-Object FullName)
Assert ($afterFiles.Count -eq $inputFiles.Count) 'Collector did not add files to the synthetic server root'
foreach ($file in $afterFiles) {
    Assert ($inputHashes.ContainsKey($file.FullName)) "No unexpected input file: $($file.Name)"
    Assert ((Hash $file.FullName) -eq $inputHashes[$file.FullName]) "Input file unchanged: $($file.Name)"
}
Write-Output ('Contest evidence collector regression passed: ' + $qaRoot)
Write-Output 'Synthetic logs only; no real server, database, network or player data was read.'
