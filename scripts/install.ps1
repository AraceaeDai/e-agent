[CmdletBinding()]
param(
    [string]$Version = $env:EAGENT_VERSION,
    [string]$InstallDir = $env:EAGENT_INSTALL_DIR,
    [string]$Repo = $env:EAGENT_REPO,
    [string]$ReleaseBaseUrl = $env:EAGENT_RELEASE_BASE_URL,
    [switch]$Uninstall,
    [switch]$NoPathUpdate
)

$ErrorActionPreference = 'Stop'

if ([string]::IsNullOrWhiteSpace($Repo)) {
    $Repo = 'AraceaeDai/e-agent'
}
if ([string]::IsNullOrWhiteSpace($Version)) {
    $Version = 'latest'
}
if ([string]::IsNullOrWhiteSpace($ReleaseBaseUrl)) {
    $ReleaseBaseUrl = "https://github.com/$Repo/releases"
}
$ReleaseBaseUrl = $ReleaseBaseUrl.TrimEnd('/')

if ([string]::IsNullOrWhiteSpace($InstallDir)) {
    if ($env:LOCALAPPDATA) {
        $InstallDir = Join-Path $env:LOCALAPPDATA 'eagent\bin'
    } else {
        $InstallDir = Join-Path $HOME '.local\bin'
    }
}

if ($Uninstall) {
    $destExe = Join-Path $InstallDir 'eagent.exe'
    if (Test-Path -Path $destExe -PathType Leaf) {
        Remove-Item -Path $destExe -Force
        Write-Host "Removed $destExe"
    } else {
        Write-Host "eagent.exe is not installed at $destExe"
    }
    $configRoot = if ($env:APPDATA) { Join-Path $env:APPDATA 'eagent' } else { Join-Path $HOME '.config\eagent' }
    Write-Host "Sessions and config under $configRoot were preserved."
    return
}

