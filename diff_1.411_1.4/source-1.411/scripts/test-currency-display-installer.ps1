[CmdletBinding()]
param(
    [Parameter(Mandatory = $true)][string] $Package,
    [Parameter(Mandatory = $true)][string] $BaselineClient,
    [Parameter(Mandatory = $true)][string] $QARoot
)
$ErrorActionPreference = 'Stop'
$root = [IO.Path]::GetFullPath($QARoot)
if (Test-Path -LiteralPath $root) { throw 'Choose a new QA directory.' }
New-Item -ItemType Directory -Path $root | Out-Null
$client = Join-Path $root 'client'
$otherClient = Join-Path $root 'other-client'
$install = Join-Path $Package 'install.ps1'
$atlasRelative = 'object\ui\common\numberMoney.img'
foreach ($directory in @($client, $otherClient)) {
    foreach ($relative in @('gameUI.dll', 'res\uiRes\uiShop.pyc', $atlasRelative)) {
        $target = Join-Path $directory $relative
        New-Item -ItemType Directory -Force -Path (Split-Path -Parent $target) | Out-Null
        Copy-Item -LiteralPath (Join-Path $BaselineClient $relative) -Destination $target
    }
    [IO.File]::WriteAllText((Join-Path $directory 'Client.exe'), 'unused-client-fixture')
    [IO.File]::WriteAllText((Join-Path $directory 'keep.txt'), 'keep-this-file')
}
function SHA([string] $path) { (Get-FileHash -LiteralPath $path -Algorithm SHA256).Hash }
function Must-Fail([scriptblock] $action, [string] $pattern) {
    $caught = $false
    try { & $action | Out-Null } catch {
        $caught = $true
        if ($_.Exception.Message -notmatch $pattern) { throw }
    }
    if (-not $caught) { throw "Expected rejection: $pattern" }
}
$targetAtlas = Join-Path $client $atlasRelative
$before = SHA $targetAtlas
$otherAtlas = SHA (Join-Path $otherClient $atlasRelative)
$sentinel = SHA (Join-Path $client 'keep.txt')
$check = (& $install -ClientRoot $client -CheckOnly | Out-String) | ConvertFrom-Json
if ($check.already_installed -or (SHA $targetAtlas) -ne $before -or
    @(Get-ChildItem -LiteralPath $client -Filter 'currency-fix-backup-*').Count) {
    throw 'CheckOnly changed a fixture or misidentified its HD atlas.'
}
Copy-Item -LiteralPath (Join-Path $env:WINDIR 'System32\PING.EXE') -Destination (Join-Path $client 'Client.exe') -Force
$owned = Start-Process -FilePath (Join-Path $client 'Client.exe') -ArgumentList @('127.0.0.1', '-n', '90') -WindowStyle Hidden -PassThru
try {
    Must-Fail { & $install -ClientRoot $client } 'selected client is running'
    if ((SHA $targetAtlas) -ne $before) { throw 'Running-client rejection changed the atlas.' }
} finally {
    if (-not $owned.HasExited) { Stop-Process -InputObject $owned -Force }
}
# Another live client copy must keep running while the chosen inactive copy
# receives its one-resource update. This is an isolated ping fixture, not TAS.
Copy-Item -LiteralPath (Join-Path $env:WINDIR 'System32\PING.EXE') -Destination (Join-Path $otherClient 'Client.exe') -Force
$other = Start-Process -FilePath (Join-Path $otherClient 'Client.exe') -ArgumentList @('127.0.0.1', '-n', '90') -WindowStyle Hidden -PassThru
try {
    & $install -ClientRoot $client | Out-Null
    $after = SHA $targetAtlas
    if ($after -eq $before -or (SHA (Join-Path $otherClient $atlasRelative)) -ne $otherAtlas -or
        (SHA (Join-Path $client 'keep.txt')) -ne $sentinel -or $other.HasExited) {
        throw 'Update failed to preserve the other live copy or fixture sentinel.'
    }
    & $install -ClientRoot $client | Out-Null
    if (@(Get-ChildItem -LiteralPath $client -Filter 'currency-fix-backup-*').Count -ne 1) {
        throw 'Idempotent update created another backup.'
    }
} finally {
    if (-not $other.HasExited) { Stop-Process -InputObject $other -Force }
}
# Fresh R2 has only the archived resource and no loose file. Check-only must
# remain read-only; applying must create the override and remain idempotent.
Remove-Item -LiteralPath $targetAtlas
$missingCheck = (& $install -ClientRoot $client -CheckOnly | Out-String) | ConvertFrom-Json
if ($missingCheck.already_installed -or (Test-Path -LiteralPath $targetAtlas)) {
    throw 'Missing loose resource was misidentified or created by CheckOnly.'
}
& $install -ClientRoot $client | Out-Null
if ((SHA $targetAtlas) -ne $after) { throw 'Fresh R2 override installation failed.' }
& $install -ClientRoot $client | Out-Null
$alias = Join-Path $root 'client-junction'
New-Item -ItemType Junction -Path $alias -Target $client | Out-Null
Must-Fail { & $install -ClientRoot $alias -CheckOnly } 'junctions and symbolic links'
$shop = Join-Path $client 'res\uiRes\uiShop.pyc'
[IO.File]::WriteAllText($shop, 'changed-ui-fixture')
Must-Fail { & $install -ClientRoot $client } 'number-label baseline has changed'
if ((SHA $targetAtlas) -ne $after) { throw 'Baseline rejection changed the atlas.' }
[pscustomobject]@{
    passed = 7; root = $root
    checks = @('check-only', 'running-target', 'other-live-copy-preserved', 'idempotence', 'fresh-r2-missing-loose', 'junction', 'changed-shop-baseline')
} | ConvertTo-Json
