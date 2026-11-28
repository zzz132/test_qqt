[CmdletBinding()]
param([Parameter(Mandatory=$true)][string] $OutputDirectory)
$ErrorActionPreference = 'Stop'
$builder = Join-Path $PSScriptRoot 'build-release.ps1'
$raw = [IO.File]::ReadAllText($builder)
$tokens = $null; $errors = $null
$ast = [Management.Automation.Language.Parser]::ParseInput($raw, [ref]$tokens, [ref]$errors)
if ($errors.Count) { throw ($errors | Out-String) }
# Execute the real option prelude and real invocation ASTs against recording
# tools. No extraction, compiler, game files or output tree are touched.
$prelude = [scriptblock]::Create($raw.Substring(0, $raw.IndexOf('$packageName =')) + @'

[pscustomobject]@{ Tags=$serverBuildTags; Enabled=[bool]$SecurityEffectTest }
'@)
$commands = @($ast.FindAll({param($n) $n -is [Management.Automation.Language.CommandAst]}, $true))
$featureCommand = @($commands | Where-Object { $_.Extent.Text -match '^& .*build-client-features.ps1' })
$serverCommand = @($commands | Where-Object { $_.Extent.Text -match '^& \$go.Source build.*qqt-server-local.exe' })
$configBlock = @($ast.FindAll({param($n) $n -is [Management.Automation.Language.IfStatementAst] -and $n.Extent.Text -match '^if \(\$SecurityEffectTest\)' -and $n.Extent.Text -match 'enable_security_effect_test'}, $true))
if ($featureCommand.Count -ne 1 -or $serverCommand.Count -ne 1 -or $configBlock.Count -ne 1) { throw 'Expected one real feature/server/config invocation' }
$workspace = [IO.Path]::GetFullPath($OutputDirectory)
if (Test-Path -LiteralPath $workspace) { throw 'Fresh output directory required' }
$null = New-Item -ItemType Directory -Path (Join-Path $workspace 'scripts')
[IO.File]::WriteAllText((Join-Path $workspace 'scripts\build-client-features.ps1'), @'
param([string]$OutputDirectory,[string]$Variant,[switch]$SecurityEffectTest)
[pscustomobject]@{Enabled=[bool]$SecurityEffectTest;Variant=$Variant}
'@)
$go = [pscustomobject]@{Source=(Join-Path $workspace 'record-go.ps1')}
[IO.File]::WriteAllText($go.Source, '$args | ConvertTo-Json -Compress')
$featureBuild = Join-Path $workspace 'features'
$target = $workspace
$count = 0
foreach ($enabled in @($false,$true)) {
    $options = @{WindowsOnly=$true; ClientServerIP='152.136.174.65'; SecurityEffectTest=$enabled}
    $plan = & $prelude @options
    $SecurityEffectTest = $enabled
    $serverBuildTags = $plan.Tags
    $native = & ([scriptblock]::Create($featureCommand[0].Extent.Text))
    $serverArgs = (& ([scriptblock]::Create($serverCommand[0].Extent.Text))) | ConvertFrom-Json
    if ($native.Enabled -ne $enabled -or $native.Variant -ne 'predictor') { throw 'Native switch did not reach real invocation' }
    $expected = if ($enabled) {'onnxruntime,qqt_effect_test'} else {'onnxruntime'}
    if ($serverArgs[0] -ne 'build' -or $serverArgs[1] -ne '-tags' -or $serverArgs[2] -ne $expected) { throw 'Server tags did not reach real invocation' }
    $releaseServerConfig = [pscustomobject]@{unchanged='retained'}
    & ([scriptblock]::Create($configBlock[0].Extent.Text))
    if ([bool]$releaseServerConfig.enable_security_effect_test -ne $enabled -or $releaseServerConfig.unchanged -ne 'retained') { throw 'Package configuration mismatch' }
    $count += 3
}
foreach ($options in @(
    @{SecurityEffectTest=$true;WindowsOnly=$true;ClientServerIP='180.76.102.76'},
    @{SecurityEffectTest=$true;WindowsOnly=$true;ClientServerIP=''},
    @{SecurityEffectTest=$true;WindowsOnly=$false;ClientServerIP='152.136.174.65'},
    @{SecurityEffectTest=$true;WindowsOnly=$true;PlayerFeatures=$false;ClientServerIP='152.136.174.65'}
)) {
    $rejected=$false
    try { $null=& $builder @options } catch {
        if ($_.Exception.Message -notmatch '^SecurityEffectTest requires') { throw }
        $rejected=$true
    }
    if (-not $rejected) { throw 'Unsafe/incomplete test build accepted' }
    $count++
}
$local = & $prelude -SecurityEffectTest -WindowsOnly -ClientServerIP 127.0.0.1
if (-not $local.Enabled) { throw 'Explicit loopback test build rejected' }
$normal = & $prelude
if ($normal.Enabled -or $normal.Tags -ne 'onnxruntime') { throw 'Default release behavior changed' }
$count += 2
Write-Output "PASS: $count actual option, command forwarding, configuration and rejection checks"
