param(
    [string]$Output,
    [string]$TargetOS = "",
    [string]$TargetArch = "",
    [string]$UpdatePubKey = "",
    [string]$UpdatePrivKey = "",
    [string]$ReleaseNotes = "",
    [switch]$PackageUpdate,
    [switch]$SkipFrontend,
    [switch]$SkipFormat
)

$ErrorActionPreference = "Stop"

# Child tools (vite, npm, go) emit UTF-8; Windows PowerShell 5.1 otherwise
# decodes their output with the console code page and prints mojibake for the
# CJK and box-drawing characters in their progress output.
[Console]::OutputEncoding = [System.Text.Encoding]::UTF8
$OutputEncoding = [System.Text.Encoding]::UTF8

# deploy/scripts/ → deploy/ → repoRoot
$repoRoot = Split-Path -Parent (Split-Path -Parent $PSScriptRoot)
$env:GOCACHE = Join-Path $repoRoot ".gocache"

if ([string]::IsNullOrWhiteSpace($TargetOS)) {
    if (-not [string]::IsNullOrWhiteSpace($env:GOOS)) {
        $TargetOS = $env:GOOS
    }
    else {
        $TargetOS = (& go env GOOS).Trim()
    }
}
if ([string]::IsNullOrWhiteSpace($TargetArch)) {
    if (-not [string]::IsNullOrWhiteSpace($env:GOARCH)) {
        $TargetArch = $env:GOARCH
    }
    else {
        $TargetArch = (& go env GOARCH).Trim()
    }
}

if (-not $SkipFormat) {
    & (Join-Path $PSScriptRoot "format.ps1")
}

# Frontend build (writes directly into backend/internal/frontend/frontend_dist)
if (-not $SkipFrontend) {
    Push-Location (Join-Path $repoRoot "frontend")
    try {
        npm run build:embed
        if ($LASTEXITCODE -ne 0) {
            throw "npm run build:embed failed with exit code $LASTEXITCODE"
        }
    }
    finally {
        Pop-Location
    }
}

New-Item -ItemType Directory -Force (Join-Path $repoRoot "dist") | Out-Null

if ([string]::IsNullOrWhiteSpace($Output)) {
    $stamp = Get-Date -Format "yyyyMMdd-HHmmss"
    $ext = ""
    if ($TargetOS -eq "windows") {
        $ext = ".exe"
    }
    $Output = Join-Path $repoRoot "dist/phishguard-$TargetOS-$TargetArch-$stamp$ext"
}
elseif (-not [System.IO.Path]::IsPathRooted($Output)) {
    $Output = Join-Path $repoRoot $Output
}

# Extract canonical version from repository-root VERSION (fail fast if missing/invalid)
$versionFile = Join-Path $repoRoot "VERSION"
if (-not (Test-Path $versionFile)) {
    throw "missing root VERSION file at $versionFile"
}
$rawVersion = (Get-Content -Raw -Path $versionFile).Trim() -replace '^[vV]', ''
if ($rawVersion -notmatch '^\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?(?:\+[0-9A-Za-z.-]+)?$') {
    throw "invalid SemVer '$rawVersion' in $versionFile"
}
$appVersion = "v$rawVersion"

$gitCommit = ""
$gitDirty = ""
try {
    $inRepo = (& git -C $repoRoot rev-parse --is-inside-work-tree 2>$null)
    if ($LASTEXITCODE -eq 0 -and "$inRepo".Trim() -eq "true") {
        $gitCommit = (& git -C $repoRoot rev-parse HEAD 2>$null).Trim()
        $status = (& git -C $repoRoot status --porcelain 2>$null)
        $gitDirty = if ($status) { "true" } else { "false" }
    }
}
catch {
    $gitCommit = ""
    $gitDirty = ""
}
$buildTime = [DateTime]::UtcNow.ToString("yyyy-MM-ddTHH:mm:ssZ")

$commitHint = if ($gitCommit.Length -ge 7) { " ($($gitCommit.Substring(0, 7)))" } else { "" }
Write-Host "Version: $appVersion$commitHint"
Write-Host "Target: $TargetOS/$TargetArch"

