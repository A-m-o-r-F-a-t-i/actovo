[CmdletBinding()]
param(
    [string] $InstallerPath = '',
    [string] $Version = 'latest',
    [string] $ReleaseBaseUrl = '',
    [int] $Port = 18765,
    [string] $CompletionFile = ''
)

Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'

if (-not $InstallerPath) {
    $InstallerPath = Join-Path $PSScriptRoot '..\install\install.ps1'
}
$resolvedInstaller = Resolve-Path -LiteralPath $InstallerPath
$testRoot = Join-Path ([IO.Path]::GetTempPath()) ('actovo-installer-e2e-' + [Guid]::NewGuid().ToString('N'))
$installDir = Join-Path $testRoot 'bin'
$binaryPath = Join-Path $installDir 'actovo-cli.exe'
$trayBinaryPath = Join-Path $installDir 'ACTOVO.exe'
$trayIconPath = Join-Path $installDir 'actovo.ico'
$runtimeManifestPath = Join-Path $testRoot 'runtime.json'
$desktopVersionPath = Join-Path $testRoot 'desktop-version.txt'
$tokenPath = Join-Path $testRoot 'auth-token.dpapi'
$runKey = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Run'
$runValueName = 'ACTOVO'
$trayRunValueName = 'ACTOVOTray'
$healthUrl = "http://127.0.0.1:$Port/healthz"
$originalUserPath = [Environment]::GetEnvironmentVariable('Path', 'User')
$originalReleaseBaseUrl = $env:ACTOVO_RELEASE_BASE_URL
if ($ReleaseBaseUrl) {
    $env:ACTOVO_RELEASE_BASE_URL = $ReleaseBaseUrl
}

function Stop-TestACTOVO {
    $generationRoot = [IO.Path]::GetFullPath((Join-Path $testRoot 'versions')) + '\'
    Get-Process -Name 'ACTOVO' -ErrorAction SilentlyContinue | Where-Object {
        try {
            $processPath = [IO.Path]::GetFullPath($_.Path)
            $processPath.Equals($trayBinaryPath, [StringComparison]::OrdinalIgnoreCase) -or
                $processPath.StartsWith($generationRoot, [StringComparison]::OrdinalIgnoreCase)
        } catch {
            $false
        }
    } | Stop-Process -Force -ErrorAction SilentlyContinue

    if ((Test-Path -LiteralPath $binaryPath -PathType Leaf) -and (Test-Path -LiteralPath $runtimeManifestPath -PathType Leaf)) {
        & $binaryPath service stop --runtime-root $testRoot | Out-Null
        if ($LASTEXITCODE -ne 0) {
            Write-Warning "Test Core stop failed: $LASTEXITCODE"
        }
    }
}

