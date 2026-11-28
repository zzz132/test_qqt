<#
Reproducible build + regression receipt for the formal 1.31 peer-autonomy
receive-witness backport (task peer-autonomy-recovery-20261113).

It never touches the installed client, the game, the server, a database or any
existing tree: it refuses a non-fresh -WorkRoot, never deletes anything, and
only writes below the task's own audit directory.

  powershell -NoProfile -ExecutionPolicy Bypass -File verify.ps1 -WorkRoot <fresh dir under <task>\audit>

Steps
  1. copy the frozen native tree into fresh per-variant directories
  2. git apply --check / --apply backport.patch into the candidate copy
  3. rebuild qqtfeatures.pyd (exact recorded output name) for baseline and
     candidate, normalize only the two 4-byte PE link stamps, and compare the
     baseline rebuild with the reference installed D42 module
  4. build + run peer_receive_gate_test.cpp against four trees with the same
     flags Root used (-Wl,--image-base,0x1000000 plus the recorded -l set)
  5. rebuild the frozen tree's existing fixture tests for baseline/candidate
     and compare stdout byte for byte
  6. write verify-receipt.json and exit non-zero unless every executed check
     passed or is a declared, identical known-baseline failure

Verdict rules (no silent skips):
  * candidate gate build/run must be 0 and report checks>0 / failures=0
  * baseline gate build must be 0 and must report failures>0
  * gate-only variant, when its patch is present, must build and must report
    at least three failures (the missing gap-completion cases)
  * every executed fixture test must be classified as pass, or as a declared
    known-baseline failure whose exit code and stdout are identical on both
    trees; anything else fails the receipt
  * tests that cannot build in the frozen tree are listed one by one in
    -DeclaredUnbuildable (default: the pre-existing peer_route_cadence_test
    missing <algorithm>), are never counted as passes, and are reported under
    declaredNotExecuted
#>
param(
    [string]$SourceRoot = 'E:\QQ堂\工作区\版本1.31与旧版禁登-20261112\client-candidate\source\native',
    [string]$ReferencePyd = 'E:\QQ堂\工作区\版本1.31与旧版禁登-20261112\client-candidate\qqtfeatures.pyd',
    [string]$TaskRoot = 'E:\QQ堂\工作区\辅机显示冻结修复-20261113',
    [Parameter(Mandatory = $true)][string]$WorkRoot,
    [string]$Compiler = 'E:\Tools\llvm-mingw-20260922-ucrt-x86_64\bin\i686-w64-mingw32-clang++.exe',
    [string]$Python = 'E:\Tools\pi-game-tools-python\Scripts\python.exe',
    [string]$GateOnlyPatch = 'E:\QQ堂\工作区\辅机显示冻结修复-20261113\audit\evidence\backport-gate-only.patch',
    [string]$DevNativeRoot = 'E:\QQ堂\工作区\辅机显示冻结修复-20261113\src\native',
    [string[]]$DeclaredUnbuildable = @('peer_route_cadence_test'),
    [hashtable]$KnownBaselineFailures = @{
        'peer_display_lifecycle_test'   = 47
        'peer_route_catchup_test'       = 39
        'peer_route_policy_test'        = 99
        'turn_anchor_continuation_test' = 27
        'turn_anchor_late_test'         = 25
        'turn_anchor_test'              = 99
    },
    [switch]$SkipPyd,
    [switch]$SkipGateTest
)

$ErrorActionPreference = 'Continue'
$sep = [System.IO.Path]::DirectorySeparatorChar
function Full-Path([string]$path) { return [System.IO.Path]::GetFullPath($path) }
function Add-Failure([string]$message) {
    $script:receipt.failures += $message
    Write-Host "FAIL $message" -ForegroundColor Red
}

# ---------------------------------------------------------------- path guards
$taskAudit = Full-Path (Join-Path $TaskRoot 'audit')
$work = Full-Path $WorkRoot
if ([System.IO.Path]::GetPathRoot($work) -eq $work) { throw "WorkRoot must not be a drive root: $work" }
if (-not $work.StartsWith($taskAudit + $sep, [System.StringComparison]::OrdinalIgnoreCase)) {
    throw "WorkRoot must be a fresh directory below $taskAudit (got $work)"
}
$forbidden = @((Full-Path $SourceRoot), (Full-Path (Join-Path $TaskRoot 'src')),
               (Full-Path (Split-Path -Parent $ReferencePyd)))