if ($PSVersionTable.PSVersion.Major -lt 6) {
    [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12
}

$iwrCommon = @{}
if ($PSVersionTable.PSVersion.Major -lt 6) {
    $iwrCommon['UseBasicParsing'] = $true
}

function Get-TargetArch {
    try {
        $osArch = [System.Runtime.InteropServices.RuntimeInformation]::OSArchitecture.ToString()
        switch ($osArch) {
            'X64' { return 'amd64' }
            'Arm64' { return 'arm64' }
            default { throw "Unsupported Windows architecture: $osArch" }
        }
    } catch [System.Management.Automation.RuntimeException] {
        if ($_.Exception.Message -like 'Unsupported Windows architecture:*') {
            throw
        }
    }

    $rawArch = if ($env:PROCESSOR_ARCHITEW6432) { $env:PROCESSOR_ARCHITEW6432 } else { $env:PROCESSOR_ARCHITECTURE }
    switch ($rawArch) {
        'AMD64' { return 'amd64' }
        'ARM64' { return 'arm64' }
        default { throw "Unsupported Windows architecture: $rawArch" }
    }
}

function Resolve-LatestTag {
    param(
        [string]$BaseUrl,
        [string]$Repository,
        [hashtable]$IwrArgs
    )

    $latestUrl = "$BaseUrl/latest"
    $effectiveUrl = $null

    foreach ($method in @('Head', 'Get')) {
        try {
            $resp = Invoke-WebRequest -Uri $latestUrl -Method $method -MaximumRedirection 10 @IwrArgs
            if ($resp -and $resp.BaseResponse) {
                if ($resp.BaseResponse.PSObject.Properties['ResponseUri'] -and $resp.BaseResponse.ResponseUri) {
                    $effectiveUrl = $resp.BaseResponse.ResponseUri.AbsoluteUri
                } elseif ($resp.BaseResponse.PSObject.Properties['RequestMessage'] -and $resp.BaseResponse.RequestMessage -and $resp.BaseResponse.RequestMessage.RequestUri) {
                    $effectiveUrl = $resp.BaseResponse.RequestMessage.RequestUri.AbsoluteUri
                }
            }
            if ($effectiveUrl) {
                break
            }
        } catch {
            if ($method -eq 'Get') {
                throw "Failed to resolve latest release from ${latestUrl}: $($_.Exception.Message)"
            }
        }
    }

    if ($effectiveUrl -and $effectiveUrl -match '/tag/([^/?#]+)') {
        return $Matches[1]
    }
    throw "No published release found for $Repository. Check $BaseUrl or install from source with: go install github.com/AraceaeDai/e-agent/go/cmd/eagent@latest"
}

function Add-ToUserPath {
    param([string]$TargetDir)

    $normalizedTarget = $TargetDir.TrimEnd('\', '/')
    $userPath = [Environment]::GetEnvironmentVariable('Path', 'User')
    $entries = @()
    if ($userPath) {
        $entries = @($userPath -split ';' | Where-Object { $_ -and $_.Trim() -ne '' })
    }

    $exists = $false
    foreach ($entry in $entries) {
        if ($entry.Trim().TrimEnd('\', '/').Equals($normalizedTarget, [System.StringComparison]::OrdinalIgnoreCase)) {
            $exists = $true
            break
        }
    }

    if (-not $exists) {
        $newUserPath = if ($entries.Count -gt 0) { ($entries + $TargetDir) -join ';' } else { $TargetDir }
        [Environment]::SetEnvironmentVariable('Path', $newUserPath, 'User')
        Write-Host "Added $TargetDir to user PATH (open a new terminal if needed)."
    }

    $sessionEntries = @()
    if ($env:Path) {
        $sessionEntries = @($env:Path -split ';' | Where-Object { $_ -and $_.Trim() -ne '' })
    }
    $inSession = $false
    foreach ($entry in $sessionEntries) {
        if ($entry.Trim().TrimEnd('\', '/').Equals($normalizedTarget, [System.StringComparison]::OrdinalIgnoreCase)) {
            $inSession = $true
            break
        }
    }
    if (-not $inSession) {
        $env:Path = if ($env:Path) { "$TargetDir;$env:Path" } else { $TargetDir }
    }
}

$arch = Get-TargetArch
if ($Version -eq 'latest') {
    $tag = Resolve-LatestTag -BaseUrl $ReleaseBaseUrl -Repository $Repo -IwrArgs $iwrCommon
} else {
    $tag = $Version.Trim()
    if (-not $tag.StartsWith('v')) {
        $tag = "v$tag"
    }
}

if ($tag -notmatch '^v[0-9]+\.[0-9]+\.[0-9]+([-.+][0-9A-Za-z.-]+)?$') {
    throw "Invalid release tag '$tag' (expected semver tag like v0.1.0)."
}

$archive = "eagent_${tag}_windows_${arch}.zip"
$archiveUrl = "$ReleaseBaseUrl/download/$tag/$archive"
$checksumsUrl = "$ReleaseBaseUrl/download/$tag/checksums.txt"

$tmpDir = Join-Path ([System.IO.Path]::GetTempPath()) ("eagent-install-" + [guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $tmpDir -Force | Out-Null

try {
    $archivePath = Join-Path $tmpDir $archive
    $checksumsPath = Join-Path $tmpDir 'checksums.txt'

    Write-Host "Downloading eagent $tag (windows/$arch)..."
    Invoke-WebRequest -Uri $archiveUrl -OutFile $archivePath @iwrCommon
    Invoke-WebRequest -Uri $checksumsUrl -OutFile $checksumsPath @iwrCommon

    $expectedSha = $null
    foreach ($line in (Get-Content -Path $checksumsPath)) {
        $trimmed = $line.Trim()
        if (-not $trimmed) { continue }
        $parts = $trimmed -split '\s+', 2
        if ($parts.Count -eq 2) {
            $fileName = $parts[1].TrimStart('*').Trim()
            if ($fileName -eq $archive) {
                $expectedSha = $parts[0].ToLowerInvariant()
                break
            }
        }
    }
    if (-not $expectedSha) {
        throw "Checksum entry for $archive not found in checksums.txt."
    }

    $actualSha = (Get-FileHash -Path $archivePath -Algorithm SHA256).Hash.ToLowerInvariant()
    if ($actualSha -ne $expectedSha) {
        throw "Checksum mismatch for ${archive}: expected $expectedSha, got $actualSha"
    }

    $extractDir = Join-Path $tmpDir 'extract'
    Expand-Archive -Path $archivePath -DestinationPath $extractDir -Force

    $extractedExe = Join-Path $extractDir 'eagent.exe'
    if (-not (Test-Path -Path $extractedExe -PathType Leaf)) {
        throw "eagent.exe not found inside $archive."
    }

    New-Item -ItemType Directory -Path $InstallDir -Force | Out-Null
    $destExe = Join-Path $InstallDir 'eagent.exe'
    Copy-Item -Path $extractedExe -Destination $destExe -Force

    if (-not $NoPathUpdate) {
        Add-ToUserPath -TargetDir $InstallDir
    }

    $installedVer = $tag
    try {
        $verOut = & $destExe --version
        if ($LASTEXITCODE -eq 0 -and -not [string]::IsNullOrWhiteSpace($verOut)) {
            $installedVer = ($verOut | Out-String).Trim()
        }
    } catch {
    }

    Write-Host "Installed eagent $installedVer to $destExe"
} finally {
    if (Test-Path -Path $tmpDir) {
        Remove-Item -Path $tmpDir -Recurse -Force -ErrorAction SilentlyContinue
    }
}
