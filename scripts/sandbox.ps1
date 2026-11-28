$ErrorActionPreference = 'Stop'

if ($args.Count -eq 0) {
    Write-Error "Usage: .\scripts\sandbox.ps1 <command...>"
    exit 1
}

$TempDir = Join-Path $env:TEMP ([System.Guid]::NewGuid().ToString())
New-Item -ItemType Directory -Path $TempDir -Force | Out-Null

$env:FREEBUFF_AUTH_SANDBOX = $TempDir
$env:FREEBUFF_AUTH_HOME = $TempDir
$env:FREEBUFF_CONFIG_DIR = $TempDir
$env:FREEBUFF_BIN = $TempDir

try {
    & $args
} finally {
    Remove-Item -Recurse -Force $TempDir -ErrorAction SilentlyContinue
}
