param(
    [string]$OutDir = (Join-Path $PSScriptRoot "..\build\netdiag"),
    [string]$Version = "0.1.0",
    [string]$GoExe = "",
    [string]$CxxExe = $env:QQT_SCALE_CXX,
    [string]$Revision = "",
    [switch]$SkipTests
)

$ErrorActionPreference = "Stop"
$RepoRoot = (Resolve-Path (Join-Path $PSScriptRoot "..")).Path
if ([string]::IsNullOrWhiteSpace($GoExe)) {
    $command = Get-Command go.exe -ErrorAction SilentlyContinue
    if ($command) {
        $GoExe = $command.Source
    } elseif (Test-Path "C:\Program Files\Go\bin\go.exe") {
        $GoExe = "C:\Program Files\Go\bin\go.exe"
    } else {
        throw "go.exe not found; pass -GoExe"
    }
}

$savedEnvironment = @{}
foreach ($name in @('GOTOOLCHAIN', 'GOPROXY', 'GOSUMDB', 'CGO_ENABLED', 'GOOS', 'GOARCH')) {
    $savedEnvironment[$name] = [Environment]::GetEnvironmentVariable($name, 'Process')
}
$locationPushed = $false
try {
    $env:GOTOOLCHAIN = 'local'
    $env:GOPROXY = 'off'
    $env:GOSUMDB = 'off'
    $env:CGO_ENABLED = '0'
    $env:GOOS = 'windows'
    $env:GOARCH = '386'
    $OutDir = [System.IO.Path]::GetFullPath($OutDir)
    New-Item -ItemType Directory -Force -Path $OutDir | Out-Null
    Push-Location $RepoRoot
    $locationPushed = $true
    if ([string]::IsNullOrWhiteSpace($Revision)) {
        $Revision = (& git rev-parse HEAD).Trim()
        if ($LASTEXITCODE -ne 0) { throw "Cannot identify source revision; pass -Revision" }
    }
    if ($Revision -notmatch '^[A-Za-z0-9._+-]{1,80}$' -or $Version -notmatch '^[A-Za-z0-9._+-]{1,80}$') {
        throw "Version and Revision must be simple build identifiers"
    }
    if (-not (Test-Path -LiteralPath $CxxExe -PathType Leaf)) { throw "x86 C++ compiler not found; pass -CxxExe" }
    $helperPath = Join-Path $OutDir "qqt-socket-observation-read.exe"
    & $CxxExe -std=c++17 -O2 -static -municode (Join-Path $RepoRoot "native\qqt-udp-recovery\socket_observation_read.cpp") -lws2_32 -ladvapi32 -o $helperPath
    if ($LASTEXITCODE -ne 0) { throw "Read-only observation helper build failed" }
    $helperHash = (Get-FileHash -LiteralPath $helperPath -Algorithm SHA256).Hash.ToLowerInvariant()
    & $GoExe vet ./internal/netdiag ./cmd/qqt-netdiag
    if ($LASTEXITCODE -ne 0) { throw "go vet failed" }

    if (-not $SkipTests) {
        & $GoExe test -count=1 ./internal/netdiag ./cmd/qqt-netdiag
        if ($LASTEXITCODE -ne 0) { throw "go test failed" }
    }

    $exePath = Join-Path $OutDir "qqt-netdiag.exe"
    & $GoExe build -trimpath -ldflags "-s -w -X main.version=$Version -X qqtang/internal/netdiag.SourceRevision=$Revision -X qqtang/internal/netdiag.NativeReaderSHA256=$helperHash" -o $exePath ./cmd/qqt-netdiag
    if ($LASTEXITCODE -ne 0) { throw "go build failed" }

    Copy-Item -Force (Join-Path $RepoRoot "deploy\netdiag\*") $OutDir
    # Bind the freshly built reader and executable to the selected source.
    $files = [ordered]@{}
    foreach ($name in @('qqt-netdiag.exe', 'qqt-socket-observation-read.exe',
                        '启动诊断工具.cmd', '普通模式-不启动游戏.cmd', 'README-玩家.txt')) {
        $path = Join-Path $OutDir $name
        $files[$name] = [ordered]@{
            size = (Get-Item -LiteralPath $path).Length
            sha256 = (Get-FileHash -LiteralPath $path -Algorithm SHA256).Hash.ToLowerInvariant()
        }
    }
    [ordered]@{ schema_version = 1; source_revision = $Revision; version = $Version
                helper_sha256 = $helperHash; files = $files } |
        ConvertTo-Json -Depth 5 | Set-Content -LiteralPath (Join-Path $OutDir 'netdiag-build.json') -Encoding utf8
    $hash = (Get-FileHash -Algorithm SHA256 -Path $exePath).Hash
    $size = (Get-Item $exePath).Length
    Write-Host ("built {0} ({1} bytes)" -f $exePath, $size)
    Write-Host ("sha256 {0}" -f $hash)
    Write-Host ("read-only helper sha256 {0}" -f $helperHash)
    Write-Host ("package files in {0}" -f $OutDir)
} finally {
    if ($locationPushed) { Pop-Location }
    foreach ($name in $savedEnvironment.Keys) {
        if ($null -eq $savedEnvironment[$name]) {
            Remove-Item -LiteralPath ('Env:' + $name) -ErrorAction SilentlyContinue
        } else {
            [Environment]::SetEnvironmentVariable($name, $savedEnvironment[$name], 'Process')
        }
    }
}