foreach ($root in $forbidden) {
    if ($work -eq $root -or $work.StartsWith($root + $sep, [System.StringComparison]::OrdinalIgnoreCase)) {
        throw "WorkRoot must not overlap $root"
    }
}
foreach ($root in @('E:\QQ堂\本地测试包-20261029', 'E:\QQ堂\工作区\版本1.31与旧版禁登-20261112\client-release')) {
    if (Test-Path -LiteralPath $root) {
        $full = Full-Path $root
        if ($work -eq $full -or $work.StartsWith($full + $sep, [System.StringComparison]::OrdinalIgnoreCase)) {
            throw "WorkRoot must not overlap the install/release tree $full"
        }
    }
}
if (-not (Test-Path -LiteralPath $ReferencePyd -PathType Leaf)) { throw "reference module not found: $ReferencePyd" }
if (Test-Path -LiteralPath $work) {
    if ((Get-ChildItem -LiteralPath $work -Force | Measure-Object).Count -gt 0) {
        throw "WorkRoot must be fresh (existing content is never deleted): $work"
    }
} else {
    New-Item -ItemType Directory -Path $work | Out-Null
}

$ScriptRoot = Split-Path -Parent $MyInvocation.MyCommand.Path
$Patch = Join-Path $ScriptRoot 'backport.patch'
$TestSource = Join-Path $ScriptRoot 'peer_receive_gate_test.cpp'
$Normalizer = Join-Path $ScriptRoot 'pe-normalize.py'
$Logs = Join-Path $work 'logs'
$BaselineTree = Join-Path $work 'formal-source-baseline'
$CandidateTree = Join-Path $work 'formal-source'
$GateTree = Join-Path $work 'formal-source-gate-only'
$FixtureTests = @('peer_display_lifecycle_test', 'peer_route_catchup_test', 'peer_route_policy_test',
                  'peer_route_wall_test', 'turn_anchor_continuation_test', 'turn_anchor_late_test',
                  'turn_anchor_test') | Where-Object { $DeclaredUnbuildable -notcontains $_ }
$PydBuildArgs = @('-std=c++17', '-O2', '-Wall', '-Wextra', '-Werror', '-static', '-DUNICODE', '-D_UNICODE',
                  '-DQQT_RELEASE_BUILD=3', '-DQQT_NEWBIE_HEAD_COLOR=1', '-shared',
                  'features.cpp', 'practice_mp4_recorder.cpp')
$PydLinkArgs = @('-luser32', '-ladvapi32', '-lbcrypt', '-lws2_32', '-liphlpapi', '-lgdiplus', '-lole32',
                 '-lgdi32', '-lwinmm', '-lmfplat', '-lmfreadwrite', '-lmfuuid', '-loleaut32', '-luuid',
                 '-lshell32')
# Same test-exe flags Root used for root-regression-1.
$TestBuildArgs = @('-std=c++17', '-O2', '-Wall', '-Wextra', '-Werror', '-static')
$TestLinkArgs = @('-Wl,--image-base,0x1000000', '-luser32', '-ladvapi32', '-lbcrypt', '-lws2_32',
                  '-liphlpapi', '-lgdiplus', '-lole32', '-lgdi32')

$receipt = [ordered]@{
    task = 'peer-autonomy-recovery-20261113'
    startedLocal = (Get-Date).ToString('s')
    workRoot = $work
    sourceRoot = $SourceRoot
    referencePyd = $ReferencePyd
    compiler = $Compiler
    compilerVersion = ((& $Compiler --version 2>&1 | Select-Object -First 1) | ForEach-Object { $_.ToString() })
    steps = [ordered]@{}
    failures = @()
    declaredNotExecuted = @()
    passed = $false
}

