[CmdletBinding()]
param(
    [Parameter(Mandatory)][string] $Compiler,
    [string] $OutputDirectory = ''
)
$ErrorActionPreference = 'Stop'
$root = (Resolve-Path (Join-Path $PSScriptRoot '..')).Path
if (-not $OutputDirectory) { $OutputDirectory = Join-Path $root 'build\competitive-contacts-native' }
New-Item -ItemType Directory -Force -Path $OutputDirectory | Out-Null
$testExe = Join-Path $OutputDirectory 'competitive-contacts-test.exe'
& $Compiler -std=c++17 -O2 -Wall -Wextra -Werror -static '-Wl,--image-base,0x370000,--disable-dynamicbase' `
    (Join-Path $root 'native\qqt-features\competitive_contacts_test.cpp') -o $testExe
if ($LASTEXITCODE -ne 0) { throw 'Competitive contact fixture compilation failed.' }
& $testExe
if ($LASTEXITCODE -ne 0) { throw 'Competitive contact fixture failed.' }
