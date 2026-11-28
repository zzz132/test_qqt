param(
    [string]$OutDir = (Join-Path $PSScriptRoot "..\..\build"),
    [string]$GoExe = "",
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

$saved = @{}
foreach ($name in @('GOTOOLCHAIN','GOPROXY','GOSUMDB','CGO_ENABLED','GOOS','GOARCH')) {
    $saved[$name] = [Environment]::GetEnvironmentVariable($name, 'Process')
}
$pushed = $false
try {
    $env:GOTOOLCHAIN = 'local'
    $env:GOPROXY = 'off'
    $env:GOSUMDB = 'off'
    $env:CGO_ENABLED = '0'
    $env:GOOS = 'windows'
    $env:GOARCH = 'amd64'
    $OutDir = [System.IO.Path]::GetFullPath($OutDir)
    New-Item -ItemType Directory -Force -Path $OutDir | Out-Null
    Push-Location $RepoRoot
    $pushed = $true
    $revision = (& git rev-parse HEAD).Trim()
    if ($LASTEXITCODE -ne 0) { throw "Cannot identify source revision" }
    $sourceDirty = @(& git status --porcelain --untracked-files=normal).Count -gt 0
    & $GoExe vet ./internal/disconnectdiag ./cmd/qqt-disconnect-watch
    if ($LASTEXITCODE -ne 0) { throw "go vet failed" }
    if (-not $SkipTests) {
        & $GoExe test -count=1 ./internal/disconnectdiag ./cmd/qqt-disconnect-watch
        if ($LASTEXITCODE -ne 0) { throw "go test failed" }
    }
    $exe = Join-Path $OutDir "qqt-disconnect-watch.exe"
    & $GoExe build -trimpath -ldflags "-s -w -H windowsgui" -o $exe ./cmd/qqt-disconnect-watch
    if ($LASTEXITCODE -ne 0) { throw "go build failed" }
    $file = Get-Item -LiteralPath $exe
    $hash = (Get-FileHash -LiteralPath $exe -Algorithm SHA256).Hash.ToLowerInvariant()
    [ordered]@{
        schema_version = 1
        source_revision = $revision
        source_dirty = $sourceDirty
        file = $file.Name
        bytes = $file.Length
        sha256 = $hash
        subsystem = 'windowsgui'
        goos = 'windows'
        goarch = 'amd64'
    } | ConvertTo-Json -Depth 4 | Set-Content -LiteralPath (Join-Path $OutDir 'disconnect-diagnostics-build.json') -Encoding utf8
    Write-Host ("built {0} ({1} bytes)" -f $exe, $file.Length)
    Write-Host ("sha256 {0}" -f $hash)
} finally {
    if ($pushed) { Pop-Location }
    foreach ($name in $saved.Keys) {
        if ($null -eq $saved[$name]) {
            Remove-Item -LiteralPath ('Env:' + $name) -ErrorAction SilentlyContinue
        } else {
            [Environment]::SetEnvironmentVariable($name, $saved[$name], 'Process')
        }
    }
}
