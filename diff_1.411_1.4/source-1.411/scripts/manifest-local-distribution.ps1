$ErrorActionPreference = 'Stop'
$packageRoot = 'E:\用户数据\森\Downloads\QQTang-Local'
$manifestPath = Join-Path $packageRoot 'release-manifest.json'
$updateState = Join-Path $packageRoot 'runtime/client-patched/QQTLiveUpdateLogFile.log'
if (-not (Test-Path -LiteralPath $updateState -PathType Leaf)) { throw 'Required client update state is missing (not a disposable log)' }
if ((Get-Content -LiteralPath $updateState -Raw) -notmatch '^state\s*=\s*[01]\s') { throw 'Invalid client update state' }
$manifest = Get-Content -LiteralPath $manifestPath -Raw | ConvertFrom-Json
$diagnosticPaths = @((Join-Path $packageRoot 'runtime/client-patched/GFX.log'), (Join-Path $packageRoot 'runtime/client-patched/log.txt'))
$entries = @(Get-ChildItem -LiteralPath $packageRoot -Recurse -File | Where-Object { $_.FullName -ne $manifestPath -and $_.FullName -notin $diagnosticPaths } | Sort-Object FullName | ForEach-Object {
 [ordered]@{path=$_.FullName.Substring($packageRoot.Length+1).Replace('\','/');size=$_.Length;sha256=(Get-FileHash -LiteralPath $_.FullName -Algorithm SHA256).Hash.ToLowerInvariant()}
})
$manifest.files = $entries
$manifest.generated_utc = [DateTime]::UtcNow.ToString('o')
$manifest | ConvertTo-Json -Depth 10 | Set-Content -LiteralPath $manifestPath -Encoding utf8
$client = Join-Path $packageRoot 'runtime/client-patched/Client.exe'
$metadata = Get-Content -LiteralPath (Join-Path $packageRoot 'runtime/client-patched/Client.tp-free.json') -Raw | ConvertFrom-Json
if ((Get-FileHash -LiteralPath $client).Hash -ne $metadata.sha256) { throw 'Client metadata mismatch' }
"Manifest regenerated: $($entries.Count) files; client SHA matches"
