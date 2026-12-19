param(
    [string]$Output = "coverage.txt",
    [switch]$Html
)

$ErrorActionPreference = "Stop"

# Child tools (go test) emit UTF-8; Windows PowerShell 5.1 otherwise decodes
# their output with the console code page and prints mojibake for the CJK and
# box-drawing characters in their progress output.
[Console]::OutputEncoding = [System.Text.Encoding]::UTF8
$OutputEncoding = [System.Text.Encoding]::UTF8

# deploy/scripts/ → deploy/ → repoRoot
$repoRoot = Split-Path -Parent (Split-Path -Parent $PSScriptRoot)
$env:GOCACHE = Join-Path $repoRoot ".gocache"

if (-not [System.IO.Path]::IsPathRooted($Output)) {
    $Output = Join-Path $repoRoot $Output
}

Push-Location (Join-Path $repoRoot "backend")
try {
    go test "-coverprofile=$Output" ./...
    if ($LASTEXITCODE -ne 0) {
        throw "go coverage tests failed with exit code $LASTEXITCODE"
    }

    go tool cover "-func=$Output"
    if ($LASTEXITCODE -ne 0) {
        throw "go coverage summary failed with exit code $LASTEXITCODE"
    }

    if ($Html) {
        $htmlOutput = [System.IO.Path]::ChangeExtension($Output, ".html")
        go tool cover "-html=$Output" "-o=$htmlOutput"
        if ($LASTEXITCODE -ne 0) {
            throw "go coverage HTML report failed with exit code $LASTEXITCODE"
        }
        Write-Host "HTML coverage report: $htmlOutput"
    }
}
finally {
    Pop-Location
}

Write-Host "Coverage profile: $Output"
