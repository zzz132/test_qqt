[CmdletBinding()]
param(
    [string] $ClientRoot = 'E:\Games\QQTang\runtime\client-patched',
    [string] $OutputDirectory = '',
    [string] $Compiler = $env:QQT_SCALE_CXX
)

$ErrorActionPreference = 'Stop'
$workspace = (Resolve-Path (Join-Path $PSScriptRoot '..')).Path
$client = (Resolve-Path -LiteralPath $ClientRoot).Path
$revision = (& git -C $workspace rev-parse HEAD).Trim()
if ($LASTEXITCODE -ne 0 -or $revision -notmatch '^[0-9a-f]{40}$') {
    throw 'A committed source revision is required for an incremental client patch.'
}
if (-not $OutputDirectory) {
    $OutputDirectory = Join-Path $workspace ('release\QQTang-incremental-' + $revision.Substring(0, 8))
}
$package = [IO.Path]::GetFullPath($OutputDirectory)
if (Test-Path -LiteralPath $package) {
    throw "Patch output already exists; choose a new directory: $package"
}
$payload = Join-Path $package 'payload'
$ui = Join-Path $payload 'res\uiRes'
$art = Join-Path $payload 'object\ui\login'
$python = Get-Command python -ErrorAction Stop
$native = Join-Path $workspace 'build\incremental-native'
$features = Join-Path $workspace 'build\incremental-features'

foreach ($relative in @('Client.exe', 'Client.tp-free.json', 'QQTSection.dll', 'res\uiRes\uiLogin.pyc',
        'res\uiRes\uiMain.pyc')) {
    if (-not (Test-Path -LiteralPath (Join-Path $client $relative) -PathType Leaf)) {
        throw "Installed client is missing $relative"
    }
}

New-Item -ItemType Directory -Force -Path $ui, $art | Out-Null
New-Item -ItemType Directory -Force -Path (Join-Path $payload 'config') | Out-Null
Copy-Item -LiteralPath (Join-Path $workspace 'assets\client-config\GFX.ini') `
    -Destination (Join-Path $payload 'config\GFX.ini')
Push-Location $workspace
try {
    & go run ./cmd/qqt-commodity-config -client-root $client `
        -out (Join-Path $payload 'config\Commodity.ini')
    if ($LASTEXITCODE -ne 0) { throw 'Commodity catalog generation failed.' }
} finally { Pop-Location }
foreach ($name in @('uiRoom', 'uiMain', 'uiShop', 'uiGame', 'uiSelRoom', 'uiLogin', 'uiLogo', 'uiSelSect')) {
    Copy-Item -LiteralPath (Join-Path $client "res\uiRes\$name.pyc") -Destination (Join-Path $ui "$name.pyc")
}
$clientExeSHA = (Get-FileHash -LiteralPath (Join-Path $client 'Client.exe')).Hash.ToLowerInvariant()
$profileFiles = @('Client.exe', 'Client.tp-free.json')
foreach ($file in $profileFiles) {
    Copy-Item -LiteralPath (Join-Path $client $file) -Destination $payload
}
& $python.Source (Join-Path $workspace 'scripts\stage-role-combat-profiles.py') $payload `
    --pytools (Join-Path $workspace 'build-assets\pytools')
if ($LASTEXITCODE -ne 0) { throw 'Incremental role combat profile staging failed.' }
$patchedClientExeSHA = (Get-FileHash -LiteralPath (Join-Path $payload 'Client.exe')).Hash.ToLowerInvariant()
if ($patchedClientExeSHA -eq $clientExeSHA) {
    foreach ($file in $profileFiles) { Remove-Item -LiteralPath (Join-Path $payload $file) }
}
& $python.Source (Join-Path $workspace 'scripts\patch-python23-feature-ui.py') $ui `
    --pytools (Join-Path $workspace 'build-assets\pytools')
if ($LASTEXITCODE -ne 0) { throw 'Python 2.3 feature UI patch failed.' }
& $python.Source (Join-Path $workspace 'scripts\patch-python23-feature-ui.py') $ui `
    --pytools (Join-Path $workspace 'build-assets\pytools') --check
if ($LASTEXITCODE -ne 0) { throw 'Python 2.3 feature UI verification failed.' }

# Generate the hidden event battlefield and native registration in the
# payload, while leaving the installed client and its original 1650 alone.
& $python.Source (Join-Path $workspace 'scripts\install-contests.py') `
    --client-root $payload --source-client $client
if ($LASTEXITCODE -ne 0) { throw 'Event battlefield integration failed.' }

# Stage the native prop resource alongside its matching decoded-size field.
# Only the payload changes; the installed client remains a read-only input.
Copy-Item -LiteralPath (Join-Path $client 'config\errorPPP.ini') `
    -Destination (Join-Path $payload 'config\errorPPP.ini')
& $python.Source (Join-Path $workspace 'scripts\stage-expired-milk.py') --client-root $payload
if ($LASTEXITCODE -ne 0) { throw 'Expired milk non-stacking prop staging failed.' }
& $python.Source (Join-Path $workspace 'scripts\stage-expired-milk.py') --client-root $payload --check
if ($LASTEXITCODE -ne 0) { throw 'Expired milk non-stacking prop verification failed.' }
& $python.Source (Join-Path $workspace 'scripts\stage-laxative-duration.py') --client-root $payload
if ($LASTEXITCODE -ne 0) { throw 'Laxative duration prop staging failed.' }
& $python.Source (Join-Path $workspace 'scripts\stage-laxative-duration.py') --client-root $payload --check
if ($LASTEXITCODE -ne 0) { throw 'Laxative duration prop verification failed.' }

# Carry the same verified artwork as a full release. The installed client's
# HD mappings/config are read-only inputs; only the new payload is changed.
& $python.Source (Join-Path $workspace 'scripts\build-events-assets.py') --check
if ($LASTEXITCODE -ne 0) { throw 'Events skin source/export validation failed.' }
& $python.Source (Join-Path $workspace 'scripts\install-events-assets.py') `
    --client-root $payload --source-client $client