function Assert-ACTOVOHealthy {
    $response = Invoke-WebRequest -UseBasicParsing -Uri $healthUrl -TimeoutSec 5
    if ($response.StatusCode -ne 200) {
        throw "Unexpected ACTOVO health status: $($response.StatusCode)"
    }
    if (-not (Test-Path -LiteralPath $binaryPath -PathType Leaf)) {
        throw "ACTOVO binary was not installed: $binaryPath"
    }
    if (-not (Test-Path -LiteralPath $trayIconPath -PathType Leaf)) {
        throw "ACTOVO tray icon was not installed: $trayIconPath"
    }
    if (-not (Test-Path -LiteralPath $trayBinaryPath -PathType Leaf)) {
        throw "ACTOVO tray was not installed: $trayBinaryPath"
    }
    if (-not (Test-Path -LiteralPath $runtimeManifestPath -PathType Leaf)) {
        throw "ACTOVO runtime manifest was not created: $runtimeManifestPath"
    }
    if (-not (Test-Path -LiteralPath $desktopVersionPath -PathType Leaf)) {
        throw "ACTOVO desktop version marker was not created: $desktopVersionPath"
    }
    $installedVersion = (& $binaryPath version --json | ConvertFrom-Json).version
    $desktopVersion = (Get-Content -LiteralPath $desktopVersionPath -Raw).Trim()
    if ($desktopVersion -ne ("v" + ([string] $installedVersion).TrimStart('v'))) {
        throw "ACTOVO desktop version marker does not match the installed core: $desktopVersion / $installedVersion"
    }
    $runtimeManifest = Get-Content -LiteralPath $runtimeManifestPath -Raw | ConvertFrom-Json
    if ($runtimeManifest.tunnel_mode -ne 'none' -or $runtimeManifest.local_mcp_url -ne "http://127.0.0.1:$Port/mcp") {
        throw 'ACTOVO runtime manifest contains unexpected local settings.'
    }
    if (-not [string]::Equals(
        [IO.Path]::GetFullPath([string] $runtimeManifest.install_root),
        [IO.Path]::GetFullPath($testRoot),
        [StringComparison]::OrdinalIgnoreCase)) {
        throw "ACTOVO runtime manifest install_root does not match the real runtime root: $($runtimeManifest.install_root) / $testRoot"
    }
    foreach ($entry in @(
        @{ Name = 'actovo_binary'; Expected = $binaryPath },
        @{ Name = 'tray_binary'; Expected = $trayBinaryPath }
    )) {
        $recordedPath = [string] $runtimeManifest.($entry.Name)
        if (-not [string]::Equals(
            [IO.Path]::GetFullPath($recordedPath),
            [IO.Path]::GetFullPath([string] $entry.Expected),
            [StringComparison]::OrdinalIgnoreCase)) {
            throw "ACTOVO runtime manifest $($entry.Name) does not match the installed file: $recordedPath / $($entry.Expected)"
        }
        if (-not (Test-Path -LiteralPath $recordedPath -PathType Leaf)) {
            throw "ACTOVO runtime manifest $($entry.Name) records a missing file: $recordedPath"
        }
    }
    if (-not (Test-Path -LiteralPath $tokenPath -PathType Leaf)) {
        throw "ACTOVO DPAPI token was not created: $tokenPath"
    }
    $startupCommand = Get-ItemPropertyValue -LiteralPath $runKey -Name $runValueName -ErrorAction Stop
    $trayStartupCommand = Get-ItemPropertyValue -LiteralPath $runKey -Name $trayRunValueName -ErrorAction Stop
    if (-not $trayStartupCommand.Contains($trayBinaryPath) -or -not $trayStartupCommand.Contains('--background')) {
        throw "ACTOVO tray HKCU startup command is incorrect: $trayStartupCommand"
    }
    if (-not $startupCommand.Contains($trayBinaryPath) -or
        -not $startupCommand.Contains('--start-core') -or
        -not $startupCommand.Contains('--runtime-root') -or
        -not $startupCommand.Contains($testRoot)) {
        throw "ACTOVO core HKCU startup command is not native: $startupCommand"
    }
    if ($startupCommand.Contains('powershell.exe') -or $startupCommand.Contains('start-actovo.ps1')) {
        throw "ACTOVO core HKCU startup command still uses the legacy launcher: $startupCommand"
    }

    $userHome = [Environment]::GetFolderPath('UserProfile')
    $skillRoot = Join-Path $userHome '.actovo\skills'
    $systemRoot = Join-Path $skillRoot '.system'
    $systemMarker = Join-Path $systemRoot '.actovo-system-skills.marker'
    if (-not (Test-Path -LiteralPath $systemMarker -PathType Leaf)) {
        throw "System Skill marker was not created: $systemMarker"
    }
    foreach ($skill in @('actovo-user-guide', 'skill-authoring', 'skill-installation')) {
        $statePath = Join-Path $skillRoot ".state\$skill.json"
        $state = Get-Content -LiteralPath $statePath -Raw | ConvertFrom-Json
        if (-not $state.active_version -or -not $state.system) {
            throw "System Skill has no active system selection: $skill"
        }
        $documentPath = Join-Path $systemRoot "$skill\SKILL.md"
        if (-not (Test-Path -LiteralPath $documentPath -PathType Leaf)) {
            throw "System Skill document was not installed: $documentPath"
        }
    }
}

