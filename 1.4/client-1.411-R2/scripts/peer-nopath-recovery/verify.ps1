<#
Reusable apply/build/run verifier for peer-nopath-recovery-20261114.
It never installs, starts a client/server, or edits the source/candidate trees.
It only writes below -WorkRoot, which must be a fresh directory below the task audit.

  powershell -NoProfile -ExecutionPolicy Bypass -File verify.ps1 `
    -WorkRoot "E:\QQ堂\工作区\辅机持续优化-20261114\audit\verify-nopath-<fresh>"

Checks:
  * change.patch applies to a copy of formal-baseline and content-matches
    formal-source modulo CRLF
  * new product-path regression: candidate 0 failures; AF baseline >0
  * existing witness gate 947/0; wall oracle 19968/0
  * candidate pyd builds with the recorded formal flags
  * baseline pyd rebuild normalizes to the AF40319b reference (when supplied)
#>
param(
    [string]$TaskRoot = 'E:\QQ堂\工作区\辅机持续优化-20261114',
    [Parameter(Mandatory = $true)][string]$WorkRoot,
    [string]$Compiler = 'E:\Tools\llvm-mingw-20260922-ucrt-x86_64\bin\i686-w64-mingw32-clang++.exe',
    [string]$Python = 'E:\Tools\pi-game-tools-python\Scripts\python.exe',
    [string]$ReferencePyd = 'E:\QQ堂\工作区\辅机显示冻结修复-20261113\candidate\paired-final\qqtfeatures.pyd',
    [switch]$SkipPyd,
    [switch]$SkipReference
)
$ErrorActionPreference = 'Continue'
$sep = [System.IO.Path]::DirectorySeparatorChar
function Full([string]$p) { [System.IO.Path]::GetFullPath($p) }
function Sha([string]$p) { if (Test-Path -LiteralPath $p) { (Get-FileHash -LiteralPath $p -Algorithm SHA256).Hash.ToLower() } else { $null } }
function Log([string]$exe, [string[]]$arguments, [string]$path) {
    $out = & $exe @arguments 2>&1 | ForEach-Object { $_.ToString() }
    $code = $LASTEXITCODE
    Set-Content -LiteralPath $path -Value $out -Encoding utf8
    return $code
}
function Counts([string]$text) {
    if ($text -match 'checks=(\d+) failures=(\d+)') { return @([int]$Matches[1], [int]$Matches[2]) }
    return @($null, $null)
}
if (-not [System.IO.Path]::IsPathRooted($WorkRoot)) { $WorkRoot = Join-Path $TaskRoot $WorkRoot }
$work = Full $WorkRoot
$audit = Full (Join-Path $TaskRoot 'audit')
$src = Join-Path $TaskRoot 'src'
$base = Join-Path $TaskRoot 'candidate\formal-baseline'
$cand = Join-Path $TaskRoot 'candidate\formal-source'
$scripts = Join-Path $src 'scripts\peer-nopath-recovery'
$patch = Join-Path $scripts 'change.patch'
$test = Join-Path $scripts 'peer_nopath_recovery_test.cpp'
$gate = Join-Path $src 'scripts\peer-autonomy-recovery\peer_receive_gate_test.cpp'
$wallTest = Join-Path $src 'native\qqt-features-adapted\peer_strict_autonomy_wall_test.cpp'
$wallFix = Join-Path $src 'native\qqt-features-adapted\turn_anchor_fixture.h'
$normalizer = Join-Path $src 'scripts\peer-autonomy-recovery\pe-normalize.py'
if (-not $work.StartsWith($audit + $sep, [System.StringComparison]::OrdinalIgnoreCase)) { throw "WorkRoot must be below $audit" }
if (Test-Path -LiteralPath $work) {
    if ((Get-ChildItem -LiteralPath $work -Force | Measure-Object).Count -gt 0) { throw "WorkRoot must be fresh; nothing is deleted: $work" }
} else { New-Item -ItemType Directory -Path $work | Out-Null }
foreach ($p in @($base, $cand, $patch, $test, $gate, $wallTest, $wallFix)) {
    if (-not (Test-Path -LiteralPath $p)) { throw "missing required input: $p" }
}

$workBase = Join-Path $work 'base'
$workCand = Join-Path $work 'cand'
$workPatch = Join-Path $work 'patch'
$workWall = Join-Path $work 'wall'
$workPyd = Join-Path $work 'pyd'
$logs = Join-Path $work 'logs'
Copy-Item -LiteralPath $base -Destination $workBase -Recurse
Copy-Item -LiteralPath $cand -Destination $workCand -Recurse
Copy-Item -LiteralPath $base -Destination $workPatch -Recurse
foreach ($d in @($workWall, $workPyd, $logs)) { New-Item -ItemType Directory -Path $d -Force | Out-Null }
Copy-Item -LiteralPath $wallTest -Destination (Join-Path $workWall 'peer_strict_autonomy_wall_test.cpp')
Copy-Item -LiteralPath $wallFix -Destination (Join-Path $workWall 'turn_anchor_fixture.h')

$testFlags = @('-std=c++17', '-O2', '-Wall', '-Wextra', '-Werror', '-static')
$testLinks = @('-Wl,--image-base,0x1000000', '-luser32', '-ladvapi32', '-lbcrypt', '-lws2_32',
               '-liphlpapi', '-lgdiplus', '-lole32', '-lgdi32')
$pydFlags = @('-std=c++17', '-O2', '-Wall', '-Wextra', '-Werror', '-static', '-DUNICODE', '-D_UNICODE',
              '-DQQT_RELEASE_BUILD=3', '-DQQT_NEWBIE_HEAD_COLOR=1', '-shared',
              'features.cpp', 'practice_mp4_recorder.cpp')
$pydLinks = @('-luser32', '-ladvapi32', '-lbcrypt', '-lws2_32', '-liphlpapi', '-lgdiplus', '-lole32',
              '-lgdi32', '-lwinmm', '-lmfplat', '-lmfreadwrite', '-lmfuuid', '-loleaut32', '-luuid', '-lshell32')

$receipt = [ordered]@{
    task = 'peer-nopath-recovery-20261114'
    startedLocal = (Get-Date).ToString('s')
    workRoot = $work
    compiler = $Compiler
    compilerVersion = ((& $Compiler --version 2>&1 | Select-Object -First 1) | ForEach-Object { $_.ToString() })
    checks = [ordered]@{}
    failures = @()
    passed = $false
}
function Fail([string]$m) { $script:receipt.failures += $m; Write-Host "FAIL $m" -ForegroundColor Red }

# ---------------------------------------------------------------- patch apply
Push-Location $workPatch
git init -q . | Out-Null
$check = Log 'git' @('-c', 'core.autocrlf=false', 'apply', '-p1', '--check', $patch) (Join-Path $logs 'patch-check.log')
$apply = if ($check -eq 0) { Log 'git' @('-c', 'core.autocrlf=false', 'apply', '-p1', $patch) (Join-Path $logs 'patch-apply.log') } else { 1 }
Pop-Location
$contentMatch = $false
if ($apply -eq 0) {
    $left = (Get-Content -LiteralPath (Join-Path $workPatch 'qqt-features-adapted\turn_autonomy.h') -Raw) -replace "`r", ""
    $right = (Get-Content -LiteralPath (Join-Path $workCand 'qqt-features-adapted\turn_autonomy.h') -Raw) -replace "`r", ""
    $contentMatch = ($left -eq $right)
}
$receipt.checks.patch = [ordered]@{ checkExit = $check; applyExit = $apply; contentMatchModuloCrlf = $contentMatch }
if ($check -ne 0 -or $apply -ne 0 -or -not $contentMatch) { Fail 'change.patch did not apply/content-match formal-baseline' }

