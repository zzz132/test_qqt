param(
    [Parameter(Mandatory = $true)][string]$NewUi,
    [Parameter(Mandatory = $true)][string]$Iscc,
    [string]$OutputDirectory = (Join-Path $PSScriptRoot 'build'),
    [string]$ExpectedNewUiSha256 = ''
)

$ErrorActionPreference = 'Stop'
$sourcePath = (Resolve-Path -LiteralPath $NewUi).Path
$compilerPath = (Resolve-Path -LiteralPath $Iscc).Path
$outputPath = [IO.Path]::GetFullPath($OutputDirectory)

if (Test-Path -LiteralPath $outputPath) {
    throw 'Use a fresh output directory.'
}
for ($ancestor = [IO.Path]::GetDirectoryName($outputPath); $ancestor;
     $ancestor = [IO.Path]::GetDirectoryName($ancestor)) {
    $client = Join-Path $ancestor 'QQTang-Client.exe'
    $manifest = Join-Path $ancestor 'release-manifest.json'
    if ((Test-Path -LiteralPath $client) -and (Test-Path -LiteralPath $manifest)) {
        throw 'Build output must not be inside an installed client.'
    }
}

# Capture one immutable input byte snapshot for both the hash and payload.
$bytes = [IO.File]::ReadAllBytes($sourcePath)
if ($bytes.Length -lt 8 -or $bytes.Length -gt 8MB -or
    [BitConverter]::ToString($bytes[0..3]) -ne '3B-F2-0D-0A') {
    throw 'Expected a bounded Python 2.3 uiMain.pyc.'
}
$hasher = [Security.Cryptography.SHA256]::Create()
try {
    $newHash = [BitConverter]::ToString($hasher.ComputeHash($bytes)).Replace('-', '').ToLowerInvariant()
} finally {
    $hasher.Dispose()
}
$oldHash = 'f9ca95689512c42e2dff9dd3d51f977fa75e307bcc5e1c8791ccf03c1e3dd189'
if ($newHash -eq $oldHash) {
    throw 'New UI equals baseline.'
}
if ($ExpectedNewUiSha256 -and $newHash -ne $ExpectedNewUiSha256.ToLowerInvariant()) {
    throw 'UI differs from the reviewed candidate hash.'
}

$languagePath = Join-Path (Split-Path $PSScriptRoot -Parent) 'ChineseSimplified.isl'
$chinese = (Resolve-Path -LiteralPath $languagePath).Path
$languageHash = (Get-FileHash -LiteralPath $chinese -Algorithm SHA256).Hash
if ($languageHash -ne 'E0B0B350E2245F3C5E65586DFE43D574F6E7F06F2261149ABA284954B3FC9A8D') {
    throw 'Chinese translation differs from reviewed source.'
}

New-Item -ItemType Directory -Path $outputPath | Out-Null
[IO.File]::WriteAllBytes((Join-Path $outputPath 'uiMain.pyc'), $bytes)
$pins = @"
internal static class ProductPins {
    internal const string OldUiHash = "$oldHash";
    internal const string NewUiHash = "$newHash";
    internal const int NewUiSize = $($bytes.Length);
}
"@
$pinsPath = Join-Path $outputPath 'ProductPins.cs'
[IO.File]::WriteAllText($pinsPath, $pins, [Text.UTF8Encoding]::new($false))

$csc = Join-Path $env:WINDIR 'Microsoft.NET\Framework64\v4.0.30319\csc.exe'
if (-not (Test-Path -LiteralPath $csc)) {
    $csc = Join-Path $env:WINDIR 'Microsoft.NET\Framework\v4.0.30319\csc.exe'
}
$helper = Join-Path $outputPath 'UpdateUi.exe'
& $csc /nologo /optimize+ /target:exe /reference:System.Web.Extensions.dll `
    ("/out:" + $helper) (Join-Path $PSScriptRoot 'UpdateUi.cs') $pinsPath
if ($LASTEXITCODE -ne 0) {
    throw 'C# helper compile failed.'
}

# Inno /D values use forward slashes to avoid backslash escape interpretation.
$defineStage = '/DStageDir=' + $outputPath.Replace('\', '/')
$defineOutput = '/DArtifactDir=' + $outputPath.Replace('\', '/')
$defineLanguage = '/DChineseMessages=' + $chinese.Replace('\', '/')
& $compilerPath $defineStage $defineOutput $defineLanguage (Join-Path $PSScriptRoot 'RoomCoinUi.iss')
if ($LASTEXITCODE -ne 0) {
    throw 'Inno compile failed.'
}

$exe = Join-Path $outputPath 'QQTang-1.4-RoomCoin-UI-Update.exe'
[ordered]@{
    state = 'built'
    old_ui_sha256 = $oldHash
    new_ui_sha256 = $newHash
    ui_size = $bytes.Length
    installer_sha256 = (Get-FileHash -LiteralPath $exe -Algorithm SHA256).Hash.ToLowerInvariant()
    installer_bytes = (Get-Item -LiteralPath $exe).Length
} | ConvertTo-Json -Compress
