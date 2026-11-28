[CmdletBinding()]
param(
    [Parameter(Mandatory)][string] $Compiler,
    [string] $OutputDirectory = ''
)
$ErrorActionPreference = 'Stop'
$root = (Resolve-Path (Join-Path $PSScriptRoot '..')).Path
if (-not $OutputDirectory) { $OutputDirectory = Join-Path $root 'build\golden-prince-native' }
New-Item -ItemType Directory -Force -Path $OutputDirectory | Out-Null
$testExe = Join-Path $OutputDirectory 'golden-prince-test.exe'
& $Compiler -std=c++17 -O2 -Wall -Wextra -Werror -static '-Wl,--image-base,0x370000,--disable-dynamicbase' `
    (Join-Path $root 'native\qqt-features\golden_prince_test.cpp') -o $testExe
if ($LASTEXITCODE -ne 0) { throw 'Golden prince native fixture compilation failed.' }
& $testExe
if ($LASTEXITCODE -ne 0) { throw 'Golden prince native fixture failed.' }
$inventoryExe = Join-Path $OutputDirectory 'inventory-ids-test.exe'
& $Compiler -std=c++17 -O2 -Wall -Wextra -Werror -static `
    (Join-Path $root 'native\qqt-features\inventory_ids_test.cpp') -o $inventoryExe
if ($LASTEXITCODE -ne 0) { throw 'Inventory uint16 fixture compilation failed.' }
& $inventoryExe
if ($LASTEXITCODE -ne 0) { throw 'Inventory uint16 fixture failed.' }
