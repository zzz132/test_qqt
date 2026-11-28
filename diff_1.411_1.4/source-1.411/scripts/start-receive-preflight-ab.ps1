param(
    [Parameter(Mandatory=$true)][string]$Root,
    [ValidateSet('A','B','C')][string]$Mode='B',
    [switch]$ObserveSockets,
    [switch]$ObserveRegistrations,
    [switch]$ObserveReceiveProgress,
    [switch]$ValidateOnly
)
$ErrorActionPreference='Stop'
# This creates a child-only environment; no persistent or machine-wide setting.
$clientRoot=[IO.Path]::GetFullPath($Root).TrimEnd('\')
$identities=@{
    'QQTang-Client.exe'='7798b3d3cd26130397951c0757ce87b06927e1c9102f023437a5653b995613c0'
    'runtime\bin\qqt-launcher-core.exe'='31533658936dca4936a788e3a9bb3898bed5ab12b20e648afed9ca26fd3b28fc'
    'runtime\client-patched\qqtfeatures.pyd'='f0e2522b4959af7f92b1894382bcaff3d95134c906a620424c84c3a8f03c9087'
}
foreach($relative in $identities.Keys){
    $path=Join-Path $clientRoot $relative
    if(-not (Test-Path -LiteralPath $path -PathType Leaf)){
        throw ('缺少测试组件：'+$relative)
    }
    if((Get-FileHash -LiteralPath $path -Algorithm SHA256).Hash -ne $identities[$relative]){
        throw ('组件已变化，请核对本次对照版本：'+$relative)
    }
}
if(-not $ValidateOnly){
    $prefix=$clientRoot+'\'
    $running=@(Get-CimInstance Win32_Process -Filter "Name='Client.exe' OR Name='QQTang-Client.exe' OR Name='qqt-launcher-core.exe'" |
        Where-Object {$_.ExecutablePath -and $_.ExecutablePath.StartsWith($prefix,[StringComparison]::OrdinalIgnoreCase)})
    if($running.Count -ne 0){
        throw ('请先关闭本套客户端和启动器，再切换对照组；仍在运行的 PID：'+(($running|ForEach-Object {$_.ProcessId}) -join ','))
    }
}
$info=New-Object Diagnostics.ProcessStartInfo
$info.FileName=Join-Path $clientRoot 'QQTang-Client.exe'
$info.WorkingDirectory=$clientRoot
$info.UseShellExecute=$false
$info.EnvironmentVariables['QQT_RECEIVE_PREFLIGHT']=if($Mode -eq 'A'){'1'}else{'0'}
$info.EnvironmentVariables['QQT_MFC_SEND_OBSERVE']=if($Mode -eq 'C'){'0'}else{'1'}
$info.EnvironmentVariables['QQT_SOCKET_OBSERVE']=if($ObserveSockets){'1'}else{'0'}
$info.EnvironmentVariables['QQT_SOCKET_REGISTER_OBSERVE']=if($ObserveRegistrations){'1'}else{'0'}
$info.EnvironmentVariables['QQT_RECEIVE_CALL_PROGRESS_OBSERVE']=if($ObserveReceiveProgress){'1'}else{'0'}
$record=[ordered]@{
    mode=$Mode
    receive_preflight_enabled=($Mode -eq 'A')
    flag=$info.EnvironmentVariables['QQT_RECEIVE_PREFLIGHT']
    mfc_send_observation_enabled=($Mode -ne 'C')
    mfc_send_observation_flag=$info.EnvironmentVariables['QQT_MFC_SEND_OBSERVE']
    socket_receive_observation_enabled=[bool]$ObserveSockets
    socket_receive_observation_flag=$info.EnvironmentVariables['QQT_SOCKET_OBSERVE']
    socket_registration_observation_enabled=[bool]$ObserveRegistrations
    socket_registration_observation_flag=$info.EnvironmentVariables['QQT_SOCKET_REGISTER_OBSERVE']
    socket_receive_progress_enabled=[bool]$ObserveReceiveProgress
    socket_receive_progress_flag=$info.EnvironmentVariables['QQT_RECEIVE_CALL_PROGRESS_OBSERVE']
    root=$clientRoot
    process_id=$null
    launched=$false
    time_utc=[DateTime]::UtcNow.ToString('o')
}
if(-not $ValidateOnly){
    $child=[Diagnostics.Process]::Start($info)
    if($null -eq $child){throw '启动器未启动。'}
    $record.process_id=$child.Id
    $record.launched=$true
    $logRoot=Join-Path $clientRoot 'runtime\logs'
    [IO.Directory]::CreateDirectory($logRoot)|Out-Null
    $json=$record|ConvertTo-Json -Compress
    [IO.File]::AppendAllText((Join-Path $logRoot 'receive-preflight-ab-launch.jsonl'),$json+[Environment]::NewLine,(New-Object Text.UTF8Encoding($false)))
    Write-Host ('对照组 '+$Mode+' 已启动；收包预检'+$(if($Mode -eq 'A'){'开启'}else{'关闭'})+'，MFC新增发包观察'+$(if($Mode -eq 'C'){'关闭'}else{'开启'})+'，接收调用诊断'+$(if($ObserveSockets){'开启'}else{'关闭'})+'。接收解压、控制包过滤、关闭清理和启动模块检查保留。')
}
$record|ConvertTo-Json -Compress