$ldflags = "-s -w -X phishguard/internal/version.Version=$appVersion -X phishguard/internal/version.BuildTime=$buildTime"
if (-not [string]::IsNullOrWhiteSpace($gitCommit)) {
    $ldflags += " -X phishguard/internal/version.Commit=$gitCommit"
}
if (-not [string]::IsNullOrWhiteSpace($gitDirty)) {
    $ldflags += " -X phishguard/internal/version.Dirty=$gitDirty"
}
$resolvedUpdatePubKey = $UpdatePubKey.Trim()
if ([string]::IsNullOrWhiteSpace($resolvedUpdatePubKey) -and -not [string]::IsNullOrWhiteSpace($env:PHISHGUARD_UPDATE_PUBKEY)) {
    $resolvedUpdatePubKey = $env:PHISHGUARD_UPDATE_PUBKEY.Trim()
}
if (-not [string]::IsNullOrWhiteSpace($resolvedUpdatePubKey)) {
    if (Test-Path $resolvedUpdatePubKey) {
        $resolvedUpdatePubKey = (Get-Content -Raw -Path $resolvedUpdatePubKey).Trim()
    }
    $ldflags += " -X phishguard/internal/updater.PublicKeyBase64=$resolvedUpdatePubKey"
}

# go build must run from inside the backend module
# -trimpath keeps the builder's absolute paths (and its OS username) out of the
# shipped binary: without it the artifact carries ~1100 absolute paths such as
# C:/Users/<user>/go/pkg/mod/... plus the toolchain install dir, which leaks the
# build machine and makes builds non-reproducible. Same flag in build.sh.
Push-Location (Join-Path $repoRoot "backend")
try {
    $env:CGO_ENABLED = "0"
    $env:GOOS = $TargetOS
    $env:GOARCH = $TargetArch
    go build -trimpath -ldflags="$ldflags" -o $Output ./cmd/phishguard/
    if ($LASTEXITCODE -ne 0) {
        throw "go build failed with exit code $LASTEXITCODE"
    }
}
finally {
    Pop-Location
}

# Go linker deliberately sets PE TimeDateStamp to 0 for reproducible builds.
# Windows displays 0 as 1601-01-01 — suspicious to recipients.  Stamp it.
if ($TargetOS -eq "windows") {
    $bin = [System.IO.File]::ReadAllBytes($Output)
    if ($bin.Length -ge 64) {
        $peOff = [BitConverter]::ToInt32($bin, 0x3C)
        if ($peOff -gt 0 -and $peOff + 12 -le $bin.Length -and
            [System.Text.Encoding]::ASCII.GetString($bin, $peOff, 4) -eq "PE`0`0") {
            $ts = [BitConverter]::GetBytes([int][DateTimeOffset]::UtcNow.ToUnixTimeSeconds())
            [Array]::Copy($ts, 0, $bin, $peOff + 8, 4)
            [System.IO.File]::WriteAllBytes($Output, $bin)
        }
    }
}

Write-Host "Built $Output"

if ($PackageUpdate -or -not [string]::IsNullOrWhiteSpace($UpdatePrivKey)) {
    $privArg = $UpdatePrivKey.Trim()
    if ([string]::IsNullOrWhiteSpace($privArg) -and -not [string]::IsNullOrWhiteSpace($env:PHISHGUARD_UPDATE_PRIVKEY)) {
        $privArg = $env:PHISHGUARD_UPDATE_PRIVKEY.Trim()
    }
    if ([string]::IsNullOrWhiteSpace($privArg)) {
        throw "PackageUpdate requested but neither -UpdatePrivKey nor PHISHGUARD_UPDATE_PRIVKEY is set"
    }
    $pkgOut = Join-Path (Split-Path -Parent $Output) "phishguard-$appVersion-$TargetOS-$TargetArch.pgupdate"
    Push-Location (Join-Path $repoRoot "backend")
    try {
        Remove-Item Env:GOOS -ErrorAction SilentlyContinue
        Remove-Item Env:GOARCH -ErrorAction SilentlyContinue
        $packArgs = @("run", "./cmd/packupdate", "-binary", $Output, "-version", $appVersion, "-os", $TargetOS, "-arch", $TargetArch, "-priv-key", $privArg, "-out", $pkgOut)
        if (-not [string]::IsNullOrWhiteSpace($gitCommit)) { $packArgs += @("-commit", $gitCommit) }
        if (-not [string]::IsNullOrWhiteSpace($ReleaseNotes)) { $packArgs += @("-notes", $ReleaseNotes) }
        & go @packArgs
        if ($LASTEXITCODE -ne 0) {
            throw "packupdate failed with exit code $LASTEXITCODE"
        }
    }
    finally {
        Pop-Location
    }
}

