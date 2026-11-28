[CmdletBinding()]
param(
    [string] $Name = 'QQTang-Local',
    [Alias('ClientIP', 'Client-IP', 'ServerIP', 'Server-IP', 'IP')]
    [string] $ClientServerIP = '',
    [string] $ActivityContentURL = '',
    [string] $HDAssetRoot = '',
    [string] $ReviewedPurpleExclusions = '',
    [string] $BuildTempDirectory = '',
    [switch] $PlayerFeatures = $true,
    [switch] $SecurityEffectTest,
    [switch] $WindowsOnly,
    [switch] $PortableOnly,
    [switch] $ClientOnly
)

$ErrorActionPreference = 'Stop'
if ($ClientOnly -and (-not $WindowsOnly -or -not $PortableOnly)) {
    throw 'ClientOnly requires WindowsOnly and PortableOnly; installer delivery is handled by qqt-release.'
}
# Explicit test-only packaging: never silently enable sample-triggered effects
# for the normal release or a different server. Keep the guard before any I/O.
if ($SecurityEffectTest -and (-not $PlayerFeatures -or -not $WindowsOnly -or
        $ClientServerIP.Trim() -notin @('152.136.174.65', '127.0.0.1'))) {
    throw 'SecurityEffectTest requires PlayerFeatures, WindowsOnly and explicit test-server 152.136.174.65 or loopback 127.0.0.1.'
}
$serverBuildTags = if ($SecurityEffectTest) { 'onnxruntime,qqt_effect_test' } else { 'onnxruntime' }
$packageName = $Name
$workspace = (Resolve-Path (Join-Path $PSScriptRoot '..')).Path
if (-not [string]::IsNullOrWhiteSpace($ReviewedPurpleExclusions)) {
    $ReviewedPurpleExclusions = [IO.Path]::GetFullPath($ReviewedPurpleExclusions)
    if (-not (Test-Path -LiteralPath $ReviewedPurpleExclusions -PathType Leaf)) {
        throw "Reviewed purple exclusion policy is missing: $ReviewedPurpleExclusions"
    }
}
# The reviewed HD inputs now travel with the repository. An explicit external
# -HDAssetRoot remains supported for the release workflow.
if ($PlayerFeatures -and [string]::IsNullOrWhiteSpace($HDAssetRoot)) {
    $HDAssetRoot = Join-Path $workspace 'build-assets\hd-inputs'
}
$appVersion = (Get-Content -LiteralPath (Join-Path $workspace 'VERSION') -Raw -Encoding UTF8).Trim()
if ($appVersion -notmatch '^\d+\.\d+(?:\.\d+){0,2}$') {
    throw "Invalid release version: $appVersion"
}
$clientBuild = [int](Get-Content -LiteralPath (Join-Path $workspace 'CLIENT_BUILD') -Raw -Encoding UTF8).Trim()
# Formal1.2 uses the already validated activity-exclusion tag for every Go entry.
# 1.4 opts into approved activities while keeping Halloween closed; other
# versions and the explicit security-effect test guard stay unchanged.
$releaseGoBuildArguments = @()
$linuxServerBuildTags = 'onnxruntime'
if ($appVersion -match '^1\.2(?:\.|$)') {
    $releaseGoBuildArguments = @('-tags', 'qqt_release_no_halloween')
    $serverBuildTags += ',qqt_release_no_halloween'
    $linuxServerBuildTags += ',qqt_release_no_halloween'
} elseif ($appVersion -match '^1\.4(?:\.|$)') {
    # Keep the excluded Halloween period closed while restoring approved 1.4 activities.
    $releaseGoBuildArguments = @('-tags', 'qqt_release_no_halloween,qqt_release_activity14')
    $serverBuildTags += ',qqt_release_no_halloween,qqt_release_activity14'
    $linuxServerBuildTags += ',qqt_release_no_halloween,qqt_release_activity14'
}
$safeBuildTemp = if ($BuildTempDirectory) {
    [IO.Path]::GetFullPath($BuildTempDirectory)
} else {
    [IO.Path]::GetFullPath((Join-Path $workspace '.cache\build-temp'))
}
New-Item -ItemType Directory -Force -Path $safeBuildTemp | Out-Null
$env:TEMP = $safeBuildTemp
$env:TMP = $safeBuildTemp
$env:GOTMPDIR = $safeBuildTemp
$releaseRoot = [IO.Path]::GetFullPath((Join-Path $workspace 'release'))
$target = [IO.Path]::GetFullPath((Join-Path $releaseRoot $packageName))
$baselineAssetRoot = [IO.Path]::GetFullPath((Join-Path $workspace 'build-assets\original-client'))
$baselineManifestPath = Join-Path $baselineAssetRoot 'manifest.json'
if (-not (Test-Path -LiteralPath $baselineManifestPath -PathType Leaf)) {
	throw "Original client manifest is missing: $baselineManifestPath"
}
$baselineManifest = Get-Content -LiteralPath $baselineManifestPath -Raw -Encoding UTF8 | ConvertFrom-Json
if ([int]$baselineManifest.schema_version -ne 1 -or [string]::IsNullOrWhiteSpace($baselineManifest.archive_file) -or [string]::IsNullOrWhiteSpace($baselineManifest.sha256)) {
	throw "Original client manifest is invalid: $baselineManifestPath"
}
$baselineArchive = [IO.Path]::GetFullPath((Join-Path $baselineAssetRoot ([string]$baselineManifest.archive_file)))
$baselineAssetPrefix = $baselineAssetRoot.TrimEnd([IO.Path]::DirectorySeparatorChar) + [IO.Path]::DirectorySeparatorChar
if (-not $baselineArchive.StartsWith($baselineAssetPrefix, [StringComparison]::OrdinalIgnoreCase)) {
	throw "Original client archive escapes its asset directory: $baselineArchive"
}
if (-not (Test-Path -LiteralPath $baselineArchive -PathType Leaf)) {
	throw "Original client archive is missing: $baselineArchive"
}
$baselineArchiveInfo = Get-Item -LiteralPath $baselineArchive
if ([int64]$baselineArchiveInfo.Length -ne [int64]$baselineManifest.size_bytes) {
	throw "Original client archive size differs from manifest: $($baselineArchiveInfo.Length) != $($baselineManifest.size_bytes)"
}
$baselineArchiveHash = (Get-FileHash -LiteralPath $baselineArchive -Algorithm SHA256).Hash
if ($baselineArchiveHash -ne ([string]$baselineManifest.sha256).ToUpperInvariant()) {
	throw "Original client archive SHA256 differs from manifest: $baselineArchiveHash"
}
$sevenZip = Get-Command '7z.exe' -ErrorAction SilentlyContinue
if (-not $sevenZip) {
	$sevenZip = Get-Command '7z' -ErrorAction SilentlyContinue
}
if (-not $sevenZip) {
	throw '7-Zip is required to extract the versioned NSIS original-client archive.'
}
$baselineCacheParent = [IO.Path]::GetFullPath((Join-Path $workspace '.cache\original-client'))
$baselineClient = [IO.Path]::GetFullPath((Join-Path $baselineCacheParent $baselineArchiveHash.ToLowerInvariant()))
$baselineCachePrefix = $baselineCacheParent.TrimEnd([IO.Path]::DirectorySeparatorChar) + [IO.Path]::DirectorySeparatorChar
if (-not $baselineClient.StartsWith($baselineCachePrefix, [StringComparison]::OrdinalIgnoreCase)) {
	throw "Original client cache escapes its expected directory: $baselineClient"
}
if (Test-Path -LiteralPath $baselineClient) {
	Remove-Item -LiteralPath $baselineClient -Recurse -Force
}
New-Item -ItemType Directory -Force -Path $baselineClient | Out-Null
& $sevenZip.Source x -y "-o$baselineClient" $baselineArchive | Out-Host
if ($LASTEXITCODE -ne 0) {
	throw "Original client extraction exited with $LASTEXITCODE"
}
foreach ($relativePath in @('Client.exe', 'Core.dll', 'QQTDir.dll', 'QQTModules.dll', 'QQTSection.dll', 'config\GameCFG.ini', 'config\GFX.ini')) {
	if (-not (Test-Path -LiteralPath (Join-Path $baselineClient $relativePath) -PathType Leaf)) {
		throw "Original client archive is missing required file after extraction: $relativePath"
	}
}
$releasePrefix = $releaseRoot.TrimEnd([IO.Path]::DirectorySeparatorChar) + [IO.Path]::DirectorySeparatorChar
if (-not $target.StartsWith($releasePrefix, [StringComparison]::OrdinalIgnoreCase)) {
    throw "Release target escapes the workspace release directory: $target"
}
$hasClientServerIP = -not [string]::IsNullOrWhiteSpace($ClientServerIP)
$clientAddress = if ($hasClientServerIP) { $ClientServerIP.Trim() } else { '127.0.0.1' }
$parsedClientAddress = $null
if (-not $hasClientServerIP) {
    $clientIPv4 = $clientAddress
}
elseif ([Net.IPAddress]::TryParse($clientAddress, [ref]$parsedClientAddress)) {
    if ($parsedClientAddress.AddressFamily -ne [Net.Sockets.AddressFamily]::InterNetwork -or $parsedClientAddress.ToString() -eq '0.0.0.0') {
        throw "ClientServerIP must be a usable IPv4 address or a hostname: $clientAddress"
    }
    $clientIPv4 = $parsedClientAddress.ToString()
}
else {
    try {
        $parsedClientAddress = [Net.Dns]::GetHostAddresses($clientAddress) |
            Where-Object { $_.AddressFamily -eq [Net.Sockets.AddressFamily]::InterNetwork -and $_.ToString() -ne '0.0.0.0' } |
            Select-Object -First 1
    }
    catch {
        throw "ClientServerIP $clientAddress cannot be resolved to IPv4: $($_.Exception.Message)"
    }
    if (-not $parsedClientAddress) {
        throw "ClientServerIP $clientAddress has no IPv4 address"
    }
    $clientIPv4 = $parsedClientAddress.ToString()
}

# Classify the resolved endpoint, not whether the caller supplied a flag.
# Explicit -ClientServerIP 127.0.0.1 must be the same local build as omission.
$endpointBytes = ([Net.IPAddress]::Parse($clientIPv4)).GetAddressBytes()
$releaseNetworkMode = 'remote-host'
if ($endpointBytes[0] -eq 127) {
    $releaseNetworkMode = 'local'
    $clientAddress = '127.0.0.1'
    $clientIPv4 = '127.0.0.1'
}
elseif ($endpointBytes[0] -eq 10 -or
        ($endpointBytes[0] -eq 172 -and $endpointBytes[1] -ge 16 -and $endpointBytes[1] -le 31) -or
        ($endpointBytes[0] -eq 192 -and $endpointBytes[1] -eq 168)) {
    $releaseNetworkMode = 'lan-host'
    $clientAddress = $clientIPv4
}

function Assert-LinuxServerBinary([string] $Path, [int] $ExpectedMachine, [string] $Architecture) {
    if (-not (Test-Path -LiteralPath $Path -PathType Leaf)) { throw "Linux $Architecture server is missing: $Path" }
    $bytes = [IO.File]::ReadAllBytes($Path)
    if ($bytes.Length -lt 20 -or $bytes[0] -ne 0x7F -or $bytes[1] -ne 0x45 -or $bytes[2] -ne 0x4C -or $bytes[3] -ne 0x46) {
        throw "Linux $Architecture server is not an ELF executable: $Path"
    }
    if ($bytes[4] -ne 2 -or $bytes[5] -ne 1) {
        throw "Linux $Architecture server is not a 64-bit little-endian ELF executable: $Path"
    }
    $machine = [int]$bytes[18] -bor ([int]$bytes[19] -shl 8)
    if ($machine -ne $ExpectedMachine) {
        throw "Linux server architecture mismatch for $Path`: ELF machine $machine, expected $ExpectedMachine ($Architecture)"
    }
}

function Test-ZipArchive([string] $Path) {
    try {
        Add-Type -AssemblyName System.IO.Compression.FileSystem
        $archive = [IO.Compression.ZipFile]::OpenRead($Path)
        try {
            # Opening the central directory is enough to reject the HTML error
            # pages that an old resource endpoint saved with a .zip suffix.
            $null = $archive.Entries.Count
            return $true
        }
        finally {
            $archive.Dispose()
        }
    }
    catch {
        return $false
    }
}

function Write-ReleaseJson([string] $Path, [object] $Value, [int] $Depth = 5) {
    $json = $Value | ConvertTo-Json -Depth $Depth
    [IO.File]::WriteAllText($Path, $json + [Environment]::NewLine, [Text.UTF8Encoding]::new($false))
}

function Resolve-MSBuild {
    $command = Get-Command msbuild.exe -ErrorAction SilentlyContinue
    if ($command) { return $command.Source }

    $vswhere = Join-Path ${env:ProgramFiles(x86)} 'Microsoft Visual Studio\Installer\vswhere.exe'
    if (Test-Path -LiteralPath $vswhere -PathType Leaf) {
        $candidate = & $vswhere -latest -products * -requires Microsoft.Component.MSBuild -find 'MSBuild\**\Bin\MSBuild.exe' |
            Select-Object -First 1
        if ($candidate -and (Test-Path -LiteralPath $candidate -PathType Leaf)) { return $candidate }
    }
    throw 'Visual Studio Build Tools with MSBuild and the .NET Framework 4.8 targeting pack are required.'
}

function Resolve-ISCC {
    $bundled = Join-Path $workspace 'build-assets\inno-setup\6.7.3\ISCC.exe'
    if (Test-Path -LiteralPath $bundled -PathType Leaf) { return $bundled }
    $scoopCurrent = Join-Path $env:USERPROFILE 'scoop\apps\inno-setup\current\ISCC.exe'
    if (Test-Path -LiteralPath $scoopCurrent -PathType Leaf) {
        return $scoopCurrent
    }
    $scoopVersioned = Get-ChildItem -Path (Join-Path $env:USERPROFILE 'scoop\apps\inno-setup\*\ISCC.exe') -File -ErrorAction SilentlyContinue |
        Select-Object -First 1 -ExpandProperty FullName
    if ($scoopVersioned) {
        return $scoopVersioned
    }
    $command = Get-Command iscc.exe -ErrorAction SilentlyContinue
    if ($command) {
        return $command.Source
    }
    foreach ($candidate in @(
        (Join-Path $env:LOCALAPPDATA 'Programs\Inno Setup 6\ISCC.exe'),
        (Join-Path ${env:ProgramFiles(x86)} 'Inno Setup 6\ISCC.exe'),
        (Join-Path $env:ProgramFiles 'Inno Setup 6\ISCC.exe')
    )) {
        if ($candidate -and (Test-Path -LiteralPath $candidate -PathType Leaf)) {
            return $candidate
        }
    }
    throw 'Inno Setup 6 (ISCC) is required to build the Windows installers.'
}

