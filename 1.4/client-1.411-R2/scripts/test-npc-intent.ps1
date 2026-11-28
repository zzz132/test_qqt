param(
    [Parameter(Mandatory = $true)][string]$Compiler,
    [Parameter(Mandatory = $true)][string]$OutputDirectory,
    [string]$Go = 'go'
)

Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'
$repoRoot = (Resolve-Path -LiteralPath (Join-Path $PSScriptRoot '..')).Path
$outputRoot = [System.IO.Path]::GetFullPath($OutputDirectory)
if (Test-Path -LiteralPath $outputRoot) {
    throw 'Choose a new output directory so prior evidence is preserved.'
}
$null = New-Item -ItemType Directory -Path $outputRoot
$compilerPath = (Get-Command $Compiler -ErrorAction Stop).Source
$goPath = (Get-Command $Go -ErrorAction Stop).Source

function Invoke-Checked {
    param([string]$Name, [string]$Executable, [string[]]$Arguments)
    & $Executable @Arguments *> (Join-Path $outputRoot ($Name + '.log'))
    if ($LASTEXITCODE -ne 0) {
        throw ($Name + ' failed. See the preserved log in ' + $outputRoot)
    }
    Write-Output ($Name + ' passed')
}

Push-Location -LiteralPath $repoRoot
try {
    $common = @('-std=c++17', '-O2', '-Wall', '-Wextra', '-Werror', '-Wno-unused-function', '-static')
    $libraries = @('-lbcrypt', '-lws2_32', '-luser32', '-ladvapi32', '-liphlpapi')
    $cases = @(
        @('wire', 'native/qqt-peer-transport/npc_intent_test.cpp'),
        @('native', 'native/qqt-features-adapted/npc_intent_native_test.cpp'),
        @('locomotion', 'native/qqt-features-adapted/peer_host_intent_test.cpp')
    )
    foreach ($case in $cases) {
        $exe = Join-Path $outputRoot ($case[0] + '.exe')
        Invoke-Checked ($case[0] + '-build') $compilerPath ($common + @($case[1], '-o', $exe) + $libraries)
        Invoke-Checked ($case[0] + '-test') $exe @()
    }
    Invoke-Checked 'go-transport' $goPath @('test', './internal/protocol/game', './internal/server/probe', '-run', 'Test(NPCIntent|PeerDirectProbe|PeerTransport|RoomPeerCompression|RoomPeerUDP|LegacyUDP|UDPReceive)', '-count=1')
    Invoke-Checked 'go-authority' $goPath @('test', './internal/game/match', '-run', 'TestAdventure(OptionalNativeAuthority|WireStageIdentity)', '-count=1')
    Write-Output 'These fixtures do not grant gameplay or production deployment acceptance.'
}
finally {
    Pop-Location
}