# Ship the docs next to the binary: docs/ is the single directory an external
# model is pointed at (README entry + MCP reference + agent setup playbook), so
# the release directory is self-contained — hand it over and a model can
# connect to the instance's MCP endpoint and drive it without reading the repo.
$distDir = Split-Path -Parent $Output
$docsDest = Join-Path $distDir "docs"
if (Test-Path $docsDest) { Remove-Item -Recurse -Force $docsDest }
New-Item -ItemType Directory -Force $docsDest | Out-Null
Copy-Item (Join-Path $repoRoot "README.md") (Join-Path $distDir "README.md") -Force
if (Test-Path (Join-Path $repoRoot "README_EN.md")) {
    Copy-Item (Join-Path $repoRoot "README_EN.md") (Join-Path $distDir "README_EN.md") -Force
}
Copy-Item (Join-Path $repoRoot "CHANGELOG.md") (Join-Path $distDir "CHANGELOG.md") -Force
if (Test-Path (Join-Path $repoRoot "LICENSE")) {
    Copy-Item (Join-Path $repoRoot "LICENSE") (Join-Path $distDir "LICENSE") -Force
}
if (Test-Path (Join-Path $repoRoot "SECURITY.md")) {
    Copy-Item (Join-Path $repoRoot "SECURITY.md") (Join-Path $distDir "SECURITY.md") -Force
}
Get-ChildItem (Join-Path $repoRoot "docs") -Filter *.md | Where-Object { $_.Name -ne "architecture-v4-upgrade.md" } | ForEach-Object {
    Copy-Item $_.FullName (Join-Path $docsDest $_.Name) -Force
}
Get-ChildItem (Join-Path $repoRoot "docs/screenshots") -Filter *.png -ErrorAction SilentlyContinue | ForEach-Object {
    $shots = Join-Path $docsDest "screenshots"
    New-Item -ItemType Directory -Force $shots | Out-Null
    Copy-Item $_.FullName (Join-Path $shots $_.Name) -Force
}
$skillsSrc = Join-Path $repoRoot "skills"
$skillsDest = Join-Path $distDir "skills"
if (Test-Path $skillsSrc) {
    if (Test-Path $skillsDest) { Remove-Item -Recurse -Force $skillsDest }
    Copy-Item $skillsSrc $skillsDest -Recurse -Force
}
$passwordScriptDest = Join-Path $distDir "deploy/scripts/change-admin-password.py"
New-Item -ItemType Directory -Force (Split-Path -Parent $passwordScriptDest) | Out-Null
Copy-Item (Join-Path $repoRoot "deploy/scripts/change-admin-password.py") $passwordScriptDest -Force
Write-Host "docs bundled into $distDir (README.md + CHANGELOG.md + docs/ + skills/)"

Write-Host ""
Write-Host ""
# The instructions name the file that was actually produced: the artifact
# carries a platform/arch/stamp suffix, so telling operators to run
# .\phishguard.exe sent them looking for a binary that does not exist.
$serverName = Split-Path -Leaf $Output
Write-Host "部署说明（产物在 dist 目录）："
Write-Host ""
if ($TargetOS -eq "windows") {
    Write-Host "  控制台（内嵌前端，单文件部署）:"
    Write-Host "    mkdir deploy-dir; copy dist\$serverName deploy-dir\phishguard.exe; cd deploy-dir"
    Write-Host "    .\phishguard.exe -addr 127.0.0.1:8080"
    Write-Host "    首次运行会在 .\data\ 自动创建配置、密钥和数据库。"
}
else {
    Write-Host "  控制台（内嵌前端，单文件部署）:"
    Write-Host "    mkdir -p deploy-dir && cp dist/$serverName deploy-dir/phishguard && cd deploy-dir"
    Write-Host "    ./phishguard -addr 127.0.0.1:8080"
    Write-Host "    首次运行会在 ./data/ 自动创建配置、密钥和数据库。"
}
Write-Host ""
