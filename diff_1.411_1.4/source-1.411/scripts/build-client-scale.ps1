[CmdletBinding()]
param(
    [string] $OutputDirectory = '',
    [switch] $Test,
    [switch] $InputTest,
    [switch] $NativeTest,
    [switch] $LoginTest,
    [switch] $ClarityTest,
    [switch] $SmallScreenTest,
    [switch] $GdiTest,
    [switch] $Bridge,
    [string] $Compiler = $env:QQT_SCALE_CXX,
    [string] $Python = ''
)
$ErrorActionPreference = 'Stop'
if (@($Test, $InputTest, $NativeTest, $LoginTest, $ClarityTest, $SmallScreenTest, $GdiTest, $Bridge).Where({ $_ }).Count -gt 1) {
    throw 'Select only one build/test mode.'
}
$root = (Resolve-Path (Join-Path $PSScriptRoot '..')).Path
$source = Join-Path $root 'native\qqt-scale'
if (-not $Python) {
    $pythonCommand = Get-Command python -ErrorAction SilentlyContinue
    if (-not $pythonCommand) { $pythonCommand = Get-Command python3 -ErrorAction SilentlyContinue }
    if (-not $pythonCommand) { throw 'Python 3 is required to generate the D3D8 forwarders.' }
    $Python = $pythonCommand.Source
}
if (-not $Compiler) {
    $portableCompiler = Join-Path (Split-Path $root -Parent) 'llvm-mingw-20260616-ucrt-x86_64\bin\i686-w64-mingw32-clang++.exe'
    if (Test-Path -LiteralPath $portableCompiler -PathType Leaf) { $Compiler = $portableCompiler }
}
if (-not $OutputDirectory) { $OutputDirectory = Join-Path $root 'build\qqt-scale' }
$OutputDirectory = [IO.Path]::GetFullPath($OutputDirectory)
New-Item -ItemType Directory -Force -Path $OutputDirectory | Out-Null
& $Python (Join-Path $source 'generate_forwarders.py')
if ($LASTEXITCODE -ne 0) { throw 'D3D8 forwarder generation failed.' }
$mode = '/LD'
$inputSource = Join-Path $source 'scaler.cpp'
$output = Join-Path $OutputDirectory 'd3d8.dll'
$linkFlags = '/DEF:"' + (Join-Path $source 'qqt-scale.def') + '"'
if ($Test) {
    $mode = '/DQQT_SCALE_TEST'
    $inputSource = Join-Path $source 'scale_test.cpp'
    $output = Join-Path $OutputDirectory 'scale-test.exe'
    $linkFlags = ''
}
if ($InputTest) {
    $Test = $true
    $mode = '/DQQT_SCALE_TEST'
    $inputSource = Join-Path $source 'window_input_test.cpp'
    $output = Join-Path $OutputDirectory 'input-test.exe'
    $linkFlags = ''
}
if ($NativeTest) {
    $Test = $true
    $mode = '/DQQT_SCALE_TEST'
    $inputSource = Join-Path $source 'native_frame_test.cpp'
    $output = Join-Path $OutputDirectory 'native-frame-test.exe'
    $linkFlags = ''
}
if ($LoginTest) {
    $Test = $true
    $mode = '/DQQT_SCALE_TEST'
    $inputSource = Join-Path $source 'login_painter_test.cpp'
    $output = Join-Path $OutputDirectory 'login-painter-test.exe'
    $linkFlags = ''
}
if ($ClarityTest) {
    $Test = $true
    $mode = '/DQQT_SCALE_TEST'
    $inputSource = Join-Path $source 'frame_clarity_test.cpp'
    $output = Join-Path $OutputDirectory 'frame-clarity-test.exe'
    $linkFlags = ''
}
if ($SmallScreenTest) {
    $Test = $true
    $mode = '/DQQT_SCALE_TEST'
    $inputSource = Join-Path $source 'native_size_clarity_test.cpp'
    $output = Join-Path $OutputDirectory 'native-size-clarity-test.exe'
    $linkFlags = ''
}
if ($Bridge) {
    $inputSource = Join-Path $source 'render_bridge.cpp'
    $output = Join-Path $OutputDirectory 'qqtrender.pyd'
    $linkFlags = '/EXPORT:initqqtrender'
}
if ($GdiTest) {
    $Test = $true
    $mode = '/DQQT_SCALE_TEST'
    $inputSource = Join-Path $source 'gdi_present_test.cpp'
    $output = Join-Path $OutputDirectory 'gdi-present-test.exe'
    $linkFlags = ''
}
$compile = 'cl /nologo /std:c++17 /O2 /W4 /WX /wd4201 /EHsc /MT /DUNICODE /D_UNICODE ' + $mode +
    ' /I"' + (Join-Path $source 'third_party') + '" "' + $inputSource + '" "' +
    (Join-Path $source 'window.cpp') + '" /link user32.lib gdi32.lib ole32.lib uuid.lib bcrypt.lib ' + $linkFlags + ' /OUT:"' + $output + '"'
Push-Location $OutputDirectory
try {
    if ($Compiler) {
        $options = @('-std=c++17','-O2','-Wall','-Wextra','-Werror','-static','-DUNICODE','-D_UNICODE',
            '-I', (Join-Path $source 'third_party'), $inputSource, (Join-Path $source 'window.cpp'),
            '-luser32','-lgdi32','-lole32','-luuid','-lbcrypt','-o',$output)
        if ($Test) { $options += '-DQQT_SCALE_TEST' }
        elseif ($Bridge) { $options += @('-shared', '-Wl,--kill-at') }
        else { $options += @('-shared', (Join-Path $source 'qqt-scale-mingw.def'), '-Wl,--kill-at') }
        & $Compiler @options
    } else {
        $vswhere = Join-Path ${env:ProgramFiles(x86)} 'Microsoft Visual Studio\Installer\vswhere.exe'
        $vs = & $vswhere -latest -products '*' -requires Microsoft.VisualStudio.Component.VC.Tools.x86.x64 -property installationPath
        if (-not $vs) { throw 'Set QQT_SCALE_CXX to an i686 LLVM-MinGW C++ compiler, or install MSVC with Windows SDK.' }
        $vcvars = Join-Path $vs 'VC\Auxiliary\Build\vcvarsall.bat'
        $PSNativeCommandArgumentPassing = 'Legacy'
        & $env:ComSpec /d /s /c ('call "' + $vcvars + '" x86 >nul && ' + $compile)
    }
    if ($LASTEXITCODE -ne 0) { throw "qqt-scale compile failed: $LASTEXITCODE" }
} finally { Pop-Location }
if ($Test) {
    Push-Location $OutputDirectory
    try {
        & $output
        if ($LASTEXITCODE -ne 0) { throw "qqt-scale GPU self-test failed: $LASTEXITCODE" }
    } finally { Pop-Location }
}
Get-FileHash -LiteralPath $output -Algorithm SHA256
