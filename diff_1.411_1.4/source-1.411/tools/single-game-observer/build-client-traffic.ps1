param(
    [string]$Compiler = 'E:\Tools\llvm-mingw-20260922-ucrt-x86_64\bin\x86_64-w64-mingw32-clang++.exe',
    [string]$OutputName = 'client_traffic_fix.exe'
)
$ErrorActionPreference = 'Stop'
if ($OutputName -notmatch '^client_traffic[a-zA-Z0-9_-]*\.exe$') {
    throw 'OutputName must be a client_traffic*.exe filename in this source directory.'
}
if (-not (Test-Path -LiteralPath $Compiler -PathType Leaf)) {
    throw "Compiler not found: $Compiler"
}
$sourceFile = Join-Path $PSScriptRoot 'client_traffic.cpp'
$outputFile = Join-Path $PSScriptRoot $OutputName
$compilerArgs = @('-std=c++17', '-O2', '-municode', '-static', '-static-libgcc',
    '-static-libstdc++', $sourceFile, '-o', $outputFile,
    '-ltdh', '-ladvapi32', '-lws2_32', '-lole32', '-liphlpapi')
& $Compiler @compilerArgs
if ($LASTEXITCODE -ne 0) { throw "Client traffic compilation failed ($LASTEXITCODE)." }
Get-FileHash -Algorithm SHA256 -LiteralPath $outputFile
