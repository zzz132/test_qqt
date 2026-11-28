[CmdletBinding()]
param([string] $FrameworkReferences = '')

$ErrorActionPreference = 'Stop'
$projectRoot = (Resolve-Path (Join-Path $PSScriptRoot '..')).Path
$workspace = (Resolve-Path (Join-Path $projectRoot '..\..')).Path
$solution = Join-Path $projectRoot 'QQTang.Launcher.sln'
$artifactRoot = Join-Path $workspace 'build\launcher-wpf-smoke'

function Resolve-MSBuild {
    $command = Get-Command msbuild.exe -ErrorAction SilentlyContinue
    if ($command) { return $command.Source }
    $vswhere = Join-Path ${env:ProgramFiles(x86)} 'Microsoft Visual Studio\Installer\vswhere.exe'
    if (Test-Path -LiteralPath $vswhere -PathType Leaf) {
        $candidate = & $vswhere -latest -products * -requires Microsoft.Component.MSBuild -find 'MSBuild\**\Bin\MSBuild.exe' |
            Select-Object -First 1
        if ($candidate) { return $candidate }
    }
    throw 'MSBuild was not found.'
}

$msbuild = Resolve-MSBuild
$frameworkArguments = @()
if ($FrameworkReferences) {
    $FrameworkReferences = (Resolve-Path -LiteralPath $FrameworkReferences).Path
    if (-not (Test-Path -LiteralPath (Join-Path $FrameworkReferences 'PresentationFramework.dll'))) {
        throw 'FrameworkReferences must contain the .NET Framework 4.8 reference assemblies.'
    }
    $referenceRoot = Split-Path -Parent (Split-Path -Parent $FrameworkReferences)
    $frameworkArguments += "/p:TargetFrameworkRootPath=$referenceRoot\"
}
else {
    $FrameworkReferences = Join-Path ${env:ProgramFiles(x86)} 'Reference Assemblies\Microsoft\Framework\.NETFramework\v4.8'
}
& $msbuild $solution /nologo /t:Rebuild /m /v:minimal /p:Configuration=Release /p:Platform=x64 @frameworkArguments
if ($LASTEXITCODE -ne 0) { throw "WPF solution build failed with $LASTEXITCODE" }

$server = Join-Path $projectRoot 'Server\bin\x64\Release\QQTang-Server.exe'
$client = Join-Path $projectRoot 'Client\bin\x64\Release\QQTang-Client.exe'
foreach ($path in @($server, $client)) {
    if (-not (Test-Path -LiteralPath $path -PathType Leaf)) { throw "Launcher output is missing: $path" }
}

Add-Type -AssemblyName System.Drawing
$backgroundPath = Join-Path $projectRoot 'Client\Assets\client-background.png'
$brandPath = Join-Path $projectRoot 'Client\Assets\client-brand.png'
$background = [Drawing.Bitmap]::FromFile($backgroundPath)
try {
    if ($background.Width * 3 -ne $background.Height * 4) {
        throw "Client background is not 4:3: $($background.Width)x$($background.Height)"
    }
}
finally { $background.Dispose() }
$brand = [Drawing.Bitmap]::FromFile($brandPath)
try {
    if (($brand.PixelFormat -band [Drawing.Imaging.PixelFormat]::Alpha) -eq 0) {
        throw "Client brand has no alpha channel: $($brand.PixelFormat)"
    }
    $corners = @(
        [Drawing.Point]::new(0, 0),
        [Drawing.Point]::new($brand.Width - 1, 0),
        [Drawing.Point]::new(0, $brand.Height - 1),
        [Drawing.Point]::new($brand.Width - 1, $brand.Height - 1)
    )
    foreach ($point in $corners) {
        if ($brand.GetPixel($point.X, $point.Y).A -ne 0) { throw 'Client brand corner is not transparent.' }
    }
}
finally { $brand.Dispose() }

$renderer = Join-Path $artifactRoot 'WindowRenderer.exe'
New-Item -ItemType Directory -Force -Path $artifactRoot | Out-Null
$csc = Join-Path $env:WINDIR 'Microsoft.NET\Framework64\v4.0.30319\csc.exe'
& $csc /nologo /target:exe /platform:x64 "/out:$renderer" `
    /reference:System.dll /reference:System.Core.dll /reference:System.Xml.dll `
    "/reference:$frameworkReferences\WindowsBase.dll" `
    "/reference:$frameworkReferences\System.Xaml.dll" `
    "/reference:$frameworkReferences\PresentationCore.dll" `
    "/reference:$frameworkReferences\PresentationFramework.dll" `
    (Join-Path $PSScriptRoot 'WindowRenderer.cs')
if ($LASTEXITCODE -ne 0) { throw "Window renderer build failed with $LASTEXITCODE" }
$coreDirectory = Join-Path $artifactRoot 'runtime\bin'
New-Item -ItemType Directory -Force -Path $coreDirectory | Out-Null
$corePath = Join-Path $coreDirectory 'qqt-launcher-core.exe'
Push-Location $workspace
try {
    & go build -trimpath -o $corePath ./cmd/qqt-launcher-ctl
    if ($LASTEXITCODE -ne 0) { throw "Launcher core build failed with $LASTEXITCODE" }
}
finally { Pop-Location }
$configDirectory = Join-Path $artifactRoot 'configs'
New-Item -ItemType Directory -Force -Path $configDirectory | Out-Null
Copy-Item -LiteralPath (Join-Path $workspace 'configs\server-directory-local-ui.json') -Destination $configDirectory -Force
Copy-Item -LiteralPath (Join-Path $workspace 'configs\network.json') -Destination $configDirectory -Force

$serverPreview = Join-Path $artifactRoot 'server-preview.png'
$clientPreview = Join-Path $artifactRoot 'client-preview.png'
& $renderer $server 'QQTang.ServerLauncher.MainWindow' $serverPreview 1020 820 (Join-Path $projectRoot 'Server\App.xaml')
if ($LASTEXITCODE -ne 0) { throw "Server window render failed with $LASTEXITCODE" }
& $renderer $client 'QQTang.ClientLauncher.MainWindow' $clientPreview 800 600 (Join-Path $projectRoot 'Client\App.xaml')
if ($LASTEXITCODE -ne 0) { throw "Client window render failed with $LASTEXITCODE" }
foreach ($preview in @($serverPreview, $clientPreview)) {
    if ((Get-Item -LiteralPath $preview).Length -lt 10000) { throw "Rendered preview is unexpectedly small: $preview" }
}

Write-Host "WPF launcher smoke test passed."
Write-Host "Server preview: $serverPreview"
Write-Host "Client preview: $clientPreview"
