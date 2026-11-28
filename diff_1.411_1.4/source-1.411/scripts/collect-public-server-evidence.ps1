# Read-only server inspection. Does not start/stop processes or modify configuration.
# Windows PowerShell 5.1+. Run on the actual public server, outside any TAS copy.
[CmdletBinding()]
param(
    [Parameter(Mandatory = $true)][string]$ServerRoot,
    [Parameter(Mandatory = $true)][string]$ConfigPath,
    [Parameter(Mandatory = $true)][string]$OutputDirectory,
    [int]$ServerProcessId = 0,
    [string]$LogPath = '',
    [DateTimeOffset]$Since = [DateTimeOffset]::UtcNow.AddMinutes(-20),
    [DateTimeOffset]$Until = [DateTimeOffset]::UtcNow,
    [string]$RoomId = '',
    [switch]$IncludeContestEvents,
    [ValidateRange(1, 32)][int]$TailMiB = 8,
    [ValidateRange(1, 64)][int]$MaxOutputMiB = 16
)
$ErrorActionPreference = 'Stop'
$utf8 = New-Object System.Text.UTF8Encoding($false)
if ($Until -le $Since) { throw 'Until must be later than Since; use ISO-8601 times with a UTC offset.' }
$serverBase = (Resolve-Path -LiteralPath $ServerRoot).ProviderPath
$configFile = (Resolve-Path -LiteralPath $ConfigPath).ProviderPath
$outputBase = [IO.Path]::GetFullPath($OutputDirectory)
if (Test-Path -LiteralPath $outputBase) { throw 'OutputDirectory must be a NEW directory; existing files will not be overwritten.' }
if (Test-Path -LiteralPath ($outputBase + '.zip')) { throw 'Output ZIP already exists.' }
$issues = New-Object 'System.Collections.Generic.List[string]'
function Read-Json([string]$Path) { [IO.File]::ReadAllText($Path, $utf8) | ConvertFrom-Json }
function Select-Fields($Object, [string[]]$Fields) {
    $selected = [ordered]@{}
    foreach ($field in $Fields) {
        if ($null -ne $Object -and $null -ne $Object.PSObject.Properties[$field]) { $selected[$field] = $Object.$field }
    }
    return $selected
}
function Resolve-Relative([string]$Path, [string]$Base) {
    if ([IO.Path]::IsPathRooted($Path)) { return [IO.Path]::GetFullPath($Path) }
    return [IO.Path]::GetFullPath((Join-Path $Base $Path))
}
function File-Evidence([string]$Path) {
    $item = Get-Item -LiteralPath $Path
    return [ordered]@{ path = $item.FullName; bytes = $item.Length; last_write_utc = $item.LastWriteTimeUtc.ToString('o'); sha256 = (Get-FileHash -LiteralPath $Path -Algorithm SHA256).Hash.ToLowerInvariant() }
}
$config = Read-Json $configFile
$configEvidence = Select-Fields $config @('log_file', 'log_level', 'log_file_max_mb', 'log_file_backups', 'capture_packets', 'capture_max_mb', 'capture_root', 'max_packet_bytes', 'network_settings_path', 'gm_http_address')
$configEvidence['listeners'] = @($config.listeners | ForEach-Object {
    $entry = Select-Fields $_ @('name', 'network', 'address')
    $entry['response'] = Select-Fields $_.response @('qqt_directory_response', 'qqt_login_success', 'qqt_start_game_success', 'qqt_game_begin', 'qqt_game_event_relay')
    $entry
})
$configEvidence['directory_hall'] = Select-Fields $config.directory_hall @('server_ip', 'server_port', 'server_udp_port', 'shop_server_ip', 'shop_server_port', 'shop_server_udp_port', 'deal_server_ip', 'deal_server_port', 'deal_server_udp_port')
$configEvidence['client_compatibility'] = Select-Fields $config.client_compatibility @('minimum_launcher_version', 'update_message')
$metadata = [ordered]@{
    schema_version = 1
    collected_at_utc = [DateTimeOffset]::UtcNow.ToString('o')
    machine_time_zone = [TimeZoneInfo]::Local.Id
    requested_window = @{ since = $Since.ToString('o'); until = $Until.ToString('o'); room_id = $RoomId }
    server_root_supplied_by_operator = $serverBase
    config_file = File-Evidence $configFile
    config_on_disk = $configEvidence
    limitations = @(
        'On-disk files may differ from files loaded at process startup. Config flags are captured separately; relative process working directory cannot be verified by this collector.',
        'Absent config keys are not assigned current-source defaults: the deployed binary version must be established first.',
        'No server restart, packet capture, authenticated login, load test, firewall change, client or TAS access is performed.',
        'Logs are bounded tails, time-filtered and field-filtered; missing events do not prove packet loss. Registration may predate the selected window.',
        'Global skipped-target totals cannot identify a room or player. Route summaries may omit the final partial second; UDP write success is not receipt or client consumption.',
        'Contest lifecycle (contest_*) and server_ready events are kept only with -IncludeContestEvents; their absence from a default bundle is a filter result, not server evidence.',
        'Contest events are bounded by the selected window, TailMiB tail and rotation files 1-10. Rotation gaps or a missing current log can hide events; a missing record does not prove the server never logged it.',
        'Account/IP aliases are consistent only within this bundle. Free-form error text is omitted; use source filename and tail line for private follow-up.',
        'Host UDP counters include all processes; firewall output covers exact port rules only, not complete policy or the provider firewall.'
    )
}
if ($config.network_settings_path) {
    $networkFile = Resolve-Relative $config.network_settings_path ([IO.Path]::GetDirectoryName($configFile))
    try {
        $metadata['network_file'] = File-Evidence $networkFile
        $metadata['network_on_disk'] = Select-Fields (Read-Json $networkFile) @('schema_version', 'mode', 'server_ip', 'client_server_ip', 'gm_remote')
    } catch { $issues.Add('Network settings could not be read: ' + $_.Exception.GetType().Name) }
}
$processes = @(Get-CimInstance Win32_Process -Filter "Name LIKE 'qqt-server%'")
if ($ServerProcessId) {
    $processes = @($processes | Where-Object { $_.ProcessId -eq $ServerProcessId })
    if ($processes.Count -ne 1) { throw 'ServerProcessId does not identify a readable qqt-server process.' }
} else {
    $prefix = $serverBase.TrimEnd('\') + '\'
    $processes = @($processes | Where-Object { $_.ExecutablePath -and $_.ExecutablePath.StartsWith($prefix, [StringComparison]::OrdinalIgnoreCase) })
}
if ($processes.Count -gt 1) { throw ('Multiple server processes found. Specify ServerProcessId: ' + (($processes | ForEach-Object { $_.ProcessId }) -join ', ')) }
$metadata['process_status'] = 'not_found_or_not_readable'
if ($processes.Count -eq 1) {
    $serverProcess = $processes[0]
    $metadata['process_status'] = 'observed'
    $configArgument = $null
    if ($serverProcess.CommandLine -match '(?:^|\s)--?config(?:=|\s+)(?:"([^"]+)"|(\S+))') {
        if ($Matches[1]) { $configArgument = $Matches[1] } else { $configArgument = $Matches[2] }
    }
    $metadata['process'] = [ordered]@{
        pid = $serverProcess.ProcessId; executable = $serverProcess.ExecutablePath
        started_at = $serverProcess.CreationDate.ToUniversalTime().ToString('o')
        observed_config_argument = $configArgument; other_command_arguments_omitted = $true
        working_set_bytes = $serverProcess.WorkingSetSize; threads = $serverProcess.ThreadCount
        user_time_100ns = $serverProcess.UserModeTime; kernel_time_100ns = $serverProcess.KernelModeTime
        read_transfer_bytes = $serverProcess.ReadTransferCount; write_transfer_bytes = $serverProcess.WriteTransferCount
    }
    $metadata['config_argument_check'] = 'unavailable_or_relative_cwd_not_verified'
    if ($configArgument -and [IO.Path]::IsPathRooted($configArgument)) {
        if ([IO.Path]::GetFullPath($configArgument) -eq $configFile) { $metadata['config_argument_check'] = 'absolute_path_matches_selected_file' }
        else { $metadata['config_argument_check'] = 'MISMATCH'; $issues.Add('Selected ConfigPath differs from the observed absolute process -config argument.') }
    }
    $metadata['config_file_modified_after_process_start'] = (Get-Item -LiteralPath $configFile).LastWriteTimeUtc -gt $serverProcess.CreationDate.ToUniversalTime()
    if ($serverProcess.ExecutablePath) {
        $metadata['executable_on_disk'] = File-Evidence $serverProcess.ExecutablePath
        if (Get-Command go -ErrorAction SilentlyContinue) {
            $buildLines = @(& go version -m $serverProcess.ExecutablePath 2>&1)
            $metadata['go_build_settings'] = @($buildLines | ForEach-Object { [string]$_ } | Where-Object { $_ -match '^\s*build\s+(vcs[.=]|GOOS=|GOARCH=|CGO_ENABLED=|-tags=)' })
            if ($LASTEXITCODE -ne 0) { $issues.Add('go version -m could not read the executable build information.') }
        } else { $issues.Add('Go is unavailable: use the binary SHA-256 with a trusted build manifest to establish the deployed revision.') }
    }
    try {
        $metadata['tcp_listeners'] = @(Get-NetTCPConnection -State Listen -OwningProcess $serverProcess.ProcessId -ErrorAction Stop | Select-Object LocalAddress, LocalPort, State)
    } catch { $issues.Add('TCP listener query unavailable or no listeners found.') }
    try {
        $metadata['udp_endpoints'] = @(Get-NetUDPEndpoint -OwningProcess $serverProcess.ProcessId -ErrorAction Stop | Select-Object LocalAddress, LocalPort)
    } catch { $issues.Add('UDP endpoint query unavailable or no endpoints found.') }
}
try {
    $metadata['firewall_profiles'] = @(Get-NetFirewallProfile -ErrorAction Stop | Select-Object Name, Enabled, DefaultInboundAction, DefaultOutboundAction)
    $metadata['firewall_exact_port_rules'] = @(Get-NetFirewallPortFilter -ErrorAction Stop | Where-Object { @($_.LocalPort) -contains '18000' } | ForEach-Object {
        $filter = $_
        Get-NetFirewallRule -AssociatedNetFirewallPortFilter $filter -ErrorAction Stop | ForEach-Object {
            [ordered]@{ name = $_.Name; enabled = [string]$_.Enabled; direction = [string]$_.Direction; action = [string]$_.Action; protocol = [string]$filter.Protocol; local_port = $filter.LocalPort }
        }
    })
} catch { $issues.Add('Some firewall queries were unavailable; provider firewall is always outside this collector.') }
try { $metadata['host_udp_counters_text'] = @(& "$env:SystemRoot\System32\netstat.exe" -s -p udp) } catch { $issues.Add('Host UDP counters unavailable.') }
if (-not $LogPath) {
    if ($config.log_file) { $LogPath = Resolve-Relative $config.log_file $serverBase }
    else { $issues.Add('No log_file configured; supply LogPath for a stdout JSONL log if available.') }
}
$metadata['selected_log_path'] = $LogPath
$metadata['log_path_basis'] = 'Explicit LogPath, or config.log_file relative to operator-supplied ServerRoot (not a verified process working directory).'
[void][IO.Directory]::CreateDirectory($outputBase)
$aliasMaps = @{ account = @{}; ip = @{} }
function Alias([string]$Kind, [string]$Value) {
    if (-not $Value) { return $Value }
    $map = $aliasMaps[$Kind]
    if (-not $map.ContainsKey($Value)) { $map[$Value] = '{0}-{1:D4}' -f $Kind, ($map.Count + 1) }
    return $map[$Value]
}
function Redact-Text([string]$Value) {
    $text = [regex]::Replace($Value, '(?<![\d.])(?:\d{1,3}\.){3}\d{1,3}(?![\d.])', [Text.RegularExpressions.MatchEvaluator]{ param($m) Alias 'ip' $m.Value })
    $text = [regex]::Replace($text, '\[([0-9a-fA-F:]*:[0-9a-fA-F:]+)\]', [Text.RegularExpressions.MatchEvaluator]{ param($m) '[' + (Alias 'ip' $m.Groups[1].Value) + ']' })
    $text = [regex]::Replace($text, '(candidate_)\[(\d{1,3}) (\d{1,3}) (\d{1,3}) (\d{1,3})\]', [Text.RegularExpressions.MatchEvaluator]{ param($m) $m.Groups[1].Value + (Alias 'ip' (($m.Groups[2..5] | ForEach-Object { $_.Value }) -join '.')) })
    return [regex]::Replace($text, '(target_)(\d+)(?=_|$)', [Text.RegularExpressions.MatchEvaluator]{ param($m) $m.Groups[1].Value + (Alias 'account' $m.Groups[2].Value) })
}
function Error-Category([string]$Value) {
    if ($Value -match 'SQLITE_BUSY|database (table )?is locked') { return 'sqlite_busy' }
    if ($Value -match 'no space|disk (full|quota)|ENOSPC|not enough space') { return 'disk_space' }
    if ($Value -match 'checksum|sha-?256 mismatch|hash mismatch') { return 'checksum' }
    if ($Value -match 'server[-_ ]?data|native[-_ ]?data|verify.*(data|archive|replay|evidence)') { return 'verify_server_data' }
    if ($Value -match 'invalid[_ ]?clock|invalid challenge clock|clock (skew|drift|jump)') { return 'invalid_clock' }
    if ($Value -match 'no live session') { return 'no_live_session' }
    if ($Value -match 'presence|mode-0 registration|observed endpoint') { return 'presence_or_endpoint' }
    if ($Value -match 'room|membership') { return 'room_membership' }
    if ($Value -match 'sequence') { return 'sequence' }
    if ($Value -match 'timeout|timed out|deadline') { return 'timeout' }
    if ($Value -match 'template') { return 'missing_packet_template' }
    return 'other_see_original_log'
}
$logFiles = @()
if ($LogPath) {
    for ($rotation = 10; $rotation -ge 1; $rotation--) { if (Test-Path -LiteralPath ($LogPath + '.' + $rotation)) { $logFiles += $LogPath + '.' + $rotation } }
    if (Test-Path -LiteralPath $LogPath) { $logFiles += $LogPath } else { $issues.Add('Selected current log file was not found.') }
}
$fileStats = New-Object 'System.Collections.Generic.List[object]'
$eventCounts = @{}
$untimedReadyCount = 0
$untimedReadySources = New-Object 'System.Collections.Generic.List[object]'
$outputBytes = 0L
$outputCapped = $false
$writer = New-Object IO.StreamWriter((Join-Path $outputBase 'events.redacted.jsonl'), $false, $utf8)
try {
    foreach ($file in $logFiles) {
        $stat = [ordered]@{ file = [IO.Path]::GetFileName($file); scanned_records = 0; invalid_records = 0; kept_records = 0 }
        $stream = $null
        try {
            $stream = [IO.File]::Open($file, [IO.FileMode]::Open, [IO.FileAccess]::Read, [IO.FileShare]::ReadWrite -bor [IO.FileShare]::Delete)
            $size = $stream.Length
            $offset = [Math]::Max(0L, $size - $TailMiB * 1MB)
            [void]$stream.Seek($offset, [IO.SeekOrigin]::Begin)
            $data = New-Object byte[] ([int]($size - $offset))
            $read = 0
            while ($read -lt $data.Length) { $count = $stream.Read($data, $read, $data.Length - $read); if ($count -eq 0) { break }; $read += $count }
            $stat['snapshot_bytes'] = $size; $stat['tail_offset_bytes'] = $offset; $stat['read_bytes'] = $read
            $lines = $utf8.GetString($data, 0, $read).Split([char]10)
            for ($index = 0; $index -lt $lines.Length; $index++) {
                if ($offset -gt 0 -and $index -eq 0) { continue }
                $line = $lines[$index].TrimStart([char]0xfeff)
                if ([string]::IsNullOrWhiteSpace($line)) { continue }
                $stat.scanned_records++
                try { $entry = $line | ConvertFrom-Json } catch { $stat.invalid_records++; continue }
                # The current server_ready stdout record has no timestamp.
                # Keep a bounded source index separately; never assign it to
                # the requested incident window using a guessed file time.
                if ($IncludeContestEvents -and $entry.event -eq 'server_ready' -and [string]::IsNullOrWhiteSpace([string]$entry.time)) {
                    $untimedReadyCount++
                    if ($untimedReadySources.Count -lt 32) {
                        $untimedReadySources.Add([ordered]@{ source_file = $stat.file; source_tail_line = $index + 1 })
                    }
                    continue
                }
                try { $when = [DateTimeOffset]::Parse($entry.time) } catch { $stat.invalid_records++; continue }
                if ($when -lt $Since -or $when -gt $Until) { continue }
                $event = [string]$entry.event
                $wanted = $event -match '^(legacy_udp_|room_peer_udp_|room_notification_|room_start_|udp_.*failed$|tcp_write_failed$|set_write_deadline_failed$|listener_started$|connection_opened$|connection_closed$|account_auth_accepted$|session_online_lease_resumed$|session_continuation_promoted$|capture_limit_reached$)'
                if ($event -eq 'message_sent' -and $entry.result -match '^qqt_(adventure_|start_game|login_success)') { $wanted = $true }
                if ($IncludeContestEvents -and ($event -match '^contest_' -or $event -eq 'server_ready')) { $wanted = $true }
                if (-not $wanted) { continue }
                $safe = Select-Fields $entry @('time', 'level', 'event', 'room_id', 'game_id', 'map_id', 'message_id', 'message_length', 'payload_length', 'outer_sequence', 'route_sequence', 'inner_sequence', 'route', 'section_id', 'network')
                foreach ($field in @('connection_id', 'local_address', 'remote_address', 'result')) { if ($entry.$field) { $safe[$field] = Redact-Text ([string]$entry.$field) } }
                if ($entry.account_id) { $safe['account_id'] = Alias 'account' ([string]$entry.account_id) }
                if ($entry.error_context) { $safe['error_category'] = Error-Category $entry.error_context; $safe['error_context_omitted'] = $true }
                $safe['source_file'] = $stat.file; $safe['source_tail_line'] = $index + 1
                $serialized = ($safe | ConvertTo-Json -Depth 8 -Compress)
                $bytes = $utf8.GetByteCount($serialized) + 2
                if ($outputBytes + $bytes -gt $MaxOutputMiB * 1MB) { $outputCapped = $true; break }
                $writer.WriteLine($serialized); $outputBytes += $bytes; $stat.kept_records++
                if (-not $eventCounts.ContainsKey($event)) { $eventCounts[$event] = 0 }
                $eventCounts[$event]++
            }
        } catch { $stat['read_error_type'] = $_.Exception.GetType().Name; $issues.Add('A selected log could not be completely processed; inspect log_files metadata.') }
        finally { if ($stream) { $stream.Dispose() } }
        $fileStats.Add($stat)
        if ($outputCapped) { break }
    }
} finally { $writer.Dispose() }
$metadata['log_files'] = @($fileStats.ToArray())
$metadata['event_counts'] = $eventCounts
$contestCounts = [ordered]@{}
$contestCollected = 0
foreach ($name in ($eventCounts.Keys | Sort-Object)) {
    if ($name -match '^contest_' -or $name -eq 'server_ready') { $contestCounts[$name] = $eventCounts[$name]; $contestCollected += [int]$eventCounts[$name] }
}
$metadata['contest_events'] = [ordered]@{
    include_contest_events = [bool]$IncludeContestEvents
    collected_event_count = $contestCollected
    event_counts = $contestCounts
    untimed_server_ready = [ordered]@{
        count = $untimedReadyCount
        sources = @($untimedReadySources.ToArray())
        sources_capped = $untimedReadyCount -gt 32
        scope = 'Untimed server_ready records in scanned tails only; excluded from the time-filtered event stream. Their occurrence inside the requested incident window is unknown.'
    }
    coverage = 'Only the selected window, TailMiB tail and rotation files 1-10 are scanned. Rotation gaps, a missing current file or an output-size cap can hide contest lifecycle events; absence is not proof that the server did not log them.'
}
$metadata['output_capped'] = $outputCapped
$metadata['filtered_log_bytes'] = $outputBytes
$metadata['issues'] = @($issues.ToArray())
[IO.File]::WriteAllText((Join-Path $outputBase 'metadata.json'), ($metadata | ConvertTo-Json -Depth 12), $utf8)
Compress-Archive -LiteralPath (Join-Path $outputBase 'metadata.json'), (Join-Path $outputBase 'events.redacted.jsonl') -DestinationPath ($outputBase + '.zip')
Write-Output ('Evidence bundle: ' + $outputBase + '.zip')
Write-Output ('Process status: ' + $metadata.process_status + '; selected log records: ' + (($eventCounts.Values | Measure-Object -Sum).Sum))
Write-Output 'This bundle is evidence only. Public incident root cause and repair acceptance are not established.'
