$ErrorActionPreference = "Stop"

# Child tools (vite, npm) emit UTF-8; Windows PowerShell 5.1 otherwise decodes
# their output with the console code page and prints mojibake for the CJK and
# box-drawing characters in their progress output.
[Console]::OutputEncoding = [System.Text.Encoding]::UTF8
$OutputEncoding = [System.Text.Encoding]::UTF8

# deploy/scripts/ → deploy/ → repoRoot
$repoRoot = Split-Path -Parent (Split-Path -Parent $PSScriptRoot)

Push-Location (Join-Path $repoRoot "frontend")
try {
    npm run typecheck
    if ($LASTEXITCODE -ne 0) { throw "frontend typecheck failed with exit code $LASTEXITCODE" }
    npm run lint
    if ($LASTEXITCODE -ne 0) { throw "frontend lint failed with exit code $LASTEXITCODE" }
    npm run check:dead-exports
    if ($LASTEXITCODE -ne 0) { throw "frontend check:dead-exports failed with exit code $LASTEXITCODE" }
    npm test
    if ($LASTEXITCODE -ne 0) { throw "frontend test failed with exit code $LASTEXITCODE" }
}
finally {
    Pop-Location
}
