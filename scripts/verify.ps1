$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
$previous = @{}
$settings = @{
    GOTOOLCHAIN = 'local'
    GOWORK = 'off'
    CGO_ENABLED = '0'
    GOFLAGS = '-mod=readonly'
    GOCACHE = (Join-Path $root 'bin/.go-work/build')
    GOMODCACHE = (Join-Path $root 'bin/.go-work/mod')
}
Push-Location $root
try {
    foreach ($key in $settings.Keys) {
        $previous[$key] = [Environment]::GetEnvironmentVariable($key, 'Process')
        [Environment]::SetEnvironmentVariable($key, $settings[$key], 'Process')
    }
    $output = Join-Path $root 'bin/verify'
    New-Item -ItemType Directory -Force $output | Out-Null
    $version = go version
    if ($LASTEXITCODE -ne 0 -or $version -notmatch '^go version go1\.27\.4 ') {
        throw "The pinned verifier requires Go 1.27.4. Found $version"
    }
    Write-Output $version
    $unformatted = @(gofmt -l cmd internal)
    if ($LASTEXITCODE -ne 0 -or $unformatted.Count) {
        throw ('gofmt check failed: ' + ($unformatted -join ', '))
    }
    go mod download
    if ($LASTEXITCODE -ne 0) { throw 'Go module download failed.' }
    go mod verify
    if ($LASTEXITCODE -ne 0) { throw 'Go module checksum verification failed.' }
    go vet ./...
    if ($LASTEXITCODE -ne 0) { throw 'go vet failed.' }

    $report = Join-Path $output 'go-test.jsonl'
    $stream = [IO.StreamWriter]::new($report, $false, [Text.UTF8Encoding]::new($false))
    try {
        go test -count=1 -json ./... | ForEach-Object { $stream.WriteLine($_) }
        if ($LASTEXITCODE -ne 0) { throw "Go tests failed. See $report" }
    } finally { $stream.Dispose() }
    $passed = 0
    Get-Content -Encoding UTF8 $report | ForEach-Object {
        $event = ConvertFrom-Json -InputObject $_
        if ($event.Action -eq 'pass' -and $event.Test) { $passed++ }
    }
    if ($passed -eq 0) { throw 'The report contains no passing Go cases.' }
    Write-Output "$passed Go test cases passed."
    $name = if ($env:OS -eq 'Windows_NT') { 'trace-demo.exe' } else { 'trace-demo' }
    go build -trimpath -buildvcs=false -o (Join-Path $output $name) ./cmd/trace-demo
    if ($LASTEXITCODE -ne 0) { throw 'Native Go build failed.' }
} finally {
    foreach ($key in $previous.Keys) {
        [Environment]::SetEnvironmentVariable($key, $previous[$key], 'Process')
    }
    Pop-Location
}
