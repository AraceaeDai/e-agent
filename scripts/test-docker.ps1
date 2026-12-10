# Run from any directory with Docker Desktop in Linux container mode.
[CmdletBinding()]
param(
    [string]$Image = 'golang:1.25.4',
    [string]$SlimImage = 'debian:bookworm-slim'
)

$ErrorActionPreference = 'Stop'
$root = (Resolve-Path (Join-Path $PSScriptRoot '..')).Path
$file = Join-Path $root 'deploy/docker/Dockerfile'
$smoke = Join-Path $root 'deploy/docker/smoke.sh'
$buildArgs = @(
    '--progress=plain',
    '--build-arg', "GO_IMAGE=$Image",
    '--build-arg', "SLIM_IMAGE=$SlimImage",
    '-f', $file
)
docker buildx build @buildArgs --target test --no-cache-filter test --output type=cacheonly $root
if ($LASTEXITCODE) { throw 'Docker vet or race tests failed.' }

foreach ($target in @('runtime', 'runtime-slim')) {
    # Use disposable volumes and a fake credential. Never read the developer's config.
    $id = "eagent-check-$target-$([guid]::NewGuid())"
    $tag = "e-agent:$id"
    $workVol = "$id-work"
    $configVol = "$id-config"
    $imageBuilt = $false
    try {
        docker buildx build @buildArgs --target $target --load -t $tag $root
        if ($LASTEXITCODE) { throw "$target image build failed." }
        $imageBuilt = $true

        $uid = (docker run --rm --network none --entrypoint id $tag -u).Trim()
        if ($LASTEXITCODE -or $uid -eq '0' -or -not $uid) {
            throw "$target must run as a non-root user (got uid '$uid')."
        }

        if ($target -eq 'runtime') {
            docker run --rm --network none --entrypoint go $tag version | Out-Null
            if ($LASTEXITCODE) { throw 'runtime image must include the Go toolchain.' }
        } else {
            docker run --rm --network none --entrypoint bash $tag -c '! command -v go >/dev/null 2>&1'
            if ($LASTEXITCODE) { throw 'runtime-slim image must not include the Go toolchain.' }
        }

        $runArgs = @(
            '--rm', '--network', 'none',
            '-v', "${workVol}:/workspace",
            '-v', "${configVol}:/home/eagent/.config/eagent",
            '-v', "${smoke}:/smoke.sh:ro",
            '--entrypoint', 'bash', $tag, '/smoke.sh'
        )
        docker run @runArgs setup
        if ($LASTEXITCODE) { throw "$target interactive setup failed." }
        docker run @runArgs check
        if ($LASTEXITCODE) { throw "$target volume recovery or endpoint isolation failed." }
    } finally {
        $prevPref = $ErrorActionPreference
        $ErrorActionPreference = 'Continue'
        try {
            docker volume rm -f $workVol $configVol 2>$null | Out-Null
            if ($imageBuilt) {
                docker image rm -f $tag 2>$null | Out-Null
            }
        } finally {
            $ErrorActionPreference = $prevPref
        }
    }
}

Write-Host 'PASS: Docker test, runtime, runtime-slim, non-root, session recovery and credential isolation'
