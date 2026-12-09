# Run from any directory with Docker Desktop in Linux container mode.
[CmdletBinding()]
param([string]$Image = 'golang:1.25.4')

$ErrorActionPreference = 'Stop'
$root = (Resolve-Path (Join-Path $PSScriptRoot '..')).Path
$file = Join-Path $root 'deploy/docker/Dockerfile'
$smoke = Join-Path $root 'deploy/docker/smoke.sh'
$buildArgs = @('--progress=plain', '--build-arg', "GO_IMAGE=$Image", '-f', $file)
docker buildx build @buildArgs --target test --no-cache-filter test --output type=cacheonly $root
if ($LASTEXITCODE) { throw 'Docker vet or race tests failed.' }

# Use disposable volumes and a fake credential. Never read the developer's config.
$id = "eagent-check-$([guid]::NewGuid())"
$tag = "e-agent:$id"
docker buildx build @buildArgs --target runtime --load -t $tag $root
if ($LASTEXITCODE) { throw 'Runtime image build failed.' }
$runArgs = @('--rm', '--network', 'none', '-v', "${id}-work:/workspace",
    '-v', "${id}-config:/root/.config/eagent", '-v', "${smoke}:/smoke.sh:ro",
    '--entrypoint', 'bash', $tag, '/smoke.sh')
try {
    docker run @runArgs setup
    if ($LASTEXITCODE) { throw 'Interactive setup failed.' }
    docker run @runArgs check
    if ($LASTEXITCODE) { throw 'Volume recovery or endpoint isolation failed.' }
    Write-Host 'PASS: Docker setup, workspace, session recovery and credential isolation'
} finally {
    docker volume rm "$id-work" "$id-config" | Out-Null
    docker image rm $tag | Out-Null
}
