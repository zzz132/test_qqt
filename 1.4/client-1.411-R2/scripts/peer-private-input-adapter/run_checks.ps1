# Offline checks for the QA-only private direction adapter.
# This script does not build qqtfeatures.pyd, does not compile features.cpp, and
# does not start Client/server/helper/GUI.  All generated audit files stay under
# this script's own out\audit-repair-* directory.
[CmdletBinding()]
param(
    [string] $Compiler = 'E:\Tools\llvm-mingw-20260922-ucrt-x86_64\bin\i686-w64-mingw32-clang++.exe',
    [string] $Python = 'E:\Tools\pi-game-tools-python\Scripts\python.exe'
)
$ErrorActionPreference = 'Stop'
$here = Split-Path -Parent $MyInvocation.MyCommand.Path
$stamp = [DateTime]::UtcNow.ToString('yyyyMMddTHHmmssZ')
$audit = Join-Path $here ('out\audit-repair-' + $stamp)
$generated = Join-Path $audit 'generated'
Push-Location $here
try {
    if (-not (Test-Path -LiteralPath $Compiler -PathType Leaf)) {
        throw "compiler not found: $Compiler"
    }
    if (-not (Test-Path -LiteralPath $Python -PathType Leaf)) {
        throw "python not found: $Python"
    }
    New-Item -ItemType Directory -Force -Path $audit | Out-Null
    $results = [ordered]@{
        utc = $stamp
        compiler = $Compiler
        python = $Python
        audit = $audit
        steps = @()
    }

    Write-Host "[audit] $audit"
    Write-Host '[1/5] strict patch generation (baseline SHA + macro-off strip)'
    & $Python -B .\generate_patch.py --out $generated |
        Out-File -LiteralPath (Join-Path $audit 'generator.txt') -Encoding utf8
    if ($LASTEXITCODE -ne 0) { throw 'generate_patch failed' }
    $generator = Get-Content -LiteralPath (Join-Path $audit 'generator.txt') -Raw |
        ConvertFrom-Json
    $results.steps += [ordered]@{
        step = 'generate_patch'
        exit = 0
        patched_sha256 = $generator.patched.sha256
        header_sha256 = $generator.header.sha256
        macro_off_stripped_equals_baseline = $generator.macro_off_stripped_equals_baseline
        all_insertions_guarded = $generator.all_insertions_guarded
        buildvalue_signatures_checked = $generator.buildvalue_signatures_checked
    }

    Write-Host '[2/5] negative baseline hash refusal'
    & $Python -B .\generate_patch.py --negative-check 2>&1 |
        Out-File -LiteralPath (Join-Path $audit 'negative.txt') -Encoding utf8
    $negativeExit = $LASTEXITCODE
    $negativeText = Get-Content -LiteralPath (Join-Path $audit 'negative.txt') -Raw
    if ($negativeExit -ne 0 -or $negativeText -notmatch 'baseline hash mismatch') {
        throw 'negative baseline hash check did not fail as expected'
    }
    $results.steps += [ordered]@{
        step = 'negative_baseline_hash'
        exit = 0
        expected = 'baseline hash mismatch'
    }

    Write-Host '[3/5] pure state-machine + exact-path fixture (synthetic, no Win32)'
    $fixtureExe = Join-Path $audit 'qqt_private_input_qa_test.exe'
    & $Compiler -std=c++17 -O2 -Wall -Wextra -Werror -static `
        -DQQT_PRIVATE_INPUT_QA=1 qqt_private_input_qa_test.cpp -o $fixtureExe
    if ($LASTEXITCODE -ne 0) { throw 'fixture compile failed' }
    & $fixtureExe | Tee-Object -FilePath (Join-Path $audit 'fixture.txt')
    if ($LASTEXITCODE -ne 0) { throw 'fixture run failed' }
    $results.steps += [ordered]@{ step = 'fixture'; exit = 0 }

    Write-Host '[4/5] macro-off header check'
    $macroExe = Join-Path $audit 'macro_off_check.exe'
    & $Compiler -std=c++17 -O2 -Wall -Wextra -Werror -static `
        macro_off_check.cpp -o $macroExe
    if ($LASTEXITCODE -ne 0) { throw 'macro-off compile failed' }
    & $macroExe
    if ($LASTEXITCODE -ne 0) { throw 'macro-off run failed' }
    $results.steps += [ordered]@{ step = 'macro_off_header'; exit = 0 }

    Write-Host '[5/5] guarded block syntax check against stubs (no pyd/core)'
    & $Compiler -std=c++17 -Wall -Wextra -Werror -fsyntax-only `
        -DQQT_PRIVATE_INPUT_QA=1 features_qa_block_syntax_check.cpp
    if ($LASTEXITCODE -ne 0) { throw 'block syntax check failed' }
    $results.steps += [ordered]@{ step = 'block_syntax_stub'; exit = 0 }

    $results | ConvertTo-Json -Depth 6 |
        Out-File -LiteralPath (Join-Path $audit 'RESULTS.json') -Encoding utf8
    Write-Host "PASS offline checks; audit=$audit"
    Write-Host 'No pyd/core build, no features.cpp compile, no game/native Client run.'
} finally {
    Pop-Location
}
