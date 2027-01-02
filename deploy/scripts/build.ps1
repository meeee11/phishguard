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
[Console]::OutputEncoding = [System.Text.Encoding]::UTF8
$OutputEncoding = [System.Text.Encoding]::UTF8

$py = if (Get-Command python -ErrorAction SilentlyContinue) { "python" }
      elseif (Get-Command python3 -ErrorAction SilentlyContinue) { "python3" }
      else { throw "python/python3 is required to run deploy/scripts/build.py" }

$argsList = @((Join-Path $PSScriptRoot "build.py"))
if (-not [string]::IsNullOrWhiteSpace($Output))        { $argsList += @("--output", $Output) }
if (-not [string]::IsNullOrWhiteSpace($TargetOS))      { $argsList += @("--goos", $TargetOS) }
if (-not [string]::IsNullOrWhiteSpace($TargetArch))    { $argsList += @("--goarch", $TargetArch) }
if (-not [string]::IsNullOrWhiteSpace($UpdatePubKey))  { $argsList += @("--update-pubkey", $UpdatePubKey) }
if (-not [string]::IsNullOrWhiteSpace($UpdatePrivKey)) { $argsList += @("--update-privkey", $UpdatePrivKey) }
if (-not [string]::IsNullOrWhiteSpace($ReleaseNotes))  { $argsList += @("--release-notes", $ReleaseNotes) }
if ($PackageUpdate) { $argsList += "--package-update" }
if ($SkipFrontend)  { $argsList += "--skip-frontend" }
if ($SkipFormat)    { $argsList += "--skip-format" }

& $py @argsList
exit $LASTEXITCODE