# ------------------------------------------------------------- product tests
function RunRegression([string]$label, [string]$tree, [string]$outDir) {
    $exe = Join-Path $outDir "nopath-$label.exe"
    $build = Log $Compiler ($testFlags + @('-I', (Join-Path $tree 'qqt-features-adapted'), $test, '-o', $exe) + $testLinks) (Join-Path $logs "nopath-$label.build.log")
    $runLog = Join-Path $logs "nopath-$label.out.txt"
    $run = if ($build -eq 0) { Log $exe @() $runLog } else { $null }
    $text = if (Test-Path -LiteralPath $runLog) { Get-Content -LiteralPath $runLog -Raw } else { '' }
    $c = Counts $text
    return [ordered]@{ buildExit = $build; runExit = $run; checks = $c[0]; failures = $c[1]; log = $runLog }
}
$candTest = RunRegression 'candidate' $workCand $work
$baseTest = RunRegression 'baseline' $workBase $work
$receipt.checks.newRegression = [ordered]@{ candidate = $candTest; baseline = $baseTest }
if ($candTest.buildExit -ne 0 -or $candTest.runExit -ne 0 -or $candTest.failures -ne 0 -or $null -eq $candTest.checks) { Fail 'candidate new regression did not run with exit 0 and 0 failures' }
if ($baseTest.buildExit -ne 0 -or $baseTest.runExit -ne 1 -or -not ($baseTest.failures -gt 0)) { Fail 'AF baseline new regression did not run exit 1 with failures' }

