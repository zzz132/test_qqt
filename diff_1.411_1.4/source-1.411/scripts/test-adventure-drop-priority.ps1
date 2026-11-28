[CmdletBinding()]
param([Parameter(Mandatory)][string] $Compiler,[Parameter(Mandatory)][string] $OutputDirectory)
$ErrorActionPreference='Stop'
$root=(Resolve-Path (Join-Path $PSScriptRoot '..')).Path
$OutputDirectory=[IO.Path]::GetFullPath($OutputDirectory)
New-Item -ItemType Directory -Path $OutputDirectory -Force | Out-Null
$common=@('-std=c++17','-O2','-Wall','-Wextra','-Werror','-static')
$queue=Join-Path $OutputDirectory 'drop-priority.exe'
& $Compiler @common (Join-Path $root 'native/qqt-features/authenticated_drop_priority_test.cpp') '-o' $queue
if($LASTEXITCODE -ne 0){throw 'Drop priority fixture compile failed'}
& $queue *> (Join-Path $OutputDirectory 'priority-run.log')
if($LASTEXITCODE -ne 0){throw 'Drop priority fixture failed'}
$gameplay=Join-Path $OutputDirectory 'activity-gameplay.exe'
& $Compiler @common (Join-Path $root 'native/qqt-features-adapted/gameplay_test.cpp') `
    (Join-Path $root 'native/qqt-features-adapted/practice_mp4_recorder.cpp') `
    '-Wl,--image-base,0x400000,--disable-dynamicbase' '-o' $gameplay `
    '-luser32' '-ladvapi32' '-lbcrypt' '-lws2_32' '-liphlpapi' '-lgdiplus' '-lole32' '-lgdi32' '-lwinmm' `
    '-lmfplat' '-lmfreadwrite' '-lmfuuid' '-loleaut32' '-luuid' '-lshell32'
if($LASTEXITCODE -ne 0){throw 'Activity gameplay fixture compile failed'}
& $gameplay --activity-carrier-only *> (Join-Path $OutputDirectory 'activity-run.log')
if($LASTEXITCODE -ne 0){throw 'Activity gameplay fixture failed'}
Get-Content -LiteralPath (Join-Path $OutputDirectory 'priority-run.log')
Get-Content -LiteralPath (Join-Path $OutputDirectory 'activity-run.log')
