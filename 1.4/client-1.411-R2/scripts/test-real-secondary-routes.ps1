[CmdletBinding()]
param(
    [Parameter(Mandatory)][string] $Compiler,
    [string] $OutputDirectory = ''
)
$ErrorActionPreference = 'Stop'
$root = (Resolve-Path (Join-Path $PSScriptRoot '..')).Path
if (-not $OutputDirectory) { $OutputDirectory = Join-Path $root 'build\real-secondary-routes' }
New-Item -ItemType Directory -Force -Path $OutputDirectory | Out-Null
$native = Join-Path $root 'native\qqt-features-adapted'
foreach ($name in @('progress_test', 'real_path_prediction_test', 'real_turn_integration_test',
        'turn_anchor_test', 'peer_route_policy_test', 'peer_route_catchup_test', 'peer_route_cadence_test', 'peer_route_source_boundary_test', 'peer_route_cold_start_test', 'peer_corner_handoff_test', 'peer_bubble_resume_test',
        'npc_prediction_test', 'gameplay_test', 'boss_score_rules_test', 'appearance_test', 'adventure_maps_test')) {
    $flags = @()
    if ($name -eq 'npc_prediction_test') { $flags = @('-DQQT_NPC_PREDICTION_TEST') }
    $source = Join-Path $native ($name + '.cpp')
    $imageFlag = '-Wl,--image-base,0x1000000'
    if ($name -eq 'gameplay_test') { $imageFlag = '-Wl,--image-base,0x400000,--disable-dynamicbase' }
    if ($name -eq 'progress_test') {
        $source = Join-Path $root 'native\qqt-adventure-progress\progress_test.cpp'
        $imageFlag = '-Wl,--image-base,0x400000,--disable-dynamicbase'
    }
    if ($name -eq 'adventure_maps_test') {
        $source = Join-Path $root 'native\qqt-features\adventure_maps_test.cpp'
    }
    $executable = Join-Path $OutputDirectory ($name + '.exe')
    & $Compiler -std=c++17 -O2 -Wall -Wextra -Werror -static @flags `
        $source $imageFlag `
        -o $executable -luser32 -ladvapi32 -lbcrypt -lws2_32 -liphlpapi -lgdiplus -lole32 -lgdi32
    if ($LASTEXITCODE -ne 0) { throw "Native test compilation failed: $name" }
    if ($name -eq 'turn_anchor_test') { & $executable controls }
    elseif ($name -eq 'peer_route_policy_test') { & $executable route }
    else { & $executable }
    if ($LASTEXITCODE -ne 0) { throw "Native test failed: $name" }
}
& (Join-Path $PSScriptRoot 'build-client-features.ps1') -Compiler $Compiler `
    -OutputDirectory (Join-Path $OutputDirectory 'module') -Variant predictor

