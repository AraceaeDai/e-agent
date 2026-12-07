# Run from any directory with Docker Desktop in Linux container mode.
[CmdletBinding()]
param([string]$Image = 'golang:1.25.4')

$ErrorActionPreference = 'Stop'
$source = (Resolve-Path (Join-Path $PSScriptRoot '../go')).Path
if (-not (Get-Command docker -ErrorAction SilentlyContinue)) {
    throw 'Docker CLI not found. Install Docker Desktop and start its Linux engine.'
}
$engine = docker info --format '{{.OSType}}'
if ($LASTEXITCODE -ne 0 -or $engine -ne 'linux') {
    throw 'A running Linux Docker engine is required.'
}

# Copy into the ephemeral container so the tests use Linux filesystem semantics.
$test = @"
set -eu
cp -R /src/. /tmp/eagent
cd /tmp/eagent
go version
go env GOOS GOARCH
go vet ./...
go test -count=1 -v ./...
"@
docker run --rm --network none --mount "type=bind,source=$source,target=/src,readonly" $Image sh -ec ($test.Replace("`r", ''))
if ($LASTEXITCODE -ne 0) { throw "Docker tests failed (exit $LASTEXITCODE)." }
