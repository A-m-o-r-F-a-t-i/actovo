[CmdletBinding()]
param(
    [Parameter(Mandatory = $true)]
    [string] $Version,
    [Parameter(Mandatory = $true)]
    [ValidateSet('amd64', 'arm64')]
    [string] $Architecture,
    [Parameter(Mandatory = $true)]
    [string] $AgentDockArchive,
    [Parameter(Mandatory = $true)]
    [string] $AgentDockChecksumFile,
    [Parameter(Mandatory = $true)]
    [string] $CloudflaredBinary,
    [Parameter(Mandatory = $true)]
    [string] $OutputDirectory,
    [string] $CorePayloadDirectory = '',
    [string] $CoreOutputDirectory = '',
    [switch] $SignedBuild
)

Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'

function Resolve-RequiredFile {
    param([string] $Path, [string] $Description)

    if (-not (Test-Path -LiteralPath $Path -PathType Leaf)) {
        throw "$Description was not found: $Path"
    }
    return (Resolve-Path -LiteralPath $Path).Path
}

function Resolve-InnoSetupCompiler {
    $command = Get-Command 'ISCC.exe' -ErrorAction SilentlyContinue
    if ($null -ne $command -and -not [string]::IsNullOrWhiteSpace([string] $command.Source)) {
        return $command.Source
    }

    $candidates = @()
    if (-not [string]::IsNullOrWhiteSpace(${env:ProgramFiles(x86)})) {
        $candidates += (Join-Path ${env:ProgramFiles(x86)} 'Inno Setup 6\ISCC.exe')
    }
    if (-not [string]::IsNullOrWhiteSpace($env:ProgramFiles)) {
        $candidates += (Join-Path $env:ProgramFiles 'Inno Setup 6\ISCC.exe')
    }
    if (-not [string]::IsNullOrWhiteSpace($env:LOCALAPPDATA)) {
        $candidates += (Join-Path $env:LOCALAPPDATA 'Programs\Inno Setup 6\ISCC.exe')
    }
    foreach ($candidate in $candidates) {
        if (Test-Path -LiteralPath $candidate -PathType Leaf) {
            return (Resolve-Path -LiteralPath $candidate).Path
        }
    }
    throw "Inno Setup compiler was not found. Checked PATH and: $($candidates -join ', ')"
}

$archivePath = Resolve-RequiredFile -Path $AgentDockArchive -Description 'AgentDock archive'
$checksumPath = Resolve-RequiredFile -Path $AgentDockChecksumFile -Description 'AgentDock checksum file'
$cloudflaredPath = Resolve-RequiredFile -Path $CloudflaredBinary -Description 'cloudflared binary'

$expectedHash = ((Get-Content -LiteralPath $checksumPath -Raw).Trim() -split '\s+')[0].ToLowerInvariant()
$actualHash = (Get-FileHash -LiteralPath $archivePath -Algorithm SHA256).Hash.ToLowerInvariant()
if ($actualHash -ne $expectedHash) {
    throw "AgentDock archive SHA-256 mismatch. Expected $expectedHash, got $actualHash."
}