function Invoke-Logged([string]$exe, [string[]]$arguments, [string]$log) {
    $out = & $exe @arguments 2>&1 | ForEach-Object { $_.ToString() }
    $code = $LASTEXITCODE
    Set-Content -LiteralPath $log -Value $out -Encoding utf8
    return $code
}
function Get-Sha([string]$path) {
    if (-not (Test-Path -LiteralPath $path)) { return $null }
    return (Get-FileHash -LiteralPath $path -Algorithm SHA256).Hash.ToLower()
}

New-Item -ItemType Directory -Path $Logs | Out-Null
foreach ($name in $DeclaredUnbuildable) {
    $receipt.declaredNotExecuted += [ordered]@{
        test = $name
        reason = 'pre-existing build break in the frozen formal 1.31 tree (identical on both trees); not a passing test'
    }
}

# ------------------------------------------------------------ trees and patch
Copy-Item -LiteralPath $SourceRoot -Destination $BaselineTree -Recurse
Copy-Item -LiteralPath $BaselineTree -Destination $CandidateTree -Recurse
Push-Location $CandidateTree
git init -q . | Out-Null
$checkCode = Invoke-Logged 'git' @('-c', 'core.autocrlf=false', 'apply', '-p1', '--check', $Patch) (Join-Path $Logs 'patch-check.log')
$applyCode = if ($checkCode -eq 0) { Invoke-Logged 'git' @('-c', 'core.autocrlf=false', 'apply', '-p1', $Patch) (Join-Path $Logs 'patch-apply.log') } else { 1 }
Pop-Location
$gateApplied = $false
if (Test-Path -LiteralPath $GateOnlyPatch) {
    Copy-Item -LiteralPath $BaselineTree -Destination $GateTree -Recurse
    Push-Location $GateTree
    git init -q . | Out-Null
    $gateCode = Invoke-Logged 'git' @('-c', 'core.autocrlf=false', 'apply', '-p1', $GateOnlyPatch) (Join-Path $Logs 'patch-gate-only.log')
    Pop-Location
    $gateApplied = ($gateCode -eq 0)
}
$receipt.steps.trees = [ordered]@{
    baseline = $BaselineTree
    candidate = $CandidateTree
    gateOnly = if ($gateApplied) { $GateTree } else { $null }
    patchCheckExit = $checkCode
    patchApplyExit = $applyCode
}
if ($checkCode -ne 0 -or $applyCode -ne 0) { Add-Failure 'backport.patch did not apply to the frozen tree' }

function Build-Pyd([string]$tree, [string]$outDir) {
    New-Item -ItemType Directory -Path $outDir | Out-Null
    $out = Join-Path $outDir 'qqtfeatures.pyd'
    $dir = Join-Path $tree 'qqt-features-adapted'
    Push-Location $dir
    $code = Invoke-Logged $Compiler ($PydBuildArgs + @('-o', $out) + $PydLinkArgs) (Join-Path $Logs ("pyd-" + (Split-Path -Leaf $outDir) + '.log'))
    Pop-Location
    return [ordered]@{ exit = $code; path = $out; sha256 = Get-Sha $out }
}

