$ErrorActionPreference = "Stop"

# deploy/scripts/ → deploy/ → repoRoot
$repoRoot = Split-Path -Parent (Split-Path -Parent $PSScriptRoot)
$targets = @(
    (Join-Path $repoRoot "backend/cmd")
    (Join-Path $repoRoot "backend/internal")
    (Join-Path $repoRoot "backend/pkg")
)

function Remove-GoTempFiles {
    Get-ChildItem -Path $targets -Recurse -File |
        Where-Object { $_.Name -match '\.go\.\d+$' } |
        ForEach-Object { Remove-Item -LiteralPath $_.FullName -Force }
}

Remove-GoTempFiles

$goFiles = @(
    Get-ChildItem -Path $targets -Recurse -File |
        Where-Object { $_.Name -match '\.go$' } |
        ForEach-Object { $_.FullName }
)

if ($goFiles.Count -gt 0) {
    for ($offset = 0; $offset -lt $goFiles.Count; $offset += 100) {
        $last = [Math]::Min($offset + 99, $goFiles.Count - 1)
        gofmt -w $goFiles[$offset..$last]
        if ($LASTEXITCODE -ne 0) {
            throw "gofmt failed with exit code $LASTEXITCODE"
        }
    }
}

Remove-GoTempFiles