function ConvertTo-InnoDefinePath([string] $Path) {
    # ISCC /D values treat backslash as an escape, so \release would become a CR.
    return $Path.Replace('\', '/')
}

function Copy-ReleaseEntry([string] $SourceRoot, [string] $DestinationRoot, [string] $RelativePath) {
    $source = Join-Path $SourceRoot $RelativePath
    $destination = Join-Path $DestinationRoot $RelativePath
    if (-not (Test-Path -LiteralPath $source)) {
        throw "Release package input is missing: $source"
    }
    if (Test-Path -LiteralPath $source -PathType Container) {
        New-Item -ItemType Directory -Force -Path $destination | Out-Null
        foreach ($entry in Get-ChildItem -LiteralPath $source -Force) {
            Copy-Item -LiteralPath $entry.FullName -Destination (Join-Path $destination $entry.Name) -Recurse -Force
        }
        return
    }
    New-Item -ItemType Directory -Force -Path (Split-Path -Parent $destination) | Out-Null
    Copy-Item -LiteralPath $source -Destination $destination -Force
}

function New-ReleaseManifest([string] $Root, [string] $PackageName) {
    $manifestFiles = @(Get-ChildItem -LiteralPath $Root -Recurse -File | Where-Object { $_.Name -ne 'release-manifest.json' } | Sort-Object FullName)
    $rootPrefix = $Root.TrimEnd([IO.Path]::DirectorySeparatorChar) + [IO.Path]::DirectorySeparatorChar
    $manifest = [pscustomobject]@{
        schema_version = 1
        generated_utc = (Get-Date).ToUniversalTime().ToString('o')
        package_name = $PackageName
        product_version = $appVersion
        client_build = $clientBuild
        source_revision = (& git -C $workspace rev-parse HEAD | Out-String).Trim()
        source_dirty = -not [string]::IsNullOrWhiteSpace((& git -C $workspace status --porcelain --untracked-files=no | Out-String))
        files = @($manifestFiles | ForEach-Object {
            [pscustomobject]@{
                path = $_.FullName.Substring($rootPrefix.Length).Replace('\', '/')
                size = $_.Length
                sha256 = (Get-FileHash -LiteralPath $_.FullName -Algorithm SHA256).Hash.ToLowerInvariant()
            }
        })
    }
    $manifestPath = Join-Path $Root 'release-manifest.json'
    Write-ReleaseJson $manifestPath $manifest 5
    $writtenManifest = Get-Content -LiteralPath $manifestPath -Raw -Encoding UTF8 | ConvertFrom-Json
    if ($writtenManifest.package_name -ne $PackageName -or @($writtenManifest.files).Count -ne $manifestFiles.Count) {
        throw "Release manifest verification failed for package $PackageName"
    }
    return $manifestFiles.Count
}

function Set-ReleaseIniValues([string] $Path, [hashtable] $Values) {
	$encoding = [Text.Encoding]::GetEncoding(936)
	$text = [IO.File]::ReadAllText($Path, $encoding)
	foreach ($name in $Values.Keys) {
		$pattern = '(?m)^(' + [Regex]::Escape($name) + '=).*$'
		if (-not [Regex]::IsMatch($text, $pattern)) { throw "Expected key $name was not found in $Path" }
		$text = [Regex]::Replace($text, $pattern, ('${1}' + $Values[$name]))
	}
	[IO.File]::WriteAllText($Path, $text, $encoding)
}

function Set-ReleaseIniExactValue([string] $Path, [string] $Name, [string] $OldValue, [string] $NewValue) {
	$encoding = [Text.Encoding]::GetEncoding(936)
	$text = [IO.File]::ReadAllText($Path, $encoding)
	$pattern = '(?m)^(' + [Regex]::Escape($Name) + '=)' + [Regex]::Escape($OldValue) + '\r?$'
	if (-not [Regex]::IsMatch($text, $pattern)) { throw "Expected value $Name=$OldValue was not found in $Path" }
	$text = [Regex]::Replace($text, $pattern, ('${1}' + $NewValue))
	[IO.File]::WriteAllText($Path, $text, $encoding)
}

function Set-ReleaseClientFrameRate([string] $Path, [int] $FrameRate) {
	$encoding = [Text.Encoding]::GetEncoding(936)
	$text = [IO.File]::ReadAllText($Path, $encoding)
	$settingPattern = '(?mi)^([ \t]*limitfps[ \t]*=[ \t]*)[^\r\n]*'
	$matches = [Regex]::Matches($text, $settingPattern)
	if ($matches.Count -gt 1) {
		throw "Expected at most one limitfps setting in $Path, found $($matches.Count)"
	}
	if ($matches.Count -eq 1) {
		$text = [Regex]::Replace($text, $settingPattern, ('${1}' + $FrameRate))
	}
	else {
		$newline = if ($text.Contains("`r`n")) { "`r`n" } else { "`n" }
		$optionsPattern = '(?m)^\[options\][ \t]*\r?$'
		if (-not [Regex]::IsMatch($text, $optionsPattern)) {
			throw "Expected [options] section was not found in $Path"
		}
		$text = [Regex]::Replace($text, $optionsPattern, ('$0' + $newline + 'limitfps=' + $FrameRate), 1)
	}
	[IO.File]::WriteAllText($Path, $text, $encoding)
}

function Set-ReleaseClientTiming([string] $Path) {
	$encoding = [Text.Encoding]::GetEncoding(936)
	$text = [IO.File]::ReadAllText($Path, $encoding)
	$newline = if ($text.Contains("`r`n")) { "`r`n" } else { "`n" }
	$lines = $text -split "\r?\n"
	$output = New-Object System.Collections.Generic.List[string]
	$inTiming = $false
	$timingSeen = $false
	$clockWritten = $false
	foreach ($line in $lines) {
		if ($line -match '^\s*\[([^\]]+)\]\s*$') {
			if ($inTiming -and -not $clockWritten) {
				$output.Add('highResolutionClock=1')
				$clockWritten = $true
			}
			$inTiming = $matches[1] -ieq 'Timing'
			if ($inTiming) { $timingSeen = $true }
			$output.Add($line)
			continue
		}
		if ($inTiming) {
			# Fresh clients default to ordinary input. A player's explicit switch is saved by the login UI.
			if ($line -match '^\s*(local1024Enabled|localOperationHz|localOperationMode|localOperationPolicy|operationBudgetClasses|operationWaitTailUs)\s*=') { continue }
			if ($line -match '^\s*highResolutionClock\s*=') {
				if (-not $clockWritten) { $output.Add('highResolutionClock=1'); $clockWritten = $true }
				continue
			}
		}
		$output.Add($line)
	}
	if ($inTiming -and -not $clockWritten) { $output.Add('highResolutionClock=1'); $clockWritten = $true }
	if (-not $timingSeen) { $output.Add('[Timing]'); $output.Add('highResolutionClock=1') }
	[IO.File]::WriteAllText($Path, ($output -join $newline), $encoding)
}

function Disable-ReleaseDirtyRects([string] $Path) {
	$encoding = [Text.Encoding]::GetEncoding(936)
	$text = [IO.File]::ReadAllText($Path, $encoding)
	$pattern = '(?mi)^([ \t]*dirtyRect[ \t]*=[ \t]*)1([ \t]*\r?)$'
	$matches = [Regex]::Matches($text, $pattern)
	if ($matches.Count -ne 1) {
		throw "Expected exactly one dirtyRect = 1 setting in $Path, found $($matches.Count)"
	}
	$text = [Regex]::Replace($text, $pattern, '${1}0${2}', 1)
	[IO.File]::WriteAllText($Path, $text, $encoding)
}

function Add-ReleasePurpleCrystalBundle([string] $Path) {
	# Temporary storefront workaround until the catalog is server-driven.
	$encoding = [Text.Encoding]::GetEncoding(936)
	$text = [IO.File]::ReadAllText($Path, $encoding)
	if ([Regex]::IsMatch($text, '(?m)^\s*120057:\(')) { return }
	$pattern = '(?m)^(?<entry>[ \t]*20057:\(''forge'',\s*7,\s*''[^'']*'',\s*''[^'']*''\),?)(?:\r?\n|$)'
	$match = [Regex]::Match($text, $pattern)
	if (-not $match.Success) { throw "Purple crystal item 20057 was not found in $Path" }
	$newline = if ($text.Contains("`r`n")) { "`r`n" } else { "`n" }
	$entry = "`t120057:('forge', 7, '紫水晶[5个', '神奇的七色水晶石，用来锻造道具。大概率锻造出5极特效和紫色。'),"
	$replacement = $match.Groups['entry'].Value + $newline + $entry + $newline
	$text = $text.Remove($match.Index, $match.Length).Insert($match.Index, $replacement)
	[IO.File]::WriteAllText($Path, $text, $encoding)
}

function Resolve-LinuxCCompiler([string] $Architecture, [string] $Preferred, [string[]] $FallbackExecutables) {
	$gnuTarget = switch ($Architecture) {
		'amd64' { 'x86_64-linux-gnu' }
		'arm64' { 'aarch64-linux-gnu' }
		default { throw "Unsupported Linux architecture: $Architecture" }
	}
	if ($Preferred) {
		if (Test-Path -LiteralPath $Preferred -PathType Leaf) {
			return $Preferred
		}
		$first = ($Preferred.TrimStart('"') -split '\s+', 2)[0].TrimEnd('"')
		if (Get-Command $first -ErrorAction SilentlyContinue) {
			return $Preferred
		}
		throw "Linux $Architecture compiler is missing: $Preferred"
	}
	foreach ($candidate in $FallbackExecutables) {
		if ($candidate -and (Test-Path -LiteralPath $candidate -PathType Leaf)) {
			return $candidate
		}
	}
	$zig = Get-Command zig -ErrorAction SilentlyContinue
	if ($zig) {
		$zigPath = $zig.Source
		if ($zigPath -match '\\scoop\\shims\\zig\.exe$') {
			$scoopZig = Join-Path $env:USERPROFILE 'scoop\apps\zig\current\zig.exe'
			if (Test-Path -LiteralPath $scoopZig -PathType Leaf) {
				$zigPath = $scoopZig
			}
		}
		if ($zigPath -match '\s') {
			return '"' + $zigPath + '" cc -target ' + $gnuTarget
		}
		return "$zigPath cc -target $gnuTarget"
	}
	return $null
}

$ensureONNXRuntimeLinux = Join-Path $workspace 'scripts\ensure-onnxruntime-linux.ps1'
if (-not (Test-Path -LiteralPath $ensureONNXRuntimeLinux -PathType Leaf)) {
	throw "Linux ONNX Runtime dependency installer is missing: $ensureONNXRuntimeLinux"
}
if (-not $WindowsOnly) {
    & $ensureONNXRuntimeLinux
}

$required = @(
	(Join-Path $workspace 'build-assets\client-no-tp\Client.exe'),
	(Join-Path $workspace 'build-assets\client-no-tp\Client.tp-free.json'),
	(Join-Path $workspace 'build-assets\resource-cache\item-zips'),
	(Join-Path $workspace 'build-assets\resource-cache\pet-model-zips'),
	(Join-Path $workspace 'build-assets\resource-cache\original-pets\index.json'),
	(Join-Path $workspace 'internal\game\petcardassets\catalog.json'),
	(Join-Path $workspace 'internal\game\petcardassets\resources.zip'),
	(Join-Path $workspace 'build-assets\pytools'),
    (Join-Path $baselineClient 'Client.exe'),
    (Join-Path $workspace 'deployment\9yue15\runtime\client-patched\config\taskSys.pkg'),
    (Join-Path $workspace 'configs\server-directory-local-ui.json'),
    (Join-Path $workspace 'configs\adventure-rules.json'),
    (Join-Path $workspace 'configs\role-rules.json'),
    (Join-Path $workspace 'configs\starter-loadouts.json'),
    (Join-Path $workspace 'configs\break-egg-rewards.json'),
    (Join-Path $workspace 'configs\chat-filter.json'),
	(Join-Path $workspace 'configs\item-image-aliases.json'),
	(Join-Path $workspace 'configs\item-resource-manifest-overrides.json'),
	(Join-Path $workspace 'configs\item-resource-variant-preferences.json'),
    (Join-Path $workspace 'configs\network.json'),
	(Join-Path $workspace 'configs\models\qqtang-rule1.onnx'),
	(Join-Path $workspace 'configs\models\qqtang-rule1.onnx.json'),
	(Join-Path $workspace 'build-assets\onnxruntime\windows-amd64\onnxruntime.dll'),
	(Join-Path $workspace 'build-assets\onnxruntime\windows-amd64\onnxruntime_providers_shared.dll'),
	(Join-Path $workspace 'data\qqt_combine_recipes.json'),
    (Join-Path $workspace 'configs\sso-message-trace-stable.json'),
	(Join-Path $workspace 'deploy\windows\README.txt'),
	(Join-Path $workspace 'deploy\windows\README-server.txt'),
	(Join-Path $workspace 'deploy\windows\RELEASE.md')
	(Join-Path $workspace 'deploy\windows\start-server-windows.cmd')
	(Join-Path $workspace 'deploy\linux\start-server-linux-amd64.sh')
	(Join-Path $workspace 'deploy\linux\start-server-linux-arm64.sh')
	(Join-Path $workspace 'scripts\ensure-client-resource-aliases.ps1')
	(Join-Path $workspace 'scripts\qqt-practice-client-installer.iss')
	(Join-Path $workspace 'scripts\ChineseSimplified.isl')
	(Join-Path $workspace 'scripts\verify-player-client.py')
	(Join-Path $workspace 'cmd\qqt-tp-compat-dll\main.go')
	(Join-Path $workspace 'cmd\qqt-static-shop-server\main.go')
	(Join-Path $workspace 'cmd\qqt-static-multi-client\main.go')
	(Join-Path $workspace 'cmd\qqt-static-solo-boss-card\main.go')
	(Join-Path $workspace 'cmd\qqt-static-room-properties\main.go')
	(Join-Path $workspace 'cmd\qqt-static-start-rejection\main.go')
	(Join-Path $workspace 'cmd\qqt-static-start-team-gate\main.go')
	(Join-Path $workspace 'cmd\qqt-static-system-broadcast\main.go')
	(Join-Path $workspace 'cmd\qqt-static-staff-dissolve\main.go')
	(Join-Path $workspace 'cmd\qqt-static-staff-title\main.go')
	(Join-Path $workspace 'cmd\qqt-static-staff-room-entry\main.go')
	(Join-Path $workspace 'cmd\qqt-static-profile-persistence\main.go')
	(Join-Path $workspace 'scripts\patch-python23-item-registry.py')
	(Join-Path $workspace 'scripts\stage-expired-milk.py')
	(Join-Path $workspace 'scripts\stage-laxative-duration.py')
	(Join-Path $workspace 'scripts\stage-native-gold-bubble-hd.py')
	(Join-Path $workspace 'assets\art\native-gold-bubble\frame-0.png')
	(Join-Path $workspace 'assets\art\native-gold-bubble\frame-1.png')
	(Join-Path $workspace 'assets\art\native-gold-bubble\frame-3.png')
	(Join-Path $workspace 'scripts\authored_item_registry.py')
	(Join-Path $workspace 'scripts\reviewed_item_registry.py')
	(Join-Path $workspace 'scripts\stage-shop-icons.py')
	(Join-Path $workspace 'assets\shop-icon-frame\catalog.json')
	(Join-Path $workspace 'scripts\cosmetic_equipment_registry.py')
	(Join-Path $workspace 'internal\game\itemeffect\cosmetic_equipment.json')
	(Join-Path $workspace 'internal\game\authoreditems\legacy-text.json')
	(Join-Path $workspace 'scripts\rainbow_crystal_registry.py')
	(Join-Path $workspace 'scripts\jie_prince_registry.py')
	(Join-Path $workspace 'scripts\generate-avatarforge-effect-colors.py')
	(Join-Path $workspace 'scripts\generate-avatarforge-crystal-icon.py')
	(Join-Path $workspace 'scripts\sync-activity-scene-images.py')
	(Join-Path $workspace 'internal\game\authoreditems\catalog.json')
	(Join-Path $workspace 'cmd\qqt-authored-items\main.go')
	(Join-Path $workspace 'scripts\set-client-icon.ps1')
	(Join-Path $workspace 'scripts\set-client-publisher.py')
	(Join-Path $workspace 'scripts\stage-client-branding.py')
	(Join-Path $workspace 'scripts\stage-client-bulletin.py')
	(Join-Path $workspace 'assets\client-config\bulletin.ini')
	(Join-Path $workspace 'assets\client-config\playCG')
	(Join-Path $workspace 'scripts\patch-python23-shop-default.py')
	(Join-Path $workspace 'cmd\qqt-static-avatar-forge\main.go')
	(Join-Path $workspace 'cmd\qqt-static-platform-effects\main.go')
	(Join-Path $workspace 'cmd\qqt-static-frame-rate\main.go')
	(Join-Path $workspace 'cmd\qqt-static-settlement-wallet\main.go')
	(Join-Path $workspace 'cmd\qqt-item-resources\main.go')
	(Join-Path $workspace 'cmd\qqt-pet-resources\main.go')
	(Join-Path $workspace 'cmd\qqt-launcher-wpf\QQTang.Launcher.sln')
	(Join-Path $workspace 'cmd\qqt-launcher-wpf\Server\QQTang.ServerLauncher.csproj')
	(Join-Path $workspace 'cmd\qqt-launcher-wpf\Client\QQTang.ClientLauncher.csproj')
	(Join-Path $workspace 'cmd\qqt-launcher-wpf\Client\Assets\client-background.png')
	(Join-Path $workspace 'cmd\qqt-launcher-wpf\Client\Assets\client-brand.png')
	(Join-Path $workspace 'cmd\qqt-launcher-winforms\QQTang.ico')
	(Join-Path $workspace 'cmd\qqt-launcher-winforms\QQTang-Launcher.exe.manifest')
	(Join-Path $workspace 'build-assets\installer\欢聚一堂.ico')
	(Join-Path $workspace 'build-assets\installer\welcome.png')
	(Join-Path $workspace 'build-assets\installer\许可.txt')
)
if (-not $WindowsOnly) {
    $required += @(
        (Join-Path $workspace 'build-assets\onnxruntime\linux-amd64\libonnxruntime.so.1.29.0'),
        (Join-Path $workspace 'build-assets\onnxruntime\linux-amd64\libonnxruntime_providers_shared.so'),
        (Join-Path $workspace 'build-assets\onnxruntime\linux-arm64\libonnxruntime.so.1.29.0'),
        (Join-Path $workspace 'build-assets\onnxruntime\linux-arm64\libonnxruntime_providers_shared.so')
    )
}
foreach ($path in $required) {
    if (-not (Test-Path -LiteralPath $path)) { throw "Release dependency is missing: $path" }
}

if (Test-Path -LiteralPath $target) {
    # $target was resolved and verified above to be a child of workspace\release.
    Remove-Item -LiteralPath $target -Recurse -Force
}
$directories = @(
    $target,
    (Join-Path $target 'configs'),
	(Join-Path $target 'data'),
    (Join-Path $target 'scripts'),
    (Join-Path $target 'runtime\bin'),
    (Join-Path $target 'runtime\client-patched'),
    (Join-Path $target 'runtime\data'),
    (Join-Path $target 'runtime\logs'),
    (Join-Path $target 'runtime\patches')
)
New-Item -ItemType Directory -Force -Path $directories | Out-Null

# Build only from immutable/reproducible inputs. The live development client is
# never read: original files come from the verified baseline, expanded assets
# come from the independent resource cache, and every patch is applied below.
$targetClient = Join-Path $target 'runtime\client-patched'
Copy-Item -Path (Join-Path $baselineClient '*') -Destination $targetClient -Recurse -Force
Get-ChildItem -LiteralPath $targetClient -Recurse -Force -File | ForEach-Object { $_.IsReadOnly = $false }
Copy-Item -LiteralPath (Join-Path $workspace 'assets\client-config\playCG') -Destination (Join-Path $targetClient 'playCG') -Force
# Use the maintained task definitions for both client and server packages.
Copy-Item -LiteralPath (Join-Path $workspace 'deployment\9yue15\runtime\client-patched\config\taskSys.pkg') `
    -Destination (Join-Path $targetClient 'config\taskSys.pkg') -Force
$sourcePlaceholder = Join-Path $targetClient 'README.md'
if (Test-Path -LiteralPath $sourcePlaceholder -PathType Leaf) {
	Remove-Item -LiteralPath $sourcePlaceholder -Force
}
Add-ReleasePurpleCrystalBundle (Join-Path $targetClient 'object\commodityCFG.py')
Copy-Item -LiteralPath (Join-Path $workspace 'build-assets\client-no-tp\Client.exe') -Destination (Join-Path $targetClient 'Client.exe') -Force
Copy-Item -LiteralPath (Join-Path $workspace 'build-assets\client-no-tp\Client.tp-free.json') -Destination (Join-Path $targetClient 'Client.tp-free.json') -Force
Copy-Item -LiteralPath (Join-Path $workspace 'assets\jie-prince-boss\object') -Destination $targetClient -Recurse -Force
Copy-Item -LiteralPath (Join-Path $workspace 'assets\jie-prince-boss-dark\object') -Destination $targetClient -Recurse -Force
Copy-Item -LiteralPath (Join-Path $workspace 'assets\golden-prince-boss\object') -Destination $targetClient -Recurse -Force
Copy-Item -LiteralPath (Join-Path $workspace 'assets\little-shrimp-role\object') -Destination $targetClient -Recurse -Force
Copy-Item -LiteralPath (Join-Path $workspace 'assets\client-ui\object\ui\blastwave') -Destination (Join-Path $targetClient 'object\ui') -Recurse -Force
Set-ReleaseClientFrameRate (Join-Path $targetClient 'config\GameCFG.ini') 256
Set-ReleaseClientTiming (Join-Path $targetClient 'config\GameCFG.ini')
Disable-ReleaseDirtyRects (Join-Path $targetClient 'config\GFX.ini')

# The baseline client ships a trimmed four-category avatarforge.ini.  Overlay the
# full six-category forge catalogue (matching qqtang-main) so every equipment
# type can be forged.  The canonical file lives in assets/client-config and is
# copied after the baseline so a rebuild never loses it.
Copy-Item -LiteralPath (Join-Path $workspace 'assets\client-config\avatarforge.ini') `
    -Destination (Join-Path $targetClient 'config\avatarforge.ini') -Force

$dirConfig = Join-Path $targetClient 'DirCfg.ini'
$p2pConfig = Join-Path $targetClient 'p2psvrInfo.ini'
$caConfig = Join-Path $targetClient 'caserver.ini'
$webConfig = Join-Path $targetClient 'webserver.ini'
Set-ReleaseIniValues $dirConfig @{ DirIP = $clientIPv4 }
Set-ReleaseIniExactValue $dirConfig 'DirPort' '80' '18080'
Set-ReleaseIniExactValue $dirConfig 'DirPort' '8000' '18000'
Set-ReleaseIniExactValue $dirConfig 'DirPort' '443' '18443'
Set-ReleaseIniValues $p2pConfig @{ tcpip = $clientIPv4; udpip = $clientIPv4; stunip = $clientIPv4 }
Set-ReleaseIniExactValue $p2pConfig 'tcpport' '443' '18443'
Set-ReleaseIniExactValue $p2pConfig 'udpport' '8000' '18000'
Set-ReleaseIniExactValue $p2pConfig 'stunport' '8000' '18000'
Set-ReleaseIniValues $caConfig @{ dn = 'localhost'; ip = $clientIPv4; ip2 = $clientIPv4 }
Set-ReleaseIniExactValue $caConfig 'port' '80' '18080'
Set-ReleaseIniExactValue $caConfig 'port2' '7000' '17000'
Set-ReleaseIniValues $webConfig @{ dn = 'localhost'; ip = $clientIPv4; ip2 = $clientIPv4 }
Set-ReleaseIniExactValue $webConfig 'port' '80' '18080'
Set-ReleaseIniExactValue $webConfig 'port2' '8080' '18080'

# The reconstructed Client.exe has a normal import table and never enters the
# legacy TP bootstrap. Do not distribute the dormant protection executable,
# user-mode modules, helper, or kernel driver.
foreach ($name in @('ClientBase.dll', 'TerSafe.dll', 'TenSLX.dll', 'TP3Helper.exe', 'TesSafe.sys')) {
    Remove-Item -LiteralPath (Join-Path $targetClient $name) -Force -ErrorAction SilentlyContinue
}
Get-ChildItem -LiteralPath $targetClient -File -Filter 'Client.no-tp.experimental*.exe' -ErrorAction SilentlyContinue |
    Remove-Item -Force
$preferredGoPath = if ($env:QQTANG_GO) {
    $env:QQTANG_GO
}
else {
    Join-Path (Split-Path (Split-Path $workspace)) 'go1.26.7\bin\go.exe'
}
$go = if (Test-Path -LiteralPath $preferredGoPath -PathType Leaf) {
    Get-Command $preferredGoPath -ErrorAction Stop
}
else {
    Get-Command go -ErrorAction Stop
}
$portableWindowsGCC = Join-Path (Split-Path $workspace -Parent) 'mingw64\bin\gcc.exe'
$gcc = if ($env:QQTANG_WINDOWS_AMD64_CC -and (Test-Path -LiteralPath $env:QQTANG_WINDOWS_AMD64_CC -PathType Leaf)) {
    Get-Command $env:QQTANG_WINDOWS_AMD64_CC -ErrorAction Stop
}
elseif (Test-Path -LiteralPath $portableWindowsGCC -PathType Leaf) {
    Get-Command $portableWindowsGCC -ErrorAction Stop
}
else {
    Get-Command gcc -ErrorAction SilentlyContinue
}
if (-not $gcc) {
    $wingetRoot = Join-Path $env:LOCALAPPDATA 'Microsoft\WinGet\Packages'
    $gccPath = Get-ChildItem -Path (Join-Path $wingetRoot 'BrechtSanders.WinLibs.POSIX.UCRT_*\mingw64\bin\gcc.exe') -File -ErrorAction SilentlyContinue |
        Select-Object -First 1 -ExpandProperty FullName
    if ($gccPath) { $gcc = Get-Command $gccPath -ErrorAction Stop }
}
if (-not $gcc) { throw 'ONNX Runtime release build requires a Windows amd64 GCC toolchain for CGO.' }
$python = Get-Command python -ErrorAction SilentlyContinue
if (-not $python) {
	$python = Get-Command python3 -ErrorAction SilentlyContinue
}
if (-not $python) {
	throw 'Release build requires Python 3.10 or newer on PATH as python or python3.'
}
$buildInputArguments = @((Join-Path $workspace 'scripts\verify-build-inputs.py'))
if ($HDAssetRoot) { $buildInputArguments += @('--hd-asset-root', $HDAssetRoot) }
& $python.Source @buildInputArguments
if ($LASTEXITCODE -ne 0) { throw 'Pinned release input verification failed.' }
$roleProfileStage = Join-Path $workspace 'scripts\stage-role-combat-profiles.py'
$roleProfileTools = Join-Path $workspace 'build-assets\pytools'
& $python.Source $roleProfileStage $targetClient --pytools $roleProfileTools
if ($LASTEXITCODE -ne 0) { throw 'Role combat profile staging failed.' }
# Reproduce the reviewed ordinary MFC derivative from the pinned retail input.
# Keep its receipt with this release; never import a DLL from an installed game.
$mfcDerivative = Join-Path $safeBuildTemp ('mfc-udp-' + [Guid]::NewGuid().ToString('N'))
& $python.Source (Join-Path $workspace 'scripts\patch-mfc-udp-empty-dispatch.py') --input (Join-Path $targetClient 'mfc42.dll') --output-directory $mfcDerivative
if ($LASTEXITCODE -ne 0) { throw 'Reviewed MFC UDP derivative generation failed.' }
Copy-Item -LiteralPath (Join-Path $mfcDerivative 'MFC42.DLL') -Destination (Join-Path $targetClient 'mfc42.dll') -Force
Copy-Item -LiteralPath (Join-Path $mfcDerivative 'derivative.json') -Destination (Join-Path $target 'runtime\patches\mfc-udp-derivative.json') -Force
$goCache = if ($env:GOCACHE) { $env:GOCACHE } else { Join-Path $workspace '.cache\go-build' }
New-Item -ItemType Directory -Force -Path $goCache | Out-Null
$env:GOCACHE = $goCache
Push-Location $workspace
try {
	# These tools embed the authored pet packs and are large executables. On
	# Windows, go run can fail while deleting its temporary executable even
	# after the tool succeeds (for example while a file scanner holds it).
	# Build once into this batch's temp directory and run the binaries directly.
	$petToolDirectory = Join-Path $safeBuildTemp ('pet-resource-tools-' + [Guid]::NewGuid().ToString('N'))
	New-Item -ItemType Directory -Force -Path $petToolDirectory | Out-Null
	$petTools = @{}
	foreach ($toolName in @('qqt-custom-pets', 'qqt-pet-resources', 'qqt-pet-card-art', 'qqt-authored-items')) {
		$toolPath = Join-Path $petToolDirectory ($toolName + '.exe')
		& $go.Source build @releaseGoBuildArguments -o $toolPath ('./cmd/' + $toolName)
		if ($LASTEXITCODE -ne 0) { throw "Pet resource tool build failed: $toolName" }
		$petTools[$toolName] = $toolPath
	}
	& $python.Source (Join-Path $workspace 'scripts\install-lost-forest.py') --client-root $targetClient
	if ($LASTEXITCODE -ne 0) { throw "Lost Forest resource integration exited with $LASTEXITCODE" }
	& $python.Source (Join-Path $workspace 'scripts\install-contests.py') --client-root $targetClient
	if ($LASTEXITCODE -ne 0) { throw "Event battlefield integration exited with $LASTEXITCODE" }
	& $python.Source (Join-Path $workspace 'scripts\stage-shop-icons.py') --client-root $targetClient
	if ($LASTEXITCODE -ne 0) { throw 'Reviewed source shop icon installation failed.' }
	& $python.Source (Join-Path $workspace 'scripts\stage-shop-icons.py') --client-root $targetClient --check
	if ($LASTEXITCODE -ne 0) { throw 'Reviewed source shop icon verification failed.' }
	& $petTools['qqt-custom-pets'] -client-root $targetClient
	if ($LASTEXITCODE -ne 0) { throw 'Hellfire Dragon resource integration failed.' }
	& $petTools['qqt-authored-items'] -client-root $targetClient
	if ($LASTEXITCODE -ne 0) { throw 'GM-only 1.3 item integration failed.' }
	# Weekly backgrounds 32810/32811 reuse the original bg7/bg9 artwork. The
	# reviewed item-registry patch verifies those files by hash, so stage the
	# versioned bg ZIPs first. The full item-resource restoration below still
	# runs and remains the final missing/partial/unmapped gate; nothing here
	# bypasses or weakens the reviewed artwork hash checks.
	$weeklyPrestageIndex = Join-Path $target 'runtime\patches\weekly-background-prestage.json'
	$weeklyPrestageReport = Join-Path $target 'runtime\patches\weekly-background-prestage.md'
	$weeklyPrestageDownloadLog = Join-Path $target 'runtime\patches\weekly-background-prestage-downloads.json'
	& $go.Source run ./cmd/qqt-item-resources `
		-client-root $targetClient `
		-cache-root (Join-Path $workspace 'build-assets\resource-cache\item-zips') `
		-json $weeklyPrestageIndex `
		-report $weeklyPrestageReport `
		-download-log $weeklyPrestageDownloadLog `
		-manifest-overrides (Join-Path $workspace 'configs\item-resource-manifest-overrides.json') `
		-variant-preferences (Join-Path $workspace 'configs\item-resource-variant-preferences.json') `
		-categories bg `
		-install
	if ($LASTEXITCODE -ne 0) { throw "Weekly background artwork pre-install exited with $LASTEXITCODE" }
	# 先补充远程分支新增的宠物卡商品注册，再恢复宠物模型资源。
	& $python.Source (Join-Path $workspace 'scripts\patch-python23-item-registry.py') --client-root $targetClient --xdis-root (Join-Path $workspace 'build-assets\pytools')
	if ($LASTEXITCODE -ne 0) { throw "Python 2.3 item-registry patch exited with $LASTEXITCODE" }
	& $python.Source (Join-Path $workspace 'scripts\patch-python23-item-registry.py') --check --client-root $targetClient --xdis-root (Join-Path $workspace 'build-assets\pytools')
	if ($LASTEXITCODE -ne 0) { throw "Python 2.3 item-registry verification exited with $LASTEXITCODE" }
	$itemResourceIndex = Join-Path $target 'runtime\patches\item-resource-index.json'
	$itemResourceReport = Join-Path $target 'runtime\patches\item-resource-restoration.md'
	$itemResourceDownloadLog = Join-Path $target 'runtime\patches\item-resource-download-results.json'
	& $go.Source run ./cmd/qqt-item-resources `
		-client-root $targetClient `
		-cache-root (Join-Path $workspace 'build-assets\resource-cache\item-zips') `
		-json $itemResourceIndex `
		-report $itemResourceReport `
		-download-log $itemResourceDownloadLog `
		-manifest-overrides (Join-Path $workspace 'configs\item-resource-manifest-overrides.json') `
		-variant-preferences (Join-Path $workspace 'configs\item-resource-variant-preferences.json') `
		-install
	if ($LASTEXITCODE -ne 0) { throw "Official item resource restoration exited with $LASTEXITCODE" }
	$itemResourceEvidence = Get-Content -Raw -Encoding UTF8 -LiteralPath $itemResourceIndex | ConvertFrom-Json
	foreach ($incompleteState in @('missing', 'partial', 'unmapped')) {
		$count = [int]($itemResourceEvidence.summary.resource_status_counts.$incompleteState)
		if ($count -ne 0) { throw "Official item resource restoration left $count resources in state $incompleteState" }
	}

	$petResourceReport = Join-Path $target 'runtime\patches\pet-resource-restoration.json'
	& $petTools['qqt-pet-resources'] `
		-client-root $targetClient `
		-cache-root (Join-Path $workspace 'build-assets\resource-cache\pet-model-zips') `
		-json $petResourceReport `
		-install
	if ($LASTEXITCODE -ne 0) { throw "Official pet resource restoration exited with $LASTEXITCODE" }
	$petResourceEvidence = Get-Content -Raw -Encoding UTF8 -LiteralPath $petResourceReport | ConvertFrom-Json
	$failedPetResources = @($petResourceEvidence.results | Where-Object {
		$_.error -or $_.download_state -eq 'missing' -or $_.install_state -notin @('installed', 'existing')
	})
	if ($failedPetResources.Count -ne 0) {
		throw "Official pet resource restoration left $($failedPetResources.Count) incomplete models"
	}
	# Register the final portrait IDs before generating Commodity.ini. The
	# portrait files are installed after the final custom-pet resource pass.
	& $python.Source (Join-Path $workspace 'scripts\patch-python23-item-registry.py') --client-root $targetClient --xdis-root (Join-Path $workspace 'build-assets\pytools') --pet-card-icons
	if ($LASTEXITCODE -ne 0) { throw 'Pet-card portrait registry update failed.' }
	& $python.Source (Join-Path $workspace 'scripts\patch-python23-item-registry.py') --client-root $targetClient --xdis-root (Join-Path $workspace 'build-assets\pytools') --pet-card-icons --check
	if ($LASTEXITCODE -ne 0) { throw 'Pet-card portrait registry verification failed.' }

	# 应用商城界面改动：默认进入糖币专区，并隐藏 Q 币入口、充值、紫钻和推荐栏目。
	$shopPyc = Join-Path $targetClient 'res\uiRes\uiShop.pyc'
	$shopPatch = Join-Path $workspace 'scripts\patch-python23-shop-default.py'
	& $python.Source $shopPatch `
		--pyc $shopPyc `
		--main-pyc (Join-Path $targetClient 'res\uiRes\uiMain.pyc') `
		--xdis-root (Join-Path $workspace 'build-assets\pytools') `
		--no-backup
	if ($LASTEXITCODE -ne 0) { throw "Python 2.3 shop UI patch exited with $LASTEXITCODE" }
	& $python.Source $shopPatch `
		--check `
		--pyc $shopPyc `
		--main-pyc (Join-Path $targetClient 'res\uiRes\uiMain.pyc') `
		--xdis-root (Join-Path $workspace 'build-assets\pytools') `
		--no-backup
	if ($LASTEXITCODE -ne 0) { throw "Python 2.3 shop UI verification exited with $LASTEXITCODE" }

	& (Join-Path $workspace 'scripts\ensure-client-resource-aliases.ps1') -ClientRoot $targetClient

	$soloBossPatchReport = Join-Path $target 'runtime\patches\qqtsection-solo-boss-card.json'
	& $go.Source run ./cmd/qqt-static-solo-boss-card -client-root $targetClient -out $soloBossPatchReport
	if ($LASTEXITCODE -ne 0) { throw "QQTSection static single-player Boss-card patch exited with $LASTEXITCODE" }
	& $go.Source run ./cmd/qqt-static-solo-boss-card -check -client-root $targetClient
	if ($LASTEXITCODE -ne 0) { throw "QQTSection static single-player Boss-card verification exited with $LASTEXITCODE" }
	if ($PlayerFeatures) {
		& $python.Source (Join-Path $workspace 'scripts\build-native-login-assets.py') $targetClient
		if ($LASTEXITCODE -ne 0) { throw 'Native login artwork conversion failed.' }
		& $python.Source (Join-Path $workspace 'scripts\build-login-panel.py') (Join-Path $targetClient 'object\ui\login\qqt_panel_hd.bgra')
		if ($LASTEXITCODE -ne 0) { throw 'Native login panel generation failed.' }
		# Ship the maintained announcement cache and its matching native chrome.
		# These assets are not generated by either login artwork builder.
		foreach ($noticeName in @('qqt_login_notice.txt', 'qqt_login_notice_panel.bgra', 'qqt_login_notice_thumb.bgra')) {
			Copy-Item -LiteralPath (Join-Path $workspace ('assets\client-config\object\ui\login\' + $noticeName)) `
				-Destination (Join-Path $targetClient ('object\ui\login\' + $noticeName)) -Force
		}
		$balanceAssetScript = Join-Path $workspace 'scripts\build-client-balance-assets.py'
		$petDropSource = Join-Path $workspace 'assets\client-config\original-pet-egg\item28001_stand.img'
		& $python.Source $balanceAssetScript $targetClient --pet-source $petDropSource
		if ($LASTEXITCODE -ne 0) { throw 'Client balance artwork conversion failed.' }
		& $python.Source $balanceAssetScript $targetClient --pet-source $petDropSource --check
		if ($LASTEXITCODE -ne 0) { throw 'Client balance artwork verification failed.' }
		$petBorderSource = Join-Path $workspace 'assets\client-ui\object\ui\pet'
		# The archived pet art lives inside object.pkg, so this loose directory may
		# not exist yet. Create it first; otherwise Copy-Item names the first border
		# file "pet" (and overwrites it per colour) instead of writing four files.
		$petBorderDirectory = Join-Path $targetClient 'object\ui\pet'
		if (Test-Path -LiteralPath $petBorderDirectory) {
			$petBorderItem = Get-Item -LiteralPath $petBorderDirectory -Force
			if (-not $petBorderItem.PSIsContainer -or
				($petBorderItem.Attributes -band [IO.FileAttributes]::ReparsePoint)) {
				throw "Pet border destination is not a plain directory: $petBorderDirectory"
			}
		}
		New-Item -ItemType Directory -Force -Path $petBorderDirectory | Out-Null
		foreach ($color in @('blue', 'black', 'orange', 'red')) {
			Copy-Item -LiteralPath (Join-Path $petBorderSource "qqt_pet_border_$color.img") `
				-Destination (Join-Path $petBorderDirectory "qqt_pet_border_$color.img") -ErrorAction Stop
		}
		$uiDirectory = Join-Path $targetClient 'res\uiRes'
		$pythonTools = Join-Path $workspace 'build-assets\pytools'
		& $python.Source (Join-Path $workspace 'scripts\patch-python23-account-privacy.py') $uiDirectory --pytools $pythonTools
		if ($LASTEXITCODE -ne 0) { throw 'Account privacy patch failed.' }
		& $python.Source (Join-Path $workspace 'scripts\patch-python23-account-privacy.py') $uiDirectory --pytools $pythonTools --check
		if ($LASTEXITCODE -ne 0) { throw 'Account privacy verification failed.' }
		& $python.Source (Join-Path $workspace 'scripts\patch-python23-room-history.py') (Join-Path $uiDirectory 'uiRoom.pyc') --pytools $pythonTools
		if ($LASTEXITCODE -ne 0) { throw 'Room chat history patch failed.' }
		& $python.Source (Join-Path $workspace 'scripts\patch-python23-room-history.py') (Join-Path $uiDirectory 'uiRoom.pyc') --pytools $pythonTools --check
		if ($LASTEXITCODE -ne 0) { throw 'Room chat history verification failed.' }
		& $python.Source (Join-Path $workspace 'scripts\patch-python23-feature-ui.py') $uiDirectory --pytools $pythonTools
		if ($LASTEXITCODE -ne 0) { throw 'Player feature UI patch failed.' }
		& $python.Source (Join-Path $workspace 'scripts\patch-python23-feature-ui.py') $uiDirectory --pytools $pythonTools --check
		if ($LASTEXITCODE -ne 0) { throw 'Player feature UI verification failed.' }
		$scaleBuild = Join-Path $workspace 'build\qqt-scale'
		& (Join-Path $workspace 'scripts\build-client-scale.ps1') -OutputDirectory $scaleBuild -Python $python.Source
		& (Join-Path $workspace 'scripts\build-client-scale.ps1') -OutputDirectory $scaleBuild -Python $python.Source -Bridge
		Copy-Item -LiteralPath (Join-Path $scaleBuild 'qqtrender.pyd') -Destination (Join-Path $targetClient 'qqtrender.pyd') -Force
		$featureBuild = Join-Path $workspace 'build\qqt-features'
		& $python.Source (Join-Path $workspace 'scripts\audit-real-secondary-route-hooks.py') (Join-Path $targetClient 'Client.exe')
		if ($LASTEXITCODE -ne 0) { throw 'Real-secondary route hook verification failed.' }
		& (Join-Path $workspace 'scripts\build-client-features.ps1') -OutputDirectory $featureBuild -Variant predictor -SecurityEffectTest:$SecurityEffectTest
		Copy-Item -LiteralPath (Join-Path $featureBuild 'qqtfeatures.pyd') -Destination (Join-Path $targetClient 'qqtfeatures.pyd') -Force
		& $go.Source build @releaseGoBuildArguments -o (Join-Path $targetClient 'qqt-practice-rules.exe') ./cmd/qqt-practice-rules
		if ($LASTEXITCODE -ne 0) { throw 'Offline practice rule helper build failed.' }
		$compiledModuleProof = [ordered]@{}
		foreach ($moduleName in @('d3d8.dll', 'qqtrender.pyd', 'qqtfeatures.pyd', 'qqt-practice-rules.exe')) {
			$modulePath = if ($moduleName -eq 'd3d8.dll') { Join-Path $scaleBuild $moduleName } else { Join-Path $targetClient $moduleName }
			$compiledModuleProof[$moduleName] = [ordered]@{
				size = (Get-Item -LiteralPath $modulePath).Length
				sha256 = (Get-FileHash -LiteralPath $modulePath -Algorithm SHA256).Hash.ToLowerInvariant()
			}
		}
		$compiledModuleProofPath = Join-Path $safeBuildTemp 'compiled-client-modules.json'
		Write-ReleaseJson $compiledModuleProofPath $compiledModuleProof 5
	}
	$soloBossPatchEvidence = Get-Content -Raw -Encoding UTF8 -LiteralPath $soloBossPatchReport | ConvertFrom-Json
	$soloBossPatchEvidence.client_root = 'runtime/client-patched'
	$soloBossPatchEvidence.dll_path = 'runtime/client-patched/QQTSection.dll'
	Write-ReleaseJson $soloBossPatchReport $soloBossPatchEvidence 5
	$roomPropertiesPatchReport = Join-Path $target 'runtime\patches\qqtsection-room-properties.json'
	& $go.Source run ./cmd/qqt-static-room-properties -file (Join-Path $targetClient 'QQTSection.dll') -out $roomPropertiesPatchReport
	if ($LASTEXITCODE -ne 0) { throw "QQTSection static room-properties patch exited with $LASTEXITCODE" }
	& $go.Source run ./cmd/qqt-static-room-properties -check -file (Join-Path $targetClient 'QQTSection.dll')
	if ($LASTEXITCODE -ne 0) { throw "QQTSection static room-properties verification exited with $LASTEXITCODE" }
	$roomPropertiesPatchEvidence = Get-Content -Raw -Encoding UTF8 -LiteralPath $roomPropertiesPatchReport | ConvertFrom-Json
	$roomPropertiesPatchEvidence.path = 'runtime/client-patched/QQTSection.dll'
	Write-ReleaseJson $roomPropertiesPatchReport $roomPropertiesPatchEvidence 5
	$startRejectionPatchReport = Join-Path $target 'runtime\patches\qqtsection-start-rejection-prompt.json'
	& $go.Source run ./cmd/qqt-static-start-rejection -file (Join-Path $targetClient 'QQTSection.dll') -out $startRejectionPatchReport
	if ($LASTEXITCODE -ne 0) { throw "QQTSection static start-rejection prompt patch exited with $LASTEXITCODE" }
	& $go.Source run ./cmd/qqt-static-start-rejection -check -file (Join-Path $targetClient 'QQTSection.dll')
	if ($LASTEXITCODE -ne 0) { throw "QQTSection static start-rejection prompt verification exited with $LASTEXITCODE" }
	$startRejectionPatchEvidence = Get-Content -Raw -Encoding UTF8 -LiteralPath $startRejectionPatchReport | ConvertFrom-Json
	$startRejectionPatchEvidence.path = 'runtime/client-patched/QQTSection.dll'
	Write-ReleaseJson $startRejectionPatchReport $startRejectionPatchEvidence 5
	$startTeamGatePatchReport = Join-Path $target 'runtime\patches\qqtsection-start-team-gate.json'
	& $go.Source run ./cmd/qqt-static-start-team-gate -file (Join-Path $targetClient 'QQTSection.dll') -out $startTeamGatePatchReport
	if ($LASTEXITCODE -ne 0) { throw "QQTSection static start-team gate patch exited with $LASTEXITCODE" }
	& $go.Source run ./cmd/qqt-static-start-team-gate -check -file (Join-Path $targetClient 'QQTSection.dll')
	if ($LASTEXITCODE -ne 0) { throw "QQTSection static start-team gate verification exited with $LASTEXITCODE" }
	$startTeamGatePatchEvidence = Get-Content -Raw -Encoding UTF8 -LiteralPath $startTeamGatePatchReport | ConvertFrom-Json
	$startTeamGatePatchEvidence.path = 'runtime/client-patched/QQTSection.dll'
	Write-ReleaseJson $startTeamGatePatchReport $startTeamGatePatchEvidence 5
	$systemBroadcastPatchReport = Join-Path $target 'runtime\patches\qqtsection-system-broadcast.json'
	& $go.Source run ./cmd/qqt-static-system-broadcast -file (Join-Path $targetClient 'QQTSection.dll') -out $systemBroadcastPatchReport
	if ($LASTEXITCODE -ne 0) { throw "QQTSection static system-broadcast patch exited with $LASTEXITCODE" }
	& $go.Source run ./cmd/qqt-static-system-broadcast -check -file (Join-Path $targetClient 'QQTSection.dll')
	if ($LASTEXITCODE -ne 0) { throw "QQTSection static system-broadcast verification exited with $LASTEXITCODE" }
	$systemBroadcastPatchEvidence = Get-Content -Raw -Encoding UTF8 -LiteralPath $systemBroadcastPatchReport | ConvertFrom-Json
	$systemBroadcastPatchEvidence.path = 'runtime/client-patched/QQTSection.dll'
	Write-ReleaseJson $systemBroadcastPatchReport $systemBroadcastPatchEvidence 5
	$staffDissolvePatchReport = Join-Path $target 'runtime\patches\qqtsection-staff-dissolve-command.json'
	& $go.Source run ./cmd/qqt-static-staff-dissolve -file (Join-Path $targetClient 'QQTSection.dll') -out $staffDissolvePatchReport
	if ($LASTEXITCODE -ne 0) { throw "QQTSection static staff-dissolve command patch exited with $LASTEXITCODE" }
	& $go.Source run ./cmd/qqt-static-staff-dissolve -check -file (Join-Path $targetClient 'QQTSection.dll')
	if ($LASTEXITCODE -ne 0) { throw "QQTSection static staff-dissolve command verification exited with $LASTEXITCODE" }
	$staffDissolvePatchEvidence = Get-Content -Raw -Encoding UTF8 -LiteralPath $staffDissolvePatchReport | ConvertFrom-Json
	$staffDissolvePatchEvidence.path = 'runtime/client-patched/QQTSection.dll'
	Write-ReleaseJson $staffDissolvePatchReport $staffDissolvePatchEvidence 5
	$staffTitlePatchReport = Join-Path $target 'runtime\patches\qqtsection-staff-title-format.json'
	& $go.Source run ./cmd/qqt-static-staff-title -file (Join-Path $targetClient 'QQTSection.dll') -out $staffTitlePatchReport
	if ($LASTEXITCODE -ne 0) { throw "QQTSection static staff-title format patch exited with $LASTEXITCODE" }
	& $go.Source run ./cmd/qqt-static-staff-title -check -file (Join-Path $targetClient 'QQTSection.dll')
	if ($LASTEXITCODE -ne 0) { throw "QQTSection static staff-title format verification exited with $LASTEXITCODE" }
	$staffTitlePatchEvidence = Get-Content -Raw -Encoding UTF8 -LiteralPath $staffTitlePatchReport | ConvertFrom-Json
	$staffTitlePatchEvidence.path = 'runtime/client-patched/QQTSection.dll'
	Write-ReleaseJson $staffTitlePatchReport $staffTitlePatchEvidence 5
	$staffRoomEntryPatchReport = Join-Path $target 'runtime\patches\qqtsection-staff-room-entry.json'
	& $go.Source run ./cmd/qqt-static-staff-room-entry -file (Join-Path $targetClient 'QQTSection.dll') -out $staffRoomEntryPatchReport
	if ($LASTEXITCODE -ne 0) { throw "QQTSection static staff room-entry patch exited with $LASTEXITCODE" }
	& $go.Source run ./cmd/qqt-static-staff-room-entry -check -file (Join-Path $targetClient 'QQTSection.dll')
	if ($LASTEXITCODE -ne 0) { throw "QQTSection static staff room-entry verification exited with $LASTEXITCODE" }
	$staffRoomEntryPatchEvidence = Get-Content -Raw -Encoding UTF8 -LiteralPath $staffRoomEntryPatchReport | ConvertFrom-Json
	$staffRoomEntryPatchEvidence.path = 'runtime/client-patched/QQTSection.dll'
	Write-ReleaseJson $staffRoomEntryPatchReport $staffRoomEntryPatchEvidence 5
	$profilePersistencePatchReport = Join-Path $target 'runtime\patches\qqtmodules-profile-persistence.json'
	& $go.Source run ./cmd/qqt-static-profile-persistence -file (Join-Path $targetClient 'QQTModules.dll') -out $profilePersistencePatchReport
	if ($LASTEXITCODE -ne 0) { throw "QQTModules static profile-persistence patch exited with $LASTEXITCODE" }
	& $go.Source run ./cmd/qqt-static-profile-persistence -check -file (Join-Path $targetClient 'QQTModules.dll')
	if ($LASTEXITCODE -ne 0) { throw "QQTModules static profile-persistence verification exited with $LASTEXITCODE" }
	$profilePersistencePatchEvidence = Get-Content -Raw -Encoding UTF8 -LiteralPath $profilePersistencePatchReport | ConvertFrom-Json
	$profilePersistencePatchEvidence.path = 'runtime/client-patched/QQTModules.dll'
	Write-ReleaseJson $profilePersistencePatchReport $profilePersistencePatchEvidence 5
    & $go.Source run ./cmd/qqt-commodity-config -client-root $targetClient -out (Join-Path $targetClient 'config\Commodity.ini')
    if ($LASTEXITCODE -ne 0) { throw "Commodity.ini generation exited with $LASTEXITCODE" }
    $serverConfig = Get-Content -Raw -Encoding UTF8 -LiteralPath (Join-Path $workspace 'configs\server-directory-local-ui.json') | ConvertFrom-Json
    $shopServerID = [uint32]$serverConfig.directory_hall.shop_server_id
    if ($shopServerID -eq 0) { throw 'Server config has no directory_hall.shop_server_id.' }
    $shopPatchReport = Join-Path $target 'runtime\patches\qqtdir-shop-server.json'
    & $go.Source run ./cmd/qqt-static-shop-server -file (Join-Path $targetClient 'QQTDir.dll') -server-id $shopServerID -out $shopPatchReport
    if ($LASTEXITCODE -ne 0) { throw "QQTDir static shop-server patch exited with $LASTEXITCODE" }
    & $go.Source run ./cmd/qqt-static-shop-server -check -file (Join-Path $targetClient 'QQTDir.dll') -server-id $shopServerID
    if ($LASTEXITCODE -ne 0) { throw "QQTDir static shop-server verification exited with $LASTEXITCODE" }
    $shopPatchEvidence = Get-Content -Raw -Encoding UTF8 -LiteralPath $shopPatchReport | ConvertFrom-Json
    $shopPatchEvidence.path = 'runtime/client-patched/QQTDir.dll'
    Write-ReleaseJson $shopPatchReport $shopPatchEvidence 5
	$multiClientPatchReport = Join-Path $target 'runtime\patches\core-multi-client.json'
	& $go.Source run ./cmd/qqt-static-multi-client -file (Join-Path $targetClient 'Core.dll') -out $multiClientPatchReport
	if ($LASTEXITCODE -ne 0) { throw "Core.dll static multi-client patch exited with $LASTEXITCODE" }
	& $go.Source run ./cmd/qqt-static-multi-client -check -file (Join-Path $targetClient 'Core.dll')
	if ($LASTEXITCODE -ne 0) { throw "Core.dll static multi-client verification exited with $LASTEXITCODE" }
	$multiClientPatchEvidence = Get-Content -Raw -Encoding UTF8 -LiteralPath $multiClientPatchReport | ConvertFrom-Json
	$multiClientPatchEvidence.path = 'runtime/client-patched/Core.dll'
	Write-ReleaseJson $multiClientPatchReport $multiClientPatchEvidence 5
	$forgePatchReport = Join-Path $target 'runtime\patches\client-avatar-forge-boundary.json'
	& $go.Source run ./cmd/qqt-static-avatar-forge `
		-file (Join-Path $targetClient 'Client.exe') `
		-metadata (Join-Path $targetClient 'Client.tp-free.json') `
		-out $forgePatchReport
	if ($LASTEXITCODE -ne 0) { throw "Client.exe static avatar-forge boundary patch exited with $LASTEXITCODE" }
	& $go.Source run ./cmd/qqt-static-avatar-forge -check `
		-file (Join-Path $targetClient 'Client.exe') `
		-metadata (Join-Path $targetClient 'Client.tp-free.json')
	if ($LASTEXITCODE -ne 0) { throw "Client.exe static avatar-forge boundary verification exited with $LASTEXITCODE" }
	$forgePatchEvidence = Get-Content -Raw -Encoding UTF8 -LiteralPath $forgePatchReport | ConvertFrom-Json
	$forgePatchEvidence.path = 'runtime/client-patched/Client.exe'
	$forgePatchEvidence.metadata_path = 'runtime/client-patched/Client.tp-free.json'
    Write-ReleaseJson $forgePatchReport $forgePatchEvidence 5
	$platformEffectPatchReport = Join-Path $target 'runtime\patches\client-platform-effects.json'
	& $go.Source run ./cmd/qqt-static-platform-effects `
		-file (Join-Path $targetClient 'Client.exe') `
		-metadata (Join-Path $targetClient 'Client.tp-free.json') `
		-out $platformEffectPatchReport
	if ($LASTEXITCODE -ne 0) { throw "Client.exe static platform-effect patch exited with $LASTEXITCODE" }
	& $go.Source run ./cmd/qqt-static-platform-effects -check `
		-file (Join-Path $targetClient 'Client.exe') `
		-metadata (Join-Path $targetClient 'Client.tp-free.json')
	if ($LASTEXITCODE -ne 0) { throw "Client.exe static platform-effect verification exited with $LASTEXITCODE" }
	$platformEffectPatchEvidence = Get-Content -Raw -Encoding UTF8 -LiteralPath $platformEffectPatchReport | ConvertFrom-Json
	$platformEffectPatchEvidence.path = 'runtime/client-patched/Client.exe'
	$platformEffectPatchEvidence.metadata_path = 'runtime/client-patched/Client.tp-free.json'
    Write-ReleaseJson $platformEffectPatchReport $platformEffectPatchEvidence 5
	$frameRatePatchReport = Join-Path $target 'runtime\patches\client-frame-rate.json'
	& $go.Source run ./cmd/qqt-static-frame-rate `
		-file (Join-Path $targetClient 'Client.exe') `
		-metadata (Join-Path $targetClient 'Client.tp-free.json') `
		-out $frameRatePatchReport
	if ($LASTEXITCODE -ne 0) { throw "Client.exe static frame-rate patch exited with $LASTEXITCODE" }
	& $go.Source run ./cmd/qqt-static-frame-rate -check `
		-file (Join-Path $targetClient 'Client.exe') `
		-metadata (Join-Path $targetClient 'Client.tp-free.json')
	if ($LASTEXITCODE -ne 0) { throw "Client.exe static frame-rate verification exited with $LASTEXITCODE" }
	$frameRatePatchEvidence = Get-Content -Raw -Encoding UTF8 -LiteralPath $frameRatePatchReport | ConvertFrom-Json
	$frameRatePatchEvidence.path = 'runtime/client-patched/Client.exe'
	$frameRatePatchEvidence.metadata_path = 'runtime/client-patched/Client.tp-free.json'
    Write-ReleaseJson $frameRatePatchReport $frameRatePatchEvidence 5
	# The settled absolute balance already contains collected coins.
	$walletPatchReport = Join-Path $target 'runtime\patches\client-settlement-wallet.json'
	& $go.Source run ./cmd/qqt-static-settlement-wallet -file (Join-Path $targetClient 'Client.exe') -metadata (Join-Path $targetClient 'Client.tp-free.json') -out $walletPatchReport
	if ($LASTEXITCODE -ne 0) { throw "Client.exe settlement-wallet patch exited with $LASTEXITCODE" }
	& $go.Source run ./cmd/qqt-static-settlement-wallet -check -file (Join-Path $targetClient 'Client.exe') -metadata (Join-Path $targetClient 'Client.tp-free.json')
	if ($LASTEXITCODE -ne 0) { throw "Client.exe settlement-wallet verification exited with $LASTEXITCODE" }
	$walletPatchEvidence = Get-Content -Raw -Encoding UTF8 -LiteralPath $walletPatchReport | ConvertFrom-Json
	$walletPatchEvidence.path = 'runtime/client-patched/Client.exe'
	$walletPatchEvidence.metadata_path = 'runtime/client-patched/Client.tp-free.json'
	Write-ReleaseJson $walletPatchReport $walletPatchEvidence 5
	$resizableWindowPatchReport = Join-Path $target 'runtime\patches\client-resizable-window.json'
	& $go.Source run ./cmd/qqt-static-resizable-window `
		-file (Join-Path $targetClient 'Client.exe') `
		-metadata (Join-Path $targetClient 'Client.tp-free.json') `
		-out $resizableWindowPatchReport
	if ($LASTEXITCODE -ne 0) { throw "Client.exe static resizable-window patch exited with $LASTEXITCODE" }
	& $go.Source run ./cmd/qqt-static-resizable-window -check `
		-file (Join-Path $targetClient 'Client.exe') `
		-metadata (Join-Path $targetClient 'Client.tp-free.json')
	if ($LASTEXITCODE -ne 0) { throw "Client.exe static resizable-window verification exited with $LASTEXITCODE" }
	$resizableWindowPatchEvidence = Get-Content -Raw -Encoding UTF8 -LiteralPath $resizableWindowPatchReport | ConvertFrom-Json
	$resizableWindowPatchEvidence.path = 'runtime/client-patched/Client.exe'
	$resizableWindowPatchEvidence.metadata_path = 'runtime/client-patched/Client.tp-free.json'
	Write-ReleaseJson $resizableWindowPatchReport $resizableWindowPatchEvidence 5
	if ($PlayerFeatures) {
		# Install after the final executable-code patch so hashes and the DPI
		# manifest describe the actual file shipped to the player.
		# Full scene redraw initializes native output after resize and Reset.
		Copy-Item -LiteralPath (Join-Path $workspace 'assets\client-config\GFX.ini') `
			-Destination (Join-Path $targetClient 'config\GFX.ini') -Force
		$scaleBackup = Join-Path $workspace ('build\scale-install-' + [Guid]::NewGuid().ToString('N'))
		& $python.Source (Join-Path $workspace 'scripts\install-client-scale.py') --client (Join-Path $targetClient 'Client.exe') --dll (Join-Path $scaleBuild 'd3d8.dll') --backup $scaleBackup
		if ($LASTEXITCODE -ne 0) { throw 'Client scale installation failed.' }
		& $python.Source (Join-Path $workspace 'scripts\install-client-scale.py') --client (Join-Path $targetClient 'Client.exe') --dll (Join-Path $scaleBuild 'd3d8.dll') --check
		if ($LASTEXITCODE -ne 0) { throw 'Client scale verification failed.' }
	}
    # Preserve the two source-verified TerSafe factory contracts with a
    # dependency-free 1.5 KiB DLL: QQTModules' legacy CreateObj(3) no-op and
    # Client.exe's CreateObj(9) safe-value vtable. The latter leaves the
    # wrapper's canonical plain value untouched while replacing only TP's
    # protected-shadow validation. The original TP implementation and driver
    # remain absent.
    & $go.Source run ./cmd/qqt-tp-compat-dll -out (Join-Path $targetClient 'TerSafe.dll')
    if ($LASTEXITCODE -ne 0) { throw "TP-free compatibility DLL generation exited with $LASTEXITCODE" }
    $msbuild = Resolve-MSBuild
    foreach ($launcher in @(
        @{ Name = 'QQTang-Server.exe'; Project = 'cmd\qqt-launcher-wpf\Server\QQTang.ServerLauncher.csproj' },
        @{ Name = 'QQTang-Client.exe'; Project = 'cmd\qqt-launcher-wpf\Client\QQTang.ClientLauncher.csproj' }
    )) {
        $project = Join-Path $workspace $launcher.Project
        & $msbuild $project /nologo /t:Rebuild /v:minimal /p:Configuration=Release /p:Platform=x64 "/p:OutDir=$target\"
        if ($LASTEXITCODE -ne 0) { throw "Failed to build $($launcher.Name) with MSBuild" }
        if (-not (Test-Path -LiteralPath (Join-Path $target $launcher.Name) -PathType Leaf)) {
            throw "WPF launcher output is missing: $($launcher.Name)"
        }
    }
	$previousWindowsCGOEnabled = $env:CGO_ENABLED
	$previousWindowsCC = $env:CC
	try {
		$env:CGO_ENABLED = '1'
		# CGO parses CC as a command; preserve compiler paths containing spaces.
		$env:CC = '"' + $gcc.Source + '"'
		& $go.Source build -tags $serverBuildTags -trimpath -o (Join-Path $target 'runtime\bin\qqt-server-local.exe') ./cmd/qqt-server
		if ($LASTEXITCODE -ne 0) { throw "qqt-server release build exited with $LASTEXITCODE" }
		& $go.Source build @releaseGoBuildArguments -trimpath -o (Join-Path $target 'runtime\bin\qqt-security-monitor.exe') ./cmd/qqt-security-monitor
		if ($LASTEXITCODE -ne 0) { throw "qqt-security-monitor release build exited with $LASTEXITCODE" }
	}
	finally {
		$env:CGO_ENABLED = $previousWindowsCGOEnabled
		$env:CC = $previousWindowsCC
	}
	if (-not $WindowsOnly) {
	$linuxAMD64Server = Join-Path $target 'runtime\bin\qqt-server-linux-amd64'
	$linuxARM64Server = Join-Path $target 'runtime\bin\qqt-server-linux-arm64'
	$linuxAMD64CC = Resolve-LinuxCCompiler 'amd64' $env:QQTANG_LINUX_AMD64_CC @(
		'D:\code\software\SysGCC\bin\x86_64-linux-gnu-gcc.exe'
		(Get-Command x86_64-linux-gnu-gcc.exe -ErrorAction SilentlyContinue).Source
	)
	$linuxARM64CC = Resolve-LinuxCCompiler 'arm64' $env:QQTANG_LINUX_ARM64_CC @(
		'D:\code\software\mingw-w64-x86_64-aarch64-none-linux-gnu\bin\aarch64-none-linux-gnu-gcc.exe'
		(Get-Command aarch64-none-linux-gnu-gcc.exe -ErrorAction SilentlyContinue).Source
		(Get-Command aarch64-linux-gnu-gcc.exe -ErrorAction SilentlyContinue).Source
	)
	if (-not $linuxAMD64CC) { throw 'Linux AMD64 cross compiler is missing. Install Zig, or set QQTANG_LINUX_AMD64_CC.' }
	if (-not $linuxARM64CC) { throw 'Linux ARM64 cross compiler is missing. Install Zig, or set QQTANG_LINUX_ARM64_CC.' }
	$crossBuilds = @(
		@{ Architecture = 'amd64'; Compiler = $linuxAMD64CC; Output = $linuxAMD64Server }
		@{ Architecture = 'arm64'; Compiler = $linuxARM64CC; Output = $linuxARM64Server }
	)
	$previousCGOEnabled = $env:CGO_ENABLED
	$previousGOOS = $env:GOOS
	$previousGOARCH = $env:GOARCH
	$previousCC = $env:CC
	try {
		foreach ($crossBuild in $crossBuilds) {
			$env:GOOS = 'linux'
			$env:GOARCH = $crossBuild.Architecture
			$env:CGO_ENABLED = '1'
			$env:CC = $crossBuild.Compiler
			& $go.Source build -tags $linuxServerBuildTags -trimpath -o $crossBuild.Output ./cmd/qqt-server
			if ($LASTEXITCODE -ne 0) {
				throw "Linux $($crossBuild.Architecture) ONNX Runtime server build exited with $LASTEXITCODE"
			}
		}
	}
	finally {
		$env:CGO_ENABLED = $previousCGOEnabled
		$env:GOOS = $previousGOOS
		$env:GOARCH = $previousGOARCH
		$env:CC = $previousCC
	}
    Assert-LinuxServerBinary (Join-Path $target 'runtime\bin\qqt-server-linux-amd64') 0x3E 'amd64'
    Assert-LinuxServerBinary (Join-Path $target 'runtime\bin\qqt-server-linux-arm64') 0xB7 'arm64'
	foreach ($linuxServer in @($linuxAMD64Server, $linuxARM64Server)) {
		$buildInfo = (& $go.Source version -m $linuxServer | Out-String)
		if ($buildInfo -notmatch 'CGO_ENABLED=1' -or
			$buildInfo -notmatch 'github.com/microsoft/onnxruntime/go') {
			throw "Linux server was built without the ONNX Runtime CGO backend: $linuxServer"
		}
	}
	}
    $playerLogHelper = Join-Path $target 'runtime\bin\qqt-player-log-export.exe'
    & $go.Source build @releaseGoBuildArguments -trimpath -buildvcs=false -ldflags '-s -w -H=windowsgui' -o $playerLogHelper ./cmd/qqt-player-log-export
    if ($LASTEXITCODE -ne 0) { throw "qqt-player-log-export release build exited with $LASTEXITCODE" }
    $playerLogHelperHash = (Get-FileHash -Algorithm SHA256 -LiteralPath $playerLogHelper).Hash.ToLowerInvariant()
    $playerLogHelperSize = (Get-Item -LiteralPath $playerLogHelper).Length
    $playerLogIdentity = "-X main.playerLogExporterSHA256=$playerLogHelperHash -X main.playerLogExporterSize=$playerLogHelperSize"
    & $go.Source build @releaseGoBuildArguments -trimpath -ldflags $playerLogIdentity -o (Join-Path $target 'runtime\bin\qqt-launch-local.exe') ./cmd/qqt-launch
    if ($LASTEXITCODE -ne 0) { throw "qqt-launch release build exited with $LASTEXITCODE" }
    & $go.Source build @releaseGoBuildArguments -trimpath -o (Join-Path $target 'runtime\bin\qqt-login-immediate.exe') ./cmd/qqt-login-immediate
    if ($LASTEXITCODE -ne 0) { throw "qqt-login-immediate release build exited with $LASTEXITCODE" }
}
finally {
    Pop-Location
}

Get-ChildItem -LiteralPath (Join-Path $target 'runtime\client-patched') -Recurse -File |
    Where-Object {
        $_.Extension -in @('.log', '.dmp', '.tmp', '.tem') -and
        $_.Name -ne 'QQTLiveUpdateLogFile.log'
    } |
    Remove-Item -Force
Get-ChildItem -LiteralPath (Join-Path $target 'runtime\client-patched') -Recurse -Force -File |
    Where-Object { $_.Name -eq 'Thumbs.db' } |
    Remove-Item -Force
foreach ($relativePath in @('TenioLog', 'Record', 'profile', 'qqshow', 'runtime')) {
    $generatedDirectory = Join-Path $target "runtime\client-patched\$relativePath"
    if (Test-Path -LiteralPath $generatedDirectory) {
        Remove-Item -LiteralPath $generatedDirectory -Recurse -Force
    }
}
$clientDataDirectory = Join-Path $targetClient 'data'
if (Test-Path -LiteralPath $clientDataDirectory -PathType Container) {
    Get-ChildItem -LiteralPath $clientDataDirectory -File -Force |
        Where-Object { $_.Name -match '^\d+-(Friends|kininfo)\.dat$' } |
        Remove-Item -Force
}
# QQTDownloadTemp may contain real resource archives, but old endpoints also
# returned HTML error pages with a .zip suffix. Preserve only archives whose
# central directory can actually be opened; stale queue/error state must never
# become part of a release package.
$downloadCache = Join-Path $target 'runtime\client-patched\QQTDownloadTemp'
if (Test-Path -LiteralPath $downloadCache -PathType Container) {
    Get-ChildItem -LiteralPath $downloadCache -Recurse -Force -File |
        Where-Object {
            $_.Extension -in @('.tem', '.tmp', '.log', '.dmp') -or
            ($_.Extension -eq '.zip' -and -not (Test-ZipArchive $_.FullName))
        } |
        Remove-Item -Force
}
foreach ($relativePath in @('log.txt')) {
    Remove-Item -LiteralPath (Join-Path $target "runtime\client-patched\$relativePath") -Force -ErrorAction SilentlyContinue
}

$liveUpdateState = Join-Path $target 'runtime\client-patched\QQTLiveUpdateLogFile.log'
if (-not (Test-Path -LiteralPath $liveUpdateState -PathType Leaf)) {
    throw "Required final-client startup state is missing: $liveUpdateState"
}
if ((Get-Content -LiteralPath $liveUpdateState -Raw) -notmatch 'state\s*=\s*[01]') {
    throw "Required final-client startup state is invalid: $liveUpdateState"
}

# Runtime cleanup must never make the distributed client less complete than
# the verified original copy. Restore only baseline paths that cleanup removed;
# never overwrite files that remain in client-patched, because those may be
# deliberate compatibility/configuration changes.
$baselinePrefix = $baselineClient.TrimEnd([IO.Path]::DirectorySeparatorChar) + [IO.Path]::DirectorySeparatorChar
$targetClient = Join-Path $target 'runtime\client-patched'
Get-ChildItem -LiteralPath $baselineClient -Recurse -Force -File | ForEach-Object {
    $relativePath = $_.FullName.Substring($baselinePrefix.Length)
    $topLevel = ($relativePath -split '[\\/]', 2)[0]
    if ($topLevel -in @('TenioLog', 'Record')) { return }
    if ($relativePath -eq 'README.md') { return }
    if ($_.Name -in @('ClientBase.dll', 'TerSafe.dll', 'TenSLX.dll', 'TP3Helper.exe', 'TesSafe.sys')) { return }
    if ((
            $_.Extension -in @('.log', '.dmp', '.tmp', '.tem') -and
            $_.Name -ne 'QQTLiveUpdateLogFile.log'
        ) -or $_.Name -eq 'Thumbs.db' -or $relativePath -eq 'log.txt') { return }
    $destination = Join-Path $targetClient $relativePath
    if (-not (Test-Path -LiteralPath $destination -PathType Leaf)) {
        New-Item -ItemType Directory -Force -Path (Split-Path -Parent $destination) | Out-Null
        Copy-Item -LiteralPath $_.FullName -Destination $destination -Force
    }
}

# Do not publish settings and machine state learned from the developer host.
# Resource/version files restored by the local project remain untouched, but
# display enumeration, launch counter, live download queue and dormant TP data
# return to the verified client baseline on every package build.
foreach ($relativePath in @('devConfig.txt', 'disp_ogl.txt', 'config\CacheConfig.xml', 'config\DLScript.xml', 'TenSLX.dat')) {
    Copy-Item -LiteralPath (Join-Path $baselineClient $relativePath) -Destination (Join-Path $targetClient $relativePath) -Force
}

$invalidReleaseArchives = @(
    Get-ChildItem -LiteralPath (Join-Path $targetClient 'QQTDownloadTemp') -Recurse -Force -File -Filter '*.zip' -ErrorAction SilentlyContinue |
        Where-Object { -not (Test-ZipArchive $_.FullName) }
)
if ($invalidReleaseArchives.Count -ne 0) {
    throw "Release safety invariant failed: invalid resource archives remain: $($invalidReleaseArchives.FullName -join ', ')"
}

foreach ($name in @('ClientBase.dll', 'TenSLX.dll', 'TP3Helper.exe', 'TesSafe.sys')) {
    if (Test-Path -LiteralPath (Join-Path $targetClient $name)) {
        throw "Release safety invariant failed: dormant TP component must not be distributed: $name"
    }
}
if (Test-Path -LiteralPath (Join-Path $target 'runtime\bin\qqt-shop-server-probe.exe')) {
    throw 'Release safety invariant failed: runtime shop-server injection helper must not be distributed.'
}
$tpCompatibilityPath = Join-Path $targetClient 'TerSafe.dll'
if (-not (Test-Path -LiteralPath $tpCompatibilityPath -PathType Leaf)) {
    throw 'Release safety invariant failed: TP-free TerSafe loader compatibility DLL is missing.'
}
$tpCompatibility = Get-Item -LiteralPath $tpCompatibilityPath
$tpCompatibilityDigest = (Get-FileHash -LiteralPath $tpCompatibilityPath -Algorithm SHA256).Hash.ToUpperInvariant()
if ($tpCompatibility.Length -ne 2048 -or $tpCompatibilityDigest -ne '1FFBE92E52862C8270E4FAF83AE6FC29AE986C8C638F6D5E295C76BCD1C07A9D') {
    throw "Release safety invariant failed: unexpected TerSafe compatibility DLL (size=$($tpCompatibility.Length), sha256=$tpCompatibilityDigest)."
}
$tpFreeMetadataPath = Join-Path $targetClient 'Client.tp-free.json'
$setClientIcon = Join-Path $workspace 'scripts\set-client-icon.ps1'
& $setClientIcon -ClientPath (Join-Path $targetClient 'Client.exe') -IconPath (Join-Path $workspace 'build-assets\installer\欢聚一堂.ico')
$clientExecutable = Join-Path $targetClient 'Client.exe'
$legacyPatchSource = Join-Path $workspace 'deployment\9yue15\runtime\patches'
$legacyPatchOutput = Join-Path $target 'runtime\patches'
# Apply this explicit gameplay set; archived patch files are not bulk-applied.
$legacyPatchSpecs = @(
    @{ Name = 'client-bubble-selfexplode.py'; StatusPattern = '已启用'; NoBackup = $false },
    @{ Name = 'client-region-wall21.py'; StatusPattern = '^wall21-candidate$'; NoBackup = $false },
    @{ Name = 'client-trap-selfauthority.py'; StatusPattern = '已打补丁 v3'; NoBackup = $false },
    @{ Name = 'client-adventure-selfharm.py'; StatusPattern = '已打补丁 v7'; NoBackup = $true },
    @{ Name = 'client-monster-smooth.py'; StatusPattern = '^applied [0-9a-f]{64}$'; NoBackup = $false },
    @{ Name = 'client-scene-cleanup.py'; StatusPattern = '^scene-cleanup-patched$'; NoBackup = $true },
    @{ Name = 'client-resource-exit.py'; StatusPattern = '^resource-exit-patched$'; NoBackup = $true }
)
$legacyPatchResults = [Collections.Generic.List[object]]::new()
foreach ($patchSpec in $legacyPatchSpecs) {
	$sourceScript = Join-Path $legacyPatchSource $patchSpec.Name
	$outputScript = Join-Path $legacyPatchOutput $patchSpec.Name
	if (-not (Test-Path -LiteralPath $sourceScript -PathType Leaf)) {
		throw "Required legacy client patch script is missing: $sourceScript"
	}
	Copy-Item -LiteralPath $sourceScript -Destination $outputScript -Force
	$applyArguments = @($sourceScript, 'apply', $clientExecutable)
	if ($patchSpec.NoBackup) { $applyArguments += '--no-backup' }
	$applyOutput = & $python.Source @applyArguments 2>&1
	if ($LASTEXITCODE -ne 0) {
		throw "Client patch $($patchSpec.Name) failed to apply: $($applyOutput | Out-String)"
	}
	$previousConsoleEncoding = [Console]::OutputEncoding
	$previousPythonEncoding = $env:PYTHONIOENCODING
	try {
		[Console]::OutputEncoding = [System.Text.UTF8Encoding]::new($false)
		$env:PYTHONIOENCODING = 'utf-8'
		$statusOutput = & $python.Source $sourceScript 'status' $clientExecutable 2>&1
	} finally {
		[Console]::OutputEncoding = $previousConsoleEncoding
		if ($null -eq $previousPythonEncoding) { Remove-Item Env:PYTHONIOENCODING -ErrorAction SilentlyContinue }
		else { $env:PYTHONIOENCODING = $previousPythonEncoding }
	}
	if ($LASTEXITCODE -ne 0) {
		throw "Client patch $($patchSpec.Name) failed its status check: $($statusOutput | Out-String)"
	}
	$statusText = ($statusOutput | Out-String).Trim()
	if (-not [regex]::IsMatch($statusText, $patchSpec.StatusPattern)) {
		throw "Client patch $($patchSpec.Name) did not reach its expected state: $statusText"
	}
	[void]$legacyPatchResults.Add([pscustomobject]@{
		name = $patchSpec.Name
		status = 'applied_and_signature_verified'
		details = $statusText
	})
}
# These patch scripts preserve intermediate executables for rollback. Keep
# them with the build evidence so they do not enter the player module tree.
$legacyClientBackups = @(Get-ChildItem -LiteralPath $targetClient -File -Filter 'Client.exe.before-*.bak' |
    Where-Object { $_.Name -match '^Client\.exe\.before-(bubble|frame16)-[0-9a-f]{12}\.bak$' })
if ($legacyClientBackups.Count -gt 0) {
    $legacyBackupDirectory = Join-Path $safeBuildTemp ('legacy-client-backups-' + [Guid]::NewGuid().ToString('N'))
    New-Item -ItemType Directory -Path $legacyBackupDirectory | Out-Null
    foreach ($backup in $legacyClientBackups) {
        Move-Item -LiteralPath $backup.FullName -Destination $legacyBackupDirectory
    }
}
Copy-Item -LiteralPath (Join-Path $legacyPatchSource 'client-region-margin.py') -Destination (Join-Path $legacyPatchOutput 'client-region-margin.py') -Force
$legacyPatchEvidence = [pscustomobject]@{
	schema_version = 1
	client_path = 'runtime/client-patched/Client.exe'
	client_sha256 = (Get-FileHash -LiteralPath $clientExecutable -Algorithm SHA256).Hash.ToLowerInvariant()
	patches = @($legacyPatchResults)
}
Write-ReleaseJson (Join-Path $legacyPatchOutput 'client-gameplay-patches.json') $legacyPatchEvidence 5
# Use the retail timed prohibition to keep expired milk non-stacking.
& $python.Source (Join-Path $workspace 'scripts\stage-expired-milk.py') --client-root $targetClient
if ($LASTEXITCODE -ne 0) { throw 'Expired milk non-stacking prop staging failed.' }
& $python.Source (Join-Path $workspace 'scripts\stage-expired-milk.py') --client-root $targetClient --check
if ($LASTEXITCODE -ne 0) { throw 'Expired milk non-stacking prop verification failed.' }
# Apply the approved three-second active effect to prop20027.
& $python.Source (Join-Path $workspace 'scripts\stage-laxative-duration.py') --client-root $targetClient
if ($LASTEXITCODE -ne 0) { throw 'Laxative duration prop staging failed.' }
& $python.Source (Join-Path $workspace 'scripts\stage-laxative-duration.py') --client-root $targetClient --check
if ($LASTEXITCODE -ne 0) { throw 'Laxative duration prop verification failed.' }
# Ship the reviewed notices instead of the archived client's old announcements.
& $python.Source (Join-Path $workspace 'scripts\stage-client-bulletin.py') --client-root $targetClient
if ($LASTEXITCODE -ne 0) { throw 'Client bulletin staging failed.' }
& $python.Source (Join-Path $workspace 'scripts\stage-client-bulletin.py') --client-root $targetClient --check
if ($LASTEXITCODE -ne 0) { throw 'Client bulletin verification failed.' }
# Ship an explicit original override so upgrades replace older loose HD digits.
& $python.Source (Join-Path $workspace 'scripts\stage-currency-atlas.py') $targetClient
if ($LASTEXITCODE -ne 0) { throw 'Currency atlas release validation failed.' }
if ($HDAssetRoot) {
    if (-not $PlayerFeatures) { throw 'HD UI assets require the production client renderer.' }
    $hdDefaults = @(if ($appVersion -match '^1\.4(?:\.|$)') { '--default-filter-on' })
    & $python.Source (Join-Path $workspace 'scripts\stage-hd-ui.py') `
        '--asset-root' $HDAssetRoot '--client-root' $targetClient `
        '--manifest' (Join-Path $workspace 'assets\dot-hd-20261001\manifest.json') `
        '--report' (Join-Path $target 'runtime\patches\dot-hd-assets.json') @hdDefaults
    if ($LASTEXITCODE -ne 0) { throw 'Reviewed HD UI resource staging failed.' }
}
& $python.Source (Join-Path $workspace 'scripts\stage-hero-grass.py') --client-root $targetClient
if ($LASTEXITCODE -ne 0) { throw 'Hero grass resource staging failed.' }
& $python.Source (Join-Path $workspace 'scripts\stage-hero-grass.py') --client-root $targetClient --check
if ($LASTEXITCODE -ne 0) { throw 'Hero grass resource verification failed.' }
# Shared Golden Armor floor/lantern art and reviewed v2 box boundaries.
& $python.Source (Join-Path $workspace 'scripts\stage-golden-map-clarity.py') --client-root $targetClient
if ($LASTEXITCODE -ne 0) { throw 'Golden Armor map clarity resource staging failed.' }
& $python.Source (Join-Path $workspace 'scripts\stage-golden-map-clarity.py') --client-root $targetClient --check
if ($LASTEXITCODE -ne 0) { throw 'Golden Armor map clarity resource verification failed.' }
& $python.Source (Join-Path $workspace 'scripts\stage-golden-map-opacity.py') --client-root $targetClient
if ($LASTEXITCODE -ne 0) { throw 'Golden Armor map opacity staging failed.' }
& $python.Source (Join-Path $workspace 'scripts\stage-golden-map-opacity.py') --client-root $targetClient --check
if ($LASTEXITCODE -ne 0) { throw 'Golden Armor map opacity verification failed.' }
# UI HD staging replaces the base index. Merge the new pet keys afterwards;
# all original UI records remain byte-for-byte intact.
Push-Location $workspace
try {
    & $petTools['qqt-custom-pets'] -client-root $targetClient
    if ($LASTEXITCODE -ne 0) { throw 'Hellfire Dragon HD index integration failed.' }
    & $petTools['qqt-authored-items'] -client-root $targetClient
    if ($LASTEXITCODE -ne 0) { throw 'GM-only 1.3 HD index integration failed.' }
} finally { Pop-Location }
# The HD merge also validates the original custom-pet card files. Apply the
# approved front portraits only after that pass, then verify every card/alias.
& $petTools['qqt-pet-card-art'] -client-root $targetClient
if ($LASTEXITCODE -ne 0) { throw 'Pet-card portrait build failed.' }
& $petTools['qqt-pet-card-art'] -client-root $targetClient -check
if ($LASTEXITCODE -ne 0) { throw 'Pet-card portrait verification failed.' }
if ($PlayerFeatures) {
    # The base HD stage replaces index.bin and pets merge their own keys.
    # Add the native events skin last so both existing collections survive.
    & $python.Source (Join-Path $workspace 'scripts\build-activity-carrier-assets.py') --client-root $targetClient
    if ($LASTEXITCODE -ne 0) { throw 'Activity carrier resource staging failed.' }
    & $python.Source (Join-Path $workspace 'scripts\build-activity-carrier-assets.py') --client-root $targetClient --check
    if ($LASTEXITCODE -ne 0) { throw 'Activity carrier resource verification failed.' }
    & $python.Source (Join-Path $workspace 'scripts\build-events-assets.py') --check
    if ($LASTEXITCODE -ne 0) { throw 'Events skin source/export validation failed.' }
    & $python.Source (Join-Path $workspace 'scripts\install-events-assets.py') --client-root $targetClient
    if ($LASTEXITCODE -ne 0) { throw 'Events native skin and HD index integration failed.' }
    & $python.Source (Join-Path $workspace 'scripts\install-events-assets.py') --client-root $targetClient --check
    if ($LASTEXITCODE -ne 0) { throw 'Staged events skin verification failed.' }
    & $python.Source (Join-Path $workspace 'scripts\install-lucky-ui-assets.py') --client-root $targetClient
    if ($LASTEXITCODE -ne 0) { throw 'Lucky Star native UI staging failed' }
    & $python.Source (Join-Path $workspace 'scripts\install-task-ui-assets.py') --client-root $targetClient
    if ($LASTEXITCODE -ne 0) { throw 'Task-center native control staging failed.' }
    & $python.Source (Join-Path $workspace 'scripts\install-task-ui-assets.py') --client-root $targetClient --check
    if ($LASTEXITCODE -ne 0) { throw 'Task-center native control verification failed.' }
}
# Generate the event crystal's real color effects after official resource repair.
foreach ($generator in @('generate-avatarforge-effect-colors.py', 'generate-avatarforge-crystal-icon.py', 'sync-activity-scene-images.py')) {
    $generatorArguments = @('--client-root', $targetClient)
    if ($generator -eq 'generate-avatarforge-effect-colors.py' -and $ReviewedPurpleExclusions) {
        $generatorArguments += @('--reviewed-exclusions', $ReviewedPurpleExclusions)
    }
    & $python.Source (Join-Path $workspace ('scripts\' + $generator)) @generatorArguments
    if ($LASTEXITCODE -ne 0) { throw "Event crystal resource generation failed: $generator" }
    & $python.Source (Join-Path $workspace ('scripts\' + $generator)) @generatorArguments --check
    if ($LASTEXITCODE -ne 0) { throw "Event crystal resource verification failed: $generator" }
}
# Final identity pass follows UI/HD staging so retired splash art cannot return.
# Run before evidence and manifests capture their final file identities.
& $python.Source (Join-Path $workspace 'scripts\stage-client-branding.py') --client-root $targetClient
if ($LASTEXITCODE -ne 0) { throw 'Client project links/labels/splash staging failed.' }
& $python.Source (Join-Path $workspace 'scripts\stage-client-branding.py') --client-root $targetClient --check
if ($LASTEXITCODE -ne 0) { throw 'Client project branding verification failed.' }
if ($PlayerFeatures -and $appVersion -match '^1\.4(?:\.|$)') {
    & $python.Source (Join-Path $workspace 'scripts\build_hd_masters.py') --client-root $targetClient
    if ($LASTEXITCODE -ne 0) { throw '1.4 optional HD atlas preparation failed.' }
}
if ($PlayerFeatures) {
    & $python.Source (Join-Path $workspace 'scripts\stage-boss-petrification.py') --client-root $targetClient `
        --report (Join-Path $target 'runtime\patches\boss-petrification-resources.json')
    if ($LASTEXITCODE -ne 0) { throw 'Boss petrification resource staging failed.' }
}
& $python.Source (Join-Path $workspace 'scripts\set-client-publisher.py') --client-root $targetClient
if ($LASTEXITCODE -ne 0) { throw 'Native game publisher/copyright update failed.' }
if ($PlayerFeatures) {
    # Merge after all UI/pet/event atlas writers. Backups stay outside the package.
    & $python.Source (Join-Path $workspace 'scripts\stage-native-gold-bubble-hd.py') --client-root $targetClient `
        --backup (Join-Path $safeBuildTemp ('native-gold-bubble-' + [Guid]::NewGuid().ToString('N')))
    if ($LASTEXITCODE -ne 0) { throw 'Native gold bubble HD resource staging failed.' }
    & $python.Source (Join-Path $workspace 'scripts\stage-native-gold-bubble-hd.py') --client-root $targetClient --check
    if ($LASTEXITCODE -ne 0) { throw 'Native gold bubble HD resource verification failed.' }
}
& $python.Source (Join-Path $workspace 'scripts\set-client-publisher.py') --client-root $targetClient --check
if ($LASTEXITCODE -ne 0) { throw 'Native game publisher/copyright verification failed.' }
& $python.Source $roleProfileStage $targetClient --pytools $roleProfileTools --check
if ($LASTEXITCODE -ne 0) { throw 'Final role combat profile verification failed.' }
$clientDigest = (Get-FileHash -LiteralPath (Join-Path $targetClient 'Client.exe') -Algorithm SHA256).Hash.ToLowerInvariant()
$legacyPatchEvidence.client_sha256 = $clientDigest
Write-ReleaseJson (Join-Path $legacyPatchOutput 'client-gameplay-patches.json') $legacyPatchEvidence 5
$tpFreeMetadata = Get-Content -LiteralPath $tpFreeMetadataPath -Raw -Encoding UTF8 | ConvertFrom-Json
$tpFreeMetadata.sha256 = $clientDigest
Write-ReleaseJson $tpFreeMetadataPath $tpFreeMetadata 5
if ($PlayerFeatures) {
	# Recheck the final executable after all gameplay/resource steps. The earlier
	# wallet receipt predates these steps and must not describe an intermediate EXE.
	& $go.Source run ./cmd/qqt-static-settlement-wallet -check -file $clientExecutable -metadata $tpFreeMetadataPath -out $walletPatchReport
	if ($LASTEXITCODE -ne 0) { throw 'Final settlement-wallet verification failed.' }
	$walletPatchEvidence = Get-Content -Raw -Encoding UTF8 -LiteralPath $walletPatchReport | ConvertFrom-Json
	$walletPatchEvidence.path = 'runtime/client-patched/Client.exe'
	$walletPatchEvidence.metadata_path = 'runtime/client-patched/Client.tp-free.json'
	Write-ReleaseJson $walletPatchReport $walletPatchEvidence 5
}
if ($PlayerFeatures) {
	# Gameplay patches run after scale installation. Keep both identities so
	# the shipped scale evidence describes the final executable, while retaining
	# the earlier installation identity for diagnosing the build sequence.
	$scaleEvidencePath = Join-Path $target 'runtime\patches\client-clear-scale.json'
	$scaleEvidence = Get-Content -LiteralPath $scaleEvidencePath -Raw -Encoding UTF8 | ConvertFrom-Json
	$scaleEvidence | Add-Member -NotePropertyName scale_install_client_sha256 -NotePropertyValue ([string]$scaleEvidence.client_sha256) -Force
	$scaleEvidence.client_sha256 = $clientDigest
	Write-ReleaseJson $scaleEvidencePath $scaleEvidence 5
}
if ([bool]$tpFreeMetadata.protection_imports_present) {
    throw 'Release safety invariant failed: reconstructed Client.exe still imports a protection module.'
}
$generatedState = [Collections.Generic.List[string]]::new()
foreach ($relativePath in @('runtime', 'qqshow', 'Record', 'TenioLog')) {
    $generatedDirectory = Join-Path $targetClient $relativePath
    if (Test-Path -LiteralPath $generatedDirectory -PathType Container) {
        foreach ($file in Get-ChildItem -LiteralPath $generatedDirectory -Recurse -Force -File) {
            [void]$generatedState.Add($file.FullName)
        }
    }
}
foreach ($file in Get-ChildItem -LiteralPath (Join-Path $targetClient 'data') -File -Force) {
    if ($file.Name -match '^\d+-(Friends|kininfo)\.dat$') { [void]$generatedState.Add($file.FullName) }
}
$releaseProfileFiles = @(Get-ChildItem -LiteralPath (Join-Path $targetClient 'profile') -Recurse -Force -File)
if ($releaseProfileFiles.Count -ne 1 -or $releaseProfileFiles[0].Name -ne '10000.tpf') {
    $profileNames = @($releaseProfileFiles | ForEach-Object { $_.FullName }) -join ', '
    throw "Release safety invariant failed: profile must contain only baseline 10000.tpf; found: $profileNames"
}
if ($generatedState.Count -ne 0) {
    throw "Release safety invariant failed: generated client account/machine state remains: $($generatedState -join ', ')"
}
foreach ($relativePath in @('devConfig.txt', 'disp_ogl.txt', 'config\CacheConfig.xml', 'config\DLScript.xml', 'TenSLX.dat', 'profile\10000.tpf')) {
    $baselineDigest = (Get-FileHash -LiteralPath (Join-Path $baselineClient $relativePath) -Algorithm SHA256).Hash
    $releaseDigest = (Get-FileHash -LiteralPath (Join-Path $targetClient $relativePath) -Algorithm SHA256).Hash
    if ($baselineDigest -ne $releaseDigest) {
        throw "Release safety invariant failed: developer machine state leaked through $relativePath"
    }
}
$shopPatchEvidence = Get-Content -Raw -Encoding UTF8 -LiteralPath (Join-Path $target 'runtime\patches\qqtdir-shop-server.json') | ConvertFrom-Json
if ($shopPatchEvidence.path -ne 'runtime/client-patched/QQTDir.dll' -or [uint32]$shopPatchEvidence.server_id -ne $shopServerID) {
    throw 'Release safety invariant failed: static shop patch evidence is not relocatable or has the wrong server ID.'
}
$multiClientPatchEvidence = Get-Content -Raw -Encoding UTF8 -LiteralPath (Join-Path $target 'runtime\patches\core-multi-client.json') | ConvertFrom-Json
if ($multiClientPatchEvidence.path -ne 'runtime/client-patched/Core.dll') {
	throw 'Release safety invariant failed: static multi-client patch evidence is not relocatable.'
}
$soloBossPatchEvidence = Get-Content -Raw -Encoding UTF8 -LiteralPath (Join-Path $target 'runtime\patches\qqtsection-solo-boss-card.json') | ConvertFrom-Json
if ($soloBossPatchEvidence.client_root -ne 'runtime/client-patched' -or
	$soloBossPatchEvidence.dll_path -ne 'runtime/client-patched/QQTSection.dll' -or
	[uint32]$soloBossPatchEvidence.item_id -ne 30098 -or
	[uint32]$soloBossPatchEvidence.resource_item_id -ne 99) {
	throw 'Release safety invariant failed: static single-player Boss-card patch evidence is incomplete or not relocatable.'
}
$roomPropertiesPatchEvidence = Get-Content -Raw -Encoding UTF8 -LiteralPath (Join-Path $target 'runtime\patches\qqtsection-room-properties.json') | ConvertFrom-Json
if ($roomPropertiesPatchEvidence.path -ne 'runtime/client-patched/QQTSection.dll' -or
	$roomPropertiesPatchEvidence.hook_rva -ne '0x29644' -or
	$roomPropertiesPatchEvidence.cave_rva -ne '0x53900' -or
	$roomPropertiesPatchEvidence.resume_rva -ne '0x2964A' -or
	[uint32]$roomPropertiesPatchEvidence.room_flag_request_offset -ne 32) {
	throw 'Release safety invariant failed: static room-properties patch evidence is incomplete or not relocatable.'
}
$startTeamGatePatchEvidence = Get-Content -Raw -Encoding UTF8 -LiteralPath (Join-Path $target 'runtime\patches\qqtsection-start-team-gate.json') | ConvertFrom-Json
if ($startTeamGatePatchEvidence.path -ne 'runtime/client-patched/QQTSection.dll' -or
	$startTeamGatePatchEvidence.hook_rva -ne '0xCC45' -or
	$startTeamGatePatchEvidence.success_rva -ne '0xCDC3' -or
	$startTeamGatePatchEvidence.patched_bytes -ne 'e979010000') {
	throw 'Release safety invariant failed: static start-team gate patch evidence is incomplete or not relocatable.'
}
$profilePersistencePatchEvidence = Get-Content -Raw -Encoding UTF8 -LiteralPath (Join-Path $target 'runtime\patches\qqtmodules-profile-persistence.json') | ConvertFrom-Json
$profilePersistenceSiteNames = @($profilePersistencePatchEvidence.sites | ForEach-Object { $_.name })
if ($profilePersistencePatchEvidence.path -ne 'runtime/client-patched/QQTModules.dll' -or
	$profilePersistencePatchEvidence.cave_rva -ne '0x6B600' -or
	[uint32]$profilePersistencePatchEvidence.cave_size -ne 0x500 -or
	@($profilePersistencePatchEvidence.sites).Count -ne 16 -or
	'serializer-mode-entry' -notin $profilePersistenceSiteNames -or
	'destructor-serializer-call' -notin $profilePersistenceSiteNames -or
	'integer-setter-exit' -notin $profilePersistenceSiteNames -or
	'string-setter-exit' -notin $profilePersistenceSiteNames -or
	'buffer-setter-exit' -notin $profilePersistenceSiteNames -or
	'buffer2-setter-exit' -notin $profilePersistenceSiteNames) {
	throw 'Release safety invariant failed: static profile-persistence patch evidence is incomplete or not relocatable.'
}
$forgePatchEvidence = Get-Content -Raw -Encoding UTF8 -LiteralPath (Join-Path $target 'runtime\patches\client-avatar-forge-boundary.json') | ConvertFrom-Json
if ($forgePatchEvidence.path -ne 'runtime/client-patched/Client.exe' -or
	$forgePatchEvidence.metadata_path -ne 'runtime/client-patched/Client.tp-free.json' -or
	@($forgePatchEvidence.sites).Count -ne 2) {
	throw 'Release safety invariant failed: static avatar-forge boundary patch evidence is incomplete or not relocatable.'
}
$frameRatePatchEvidence = Get-Content -Raw -Encoding UTF8 -LiteralPath (Join-Path $target 'runtime\patches\client-frame-rate.json') | ConvertFrom-Json
$frameRatePatchSiteNames = @($frameRatePatchEvidence.sites | ForEach-Object { $_.name })
if ($frameRatePatchEvidence.path -ne 'runtime/client-patched/Client.exe' -or
	$frameRatePatchEvidence.metadata_path -ne 'runtime/client-patched/Client.tp-free.json' -or
	$frameRatePatchEvidence.section_rva -ne '0xD37000' -or
	[uint32]$frameRatePatchEvidence.section_size -le 0 -or
	@($frameRatePatchEvidence.sites).Count -ne 6 -or
	'legacy-render-throttle-compare' -notin $frameRatePatchSiteNames -or
	'legacy-render-throttle-unsigned-tick' -notin $frameRatePatchSiteNames -or
	'legacy-render-throttle-target' -notin $frameRatePatchSiteNames -or
	'phantom-history-time-sampling' -notin $frameRatePatchSiteNames -or
	'banana-forced-slide-constructor' -notin $frameRatePatchSiteNames -or
	'banana-forced-slide-position-sampling' -notin $frameRatePatchSiteNames) {
	throw 'Release safety invariant failed: static frame-rate patch evidence is incomplete or not relocatable.'
}
$walletPatchEvidence = Get-Content -Raw -Encoding UTF8 -LiteralPath (Join-Path $target 'runtime\patches\client-settlement-wallet.json') | ConvertFrom-Json
if ($walletPatchEvidence.path -ne 'runtime/client-patched/Client.exe' -or
	$walletPatchEvidence.metadata_path -ne 'runtime/client-patched/Client.tp-free.json' -or
	$walletPatchEvidence.hook_rva -ne '0x1A2D98') {
	throw 'Release settlement-wallet patch evidence is incomplete or not relocatable.'
}
$resizableWindowPatchEvidence = Get-Content -Raw -Encoding UTF8 -LiteralPath (Join-Path $target 'runtime\patches\client-resizable-window.json') | ConvertFrom-Json
$resizableWindowPatchSiteNames = @($resizableWindowPatchEvidence.sites | ForEach-Object { $_.name })
if ($resizableWindowPatchEvidence.path -ne 'runtime/client-patched/Client.exe' -or
	$resizableWindowPatchEvidence.metadata_path -ne 'runtime/client-patched/Client.tp-free.json' -or
	@($resizableWindowPatchEvidence.sites).Count -ne 3 -or
	'borderless-resizable-style' -notin $resizableWindowPatchSiteNames -or
	'window-procedure-hook' -notin $resizableWindowPatchSiteNames -or
	'aspect-locked-resize-handler' -notin $resizableWindowPatchSiteNames) {
	throw 'Release safety invariant failed: static resizable-window patch evidence is incomplete or not relocatable.'
}

foreach ($fileName in @('server-directory-local-ui.json', 'adventure-rules.json', 'role-rules.json', 'starter-loadouts.json', 'break-egg-rewards.json', 'chat-filter.json', 'item-image-aliases.json', 'network.json', 'gm-settings.json', 'sso-message-trace-stable.json')) {
    Copy-Item -LiteralPath (Join-Path $workspace "configs\$fileName") -Destination (Join-Path $target "configs\$fileName") -Force
}
$releaseNetworkPath = Join-Path $target 'configs\network.json'
$releaseNetworkSettings = Get-Content -Raw -Encoding UTF8 -LiteralPath $releaseNetworkPath | ConvertFrom-Json
$releaseNetworkSettings.mode = $releaseNetworkMode
$releaseNetworkSettings.server_ip = $clientAddress
$releaseNetworkSettings.client_server_ip = $clientAddress
# This production host serves public activity content on its existing 18100 listener.
# Other hosts retain the dedicated activity-content listener on 18101.
$releaseActivityContentPort = if ($clientAddress -eq '180.188.24.87') { 18100 } else { 18101 }
$releaseContentURL = if ($ActivityContentURL) { $ActivityContentURL.Trim() } else { "http://{0}:{1}/content/activities" -f $clientAddress, $releaseActivityContentPort }
$contentURI = $null
if (-not [Uri]::TryCreate($releaseContentURL, [UriKind]::Absolute, [ref]$contentURI) -or
    $contentURI.Scheme -notin @('http', 'https') -or -not $contentURI.Host -or
    $contentURI.UserInfo -or $contentURI.Query -or $contentURI.Fragment -or $releaseContentURL -match '\s') {
    throw 'ActivityContentURL must be an absolute HTTP/HTTPS URL without credentials, query or fragment.'
}
$releaseNetworkSettings | Add-Member -NotePropertyName activity_content_url -NotePropertyValue $releaseContentURL -Force
Write-ReleaseJson $releaseNetworkPath $releaseNetworkSettings 5
$releaseServerConfigPath = Join-Path $target 'configs\server-directory-local-ui.json'
$releaseServerConfig = Get-Content -Raw -Encoding UTF8 -LiteralPath $releaseServerConfigPath | ConvertFrom-Json
$releaseServerConfig | Add-Member -NotePropertyName activity_content_http_address -NotePropertyValue '127.0.0.1:18101' -Force
if ($SecurityEffectTest) {
    # Both split packages copy this generated config; source config stays clean.
    $releaseServerConfig | Add-Member -NotePropertyName enable_security_effect_test -NotePropertyValue $true -Force
}
if ($null -eq $releaseServerConfig.directory_hall) {
    throw 'Release server configuration has no directory_hall section.'
}
$releaseServerConfig.directory_hall.server_ip = $clientAddress
if ([uint32]$releaseServerConfig.directory_hall.shop_server_id -ne 0) {
    $releaseServerConfig.directory_hall | Add-Member -NotePropertyName shop_server_ip -NotePropertyValue $clientAddress -Force
}
if ([uint32]$releaseServerConfig.directory_hall.deal_server_id -ne 0) {
    $releaseServerConfig.directory_hall | Add-Member -NotePropertyName deal_server_ip -NotePropertyValue $clientAddress -Force
}
Write-ReleaseJson $releaseServerConfigPath $releaseServerConfig 20
foreach ($architecture in $(if ($WindowsOnly) { @() } else { @('amd64', 'arm64') })) {
	$linuxServerConfig = $releaseServerConfig
	$linuxServerConfig.competitive_ai.backend = 'onnxruntime'
	$linuxServerConfig.competitive_ai.model_path = 'models/qqtang-rule1.onnx'
	$linuxServerConfig.competitive_ai | Add-Member -NotePropertyName metadata_path -NotePropertyValue 'models/qqtang-rule1.onnx.json' -Force
	$linuxServerConfig.competitive_ai.shared_library_path = ''
	Write-ReleaseJson (Join-Path $target "configs\server-directory-local-ui-linux-$architecture.json") $linuxServerConfig 20
}
New-Item -ItemType Directory -Force -Path (Join-Path $target 'configs\models') | Out-Null
Copy-Item -LiteralPath (Join-Path $workspace 'configs\models\qqtang-rule1.onnx') -Destination (Join-Path $target 'configs\models\qqtang-rule1.onnx') -Force
Copy-Item -LiteralPath (Join-Path $workspace 'configs\models\qqtang-rule1.onnx.json') -Destination (Join-Path $target 'configs\models\qqtang-rule1.onnx.json') -Force
New-Item -ItemType Directory -Force -Path (Join-Path $target 'runtime\onnxruntime\windows-amd64') | Out-Null
Copy-Item -LiteralPath (Join-Path $workspace 'build-assets\onnxruntime\windows-amd64\onnxruntime.dll') -Destination (Join-Path $target 'runtime\onnxruntime\windows-amd64\onnxruntime.dll') -Force
Copy-Item -LiteralPath (Join-Path $workspace 'build-assets\onnxruntime\windows-amd64\onnxruntime_providers_shared.dll') -Destination (Join-Path $target 'runtime\onnxruntime\windows-amd64\onnxruntime_providers_shared.dll') -Force
foreach ($architecture in $(if ($WindowsOnly) { @() } else { @('amd64', 'arm64') })) {
	$linuxRuntimeSource = Join-Path $workspace "build-assets\onnxruntime\linux-$architecture"
	$linuxRuntimeDestination = Join-Path $target "runtime\onnxruntime\linux-$architecture"
	New-Item -ItemType Directory -Force -Path $linuxRuntimeDestination | Out-Null
	Copy-Item -LiteralPath (Join-Path $linuxRuntimeSource 'libonnxruntime.so.1.29.0') -Destination (Join-Path $linuxRuntimeDestination 'libonnxruntime.so.1.29.0') -Force
	Copy-Item -LiteralPath (Join-Path $linuxRuntimeSource 'libonnxruntime_providers_shared.so') -Destination (Join-Path $linuxRuntimeDestination 'libonnxruntime_providers_shared.so') -Force
}
Copy-Item -LiteralPath (Join-Path $workspace 'data\qqt_combine_recipes.json') -Destination (Join-Path $target 'data\qqt_combine_recipes.json') -Force
Copy-Item -LiteralPath (Join-Path $workspace 'deploy\windows\README.txt') -Destination (Join-Path $target 'README.txt') -Force
Copy-Item -LiteralPath (Join-Path $workspace 'deploy\windows\start-server-windows.cmd') -Destination (Join-Path $target 'start-server-windows.cmd') -Force
Copy-Item -LiteralPath (Join-Path $workspace 'deploy\windows\start-security-monitor.cmd') -Destination (Join-Path $target 'start-security-monitor.cmd') -Force
Copy-Item -LiteralPath (Join-Path $workspace 'deploy\windows\SECURITY-MONITOR.txt') -Destination (Join-Path $target 'SECURITY-MONITOR.txt') -Force
if (-not $WindowsOnly) {
    Copy-Item -LiteralPath (Join-Path $workspace 'deploy\linux\start-server-linux-amd64.sh') -Destination (Join-Path $target 'start-server-linux-amd64.sh') -Force
    Copy-Item -LiteralPath (Join-Path $workspace 'deploy\linux\start-server-linux-arm64.sh') -Destination (Join-Path $target 'start-server-linux-arm64.sh') -Force
}

# The Golden Armor opacity stage changes mapElem.prop, while branding and the
# publisher pass can still touch native modules. Synchronise the exact reviewed
# 32-byte MD5 constant in QQTSection.dll only after those steps, then verify the
# pair before the module catalog and release manifests capture final identities.
& $python.Source (Join-Path $workspace 'scripts\stage-mapelem-integrity.py') --client-root $targetClient `
    --receipt (Join-Path $target 'runtime\patches\mapelem-integrity.json')
if ($LASTEXITCODE -ne 0) { throw 'mapElem integrity digest staging failed.' }
& $python.Source (Join-Path $workspace 'scripts\stage-mapelem-integrity.py') --client-root $targetClient --check
if ($LASTEXITCODE -ne 0) { throw 'mapElem integrity digest verification failed.' }
# Compile the controller only after the final module identities are known.
# Keep the reviewed catalog immutable; no installed client can enroll a module.
$controllerBuildArgs = @('build', '-trimpath')
if ($PlayerFeatures) {
    $modulePolicyBuild = Join-Path $safeBuildTemp 'client-module-policy'
    & $python.Source (Join-Path $workspace 'scripts\build-client-module-catalog.py') --client-root $targetClient --compiled-proof $compiledModuleProofPath --output $modulePolicyBuild
    if ($LASTEXITCODE -ne 0) { throw 'Release module catalog binding failed.' }
    $controllerBuildArgs += @('-overlay', (Join-Path $modulePolicyBuild 'overlay.json'))
}
Push-Location $workspace
try {
    & $go.Source @controllerBuildArgs -o (Join-Path $target 'runtime\bin\qqt-launcher-core.exe') ./cmd/qqt-launcher-ctl
    if ($LASTEXITCODE -ne 0) { throw 'Release controller build failed.' }
    if ($PlayerFeatures) {
        $moduleChecker = Join-Path $modulePolicyBuild 'qqt-module-check.exe'
        & $go.Source @controllerBuildArgs -o $moduleChecker ./cmd/qqt-module-check
        if ($LASTEXITCODE -ne 0) { throw 'Release module checker build failed.' }
        & $moduleChecker -client-root $targetClient
        if ($LASTEXITCODE -ne 0) { throw 'Built client failed its actual startup module policy.' }
    }
} finally { Pop-Location }
# Build player diagnostics from this source for every normal client delivery.
$netdiagRevision = (& git -C $workspace rev-parse HEAD | Out-String).Trim()
if ($LASTEXITCODE -ne 0) { throw 'Cannot identify diagnostic source revision.' }
& (Join-Path $workspace 'scripts\build-netdiag.ps1') `
    -OutDir (Join-Path $target 'tools\netdiag') -Version $appVersion `
    -GoExe $go.Source -CxxExe $env:QQT_SCALE_CXX -Revision $netdiagRevision
$manifestFileCount = New-ReleaseManifest $target $packageName
Copy-Item -LiteralPath (Join-Path $workspace 'deploy\windows\RELEASE.md') -Destination (Join-Path $releaseRoot 'README.md') -Force

$totalBytes = (Get-ChildItem -LiteralPath $target -Recurse -File | Measure-Object Length -Sum).Sum
$serverPackageName = $packageName + '-Server'
$clientPackageName = $packageName + '-Client'
$packageStagingRoot = Join-Path $releaseRoot '.package-staging'
$serverStage = Join-Path $packageStagingRoot $serverPackageName
$clientStage = Join-Path $packageStagingRoot $clientPackageName
$stagingPrefix = $releaseRoot.TrimEnd([IO.Path]::DirectorySeparatorChar) + [IO.Path]::DirectorySeparatorChar
if (-not $packageStagingRoot.StartsWith($stagingPrefix, [StringComparison]::OrdinalIgnoreCase)) {
    throw "Package staging directory escapes the workspace release directory: $packageStagingRoot"
}

# Build two self-contained package roots from the verified full release. The
# server keeps only the client data that the server and GM backend read; the
# playable client keeps the complete patched client tree.
if (Test-Path -LiteralPath $packageStagingRoot) {
    Remove-Item -LiteralPath $packageStagingRoot -Recurse -Force
}
New-Item -ItemType Directory -Force -Path $serverStage, $clientStage | Out-Null
try {
    $serverRootEntries = @(
        'QQTang-Server.exe',
        'QQTang-Server.exe.config',
        'start-server-windows.cmd',
        'start-security-monitor.cmd',
        'SECURITY-MONITOR.txt'
    )
    if (-not $WindowsOnly) {
        $serverRootEntries += @('start-server-linux-amd64.sh', 'start-server-linux-arm64.sh')
    }
    foreach ($relativePath in $serverRootEntries) {
        Copy-ReleaseEntry $target $serverStage $relativePath
    }
    Copy-Item -LiteralPath (Join-Path $workspace 'deploy\windows\README-server.txt') -Destination (Join-Path $serverStage 'README.txt') -Force
    $serverPayloadEntries = @(
        'configs\adventure-rules.json',
        'configs\break-egg-rewards.json',
        'configs\chat-filter.json',
        'configs\gm-settings.json',
        'configs\item-image-aliases.json',
        'configs\network.json',
        'configs\role-rules.json',
        'configs\server-directory-local-ui.json',
        'configs\starter-loadouts.json',
        'configs\models',
        'data',
        'runtime\bin\qqt-server-local.exe',
        'runtime\bin\qqt-security-monitor.exe',
        'runtime\bin\qqt-launcher-core.exe',
        'runtime\onnxruntime'
    )
    if (-not $WindowsOnly) {
        $serverPayloadEntries += @(
            'configs\server-directory-local-ui-linux-amd64.json',
            'configs\server-directory-local-ui-linux-arm64.json',
            'runtime\bin\qqt-server-linux-amd64',
            'runtime\bin\qqt-server-linux-arm64'
        )
    }
    foreach ($relativePath in $serverPayloadEntries) {
        Copy-ReleaseEntry $target $serverStage $relativePath
    }
    foreach ($relativePath in @(
        # The server GUI reuses the manager's client-target updater before
        # launching the server, so keep its endpoint INIs available.
        'DirCfg.ini',
        'p2psvrInfo.ini',
        'caserver.ini',
        'webserver.ini',
        # These files are read by the server's static catalog loaders.
        'config\avatarforge.ini',
        'config\Commodity.ini',
        'config\Continue.ini',
        'config\DealProp2.xml',
        'config\DLVersion.ini',
        'config\PetCfg.ini',
        'config\propdescrip.xml',
        'config\taskSys.pkg',
        'data\object.idx',
        'data\object.pkg',
        'map',
        'object\commodityCFG.py',
        'object\itemCFG.py',
        'object\mapElem',
        # These loose resources keep GM item and pet previews available. The
        # object archive still supplies the larger appearance catalog.
        'object\eye\eye123.img',
        'object\pet',
        'object\bg\bg1001_stand.img',
        'object\bomb\bomb1001_stand.img',
        'object\bomb\bomb1002_stand.img',
        'object\bomb\bomb1003_stand.img',
        'object\platform\platform32005_stand.img',
        'object\platform\platform32006_stand.img',
        'object\platform\platform32738_stand.img',
        'object\bg\bg1002_stand.img',
        'object\bomb\bomb1004_stand.img',
        'object\namecard\namecard1001_stand.img',
        'object\namecard\namecard1001_walk.img',
        'object\namecard\namecard1001_trigger.img',
        'res\uiRes\icon'
    )) {
        Copy-ReleaseEntry (Join-Path $target 'runtime\client-patched') (Join-Path $serverStage 'runtime\client-patched') $relativePath
    }

    foreach ($relativePath in @(
        'QQTang-Client.exe',
        'QQTang-Client.exe.config'
    )) {
        Copy-ReleaseEntry $target $clientStage $relativePath
    }
    foreach ($relativePath in @(
        # The client controller uses the server summary for the static shop
        # check and the network/trace files for remote login.
        'configs\network.json',
        'configs\server-directory-local-ui.json',
        'configs\sso-message-trace-stable.json',
        'runtime\bin\qqt-launcher-core.exe',
        'runtime\bin\qqt-launch-local.exe',
        'runtime\bin\qqt-player-log-export.exe',
        'runtime\bin\qqt-login-immediate.exe',
        'tools\netdiag',
        'runtime\patches\client-gameplay-patches.json',
        'runtime\client-patched'
    )) {
        Copy-ReleaseEntry $target $clientStage $relativePath
    }

    # Embed the build-time endpoint in the distributable client package. The
    # source configs/network.json remains unchanged for the next build.
    $clientNetworkPath = Join-Path $clientStage 'configs\network.json'
    $clientNetworkSettings = Get-Content -Raw -Encoding UTF8 -LiteralPath $clientNetworkPath | ConvertFrom-Json
    $clientNetworkSettings.client_server_ip = $clientAddress
    Write-ReleaseJson $clientNetworkPath $clientNetworkSettings 5

    if ($PlayerFeatures) {
        foreach ($relativePath in @('runtime\licenses\qqt-scale', 'runtime\patches\client-clear-scale.json',
                                   'runtime\patches\client-settlement-wallet.json')) {
            Copy-ReleaseEntry $target $clientStage $relativePath
        }
    }
    if ($HDAssetRoot) {
        Copy-ReleaseEntry $target $clientStage 'runtime\patches\dot-hd-assets.json'
    }
    $serverManifestCount = New-ReleaseManifest $serverStage $serverPackageName
    $clientManifestCount = New-ReleaseManifest $clientStage $clientPackageName

    if ($PortableOnly) {
        if ($PlayerFeatures) {
            & $python.Source (Join-Path $workspace 'scripts\verify-player-client.py') $clientStage
            if ($LASTEXITCODE -ne 0) { throw "Player client verification exited with $LASTEXITCODE" }
        }
        Add-Type -AssemblyName System.IO.Compression.FileSystem
        foreach ($package in @(
            @{ Stage = $serverStage; Name = $serverPackageName },
            @{ Stage = $clientStage; Name = $clientPackageName }
        )) {
            if ($ClientOnly -and $package.Name -eq $serverPackageName) { continue }
            $archivePath = [IO.Path]::GetFullPath((Join-Path $releaseRoot ($package.Name + '.zip')))
            if (-not $archivePath.StartsWith($releasePrefix, [StringComparison]::OrdinalIgnoreCase)) {
                throw "Portable archive escapes the release directory: $archivePath"
            }
            if (Test-Path -LiteralPath $archivePath) { Remove-Item -LiteralPath $archivePath -Force }
            [IO.Compression.ZipFile]::CreateFromDirectory($package.Stage, $archivePath,
                [IO.Compression.CompressionLevel]::Optimal, $true)
            if (-not (Test-ZipArchive $archivePath)) { throw "Portable archive is invalid: $archivePath" }
            Write-Host "Portable package: $archivePath"
        }
    }
    else {

    # Remove old ZIP deliverables with this build name; installers are the
    # only published package format.
    Get-ChildItem -LiteralPath $releaseRoot -File -Filter ($packageName + '*.zip') -ErrorAction SilentlyContinue |
        Remove-Item -Force

    $chineseMessages = Join-Path $workspace 'scripts\ChineseSimplified.isl'
    $chineseMessagesHash = (Get-FileHash -LiteralPath $chineseMessages -Algorithm SHA256).Hash.ToUpperInvariant()
    if ($chineseMessagesHash -ne 'E0B0B350E2245F3C5E65586DFE43D574F6E7F06F2261149ABA284954B3FC9A8D') {
        throw "Inno Setup Chinese messages SHA256 differs from the verified translation: $chineseMessagesHash"
    }
    $iscc = Resolve-ISCC
    $localOnlyInstaller = if ($releaseNetworkMode -eq 'local') { 1 } else { 0 }
    $serverInstallerBaseName = $serverPackageName + '-Setup'
    $script:serverInstallerPath = Join-Path $releaseRoot ($serverInstallerBaseName + '.exe')
    if (-not $script:serverInstallerPath.StartsWith($releasePrefix, [StringComparison]::OrdinalIgnoreCase)) {
        throw "Server installer output escapes the workspace release directory: $($script:serverInstallerPath)"
    }
    if (Test-Path -LiteralPath $script:serverInstallerPath) {
        Remove-Item -LiteralPath $script:serverInstallerPath -Force
    }
    & $iscc `
        ('/DStageDir=' + (ConvertTo-InnoDefinePath $serverStage)) `
        ('/DArtifactDir=' + (ConvertTo-InnoDefinePath $releaseRoot)) `
        ('/DChineseMessages=' + (ConvertTo-InnoDefinePath $chineseMessages)) `
        "/DAppVersion=$appVersion" `
        "/DLocalOnly=$localOnlyInstaller" `
        "/DOutputBaseFilename=$serverInstallerBaseName" `
        (Join-Path $workspace 'scripts\qqt-server-installer.iss')
    if ($LASTEXITCODE -ne 0) {
        throw "Server installer compilation exited with $LASTEXITCODE"
    }
    if (-not (Test-Path -LiteralPath $script:serverInstallerPath -PathType Leaf)) {
        throw "Server installer output is missing: $($script:serverInstallerPath)"
    }

    $script:installerPath = $null
    if (-not $PlayerFeatures) {
        Write-Host 'Skipping player installer because -PlayerFeatures is disabled.'
    }
    else {
        $installerScript = Join-Path $workspace 'scripts\qqt-practice-client-installer.iss'
        $verifyPlayerClient = Join-Path $workspace 'scripts\verify-player-client.py'
        & $python.Source $verifyPlayerClient $clientStage
        if ($LASTEXITCODE -ne 0) {
            throw "Player client verification exited with $LASTEXITCODE"
        }
        $installerBaseName = $clientPackageName + '-Setup'
        $script:installerPath = Join-Path $releaseRoot ($installerBaseName + '.exe')
        if (-not $script:installerPath.StartsWith($releasePrefix, [StringComparison]::OrdinalIgnoreCase)) {
            throw "Installer output escapes the workspace release directory: $($script:installerPath)"
        }
        Get-ChildItem -LiteralPath $releaseRoot -File -Filter ($installerBaseName + '.exe') -ErrorAction SilentlyContinue |
            Remove-Item -Force
        & $iscc `
            ('/DStageDir=' + (ConvertTo-InnoDefinePath $clientStage)) `
            ('/DArtifactDir=' + (ConvertTo-InnoDefinePath $releaseRoot)) `
            ('/DChineseMessages=' + (ConvertTo-InnoDefinePath $chineseMessages)) `
            "/DAppVersion=$appVersion" `
            "/DLocalOnly=$localOnlyInstaller" `
            "/DOutputBaseFilename=$installerBaseName" `
            $installerScript
        if ($LASTEXITCODE -ne 0) {
            throw "Player installer compilation exited with $LASTEXITCODE"
        }
        if (-not (Test-Path -LiteralPath $script:installerPath -PathType Leaf)) {
            throw "Player installer output is missing: $($script:installerPath)"
        }
    }
    }
}
finally {
    if (Test-Path -LiteralPath $packageStagingRoot) {
        Remove-Item -LiteralPath $packageStagingRoot -Recurse -Force
    }
}
Write-Host "Release ready: $target"
Write-Host "Full release files: $manifestFileCount; bytes: $totalBytes"
Write-Host "Server package files: $serverManifestCount"
Write-Host "Client package files: $clientManifestCount"
if ($installerPath) {
    $installerBytes = (Get-Item -LiteralPath $installerPath).Length
    Write-Host "Client installer bytes: $installerBytes; installer: $installerPath"
}
if ($serverInstallerPath) {
    $serverInstallerBytes = (Get-Item -LiteralPath $serverInstallerPath).Length
    Write-Host "Server installer bytes: $serverInstallerBytes; installer: $serverInstallerPath"
}
