#requires -Version 7.0
[CmdletBinding()]
param(
    [ValidateSet('amd64','arm64')][string[]] $Architectures = @('amd64','arm64'),
    [string] $OutputDirectory = '',
    [string] $CloudflaredBinary = '',
    [switch] $SignedBuild,
    [switch] $Candidate
)
Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
$repository = (Resolve-Path (Join-Path $PSScriptRoot '..\..')).Path
if ([string]::IsNullOrWhiteSpace($OutputDirectory)) { $OutputDirectory = Join-Path $repository 'dist\windows-release' }
$outputRoot = [IO.Path]::GetFullPath($OutputDirectory)
$releaseRoot = Join-Path $outputRoot 'release'
$headlessRoot = Join-Path $outputRoot 'headless'
New-Item -ItemType Directory -Force -Path $outputRoot,$releaseRoot,$headlessRoot | Out-Null
$version = (& go -C $repository run ./tools/release version).Trim()
if ($LASTEXITCODE -ne 0 -or $version -notmatch '^\d+\.\d+\.\d+$') { throw 'Could not read the release version.' }
if ($version -eq '1.1.2' -and -not $Candidate) {
    & go -C $repository run ./tools/release verify-acceptance (Join-Path $repository 'docs/releases/v1.1.2-acceptance.json')
    if ($LASTEXITCODE -ne 0) { throw 'Formal 1.1.2 build is blocked. Use -Candidate only for isolated verification, never as release acceptance.' }
}
$sourceChanges = @(& git -C $repository status --porcelain)
if ($LASTEXITCODE -ne 0) { throw 'Could not inspect source state.' }
if (-not $Candidate -and $version -eq '1.1.2' -and $sourceChanges.Count -gt 0) { throw 'Formal release requires a clean verified source commit.' }
$commit = (& git -C $repository rev-parse HEAD).Trim()
if ($LASTEXITCODE -ne 0) { throw 'Could not read the source commit.' }
$buildDate = [DateTime]::UtcNow.ToString('yyyy-MM-ddTHH:mm:ssZ')
$ldflags = "-s -w -X github.com/A-m-o-r-F-a-t-i/actovo/internal/buildinfo.Commit=$commit -X github.com/A-m-o-r-F-a-t-i/actovo/internal/buildinfo.BuildDate=$buildDate"
$originalGoOS,$originalGoArch,$originalCGO = $env:GOOS,$env:GOARCH,$env:CGO_ENABLED
$utf8 = [Text.UTF8Encoding]::new($false)

function Assert-NativeExit([string] $Operation) {
    if ($LASTEXITCODE -ne 0) { throw "$Operation failed with exit code $LASTEXITCODE." }
}
function Write-Checksum([string] $Path) {
    $hash = (Get-FileHash -LiteralPath $Path -Algorithm SHA256).Hash.ToLowerInvariant()
    [IO.File]::WriteAllText("$Path.sha256", "$hash  $([IO.Path]::GetFileName($Path))`n", $utf8)
}

