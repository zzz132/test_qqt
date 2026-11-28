# Exercise the real build call and staging lists without running a release build.
$ErrorActionPreference = 'Stop'
$tokens = $null; $errors = $null
$ast = [Management.Automation.Language.Parser]::ParseFile((Join-Path $PSScriptRoot 'build-release.ps1'), [ref]$tokens, [ref]$errors)
if ($errors.Count) { throw 'Release script has syntax errors.' }
$calls = @($ast.FindAll({ param($node)
    $node -is [Management.Automation.Language.CommandAst] -and
    $node.Extent.Text.StartsWith("& (Join-Path `$workspace 'scripts\build-netdiag.ps1')")
}, $true))
if ($calls.Count -ne 1) { throw 'Expected exactly one diagnostic build call.' }
$manifestCalls = @($ast.FindAll({ param($node)
    $node -is [Management.Automation.Language.CommandAst] -and $node.GetCommandName() -eq 'New-ReleaseManifest'
}, $true))
if ($manifestCalls[0].Extent.StartOffset -lt $calls[0].Extent.EndOffset) { throw 'Diagnostics must precede release manifests.' }
$loops = @($ast.FindAll({ param($node)
    $node -is [Management.Automation.Language.ForEachStatementAst] -and
    $node.Body.Extent.Text.Contains('Copy-ReleaseEntry $target $clientStage $relativePath')
}, $true))
$entries = @($loops | ForEach-Object { & ([scriptblock]::Create($_.Condition.Extent.Text)) })
if ('tools\netdiag' -notin $entries) { throw 'Client staging omits diagnostics.' }

$workspace = Join-Path ([IO.Path]::GetTempPath()) ('qqt-netdiag-wiring-' + [Guid]::NewGuid().ToString('N'))
$savedCompiler = $env:QQT_SCALE_CXX
try {
    New-Item -ItemType Directory -Path (Join-Path $workspace 'scripts') -Force | Out-Null
    @'
param($OutDir, $Version, $GoExe, $CxxExe, $Revision)
[pscustomobject]@{OutDir=$OutDir;Version=$Version;GoExe=$GoExe;CxxExe=$CxxExe;Revision=$Revision}
'@ | Set-Content -LiteralPath (Join-Path $workspace 'scripts/build-netdiag.ps1') -Encoding utf8
    $target = Join-Path $workspace 'never-built-client'
    $appVersion = '9.8.7.6'; $netdiagRevision = 'a' * 40
    $go = [pscustomobject]@{Source='owned-go-fixture.exe'}
    $env:QQT_SCALE_CXX = 'owned-x86-fixture.exe'
    $result = & ([scriptblock]::Create($calls[0].Extent.Text))
    if ($result.OutDir -ne (Join-Path $target 'tools/netdiag') -or
        $result.Version -ne $appVersion -or $result.Revision -ne $netdiagRevision -or
        $result.GoExe -ne $go.Source -or $result.CxxExe -ne $env:QQT_SCALE_CXX) {
        throw 'Actual release call did not pass the selected source/version/toolchain.'
    }
    if (Test-Path -LiteralPath $target) { throw 'Wiring test unexpectedly created a release stage.' }
    Write-Output 'PASS: actual build call, source/version/toolchain, manifest order, client staging; no release built.'
} finally {
    if ($null -eq $savedCompiler) {
        Remove-Item -LiteralPath Env:QQT_SCALE_CXX -ErrorAction SilentlyContinue
    } else {
        $env:QQT_SCALE_CXX = $savedCompiler
    }
    $resolved = [IO.Path]::GetFullPath($workspace)
    $parent = [IO.Path]::GetFullPath([IO.Path]::GetTempPath()).TrimEnd('\') + '\'
    if (-not $resolved.StartsWith($parent, [StringComparison]::OrdinalIgnoreCase) -or
        (Split-Path $resolved -Leaf) -notlike 'qqt-netdiag-wiring-*') { throw 'Unsafe test cleanup path.' }
    Remove-Item -LiteralPath $resolved -Recurse -Force
}
