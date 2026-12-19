$ErrorActionPreference = "Stop"

# Child tools (go test) emit UTF-8; Windows PowerShell 5.1 otherwise decodes
# their output with the console code page and prints mojibake for the CJK and
# box-drawing characters in their progress output.
[Console]::OutputEncoding = [System.Text.Encoding]::UTF8
$OutputEncoding = [System.Text.Encoding]::UTF8

# deploy/scripts/ → deploy/ → repoRoot
$repoRoot = Split-Path -Parent (Split-Path -Parent $PSScriptRoot)
$env:GOCACHE = Join-Path $repoRoot ".gocache"

& (Join-Path $PSScriptRoot "format.ps1")

Push-Location (Join-Path $repoRoot "backend")
try {
    go test ./...
    if ($LASTEXITCODE -ne 0) {
        throw "go test failed with exit code $LASTEXITCODE"
    }
}
finally {
    Pop-Location
}
