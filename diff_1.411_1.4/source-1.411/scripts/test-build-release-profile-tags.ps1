param([string] $BuildScriptPath = (Join-Path $PSScriptRoot 'build-release.ps1'), [string] $ResultPath = '')
$ErrorActionPreference = 'Stop'
$taskScript = $BuildScriptPath
$taskText = [IO.File]::ReadAllText($taskScript)
$taskTokens = $null; $taskErrors = $null
$taskAst = [Management.Automation.Language.Parser]::ParseFile($taskScript,[ref]$taskTokens,[ref]$taskErrors)
if (@($taskErrors).Count -ne 0) { throw 'Actual build-release.ps1 has AST errors' }
$taskCalls = @($taskAst.FindAll({ param($node) $node -is [Management.Automation.Language.CommandAst] -and $node.Extent.Text.StartsWith('& $go.Source build ') },$true))
if ($taskCalls.Count -ne 7) { throw "Expected all7 Go build entries, got $($taskCalls.Count)" }
$taskStart = $taskText.IndexOf('# Formal1.2 uses the already validated activity-exclusion tag')
$taskEnd = $taskText.IndexOf('$safeBuildTemp =', $taskStart)
if ($taskStart -lt 0 -or $taskEnd -le $taskStart) { throw 'Cannot extract the exact version-qualified tag block' }
$taskTagBlock = [scriptblock]::Create($taskText.Substring($taskStart,$taskEnd-$taskStart))
$taskServerInitLine = @($taskText -split "`r?`n" | Where-Object { $_.StartsWith('$serverBuildTags = if ($SecurityEffectTest)') })
if ($taskServerInitLine.Count -ne 1) { throw 'Original security-effect tag initialization changed' }
$taskServerInit = [scriptblock]::Create($taskServerInitLine[0])
$taskGuardStart = $taskText.IndexOf('if ($SecurityEffectTest -and')
$taskGuardEnd = $taskText.IndexOf('$serverBuildTags =', $taskGuardStart)
$taskGuard = [scriptblock]::Create($taskText.Substring($taskGuardStart,$taskGuardEnd-$taskGuardStart))
$script:taskCaptured = New-Object 'System.Collections.Generic.List[object]'
function Invoke-OwnedGoStub { $script:taskCaptured.Add(@($args)); $global:LASTEXITCODE = 0 }
$go = [pscustomobject]@{Source='Invoke-OwnedGoStub'}
$toolName='qqt-owned-no-build'; $toolPath=Join-Path $PSScriptRoot 'never-built-tool.exe'
$target=Join-Path $PSScriptRoot 'never-built-server'; $targetClient=Join-Path $PSScriptRoot 'never-built-client'
$crossBuild=[pscustomobject]@{Output=(Join-Path $PSScriptRoot 'never-built-linux-server')}
$taskResults = New-Object 'System.Collections.Generic.List[object]'
foreach ($taskVersion in @('1.2','1.2.0.0','1.2.99.7','1.20.0.0','1.3.0.0','2.0.0.0','0.0')) {
 foreach ($taskEffect in @($false,$true)) {
  $appVersion=$taskVersion; $SecurityEffectTest=$taskEffect
  . $taskServerInit
  . $taskTagBlock
  $script:taskCaptured.Clear()
  foreach ($taskCall in $taskCalls) { & ([scriptblock]::Create($taskCall.Extent.Text)) }
  if ($script:taskCaptured.Count -ne 7) { throw 'Stub did not observe exactly7 actual source commands' }
  $taskIs12=$taskVersion -match '^1\.2(?:\.|$)'
  for ($taskIndex=0; $taskIndex -lt 7; $taskIndex++) {
   $taskArgv=@($script:taskCaptured[$taskIndex])
   $taskTagPosition=[Array]::IndexOf($taskArgv,'-tags')
   $taskActualTags=if ($taskTagPosition -ge 0) { [string]$taskArgv[$taskTagPosition+1] } else { '' }
   $taskExpectedTags=if ($taskIndex -eq 2) {
    if ($taskEffect) { 'onnxruntime,qqt_effect_test' } else { 'onnxruntime' }
   } elseif ($taskIndex -eq 4) { 'onnxruntime' } else { '' }
   if ($taskIs12) { $taskExpectedTags=if ($taskExpectedTags) { $taskExpectedTags+',qqt_release_no_halloween' } else { 'qqt_release_no_halloween' } }
   if ($taskActualTags -cne $taskExpectedTags) { throw "Tag mismatch version=$taskVersion effect=$taskEffect entry=$taskIndex actual=$taskActualTags expected=$taskExpectedTags" }
   $taskResults.Add([pscustomobject]@{version=$taskVersion;effect_test=$taskEffect;entry=$taskIndex;source_line=$taskCalls[$taskIndex].Extent.StartLineNumber;argv=$taskArgv;expected_tags=$taskExpectedTags;actual_tags=$taskActualTags;passed=$true})
  }
 }
}
$taskGuards=New-Object 'System.Collections.Generic.List[object]'
foreach ($taskCase in @(
 @{effect=$false;features=$false;windows=$false;ip='';throws=$false},
 @{effect=$true;features=$true;windows=$true;ip='152.136.174.65';throws=$false},
 @{effect=$true;features=$true;windows=$true;ip='127.0.0.1';throws=$false},
 @{effect=$true;features=$true;windows=$true;ip='127.0.0.2';throws=$true},
 @{effect=$true;features=$false;windows=$true;ip='152.136.174.65';throws=$true},
 @{effect=$true;features=$true;windows=$false;ip='152.136.174.65';throws=$true},
 @{effect=$true;features=$true;windows=$true;ip='180.188.24.87';throws=$true},
 @{effect=$true;features=$true;windows=$true;ip='';throws=$true}
)) {
 $SecurityEffectTest=$taskCase.effect; $PlayerFeatures=$taskCase.features; $WindowsOnly=$taskCase.windows; $ClientServerIP=$taskCase.ip
 $taskThrew=$false
 try { . $taskGuard } catch { $taskThrew=$true }
 if ($taskThrew -ne $taskCase.throws) { throw 'Original SecurityEffectTest guard behavior changed' }
 $taskGuards.Add([pscustomobject]@{input=$taskCase;observed_throw=$taskThrew;passed=$true})
}
$taskResult=[ordered]@{schema='qqt-formal12-version-qualified-build-tags-owned-test/v1';status='PASS_NEW_TAG_WIRING_ONLY_NOT_PACKAGE_BUILD';powershell=$PSVersionTable.PSVersion.ToString();ast_errors=@($taskErrors).Count;actual_go_build_entries=$taskCalls.Count;version_effect_rows=14;observed_command_rows=$taskResults.Count;guard_rows=$taskGuards.Count;commands=$taskResults.ToArray();guards=$taskGuards.ToArray();native_Go_or_package_commands_executed=$false;actual_script_only_AST_and_selected_pure_tag_block_executed=$true}
if ([string]::IsNullOrWhiteSpace($ResultPath)) { $taskResult | ConvertTo-Json -Depth 10; exit 0 }
$taskOutput=[IO.Path]::GetFullPath($ResultPath)
if ([IO.File]::Exists($taskOutput)) { throw 'Owned result already exists' }
$taskJSON=$taskResult | ConvertTo-Json -Depth 10
$taskBytes=[Text.Encoding]::UTF8.GetBytes($taskJSON+"`n")
$taskStream=New-Object IO.FileStream($taskOutput,[IO.FileMode]::CreateNew,[IO.FileAccess]::Write,[IO.FileShare]::None)
try { $taskStream.Write($taskBytes,0,$taskBytes.Length); $taskStream.Flush($true) } finally { $taskStream.Dispose() }
[pscustomobject]@{result=$taskOutput;command_rows=$taskResults.Count;guards=$taskGuards.Count;real_go_builds=0} | ConvertTo-Json -Compress
