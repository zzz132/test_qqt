[CmdletBinding()]
param(
    [Parameter(Mandatory=$true)][string] $OutputDirectory,
    [Parameter(Mandatory=$true)][string] $Compiler
)
$ErrorActionPreference = 'Stop'
$root = (Resolve-Path (Join-Path $PSScriptRoot '..')).Path
$output = Join-Path ([IO.Path]::GetFullPath($OutputDirectory)) 'qqtitemkeys.pyd'
New-Item -ItemType Directory -Force -Path (Split-Path $output -Parent) | Out-Null
& $Compiler -std=c++17 -O2 -Wall -Wextra -Werror -static -shared -DUNICODE -D_UNICODE (Join-Path $root 'native\qqt-itemkeys\itemkeys.cpp') -o $output
if ($LASTEXITCODE -ne 0) { throw 'Extra item-key addon build failed.' }
Get-FileHash -LiteralPath $output -Algorithm SHA256
