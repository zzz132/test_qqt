[CmdletBinding()]
param(
    [Parameter(Mandatory = $true)][string] $Compiler,
    [string] $OutputDirectory = '',
    [string] $ClientPath = '',
    [string] $Python = 'python'
)
$ErrorActionPreference = 'Stop'
$root = (Resolve-Path (Join-Path $PSScriptRoot '..')).Path
if (-not $OutputDirectory) { $OutputDirectory = Join-Path $root 'build\ordinary-native-hooks-test' }
$OutputDirectory = [IO.Path]::GetFullPath($OutputDirectory)
New-Item -ItemType Directory -Force -Path $OutputDirectory | Out-Null
$common = @('-std=c++17', '-O2', '-Wall', '-Wextra', '-Werror', '-static')
$cases = @(
    @{ Name = 'ordinary-scene-hooks'; Source = 'native\qqt-features\ordinary_scene_hooks_test.cpp'; Extra = @('-Wl,--image-base,0x400000', '-Wl,--disable-dynamicbase'); Run = @() },
    @{ Name = 'football-rules'; Source = 'native\qqt-features-adapted\football_rules_test.cpp'; Extra = @(); Run = @() },
    @{ Name = 'football-native-clock'; Source = 'native\qqt-features-adapted\gameplay_test.cpp'; Extra = @('-Wl,--image-base,0x400000', '-Wl,--disable-dynamicbase', '-luser32', '-ladvapi32', '-lbcrypt', '-lws2_32', '-liphlpapi', '-lgdiplus', '-lole32', '-lgdi32'); Run = @('--football-duration-only') }
)
foreach ($case in $cases) {
    $exe = Join-Path $OutputDirectory ($case.Name + '.exe')
    $source = Join-Path $root $case.Source
    & $Compiler @common $source '-o' $exe @($case.Extra) *> (Join-Path $OutputDirectory ($case.Name + '-build.log'))
    if ($LASTEXITCODE -ne 0) { throw ('x86 compilation failed: ' + $case.Name) }
    & $exe @($case.Run) *> (Join-Path $OutputDirectory ($case.Name + '-run.log'))
    if ($LASTEXITCODE -ne 0) { throw ('x86 fixture failed: ' + $case.Name) }
    Get-Content -LiteralPath (Join-Path $OutputDirectory ($case.Name + '-run.log'))
}
if ($ClientPath) {
    & $Python '-X' 'utf8' (Join-Path $root 'scripts\test-ordinary-native-sites.py') '--client' $ClientPath '--output' (Join-Path $OutputDirectory 'retail-native-sites.json') *> (Join-Path $OutputDirectory 'retail-native-sites.log')
    if ($LASTEXITCODE -ne 0) { throw 'Retail file signatures do not match; do not install hooks.' }
    Get-Content -LiteralPath (Join-Path $OutputDirectory 'retail-native-sites.log')
}
