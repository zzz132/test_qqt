[CmdletBinding()]
param([string] $ConfigDirectory = $env:QQT_RELEASE_CONFIG_DIR,
      [string] $Python = $env:QQT_RELEASE_PYTHON)
$ErrorActionPreference = 'Stop'
$repo = [IO.Path]::GetFullPath((Join-Path $PSScriptRoot '..'))
if (-not $Python) {
    $bundled = Join-Path $env:USERPROFILE '.cache\codex-runtimes\codex-primary-runtime\dependencies\python\python.exe'
    if (Test-Path -LiteralPath $bundled -PathType Leaf) { $Python = $bundled }
}
if (-not $Python) {
    $found = Get-Command python.exe -ErrorAction SilentlyContinue
    if ($found -and $found.Source -notmatch '\\WindowsApps\\') { $Python = $found.Source }
}
if (-not $Python) { throw 'Set -Python to an existing Python 3.10+ executable.' }
if (-not $ConfigDirectory) {
    $common = & git -c "safe.directory=$repo" -C $repo rev-parse --path-format=absolute --git-common-dir
    if ($LASTEXITCODE -ne 0) { throw 'Cannot locate shared repository.' }
    $ConfigDirectory = Join-Path (Split-Path $common.Trim() -Parent) 'outputs\windows-packaging'
}
& $Python -u (Join-Path $PSScriptRoot 'packaging-tool.py') --config-directory $ConfigDirectory
exit $LASTEXITCODE
