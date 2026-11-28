[CmdletBinding()]
param([Parameter(Mandatory = $true)][string] $UpdateRoot)

$ErrorActionPreference = 'Stop'
$package = (Resolve-Path -LiteralPath $UpdateRoot).ProviderPath
$installer = Join-Path $package 'install-server-tcp-send-fix.ps1'
$qaRoot = Join-Path ([IO.Path]::GetTempPath()) ('qqt-tcp-send-qa-' + [guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $qaRoot | Out-Null
function Hash([string] $path) { (Get-FileHash -LiteralPath $path -Algorithm SHA256).Hash }
function Fixture([string] $name) {
    $path = Join-Path $qaRoot $name
    foreach ($dir in @('runtime\bin', 'configs', 'runtime\data', 'runtime\logs')) {
        New-Item -ItemType Directory -Path (Join-Path $path $dir) -Force | Out-Null
    }
    [IO.File]::WriteAllText((Join-Path $path 'runtime\bin\qqt-server-local.exe'), 'old-server')
    $config = @{
        max_packet_bytes = 4096; idle_timeout_ms = 30000
        log_file = (Join-Path $path 'runtime\logs\test.jsonl')
        listeners = @(@{ name = 'test'; network = 'tcp'; address = '127.0.0.1:0'; response = @{ echo_after_receive = $true } })
    }
    $config | ConvertTo-Json -Depth 8 | Set-Content -LiteralPath (Join-Path $path 'configs\server-directory-local-ui.json') -Encoding UTF8
    [IO.File]::WriteAllText((Join-Path $path 'runtime\data\keep.sqlite'), 'keep-player-data')
    return $path
}

$installed = Fixture 'installed with spaces'
$before = @{}
Get-ChildItem -LiteralPath $installed -Recurse -File | ForEach-Object { $before[$_.FullName] = Hash $_.FullName }
$check = & $installer -ServerRoot $installed -CheckOnly | ConvertFrom-Json
if ($check.config_fields_to_change.Count -ne 0) { throw 'Update changes configuration.' }
foreach ($path in $before.Keys) {
    if ((Hash $path) -ne $before[$path]) { throw 'Check-only changed installed files.' }
}
& $installer -ServerRoot $installed
foreach ($path in $before.Keys) {
    if ($path.EndsWith('\runtime\bin\qqt-server-local.exe')) { continue }
    if ((Hash $path) -ne $before[$path]) { throw "Unrelated file changed: $path" }
}
$backup = @(Get-ChildItem -LiteralPath (Join-Path $installed 'runtime\backups') -Directory)
if ($backup.Count -ne 1) { throw 'Expected one rollback backup.' }
if ((Hash (Join-Path $backup[0].FullName 'qqt-server-local.exe')) -ne $before[(Join-Path $installed 'runtime\bin\qqt-server-local.exe')]) {
    throw 'Rollback binary does not match the former server.'
}
& $installer -ServerRoot $installed
if (@(Get-ChildItem -LiteralPath (Join-Path $installed 'runtime\backups') -Directory).Count -ne 1) { throw 'Repeated install created a backup.' }
$rejected = $false
try { & $installer -ServerRoot $installed -ServerRelativePath '..\escape.exe' -CheckOnly } catch { $rejected = $true }
if (-not $rejected) { throw 'Path traversal was accepted.' }
$linked = Join-Path $qaRoot 'linked-server'
New-Item -ItemType Junction -Path $linked -Target $installed | Out-Null
$rejected = $false
try { & $installer -ServerRoot $linked -CheckOnly } catch { $rejected = $true }
if (-not $rejected) { throw 'Junction was accepted.' }

$invalidPackage = Join-Path $qaRoot 'invalid-package'
New-Item -ItemType Directory -Path (Join-Path $invalidPackage 'payload') -Force | Out-Null
Copy-Item -LiteralPath $installer -Destination (Join-Path $invalidPackage 'install.ps1')
[IO.File]::WriteAllText((Join-Path $invalidPackage 'payload\qqt-server-local.exe'), 'corrupt-payload')
Copy-Item -LiteralPath (Join-Path $package 'manifest.json') -Destination (Join-Path $invalidPackage 'manifest.json')
$installedHash = Hash (Join-Path $installed 'runtime\bin\qqt-server-local.exe')
$rejected = $false
try { & (Join-Path $invalidPackage 'install.ps1') -ServerRoot $installed -CheckOnly } catch { $rejected = $true }
if (-not $rejected -or (Hash (Join-Path $installed 'runtime\bin\qqt-server-local.exe')) -ne $installedHash) {
    throw 'Corrupt payload was accepted or changed the installed server.'
}

# Smoke only the installed fixture. No production process is started/stopped.
$exe = Join-Path $installed 'runtime\bin\qqt-server-local.exe'
$stdout = Join-Path $qaRoot 'stdout.log'
$stderr = Join-Path $qaRoot 'stderr.log'
$process = Start-Process -FilePath $exe -WorkingDirectory $installed -ArgumentList '-config configs\server-directory-local-ui.json' -WindowStyle Hidden -RedirectStandardOutput $stdout -RedirectStandardError $stderr -PassThru
try {
    $ready = $null
    for ($attempt = 0; $attempt -lt 100; $attempt++) {
        $process.Refresh()
        if ($process.HasExited) { throw ('Fixture server exited: ' + (Get-Content -LiteralPath $stderr -Raw)) }
        if (Test-Path -LiteralPath $stdout) {
            foreach ($line in (Get-Content -LiteralPath $stdout)) {
                if ($line.Contains('"server_ready"')) { $ready = $line | ConvertFrom-Json }
            }
        }
        if ($ready) { break }
        Start-Sleep -Milliseconds 100
    }
    if (-not $ready) { throw 'Fixture server did not become ready.' }
    $port = [int]($ready.addresses[0].address.Split(':')[-1])
    $client = [Net.Sockets.TcpClient]::new()
    try {
        $client.Connect('127.0.0.1', $port)
        $stream = $client.GetStream()
        $stream.ReadTimeout = 2000
        $data = [Text.Encoding]::UTF8.GetBytes('tcp-send-fix-smoke')
        $stream.Write($data, 0, $data.Length)
        $received = [byte[]]::new($data.Length)
        $offset = 0
        while ($offset -lt $received.Length) {
            $n = $stream.Read($received, $offset, $received.Length - $offset)
            if ($n -eq 0) { throw 'Fixture echo ended early.' }
            $offset += $n
        }
        if ([Text.Encoding]::UTF8.GetString($received) -ne 'tcp-send-fix-smoke') { throw 'Fixture echo differs.' }
    } finally { $client.Dispose() }
    $rejected = $false
    try { & $installer -ServerRoot $installed } catch { $rejected = $true }
    if (-not $rejected) { throw 'Running server was accepted for replacement.' }
} finally {
    $process.Refresh()
    if (-not $process.HasExited) {
        $stop = [Threading.EventWaitHandle]::OpenExisting('Local\QQTangLocalServerStop-' + $process.Id)
        try { [void]$stop.Set() } finally { $stop.Dispose() }
        if (-not $process.WaitForExit(10000)) { throw 'Fixture server did not stop normally.' }
    }
}
if ($process.ExitCode -ne 0) { throw "Fixture server shutdown returned $($process.ExitCode)." }
Write-Host "PASS: update integrity, backup, unchanged config/data, path guards, running-server guard, binary echo and normal shutdown. Evidence: $qaRoot"
