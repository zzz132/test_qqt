[CmdletBinding()]
param(
    [ValidateSet('Test', 'Local', 'Both')][string] $Target = 'Test',
    [string] $ConfigDirectory = $env:QQT_RELEASE_CONFIG_DIR,
    [string] $Python = $env:QQT_RELEASE_PYTHON,
    [string] $Source = '',
    [switch] $CheckOnly,
    [switch] $ClientOnly,
    [switch] $ServerOnly,
    [string] $VerifyReceipt = ''
)
$ErrorActionPreference = 'Stop'
if ($ClientOnly -and $ServerOnly) { throw 'Choose ClientOnly or ServerOnly, not both.' }
$repo = [IO.Path]::GetFullPath((Join-Path $PSScriptRoot '..'))
if (-not $Python) {
    $bundled = Join-Path $env:USERPROFILE '.cache\codex-runtimes\codex-primary-runtime\dependencies\python\python.exe'
    if (Test-Path -LiteralPath $bundled -PathType Leaf) { $Python = $bundled }
}
if (-not $Python) {
    $command = Get-Command python.exe -ErrorAction SilentlyContinue
    if ($command -and $command.Source -notmatch '\\WindowsApps\\') { $Python = $command.Source }
}
if (-not $Python -or -not (Test-Path -LiteralPath $Python -PathType Leaf)) {
    throw 'Set -Python to an existing Python 3.10+ executable; no dependencies are installed.'
}
$entry = Join-Path $PSScriptRoot 'package-windows.py'
if ($VerifyReceipt) {
    & $Python $entry --verify $VerifyReceipt
    exit $LASTEXITCODE
}
if (-not $ConfigDirectory) {
    $common = & git -c "safe.directory=$repo" -C $repo rev-parse --path-format=absolute --git-common-dir
    if ($LASTEXITCODE -ne 0) { throw 'Cannot locate the repository configuration directory.' }
    $ConfigDirectory = Join-Path (Split-Path $common.Trim() -Parent) 'outputs\windows-packaging'
}
if (-not $Source) {
    $Source = & git -c "safe.directory=$repo" -C $repo rev-parse HEAD
    if ($LASTEXITCODE -ne 0) { throw 'Cannot resolve a committed source revision.' }
    $Source = $Source.Trim()
}
$targets = if ($Target -eq 'Both') { @('Test', 'Local') } else { @($Target) }
foreach ($current in $targets) {
    $config = Join-Path $ConfigDirectory ($current.ToLowerInvariant() + '.json')
    if (-not (Test-Path -LiteralPath $config -PathType Leaf)) { throw "Missing machine configuration: $config" }
    $parameters = @($entry, '--config', $config, '--source', $Source)
    if ($CheckOnly) { $parameters += '--check-only' }
    if ($ClientOnly) { $parameters += '--client-only' }
    if ($ServerOnly) { $parameters += '--server-only' }
    Write-Host ("QQTang packaging target: " + $current)
    & $Python @parameters
    if ($LASTEXITCODE -ne 0) { throw "Packaging/check failed for $current; inspect the reported log." }
}
