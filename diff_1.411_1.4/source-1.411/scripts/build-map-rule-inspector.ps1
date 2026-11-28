[CmdletBinding()]
param(
    [string] $OutputPath = (Join-Path $env:USERPROFILE 'Desktop\QQTMapRuleInspector')
)

$ErrorActionPreference = 'Stop'
$workspace = (Resolve-Path (Join-Path $PSScriptRoot '..')).Path
$project = Join-Path $workspace 'tools\QQTMapRuleInspector\QQTMapRuleInspector.csproj'
if (-not (Test-Path -LiteralPath $project -PathType Leaf)) {
    throw "WPF project is missing: $project"
}

New-Item -ItemType Directory -Force -Path $OutputPath | Out-Null
dotnet publish $project -c Release -r win-x64 --self-contained true `
    -p:PublishSingleFile=true `
    -p:IncludeNativeLibrariesForSelfExtract=true `
    -p:EnableCompressionInSingleFile=true `
    -o $OutputPath
if ($LASTEXITCODE -ne 0) {
    throw "QQTMapRuleInspector publish exited with $LASTEXITCODE"
}

Write-Host "WPF map rule inspector ready: $(Join-Path $OutputPath 'QQTMapRuleInspector.exe')"