# --------------------------------------------------------------- gate + wall
$gateExe = Join-Path $work 'gate.exe'
$gateBuild = Log $Compiler ($testFlags + @('-I', (Join-Path $workCand 'qqt-features-adapted'), $gate, '-o', $gateExe) + $testLinks) (Join-Path $logs 'gate.build.log')
$gateLog = Join-Path $logs 'gate.out.txt'
$gateRun = if ($gateBuild -eq 0) { Log $gateExe @() $gateLog } else { $null }
$gateText = if (Test-Path -LiteralPath $gateLog) { Get-Content -LiteralPath $gateLog -Raw } else { '' }
$gateC = Counts $gateText
$receipt.checks.witnessGate = [ordered]@{ buildExit = $gateBuild; runExit = $gateRun; checks = $gateC[0]; failures = $gateC[1]; log = $gateLog }
if ($gateRun -ne 0 -or $gateC[0] -ne 947 -or $gateC[1] -ne 0) { Fail "witness gate was not 947/0 exit0 (got exit $gateRun, $($gateC[0])/$($gateC[1]))" }

$wallExe = Join-Path $work 'wall.exe'
$wallBuild = Log $Compiler ($testFlags + @('-I', (Join-Path $workCand 'qqt-features-adapted'), (Join-Path $workWall 'peer_strict_autonomy_wall_test.cpp'), '-o', $wallExe) + $testLinks) (Join-Path $logs 'wall.build.log')
$wallLog = Join-Path $logs 'wall.out.txt'
$wallRun = if ($wallBuild -eq 0) { Log $wallExe @() $wallLog } else { $null }
$wallText = if (Test-Path -LiteralPath $wallLog) { Get-Content -LiteralPath $wallLog -Raw } else { '' }
$wallC = Counts $wallText
$receipt.checks.wallOracle = [ordered]@{ buildExit = $wallBuild; runExit = $wallRun; checks = $wallC[0]; failures = $wallC[1]; log = $wallLog }
if ($wallRun -ne 0 -or $wallC[0] -ne 19968 -or $wallC[1] -ne 0) { Fail "wall oracle was not 19968/0 exit0 (got exit $wallRun, $($wallC[0])/$($wallC[1])) " }

# --------------------------------------------------------------------- pyd
if (-not $SkipPyd) {
    $pyd = Join-Path $workPyd 'qqtfeatures.pyd'
    Push-Location (Join-Path $workCand 'qqt-features-adapted')
    $pydBuild = Log $Compiler ($pydFlags + @('-o', $pyd) + $pydLinks) (Join-Path $logs 'pyd-candidate.build.log')
    Pop-Location
    $pydSize = if (Test-Path $pyd) { (Get-Item -LiteralPath $pyd).Length } else { $null }
    $receipt.checks.candidatePyd = [ordered]@{ buildExit = $pydBuild; path = $pyd; size = $pydSize; sha256 = (Sha $pyd) }
    if ($pydBuild -ne 0) { Fail 'candidate pyd build failed' }
    if (-not $SkipReference) {
        if (-not (Test-Path -LiteralPath $ReferencePyd)) {
            $receipt.checks.baselineReference = [ordered]@{ status = 'reference-missing'; path = $ReferencePyd }
            Fail 'reference pyd is missing; baseline/AF binding not checked'
        } else {
            $basePydDir = Join-Path $workPyd 'baseline'
            New-Item -ItemType Directory -Path $basePydDir -Force | Out-Null
            $basePyd = Join-Path $basePydDir 'qqtfeatures.pyd'
            Push-Location (Join-Path $workBase 'qqt-features-adapted')
            $baseBuild = Log $Compiler ($pydFlags + @('-o', $basePyd) + $pydLinks) (Join-Path $logs 'pyd-baseline.build.log')
            Pop-Location
            $normLog = Join-Path $logs 'baseline-vs-af.json'
            $norm = Log $Python @('-B', '-X', 'utf8', $normalizer, $basePyd, '--compare', $ReferencePyd) $normLog
            $normText = if (Test-Path -LiteralPath $normLog) { [System.IO.File]::ReadAllText($normLog) } else { '' }
            $identical = ($normText -match '"identical"\s*:\s*true')
            $receipt.checks.baselineReference = [ordered]@{
                buildExit = $baseBuild; normalizeExit = $norm; normalizedIdentical = $identical
                referenceSha256 = (Sha $ReferencePyd); baselineSha256 = (Sha $basePyd); log = $normLog
            }
            if ($baseBuild -ne 0 -or $norm -ne 0 -or $identical -ne $true) { Fail 'baseline rebuild did not normalize to AF40319b' }
        }
    }
} else {
    $receipt.checks.candidatePyd = 'skipped; not a build receipt'
    Fail 'pyd build was skipped'
}

# ---------------------------------------------------------------- verdict
$receipt.finishedLocal = (Get-Date).ToString('s')
$receipt.passed = ($receipt.failures.Count -eq 0)
$receiptPath = Join-Path $work 'verify-receipt.json'
$receipt | ConvertTo-Json -Depth 8 | Set-Content -LiteralPath $receiptPath -Encoding utf8
Write-Host "receipt: $receiptPath"
if ($receipt.passed) { Write-Host 'VERIFY PASSED' -ForegroundColor Green; exit 0 }
Write-Host ('VERIFY FAILED: ' + ($receipt.failures -join '; ')) -ForegroundColor Red
exit 1