$headlessAssets = [ordered]@{}
Push-Location $repository
try {
    if ([string]::IsNullOrWhiteSpace($CloudflaredBinary)) {
        $CloudflaredBinary = Join-Path $outputRoot 'cloudflared.exe'
        $url = 'https://github.com/cloudflare/cloudflared/releases/latest/download/cloudflared-windows-amd64.exe'
        for ($attempt = 1; $attempt -le 4; $attempt++) {
            try { Invoke-WebRequest -Uri $url -OutFile $CloudflaredBinary -TimeoutSec 120; break }
            catch { if ($attempt -eq 4) { throw }; Start-Sleep -Seconds 2 }
        }
    }
    $CloudflaredBinary = (Resolve-Path -LiteralPath $CloudflaredBinary).Path
    $signature = Get-AuthenticodeSignature -LiteralPath $CloudflaredBinary
    if ($signature.Status -ne [Management.Automation.SignatureStatus]::Valid) { throw 'The official cloudflared payload has an invalid Authenticode signature.' }
    if ($SignedBuild -and ([string]::IsNullOrWhiteSpace($env:WINDOWS_SIGNING_CERT_BASE64) -or [string]::IsNullOrWhiteSpace($env:WINDOWS_SIGNING_CERT_PASSWORD))) { throw 'SignedBuild requires both Windows signing secrets.' }
    if (-not $SignedBuild) { Write-Host 'AgentDock payloads are explicitly unsigned; cloudflared signature verification remains required.' }

    $helperRoot = Join-Path $outputRoot 'wsl-helper'
    & (Join-Path $PSScriptRoot 'build-wsl-helper-payload.ps1') -OutputDirectory $helperRoot
    foreach ($architecture in $Architectures | Select-Object -Unique) {
        $payload = Join-Path $outputRoot "payload-$architecture"
        $panel = Join-Path $outputRoot "control-panel-$architecture"
        New-Item -ItemType Directory -Force -Path $payload,$panel | Out-Null
        $env:CGO_ENABLED = '0'; $env:GOOS = 'windows'; $env:GOARCH = $architecture
        & go build -trimpath -ldflags $ldflags -o (Join-Path $payload 'actovo-core.exe') ./cmd/actovo
        Assert-NativeExit 'Core build'
        & go build -trimpath -ldflags '-s -w' -o (Join-Path $payload 'actovo-migrate.exe') ./cmd/actovo-migrate
        Assert-NativeExit 'Data migration helper build'
        & go build -trimpath -ldflags '-s -w' -o (Join-Path $payload 'actovo-arbiter.exe') ./cmd/actovo-arbiter
        Assert-NativeExit 'Arbiter build'
        & go build -trimpath -ldflags '-s -w' -o (Join-Path $payload 'actovo-shim.exe') ./cmd/actovo-shim
        Assert-NativeExit 'CUI shim build'
        & go build -trimpath -ldflags '-s -w -H=windowsgui' -o (Join-Path $payload 'actovo-tray-shim.exe') ./cmd/actovo-shim
        Assert-NativeExit 'GUI shim build'
        $wailsDir = Join-Path $repository 'desktop\app'
        $prevGoWork = $env:GOWORK
        try {
            $env:GOWORK = 'off'
            Push-Location $wailsDir
            try {
                & wails build -platform "windows/$architecture" -o 'ACTOVO.exe' -s
                Assert-NativeExit "Wails desktop build ($architecture)"
            } finally {
                Pop-Location
            }
        } finally {
            $env:GOWORK = $prevGoWork
        }
        $wailsExe = Join-Path $wailsDir 'build\bin\ACTOVO.exe'
        if (-not (Test-Path -LiteralPath $wailsExe -PathType Leaf)) { throw "Wails desktop binary is missing: $wailsExe" }
        Copy-Item -LiteralPath $wailsExe -Destination (Join-Path $payload 'ACTOVO.exe') -Force
        Copy-Item -LiteralPath (Join-Path $PSScriptRoot 'assets\actovo.ico') -Destination (Join-Path $payload 'actovo.ico') -Force
        & python ./packaging/build-core-skill-bundle.py --output (Join-Path $payload 'share\actovo\core-skills')
        Assert-NativeExit 'Core Skill bundle'
        Copy-Item -LiteralPath (Join-Path $repository 'LICENSE') -Destination (Join-Path $payload 'share\actovo\LICENSE') -Force
        if (Test-Path -LiteralPath (Join-Path $payload 'wsl-helper')) { Remove-Item -LiteralPath (Join-Path $payload 'wsl-helper') -Recurse -Force }
        Copy-Item -LiteralPath $helperRoot -Destination (Join-Path $payload 'wsl-helper') -Recurse
        if ($SignedBuild) {
            & (Join-Path $PSScriptRoot 'sign-windows.ps1') -Path @('actovo-core.exe','actovo-migrate.exe','ACTOVO.exe','actovo-arbiter.exe','actovo-shim.exe','actovo-tray-shim.exe').ForEach({ Join-Path $payload $_ })
        }
        $archive = Join-Path $releaseRoot "actovo_windows_$architecture.zip"
        $paths = @('actovo-core.exe','actovo-migrate.exe','ACTOVO.exe','actovo-arbiter.exe','actovo-shim.exe','actovo-tray-shim.exe','actovo.ico','share','wsl-helper').ForEach({ Join-Path $payload $_ })
        Compress-Archive -LiteralPath $paths -DestinationPath $archive -Force
        Write-Checksum $archive
        $corePayload = Join-Path $outputRoot "core-payload-$architecture"
        $coreShare = Join-Path $corePayload 'share\actovo'
        New-Item -ItemType Directory -Force -Path $coreShare | Out-Null
        Copy-Item -LiteralPath (Join-Path $payload 'actovo-core.exe') -Destination (Join-Path $corePayload 'actovo.exe') -Force
        Copy-Item -LiteralPath (Join-Path $payload 'actovo-migrate.exe') -Destination (Join-Path $corePayload 'actovo-migrate.exe') -Force
        Copy-Item -LiteralPath (Join-Path $payload 'share\actovo\core-skills') -Destination $coreShare -Recurse -Force
        $coreResources = @(
            (Join-Path $repository 'LICENSE'),
            (Join-Path $repository 'packaging\core\config.example.toml'),
            (Join-Path $PSScriptRoot 'assets\actovo.ico')
        )
        Copy-Item -LiteralPath $coreResources -Destination $coreShare -Force
        $coreArchive = Join-Path $headlessRoot "ACTOVO-Core-windows-$architecture-v$version.zip"
        $coreFiles = @('actovo.exe', 'actovo-migrate.exe', 'share').ForEach({ Join-Path $corePayload $_ })
        Compress-Archive -LiteralPath $coreFiles -DestinationPath $coreArchive -Force
        Write-Checksum $coreArchive
        $parameters = @{
            Version=$version; Architecture=$architecture; AgentDockArchive=$archive
            AgentDockChecksumFile="$archive.sha256"; CloudflaredBinary=$CloudflaredBinary; OutputDirectory=$releaseRoot
            CorePayloadDirectory=$corePayload; CoreOutputDirectory=$headlessRoot
        }
        if ($SignedBuild) { $parameters.SignedBuild=$true }
        & (Join-Path $PSScriptRoot 'build-windows-offline-setup.ps1') @parameters
        $setup = Join-Path $releaseRoot "ACTOVO-Setup-windows-$architecture-v$version.exe"
        if (-not (Test-Path -LiteralPath $setup -PathType Leaf)) { throw "Setup payload is missing: $architecture" }
        Write-Checksum $setup
        $coreSetup = Join-Path $headlessRoot "ACTOVO-Core-Setup-windows-$architecture-v$version.exe"
        Write-Checksum $coreSetup
        foreach ($coreAsset in @($coreArchive, $coreSetup)) {
            $headlessAssets[[IO.Path]::GetFileName($coreAsset)] = (Get-FileHash -LiteralPath $coreAsset -Algorithm SHA256).Hash.ToLowerInvariant()
        }
        Write-Host "Windows $architecture release assets ready."
    }
    Copy-Item -LiteralPath (Join-Path $repository 'scripts\install\install.ps1') -Destination (Join-Path $releaseRoot 'install.ps1') -Force
    Write-Checksum (Join-Path $releaseRoot 'install.ps1')
    [ordered]@{
        version=$version; channel=$(if($Candidate){'candidate-not-released'}else{'release'}); source_dirty=($sourceChanges.Count -gt 0); changed_paths=$sourceChanges; commit=$commit; build_date=$buildDate; platforms=@($Architectures | ForEach-Object {"windows/$_"})
        agentdock_authenticode=$(if($SignedBuild){'signed'}else{'unsigned'}); cloudflared_authenticode='valid'
        wsl_helpers='Windows feature payload only; no separate Linux release'
        headless_assets=$headlessAssets
    } | ConvertTo-Json -Depth 4 | Set-Content -LiteralPath (Join-Path $outputRoot 'build-report.json') -Encoding utf8NoBOM
} finally {
    $env:GOOS=$originalGoOS; $env:GOARCH=$originalGoArch; $env:CGO_ENABLED=$originalCGO
    Pop-Location
}
