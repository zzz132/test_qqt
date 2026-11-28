[CmdletBinding()]
param(
    [string] $OutputDirectory = '',
    [string] $Compiler = $env:QQT_SCALE_CXX,
    [ValidateSet('default', 'predictor')][string] $Variant = 'predictor',
    [switch] $SecurityEffectTest,
    [switch] $PracticeQa
)
$ErrorActionPreference = 'Stop'
$root = (Resolve-Path (Join-Path $PSScriptRoot '..')).Path
$displayBuild = (Get-Content -LiteralPath (Join-Path $root 'CLIENT_BUILD') -Raw -Encoding UTF8).Trim()
if ($displayBuild -notmatch '^\d{1,2}$' -or [int]$displayBuild -lt 1) { throw 'CLIENT_BUILD must be an integer from 1 to 99.' }
$displayBuild = [int]$displayBuild
if (-not $Compiler) {
    $portableCompiler = Join-Path (Split-Path $root -Parent) 'llvm-mingw-20260616-ucrt-x86_64\bin\i686-w64-mingw32-clang++.exe'
    if (Test-Path -LiteralPath $portableCompiler -PathType Leaf) { $Compiler = $portableCompiler }
}
if (-not $OutputDirectory) { $OutputDirectory = Join-Path $root 'build\qqt-features' }
$OutputDirectory = [IO.Path]::GetFullPath($OutputDirectory)
New-Item -ItemType Directory -Force -Path $OutputDirectory | Out-Null
$output = Join-Path $OutputDirectory 'qqtfeatures.pyd'
$featureSource = if ($Variant -eq 'predictor') {
    Join-Path $root 'native\qqt-features-adapted\features.cpp'
} else {
    Join-Path $root 'native\qqt-features\features.cpp'
}
$featureSources = @($featureSource)
$recorderLibraries = @()
if ($Variant -eq 'predictor') {
    $featureSources += Join-Path $root 'native\qqt-features-adapted\practice_mp4_recorder.cpp'
    $recorderLibraries = @('-lmfplat', '-lmfreadwrite', '-lmfuuid', '-loleaut32', '-luuid', '-lshell32')
}
Push-Location $OutputDirectory
try {
    $testDefines = @('-DQQT_NEWBIE_HEAD_COLOR=1')
    if ($SecurityEffectTest) { $testDefines += '-DQQT_SECURITY_EFFECT_TEST=1' }
    if ($PracticeQa) { $testDefines += @('-DQQT_PRACTICE_QA=1', '-DQQT_NEWBIE_HEAD_PROBE=1') }
    if ($Compiler) {
        & $Compiler @testDefines '-std=c++17' '-O2' '-Wall' '-Wextra' '-Werror' '-static' '-shared' '-DUNICODE' '-D_UNICODE' ('-DQQT_RELEASE_BUILD=' + $displayBuild) @featureSources '-o' $output '-luser32' '-ladvapi32' '-lbcrypt' '-lws2_32' '-liphlpapi' '-lgdiplus' '-lole32' '-lgdi32' '-lwinmm' @recorderLibraries
    } else {
        $vswhere = Join-Path ${env:ProgramFiles(x86)} 'Microsoft Visual Studio\Installer\vswhere.exe'
        $vs = & $vswhere -latest -products '*' -requires Microsoft.VisualStudio.Component.VC.Tools.x86.x64 -property installationPath
        if (-not $vs) { throw 'Set QQT_SCALE_CXX to an i686 LLVM-MinGW compiler, or install MSVC with Windows SDK.' }
        $vcvars = Join-Path $vs 'VC\Auxiliary\Build\vcvarsall.bat'
        $sourcesQuoted = ($featureSources | ForEach-Object { '"' + $_ + '"' }) -join ' '
        $recorderLinks = if ($Variant -eq 'predictor') { ' mfplat.lib mfreadwrite.lib mfuuid.lib oleaut32.lib uuid.lib shell32.lib' } else { '' }
        $compile = 'cl /nologo /LD /std:c++17 /O2 /W4 /WX /EHsc /MT /DUNICODE /D_UNICODE /DQQT_RELEASE_BUILD=' + $displayBuild + ' ' + $sourcesQuoted + ' /link user32.lib advapi32.lib bcrypt.lib ws2_32.lib iphlpapi.lib gdiplus.lib ole32.lib gdi32.lib winmm.lib' + $recorderLinks + ' /OUT:"' + $output + '"'
        if ($SecurityEffectTest) { $compile = $compile.Replace(' /DUNICODE', ' /DQQT_SECURITY_EFFECT_TEST=1 /DUNICODE') }
        $compile = $compile.Replace(' /DUNICODE', ' /DQQT_NEWBIE_HEAD_COLOR=1 /DUNICODE')
        if ($PracticeQa) { $compile = $compile.Replace(' /DUNICODE', ' /DQQT_PRACTICE_QA=1 /DQQT_NEWBIE_HEAD_PROBE=1 /DUNICODE') }
        $PSNativeCommandArgumentPassing = 'Legacy'
        & $env:ComSpec /d /s /c ('call "' + $vcvars + '" x86 >nul && ' + $compile)
    }
} finally {
    Pop-Location
}
if ($LASTEXITCODE -ne 0) { throw 'Native client feature build failed.' }
Get-FileHash -LiteralPath $output -Algorithm SHA256