if ($LASTEXITCODE -ne 0) { throw 'Incremental events native skin integration failed.' }
& $python.Source (Join-Path $workspace 'scripts\install-events-assets.py') --client-root $payload --check
if ($LASTEXITCODE -ne 0) { throw 'Incremental events skin verification failed.' }
& $python.Source (Join-Path $workspace 'scripts\install-lucky-ui-assets.py') --client-root $payload
if ($LASTEXITCODE -ne 0) { throw 'Lucky Star native UI staging failed' }
& $python.Source (Join-Path $workspace 'scripts\install-task-ui-assets.py') --client-root $payload
if ($LASTEXITCODE -ne 0) { throw 'Task-center native control staging failed.' }
& $python.Source (Join-Path $workspace 'scripts\install-task-ui-assets.py') --client-root $payload --check
if ($LASTEXITCODE -ne 0) { throw 'Task-center native control verification failed.' }

& $python.Source (Join-Path $workspace 'scripts\build-native-login-assets.py') $payload
if ($LASTEXITCODE -ne 0) { throw 'Login artwork conversion failed.' }
& $python.Source (Join-Path $workspace 'scripts\build-login-panel.py') (Join-Path $art 'qqt_panel_hd.bgra')
if ($LASTEXITCODE -ne 0) { throw 'Login panel generation failed.' }
Copy-Item -LiteralPath (Join-Path $art 'qqt_panel_hd.png') -Destination (Join-Path $package 'login-preview.png')
Remove-Item -LiteralPath (Join-Path $art 'qqt_panel_hd.png'), (Join-Path $art 'qqt_panel_hd.json')

& (Join-Path $workspace 'scripts\build-client-scale.ps1') -OutputDirectory $native -Python $python.Source -Compiler $Compiler
& (Join-Path $workspace 'scripts\build-client-scale.ps1') -OutputDirectory $native -Python $python.Source -Compiler $Compiler -Bridge
& $python.Source (Join-Path $workspace 'scripts\audit-real-secondary-route-hooks.py') (Join-Path $client 'Client.exe')
if ($LASTEXITCODE -ne 0) { throw 'Real-secondary route hook verification failed.' }
& (Join-Path $workspace 'scripts\build-client-features.ps1') -OutputDirectory $features -Compiler $Compiler -Variant predictor
foreach ($pair in @(
        @((Join-Path $native 'd3d8.dll'), (Join-Path $payload 'd3d8.dll')),
        @((Join-Path $native 'qqtrender.pyd'), (Join-Path $payload 'qqtrender.pyd')),
        @((Join-Path $features 'qqtfeatures.pyd'), (Join-Path $payload 'qqtfeatures.pyd'))
    )) {
    Copy-Item -LiteralPath $pair[0] -Destination $pair[1]
}

$payloadPrefix = $payload.TrimEnd([IO.Path]::DirectorySeparatorChar) + [IO.Path]::DirectorySeparatorChar
$files = @(Get-ChildItem -LiteralPath $payload -Recurse -File | Sort-Object FullName | ForEach-Object {
    $relative = $_.FullName.Substring($payloadPrefix.Length).Replace('\', '/')
    $old = Join-Path $client $relative
    [pscustomobject]@{
        path = $relative
        sha256 = (Get-FileHash -LiteralPath $_.FullName -Algorithm SHA256).Hash.ToLowerInvariant()
        previous_sha256 = if (Test-Path -LiteralPath $old -PathType Leaf) {
            (Get-FileHash -LiteralPath $old -Algorithm SHA256).Hash.ToLowerInvariant()
        } else { $null }
    }
})
$manifest = [pscustomobject]@{
    schema_version = 1
    source_revision = $revision
    generated_utc = (Get-Date).ToUniversalTime().ToString('o')
    anchor = [pscustomobject]@{
        client_exe_sha256 = $clientExeSHA
        client_exe_sha256_alternates = @($patchedClientExeSHA)
        qqtsection_sha256 = (Get-FileHash -LiteralPath (Join-Path $client 'QQTSection.dll') -Algorithm SHA256).Hash.ToLowerInvariant()
    }
    files = $files
}
[IO.File]::WriteAllText((Join-Path $package 'manifest.json'),
    ($manifest | ConvertTo-Json -Depth 5) + [Environment]::NewLine,
    [Text.UTF8Encoding]::new($false))
Copy-Item -LiteralPath (Join-Path $PSScriptRoot 'install-incremental-client-patch.ps1') `
    -Destination (Join-Path $package 'install.ps1')
Write-Host "Incremental client patch ready: $package"
Write-Host "Source revision: $revision; payload files: $($files.Count)"