Add-Type -AssemblyName System.IO.Compression.FileSystem
$archive = [IO.Compression.ZipFile]::OpenRead($archivePath)
try {
    $entryNames = @($archive.Entries | ForEach-Object { $_.FullName.Replace('\', '/') })
    foreach ($requiredEntry in @(
        'actovo.exe',
        'actovo-migrate.exe',
        'ACTOVO.Workbench.exe',
        'actovo-arbiter.exe',
        'actovo-shim.exe',
        'actovo-tray-shim.exe',
        'actovo.ico',
        'wsl-helper/manifest.json',
        'wsl-helper/actovo-wsl-helper-linux-amd64',
        'wsl-helper/actovo-wsl-helper-linux-arm64',
        'share/agentdock/core-skills/manifest.json'
    )) {
        if ($entryNames -notcontains $requiredEntry) {
            throw "AgentDock archive does not contain required entry: $requiredEntry"
        }
    }
} finally {
    $archive.Dispose()
}

$cloudflaredSignature = Get-AuthenticodeSignature -LiteralPath $cloudflaredPath
if ($cloudflaredSignature.Status -ne [Management.Automation.SignatureStatus]::Valid) {
    throw "cloudflared Authenticode signature is not valid: $($cloudflaredSignature.StatusMessage)"
}

$iscc = Resolve-InnoSetupCompiler

$outputRoot = [IO.Path]::GetFullPath($OutputDirectory)
New-Item -ItemType Directory -Path $outputRoot -Force | Out-Null
$payloadRoot = Join-Path ([IO.Path]::GetTempPath()) ('agentdock-offline-payload-' + [Guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $payloadRoot -Force | Out-Null

try {
    $assetName = "agentdock_windows_$Architecture.zip"
    Copy-Item -LiteralPath $archivePath -Destination (Join-Path $payloadRoot $assetName) -Force
    Copy-Item -LiteralPath $checksumPath -Destination (Join-Path $payloadRoot "$assetName.sha256") -Force
    # cloudflared is an independent compatibility payload. Keep its internal name architecture-neutral.
    Copy-Item -LiteralPath $cloudflaredPath -Destination (Join-Path $payloadRoot 'cloudflared.exe') -Force
	# The outer Inno process must never spawn a console host, including probes
	# before ZIP extraction. Reuse the verified GUI shim as its native executor.
	$archive = [IO.Compression.ZipFile]::OpenRead($archivePath)
	try {
		$nativeEntry = $archive.GetEntry('actovo-tray-shim.exe')
		$nativeTarget = Join-Path $payloadRoot 'agentdock-setup-launcher.exe'
		[IO.Compression.ZipFileExtensions]::ExtractToFile($nativeEntry, $nativeTarget, $true)
		[IO.Compression.ZipFileExtensions]::ExtractToFile($archive.GetEntry('actovo-migrate.exe'), (Join-Path $payloadRoot 'actovo-migrate.exe'), $true)
		$image = [IO.File]::ReadAllBytes($nativeTarget)
		$pe = [BitConverter]::ToInt32($image, 0x3c)
		if ([BitConverter]::ToUInt16($image, $pe + 24 + 68) -ne 2) { throw 'Setup native launcher must use the Windows GUI subsystem.' }
	} finally { $archive.Dispose() }

    $arguments = @(
        "/DAppVersion=$Version",
        "/DOutputDir=$outputRoot",
        "/DOfflinePayloadDir=$payloadRoot"
    )
    if ($Architecture -eq 'arm64') {
        $arguments += '/DWindowsARM64=1'
    }
    if ($SignedBuild) {
        if ([string]::IsNullOrWhiteSpace($env:WINDOWS_SIGNING_CERT_BASE64) -or
            [string]::IsNullOrWhiteSpace($env:WINDOWS_SIGNING_CERT_PASSWORD)) {
            throw 'Windows signing secrets are required for a signed offline Setup.'
        }
        $signScript = Join-Path $PSScriptRoot 'sign-windows.ps1'
        $signCommand = "pwsh.exe -NoLogo -NoProfile -NonInteractive -ExecutionPolicy Bypass -File `$q$signScript`$q -Path `$q`$f`$q"
        $arguments += '/DSignedBuild=1'
        $arguments += "/Sagentdock-sign=$signCommand"
    }
    $arguments += (Join-Path $PSScriptRoot 'Actovo.iss')

    & $iscc @arguments
    if ($LASTEXITCODE -ne 0) {
        throw "ISCC failed with exit code $LASTEXITCODE."
    }

    $setupPath = Join-Path $outputRoot "ACTOVO-Setup-windows-$Architecture-v$Version.exe"
    if (-not (Test-Path -LiteralPath $setupPath -PathType Leaf)) {
        throw "Offline Setup was not produced: $setupPath"
    }
    if ($SignedBuild) {
        & (Join-Path $PSScriptRoot 'sign-windows.ps1') -Path $setupPath -VerifyOnly
    }

    $minimumExpectedSize = (Get-Item -LiteralPath $archivePath).Length + 1MB
    if ((Get-Item -LiteralPath $setupPath).Length -lt $minimumExpectedSize) {
        throw 'Offline Setup is unexpectedly small and may not contain cloudflared.'
    }

    if ($CorePayloadDirectory) {
        $corePayload = (Resolve-Path -LiteralPath $CorePayloadDirectory).Path
        $coreOutput = (Resolve-Path -LiteralPath $CoreOutputDirectory).Path
        $coreArguments = @(
            "/DAppVersion=$Version",
            "/DTargetArchitecture=$Architecture",
            "/DOutputDir=$coreOutput",
            "/DCorePayloadDir=$corePayload"
        )
        if ($Architecture -eq 'arm64') { $coreArguments += '/DWindowsARM64=1' }
        if ($SignedBuild) { $coreArguments += @('/DSignedBuild=1', "/Sagentdock-sign=$signCommand") }
        & $iscc @coreArguments (Join-Path $PSScriptRoot 'ActovoCore.iss')
        if ($LASTEXITCODE -ne 0) { throw "ACTOVO Core Setup compilation failed with exit code $LASTEXITCODE." }
        $coreSetup = Resolve-RequiredFile -Path (Join-Path $coreOutput "ACTOVO-Core-Setup-windows-$Architecture-v$Version.exe") -Description 'ACTOVO Core Setup'
        if ($SignedBuild) { & (Join-Path $PSScriptRoot 'sign-windows.ps1') -Path $coreSetup -VerifyOnly }
    }

    Write-Host "Offline Windows Setup created: $setupPath"
    Write-Output $setupPath
} finally {
    Remove-Item -LiteralPath $payloadRoot -Recurse -Force -ErrorAction SilentlyContinue
}
