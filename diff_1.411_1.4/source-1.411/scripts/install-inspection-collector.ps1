# Installs only the independent diagnostic receiver. The game service is untouched.
[CmdletBinding()]
param(
    [Parameter(Mandatory=$true)][string]$PackageRoot,
    [Parameter(Mandatory=$true)][string]$InstallRoot,
    [ValidateSet('Check','Install')][string]$Action='Check',
    [switch]$OpenFirewall
)
$ErrorActionPreference='Stop'
$taskName='QQTangInspectionDiagnostics'
$taskPath='\'
$source=(Resolve-Path -LiteralPath $PackageRoot).Path.TrimEnd('\')
$destination=[IO.Path]::GetFullPath($InstallRoot).TrimEnd('\')
if (-not [IO.Path]::IsPathRooted($InstallRoot) -or $destination.Length -le [IO.Path]::GetPathRoot($destination).Length+3) {
    throw 'Use an explicit, dedicated diagnostic receiver directory.'
}
function Assert-NoReparse([string]$Path) {
    $cursor=$Path
    while ($cursor) {
        if (Test-Path -LiteralPath $cursor) {
            $item=Get-Item -LiteralPath $cursor -Force
            if ($item.Attributes -band [IO.FileAttributes]::ReparsePoint) { throw 'Reparse points are outside deployment scope.' }
        }
        $parent=Split-Path -Parent $cursor
        if ($parent -eq $cursor) { break }
        $cursor=$parent
    }
}
Assert-NoReparse $source
Assert-NoReparse $destination
$manifestPath=Join-Path $source 'receiver-manifest.json'
$manifest=Get-Content -LiteralPath $manifestPath -Raw -Encoding UTF8 | ConvertFrom-Json
if ($manifest.schema -ne 1 -or $manifest.port -ne 18118) { throw 'Unexpected receiver manifest.' }
$names=@('qqt-inspection-collector.exe','receiver-cert.pem','receiver-key.pem')
if (@($manifest.files).Count -ne $names.Count) { throw 'Unexpected receiver file set.' }
foreach ($name in $names) {
    $rows=@($manifest.files | Where-Object {$_.name -ceq $name})
    if ($rows.Count -ne 1) { throw 'Missing or duplicate receiver component.' }
    $path=Join-Path $source $name
    Assert-NoReparse $path
    $file=Get-Item -LiteralPath $path
    $digest=(Get-FileHash -LiteralPath $path -Algorithm SHA256).Hash.ToLowerInvariant()
    if ($file.Length -ne $rows[0].bytes -or $digest -cne $rows[0].sha256) { throw 'Receiver component does not match its manifest.' }
}
$existingTask=Get-ScheduledTask -TaskName $taskName -TaskPath $taskPath -ErrorAction SilentlyContinue
if ($existingTask) { throw 'A diagnostic task already exists; review it before making any changes.' }
$port=@(Get-NetTCPConnection -LocalPort 18118 -State Listen -ErrorAction SilentlyContinue)
if ($port.Count -ne 0) { throw 'Diagnostic port is already in use; no existing process will be stopped.' }
if (Test-Path -LiteralPath $destination) {
    if (@(Get-ChildItem -LiteralPath $destination -Force).Count -ne 0) { throw 'Use a new, empty deployment directory.' }
}
if ($Action -eq 'Check') {
    [PSCustomObject]@{status='ready';port=18118;game_service_changed=$false;private_key_in_client=$false} | ConvertTo-Json -Compress
    exit 0
}
$principal=[Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()
if (-not $principal.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) { throw 'Installing the independent receiver requires an administrator session.' }
New-Item -ItemType Directory -Path $destination -Force | Out-Null
Assert-NoReparse $destination
$acl=New-Object Security.AccessControl.DirectorySecurity
$acl.SetAccessRuleProtection($true,$false)
$inherit=[Security.AccessControl.InheritanceFlags]'ContainerInherit,ObjectInherit'
foreach ($sidText in @('S-1-5-18','S-1-5-32-544')) {
    $sid=New-Object Security.Principal.SecurityIdentifier($sidText)
    $rule=New-Object Security.AccessControl.FileSystemAccessRule($sid,[Security.AccessControl.FileSystemRights]::FullControl,$inherit,[Security.AccessControl.PropagationFlags]::None,[Security.AccessControl.AccessControlType]::Allow)
    $acl.AddAccessRule($rule)
}
$serviceSID=New-Object Security.Principal.SecurityIdentifier('S-1-5-19')
$serviceRead=New-Object Security.AccessControl.FileSystemAccessRule($serviceSID,[Security.AccessControl.FileSystemRights]::ReadAndExecute,$inherit,[Security.AccessControl.PropagationFlags]::None,[Security.AccessControl.AccessControlType]::Allow)
$acl.AddAccessRule($serviceRead)
Set-Acl -LiteralPath $destination -AclObject $acl
foreach ($name in $names) { Copy-Item -LiteralPath (Join-Path $source $name) -Destination (Join-Path $destination $name) }
Copy-Item -LiteralPath $manifestPath -Destination (Join-Path $destination 'receiver-manifest.json')
$data=Join-Path $destination 'data'
New-Item -ItemType Directory -Path $data -Force | Out-Null
$dataAcl=Get-Acl -LiteralPath $data
$dataWrite=New-Object Security.AccessControl.FileSystemAccessRule($serviceSID,[Security.AccessControl.FileSystemRights]::Modify,$inherit,[Security.AccessControl.PropagationFlags]::None,[Security.AccessControl.AccessControlType]::Allow)
$dataAcl.AddAccessRule($dataWrite)
Set-Acl -LiteralPath $data -AclObject $dataAcl
$executable=Join-Path $destination 'qqt-inspection-collector.exe'
$certificate=Join-Path $destination 'receiver-cert.pem'
$key=Join-Path $destination 'receiver-key.pem'
# Fixed flags plus checked path arguments. Paths containing a quote cannot be represented safely here.
if ($destination.Contains('"')) { throw 'Deployment paths must not contain quotes.' }
$arguments='-listen 0.0.0.0:18118 -cert "'+$certificate+'" -key "'+$key+'" -data-root "'+$data+'"'
$taskAction=New-ScheduledTaskAction -Execute $executable -Argument $arguments -WorkingDirectory $destination
$taskPrincipal=New-ScheduledTaskPrincipal -UserId 'S-1-5-19' -LogonType ServiceAccount
$trigger=New-ScheduledTaskTrigger -AtStartup
$settings=New-ScheduledTaskSettingsSet -RestartCount 3 -RestartInterval (New-TimeSpan -Minutes 1) -ExecutionTimeLimit ([TimeSpan]::Zero) -Priority 8 -MultipleInstances IgnoreNew -StartWhenAvailable
Register-ScheduledTask -TaskName $taskName -TaskPath $taskPath -Action $taskAction -Principal $taskPrincipal -Trigger $trigger -Settings $settings -Description 'Bounded anonymous QQTang inspection diagnostics only; independent of game service.' | Out-Null
if ($OpenFirewall) {
    $ruleName='QQTang-Inspection-Collector-18118'
    if (Get-NetFirewallRule -Name $ruleName -ErrorAction SilentlyContinue) { throw 'A firewall rule with this name already exists; it was not changed.' }
    New-NetFirewallRule -Name $ruleName -DisplayName $ruleName -Direction Inbound -Action Allow -Protocol TCP -LocalPort 18118 -Program $executable -Profile Any | Out-Null
}
Start-ScheduledTask -TaskName $taskName -TaskPath $taskPath
$deadline=[DateTime]::UtcNow.AddSeconds(10)
$ready=$false
while ([DateTime]::UtcNow -lt $deadline) {
    $connections=@(Get-NetTCPConnection -LocalPort 18118 -State Listen -ErrorAction SilentlyContinue)
    foreach ($connection in $connections) {
        $process=Get-CimInstance Win32_Process -Filter ('ProcessId='+$connection.OwningProcess)
        if ($process -and [String]::Equals($process.ExecutablePath,$executable,[StringComparison]::OrdinalIgnoreCase)) { $ready=$true }
    }
    if ($ready) { break }
    Start-Sleep -Milliseconds 200
}
if (-not $ready) { throw 'Receiver listener did not become ready. Inspect its private data/collector.log; game service was not changed.' }
[PSCustomObject]@{status='listening';port=18118;task=$taskName;game_service_changed=$false;public_https_acceptance='must_be_verified_from_client'} | ConvertTo-Json -Compress