# ------------------------------------------------- pyd reproduction + candidate
if (-not $SkipPyd) {
    $base = Build-Pyd $BaselineTree (Join-Path $work 'pyd-baseline')
    $cand = Build-Pyd $CandidateTree (Join-Path $work 'pyd-candidate')
    $normalizeLog = Join-Path $work 'normalize-repro-vs-reference.json'
    $normCode = Invoke-Logged $Python @('-B', '-X', 'utf8', $Normalizer, $base.path, '--compare', $ReferencePyd) $normalizeLog
    $normalize = if (Test-Path -LiteralPath $normalizeLog) {
        try { Get-Content -LiteralPath $normalizeLog -Raw | ConvertFrom-Json } catch { $null }
    } else { $null }
    $receipt.steps.pyd = [ordered]@{
        baseline = $base
        candidate = $cand
        referenceSha256 = Get-Sha $ReferencePyd
        normalizeExit = $normCode
        normalizeLog = $normalizeLog
        normalizedFields = if ($normalize) { $normalize.module.normalized_fields } else { $null }
        buildidMatchesTimestamp = if ($normalize) { $normalize.module.buildid_matches_timestamp } else { $null }
        rawDifferingOffsets = if ($normalize) { $normalize.raw.differing_offsets } else { $null }
        rawDifferingRanges = if ($normalize) { $normalize.raw.differing_ranges } else { $null }
        normalizedIdentical = if ($normalize) { $normalize.normalized.identical } else { $null }
        normalizedDifferingBytes = if ($normalize) { $normalize.normalized.differing_byte_count } else { $null }
    }
    if ($base.exit -ne 0) { Add-Failure 'baseline pyd build failed' }
    if ($cand.exit -ne 0) { Add-Failure 'candidate pyd build failed' }
    if ($normCode -ne 0) { Add-Failure 'baseline rebuild did not normalize to the reference module' }
    if (-not $normalize) { Add-Failure 'normalizer produced no parsable JSON' }
} else {
    $receipt.steps.pyd = 'skipped by -SkipPyd; the receipt is not a pyd reproduction'
    Add-Failure 'pyd reproduction was skipped, so this run cannot certify the module'
}

# ------------------------------------------------------------- gate regression
$gateResults = [ordered]@{}
$gateTrees = [ordered]@{ baseline = (Join-Path $BaselineTree 'qqt-features-adapted')
                         candidate = (Join-Path $CandidateTree 'qqt-features-adapted')
                         gateOnly = (Join-Path $GateTree 'qqt-features-adapted')
                         dev = (Join-Path $DevNativeRoot 'qqt-features-adapted') }
if ($SkipGateTest) {
    $receipt.steps.gateTest = 'skipped by -SkipGateTest; counters unavailable'
    Add-Failure 'gate regression was skipped, so this run cannot certify it'
} else {
    foreach ($name in $gateTrees.Keys) {
        $include = $gateTrees[$name]
        if (-not (Test-Path -LiteralPath $include)) {
            $gateResults[$name] = [ordered]@{ status = 'not available' }
            if ($name -ne 'gateOnly') { Add-Failure "gate tree $name is missing" }
            continue
        }
        $exe = Join-Path $work "gate-$name.exe"
        $buildLog = Join-Path $Logs "gate-$name.build.log"
        $buildCode = Invoke-Logged $Compiler ($TestBuildArgs + @('-I', $include, $TestSource, '-o', $exe) + $TestLinkArgs) $buildLog
        $runLog = Join-Path $Logs "gate-$name.out.txt"
        $runCode = if ($buildCode -eq 0) { Invoke-Logged $exe @() $runLog } else { $null }
        $text = if (Test-Path -LiteralPath $runLog) { Get-Content -LiteralPath $runLog -Raw } else { '' }
        $checks = $null
        $failures = $null
        if ($text -match 'checks=(\d+) failures=(\d+)') {
            $checks = [int]$Matches[1]
            $failures = [int]$Matches[2]
        }
        $gateResults[$name] = [ordered]@{
            status = if ($buildCode -ne 0) { 'build-failed' } elseif ($null -eq $checks) { 'counters-missing' } elseif ($failures -eq 0) { 'pass' } else { 'failures-present' }
            buildExit = $buildCode
            runExit = $runCode
            checks = $checks
            failures = $failures
            failedCases = @([regex]::Matches($text, '(?m)^FAIL (gate_[a-z0-9_]+)\r?$') | ForEach-Object { $_.Groups[1].Value } | Select-Object -Unique)
            log = $runLog
        }
    }
    $receipt.steps.gateTest = $gateResults
    if ($gateResults.candidate.buildExit -ne 0) { Add-Failure 'gate test did not build against the candidate tree' }
    if ($null -eq $gateResults.candidate.checks) { Add-Failure 'candidate gate counters are missing' }
    if ($gateResults.candidate.failures -ne 0) { Add-Failure 'gate test reported candidate failures' }
    if ($gateResults.baseline.buildExit -ne 0) { Add-Failure 'gate test did not build against the frozen baseline' }
    if (-not ($gateResults.baseline.failures -gt 0)) { Add-Failure 'gate test did not distinguish the frozen baseline' }
    if ($gateResults.gateOnly.status -eq 'failures-present') {
        if ($gateResults.gateOnly.failures -lt 3) {
            Add-Failure 'gate-only variant did not expose the missing gap-completion witness'
        }
    } elseif ($gateResults.gateOnly.status -ne 'not available') {
        Add-Failure ("gate-only variant status: " + $gateResults.gateOnly.status)
    }
}