function Assert-RedirectedManifestRecovery {
    $stableBinary = $binaryPath
    if (-not (Test-Path -LiteralPath $stableBinary -PathType Leaf)) {
        throw "ACTOVO stable binary was not installed: $stableBinary"
    }

    $manifest = Get-Content -LiteralPath $runtimeManifestPath -Raw | ConvertFrom-Json
    $staleRoot = Join-Path ([IO.Path]::GetTempPath()) ('actovo-msix-stale-' + [Guid]::NewGuid().ToString('N'))
    $manifest.install_root = $staleRoot
    $manifest.actovo_binary = Join-Path $staleRoot 'bin\actovo-cli.exe'
    $manifest.tray_binary = Join-Path $staleRoot 'bin\ACTOVO.exe'
    $manifest | Add-Member -Force -NotePropertyName actovo_launcher -NotePropertyValue (Join-Path $staleRoot 'start-actovo.ps1')
    if ($null -ne $manifest.PSObject.Properties['cloudflared_binary'] -and
        -not [string]::IsNullOrWhiteSpace([string] $manifest.cloudflared_binary)) {
        $manifest.cloudflared_binary = Join-Path $staleRoot 'bin\cloudflared.exe'
    }
    if ($null -ne $manifest.PSObject.Properties['cloudflared_launcher'] -and
        -not [string]::IsNullOrWhiteSpace([string] $manifest.cloudflared_launcher)) {
        $manifest.cloudflared_launcher = Join-Path $staleRoot 'start-cloudflared.ps1'
    }
    [IO.File]::WriteAllText(
        $runtimeManifestPath,
        ($manifest | ConvertTo-Json -Depth 4),
        (New-Object System.Text.UTF8Encoding($false)))

    if (Test-Path -LiteralPath $manifest.actovo_binary -PathType Leaf) {
        throw 'Issue #22 fixture is invalid: stale core path unexpectedly exists.'
    }
    & $stableBinary service restart --runtime-root $testRoot | Out-Null
    if ($LASTEXITCODE -ne 0) {
        throw "ACTOVO native service restart could not recover a redirected runtime manifest: $LASTEXITCODE"
    }

    $response = Invoke-WebRequest -UseBasicParsing -Uri $healthUrl -TimeoutSec 5
    if ($response.StatusCode -ne 200) {
        throw "ACTOVO redirected manifest recovery health check failed: $($response.StatusCode)"
    }
    $after = Get-Content -LiteralPath $runtimeManifestPath -Raw | ConvertFrom-Json
    if (-not [string]::Equals(
        [IO.Path]::GetFullPath([string] $after.install_root),
        [IO.Path]::GetFullPath($staleRoot),
        [StringComparison]::OrdinalIgnoreCase)) {
        throw 'Issue #22 recovery test was masked by rewriting runtime.json before restart completed.'
    }
}

$identity = [System.Security.Principal.WindowsIdentity]::GetCurrent()
$principal = [System.Security.Principal.WindowsPrincipal]::new($identity)
if ($principal.IsInRole([System.Security.Principal.WindowsBuiltInRole]::Administrator)) {
    throw 'Windows installer E2E must run as a non-administrator.'
}

try {
    & $resolvedInstaller `
        -Version $Version `
        -InstallDir $installDir `
        -RegisterStartup `
        -TunnelMode none `
        -Port $Port `
        -AuthToken 'actovo-e2e-token'

    Assert-ACTOVOHealthy
    $tokenHashBeforeUpgrade = (Get-FileHash -LiteralPath $tokenPath -Algorithm SHA256).Hash

    # 第二次执行必须覆盖正在运行的二进制，并保留已有 DPAPI Token。
    & $resolvedInstaller `
        -Version $Version `
        -InstallDir $installDir `
        -RegisterStartup `
        -TunnelMode none `
        -Port $Port

    Assert-ACTOVOHealthy
    $tokenHashAfterUpgrade = (Get-FileHash -LiteralPath $tokenPath -Algorithm SHA256).Hash
    if ($tokenHashBeforeUpgrade -ne $tokenHashAfterUpgrade) {
        throw 'ACTOVO DPAPI token changed during an in-place upgrade.'
    }

    Assert-RedirectedManifestRecovery
    Write-Host 'ACTOVO Windows full install, in-place upgrade, and redirected manifest recovery passed.'
}
finally {
    Stop-TestACTOVO
    Remove-ItemProperty -LiteralPath $runKey -Name $runValueName -ErrorAction SilentlyContinue
    Remove-ItemProperty -LiteralPath $runKey -Name $trayRunValueName -ErrorAction SilentlyContinue
    Remove-Item -LiteralPath $testRoot -Recurse -Force -ErrorAction SilentlyContinue
    [Environment]::SetEnvironmentVariable('Path', $originalUserPath, 'User')
    $env:ACTOVO_RELEASE_BASE_URL = $originalReleaseBaseUrl
}

if ($CompletionFile) {
    New-Item -ItemType File -Path $CompletionFile -Force | Out-Null
}
