#requires -version 5.1
# Starts only pinned Reader children; optional discovery is restricted to the fixed image.
[CmdletBinding()]
param(
    [Parameter(Mandatory = $true, Position = 0)]
    [ValidateNotNullOrEmpty()][string]$Root,
    [Parameter(Position = 1)][uint32]$TargetProcessId = 0,
    [ValidateRange(1, 120)][int]$DurationSeconds = 30,
    [ValidateRange(50, 5000)][int]$PollMilliseconds = 1000,
    [ValidateRange(1, 60000)][int]$MaximumAgeMilliseconds = 15000,
    [ValidateRange(0, 50)][int]$ReadWaitMilliseconds = 10,
    [switch]$BothChannels,
    [switch]$AllChannels,
    [switch]$ValidateOnly
)
Set-StrictMode -Version 2.0
$ErrorActionPreference = 'Stop'
$expectedReaderSHA256 = '8247a59a66b888233cfbf7ba56583b6aa7b6940b3dfc71915e2c5c6939edaad5'
$readerFile = $null
$captures = New-Object System.Collections.ArrayList
$exitCode = 11
$stage = 'Validate'

function ConvertTo-WindowsArgument {
    param([Parameter(Mandatory = $true)][AllowEmptyString()][string]$Value)
    # Windows CRT quoting; no command shell handles the Reader arguments.
    $builder = New-Object System.Text.StringBuilder
    [void]$builder.Append([char]34)
    $slashes = 0
    foreach ($character in $Value.ToCharArray()) {
        if ($character -eq [char]92) { $slashes++; continue }
        if ($character -eq [char]34) {
            [void]$builder.Append([char]92, (2 * $slashes + 1))
            [void]$builder.Append([char]34)
        }
        else {
            [void]$builder.Append([char]92, $slashes)
            [void]$builder.Append($character)
        }
        $slashes = 0
    }
    [void]$builder.Append([char]92, (2 * $slashes))
    [void]$builder.Append([char]34)
    return $builder.ToString()
}
function Reader-Arguments {
    param([uint32]$Target, [string]$Channel)
    $values = @('--pid', $Target.ToString([Globalization.CultureInfo]::InvariantCulture),
        '--image', $expectedImage,
        '--duration-ms', ($DurationSeconds * 1000).ToString([Globalization.CultureInfo]::InvariantCulture),
        '--poll-ms', $PollMilliseconds.ToString([Globalization.CultureInfo]::InvariantCulture),
        '--max-age-ms', $MaximumAgeMilliseconds.ToString([Globalization.CultureInfo]::InvariantCulture),
        '--wait-ms', $ReadWaitMilliseconds.ToString([Globalization.CultureInfo]::InvariantCulture))
    # The default single-channel command line retains the original receive default.
    if ($BothChannels -or $AllChannels) { $values += @('--channel', $Channel) }
    return (($values | ForEach-Object { ConvertTo-WindowsArgument -Value $_ }) -join ' ')
}
function Stop-OwnedReader {
    param($Capture)
    # Only the Process object created here is eligible; never look up/kill the target PID.
    if ($Capture.started -and -not $Capture.exited -and $null -ne $Capture.process) {
        if (-not $Capture.process.HasExited) { $Capture.process.Kill() }
        [void]$Capture.process.WaitForExit(5000)
    }
}
try {
    if ($PSBoundParameters.ContainsKey('TargetProcessId') -and $TargetProcessId -eq 0) {
        throw 'An explicit TargetProcessId must be nonzero.'
    }
    if ($Root -notmatch '^(?:[A-Za-z]:[\\/]|\\\\[^\\]+\\[^\\]+)') {
        throw 'Root must be an explicit absolute filesystem directory.'
    }
    $rootItem = Get-Item -LiteralPath $Root -Force
    if ($rootItem -isnot [IO.DirectoryInfo]) { throw 'Root must be an existing filesystem directory.' }
    $resolvedRoot = [IO.Path]::GetFullPath($rootItem.FullName)
    $expectedImage = [IO.Path]::Combine($resolvedRoot, 'runtime\client-patched\Client.exe')
    $readerPath = [IO.Path]::Combine($resolvedRoot, 'tools\qqt-socket-observation-read.exe')
    $logDirectory = [IO.Path]::Combine($resolvedRoot, 'runtime\logs')
    if (-not (Test-Path -LiteralPath $expectedImage -PathType Leaf)) {
        throw 'The fixed expected image is missing: runtime\client-patched\Client.exe.'
    }
    if (-not (Test-Path -LiteralPath $readerPath -PathType Leaf)) {
        throw 'The fixed Reader is missing: tools\qqt-socket-observation-read.exe.'
    }
    if ((Test-Path -LiteralPath $logDirectory) -and -not (Test-Path -LiteralPath $logDirectory -PathType Container)) {
        throw 'The fixed runtime\logs path is not a directory.'
    }
    # Pin the exact Reader bytes until all owned Readers finish.
    $readerFile = [IO.File]::Open($readerPath, [IO.FileMode]::Open, [IO.FileAccess]::Read, [IO.FileShare]::Read)
    $sha256 = [Security.Cryptography.SHA256]::Create()
    try { $actualReaderSHA256 = [BitConverter]::ToString($sha256.ComputeHash($readerFile)).Replace('-', '').ToLowerInvariant() }
    finally { $sha256.Dispose() }
    if ($actualReaderSHA256 -ne $expectedReaderSHA256) {
        throw ('Reader SHA256 mismatch. Expected {0}; observed {1}.' -f $expectedReaderSHA256, $actualReaderSHA256)
    }
    $channels = @('receive')
    if ($BothChannels -or $AllChannels) { $channels += 'registration' }
    if ($AllChannels) { $channels += 'receive-progress' }
    if ($ValidateOnly) {
        # No target lookup, Process construction/start, directory or capture creation.
        $plans = @($channels | ForEach-Object {
            [ordered]@{ channel = $_; arguments = $(if ($TargetProcessId) { Reader-Arguments $TargetProcessId $_ } else { $null }) }
        })
        [ordered]@{
            event = 'socket_observation_collection_validated'; status = 'ValidateOnly'
            root = $resolvedRoot; expectedImage = $expectedImage; reader = $readerPath; readerSHA256 = $actualReaderSHA256
            targetProcessId = $(if ($TargetProcessId) { $TargetProcessId } else { $null })
            targetSelection = $(if ($TargetProcessId) { 'ExplicitPid' } else { 'ExactImageDeferred' })
            bothChannels = [bool]$BothChannels; allChannels = [bool]$AllChannels; readers = $plans; durationSeconds = $DurationSeconds
            logDirectory = $logDirectory; readerStarted = $false; captureCreated = $false; gameApplication = 'Unknown'
        } | ConvertTo-Json -Depth 5 -Compress
        $exitCode = 0
    }
    else {
        $stage = 'Target'
        if (-not $TargetProcessId) {
            $matching = @(Get-CimInstance Win32_Process -Filter "Name='Client.exe'" | Where-Object {
                $_.ExecutablePath -and [string]::Equals([IO.Path]::GetFullPath($_.ExecutablePath),
                    $expectedImage, [StringComparison]::OrdinalIgnoreCase)
            })
            if ($matching.Count -eq 0) { throw 'No running target matches this Root/runtime/client-patched/Client.exe. Start this package first or specify its PID.' }
            if ($matching.Count -ne 1) { throw 'Multiple targets match this exact image; specify -TargetProcessId. No target was selected.' }
            $TargetProcessId = [uint32]$matching[0].ProcessId
        }
        $stage = 'Capture'
        [void][IO.Directory]::CreateDirectory($logDirectory)
        $stamp = [DateTime]::UtcNow.ToString('yyyyMMddTHHmmssfffZ', [Globalization.CultureInfo]::InvariantCulture)
        $group = [Guid]::NewGuid().ToString('N')
        $clock = [Diagnostics.Stopwatch]::StartNew()
        # Start every channel before waiting for either. Failures remain per channel.
        foreach ($channel in $channels) {
            $prefix = if ($channel -eq 'receive') { 'socket-observation' } elseif ($channel -eq 'registration') { 'socket-registration' } else { 'receive-call-progress' }
            $name = '{0}-P{1}-{2}-{3}.jsonl' -f $prefix, $TargetProcessId, $stamp, $group
            $capture = [pscustomobject]@{
                channel = $channel; path = [IO.Path]::Combine($logDirectory, $name)
                process = $null; stream = $null; copy = $null; stderr = $null
                started = $false; exited = $false; timedOut = $false; startedMilliseconds = 0L
                readerExitCode = $null; collectorExitCode = 11; failure = $null
            }
            [void]$captures.Add($capture)
            try {
                # Exact raw stdout bytes, CreateNew, no BOM/headers/re-serialization.
                $capture.stream = [IO.File]::Open($capture.path, [IO.FileMode]::CreateNew, [IO.FileAccess]::Write, [IO.FileShare]::Read)
                $info = New-Object Diagnostics.ProcessStartInfo
                $info.FileName = $readerPath
                $info.Arguments = Reader-Arguments $TargetProcessId $channel
                $info.WorkingDirectory = $resolvedRoot
                $info.UseShellExecute = $false; $info.CreateNoWindow = $true
                $info.RedirectStandardOutput = $true; $info.RedirectStandardError = $true
                $info.StandardErrorEncoding = New-Object Text.UTF8Encoding($false)
                $capture.process = New-Object Diagnostics.Process
                $capture.process.StartInfo = $info
                if (-not $capture.process.Start()) { throw 'Could not start the pinned Reader.' }
                $capture.started = $true
                $capture.startedMilliseconds = $clock.ElapsedMilliseconds
                $capture.copy = $capture.process.StandardOutput.BaseStream.CopyToAsync($capture.stream)
                $capture.stderr = $capture.process.StandardError.ReadToEndAsync()
            }
            catch { $capture.failure = $_.Exception.Message }
        }
        $exitCode = 0
        foreach ($capture in $captures) {
            try {
                if ($null -ne $capture.failure) { throw $capture.failure }
                $remaining = [Math]::Max(0, ($DurationSeconds * 1000 + 5000) - ($clock.ElapsedMilliseconds - $capture.startedMilliseconds))
                if (-not $capture.process.WaitForExit([int]$remaining)) {
                    $capture.timedOut = $true
                    Stop-OwnedReader $capture
                    if (-not $capture.process.HasExited) { throw 'The owned Reader did not exit after timeout termination.' }
                }
                $capture.exited = $true
                if (-not $capture.copy.Wait(5000)) { throw 'Timed out draining Reader stdout.' }
                [void]$capture.copy.GetAwaiter().GetResult()
                if (-not $capture.stderr.Wait(5000)) { throw 'Timed out draining Reader stderr.' }
                $readerStderr = $capture.stderr.GetAwaiter().GetResult()
                if ($readerStderr) { [Console]::Error.Write($readerStderr) }
                $capture.stream.Flush()
                $capture.readerExitCode = $capture.process.ExitCode
                $capture.collectorExitCode = if ($capture.timedOut) { 124 } else { $capture.readerExitCode }
            }
            catch {
                $capture.failure = $_.Exception.Message
                $capture.collectorExitCode = if ($capture.timedOut) { 124 } else { 11 }
                try { Stop-OwnedReader $capture } catch { [Console]::Error.WriteLine($_.Exception.Message) }
            }
            if ($exitCode -eq 0 -and $capture.collectorExitCode -ne 0) { $exitCode = $capture.collectorExitCode }
            [ordered]@{
                event = $(if ($null -eq $capture.failure) { 'socket_observation_collection_complete' } else { 'socket_observation_collection_failed' })
                channel = $capture.channel; capturePath = $capture.path; targetProcessId = $TargetProcessId
                readerProcessId = $(if ($capture.started) { $capture.process.Id } else { $null })
                readerExitCode = $capture.readerExitCode; collectorExitCode = $capture.collectorExitCode
                timedOut = $capture.timedOut; message = $capture.failure; gameApplication = 'Unknown'
            } | ConvertTo-Json -Compress
        }
        if ($BothChannels -or $AllChannels) {
            [ordered]@{ event = 'socket_observation_collection_group_complete'; targetProcessId = $TargetProcessId
                channels = $channels; collectorExitCode = $exitCode; gameApplication = 'Unknown' } | ConvertTo-Json -Compress
        }
    }
}
catch {
    $exitCode = if ($stage -eq 'Validate') { 10 } elseif ($stage -eq 'Target') { 12 } else { 11 }
    [ordered]@{ event = 'socket_observation_collection_failed'; stage = $stage; message = $_.Exception.Message
        readerStarted = (@($captures | Where-Object { $_.started }).Count -ne 0)
        captureCreated = (@($captures | Where-Object { $null -ne $_.stream }).Count -ne 0)
        collectorExitCode = $exitCode; gameApplication = 'Unknown' } | ConvertTo-Json -Compress
}
finally {
    foreach ($capture in $captures) {
        try {
            Stop-OwnedReader $capture
            if ($null -ne $capture.copy) { [void]$capture.copy.Wait(1000) }
            if ($null -ne $capture.stderr) { [void]$capture.stderr.Wait(1000) }
        }
        catch { [Console]::Error.WriteLine('Owned Reader cleanup: ' + $_.Exception.Message) }
        if ($null -ne $capture.stream) { $capture.stream.Dispose() }
        if ($null -ne $capture.process) { $capture.process.Dispose() }
    }
    if ($null -ne $readerFile) { $readerFile.Dispose() }
}
exit $exitCode