# --------------------------------------------- existing frozen fixture tests
$fixtures = [ordered]@{}
foreach ($test in $FixtureTests) {
    $pair = [ordered]@{}
    foreach ($name in @('baseline', 'candidate')) {
        $tree = if ($name -eq 'baseline') { Join-Path $BaselineTree 'qqt-features-adapted' } else { Join-Path $CandidateTree 'qqt-features-adapted' }
        $exe = Join-Path $work "$test.$name.exe"
        $buildCode = Invoke-Logged $Compiler ($TestBuildArgs + @('-I', $tree, (Join-Path $tree "$test.cpp"), '-o', $exe) + $TestLinkArgs) (Join-Path $Logs "$test.$name.build.log")
        $runLog = Join-Path $Logs "$test.$name.out.txt"
        $runCode = if ($buildCode -eq 0) { Invoke-Logged $exe @() $runLog } else { $null }
        $pair[$name] = [ordered]@{ buildExit = $buildCode; runExit = $runCode; log = $runLog }
    }
    $pair.identicalOutput = $null
    if ($pair.baseline.buildExit -ne 0 -or $pair.candidate.buildExit -ne 0) {
        $pair.status = 'build-failed'
        Add-Failure "$test failed to compile (baseline=$($pair.baseline.buildExit) candidate=$($pair.candidate.buildExit))"
    } else {
        $left = Get-Content -LiteralPath (Join-Path $Logs "$test.baseline.out.txt") -Raw
        $right = Get-Content -LiteralPath (Join-Path $Logs "$test.candidate.out.txt") -Raw
        $pair.identicalOutput = ($left -eq $right)
        $sameExit = ($pair.baseline.runExit -eq $pair.candidate.runExit)
        if ($pair.baseline.runExit -eq 0 -and $pair.candidate.runExit -eq 0 -and $pair.identicalOutput) {
            $pair.status = 'pass'
        } elseif ($KnownBaselineFailures.ContainsKey($test) -and
                  $pair.baseline.runExit -eq $KnownBaselineFailures[$test] -and
                  $sameExit -and $pair.identicalOutput) {
            $pair.status = 'known-baseline-failure'
            $receipt.declaredNotExecuted += [ordered]@{
                test = $test
                reason = "pre-existing failure in the frozen formal 1.31 tree (exit $($pair.baseline.runExit) on both trees, identical stdout); not a passing test"
            }
        } else {
            $pair.status = 'fail'
            Add-Failure ("$test regressed or changed: baseline exit $($pair.baseline.runExit), candidate exit $($pair.candidate.runExit), identicalOutput=$($pair.identicalOutput)")
        }
    }
    $fixtures[$test] = $pair
}
$receipt.steps.frozenFixtureTests = $fixtures

# ---------------------------------------------------------------------- verdict
$receipt.finishedLocal = (Get-Date).ToString('s')
$receipt.executedFixtureTests = @($FixtureTests).Count
$receipt.failedCounters = $receipt.failures.Count
$receipt.passed = ($receipt.failures.Count -eq 0)
$receiptPath = Join-Path $work 'verify-receipt.json'
$receipt | ConvertTo-Json -Depth 9 | Set-Content -LiteralPath $receiptPath -Encoding utf8
Write-Host ("receipt: " + $receiptPath)
if ($receipt.passed) {
    Write-Host 'VERIFY PASSED (declared exclusions listed in the receipt)' -ForegroundColor Green
    exit 0
}
Write-Host ("VERIFY FAILED: " + ($receipt.failures -join '; ')) -ForegroundColor Red
exit 1
