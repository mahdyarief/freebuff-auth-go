# Run a command with every freebuff-auth / Freebuff path pointed at a throwaway
# directory, so it cannot read or write the real ~/.config, keychain or API.
$ErrorActionPreference = 'Stop'

if ($args.Count -eq 0) {
    Write-Error "Usage: .\scripts\sandbox.ps1 <command> [args...]"
    exit 1
}

$Sandbox = Join-Path ([System.IO.Path]::GetTempPath()) ("freebuff-auth-sandbox." + [System.Guid]::NewGuid().ToString('N'))
foreach ($d in 'home', 'auth', 'config', 'bin', 'tmp') {
    New-Item -ItemType Directory -Path (Join-Path $Sandbox $d) -Force | Out-Null
}

$vars = [ordered]@{
    FREEBUFF_AUTH_SANDBOX        = $Sandbox
    # Temp dirs inside the sandbox so t.TempDir() and test-built fakes pass the guard.
    TMPDIR                       = Join-Path $Sandbox 'tmp'
    TMP                          = Join-Path $Sandbox 'tmp'
    TEMP                         = Join-Path $Sandbox 'tmp'
    HOME                         = Join-Path $Sandbox 'home'
    USERPROFILE                  = Join-Path $Sandbox 'home'
    XDG_CONFIG_HOME              = Join-Path $Sandbox 'home\.config'
    FREEBUFF_AUTH_HOME           = Join-Path $Sandbox 'auth'
    FREEBUFF_CONFIG_DIR          = Join-Path $Sandbox 'config'
    FREEBUFF_BIN                 = Join-Path $Sandbox 'bin\freebuff-not-installed.exe'
    FREEBUFF_AUTH_STORAGE        = 'file'
    FREEBUFF_AUTH_API_URL        = 'http://127.0.0.1:9'
    NEXT_PUBLIC_CODEBUFF_APP_URL = $null
}
# Keep Go's build and module caches where they are (no Freebuff data in them).
if (Get-Command go -ErrorAction SilentlyContinue) {
    foreach ($k in 'GOMODCACHE', 'GOCACHE', 'GOPATH') { $vars[$k] = (& go env $k) }
}
$saved = @{}
foreach ($k in $vars.Keys) {
    $saved[$k] = [Environment]::GetEnvironmentVariable($k, 'Process')
    [Environment]::SetEnvironmentVariable($k, $vars[$k], 'Process')
}

$cmd = $args[0]
$rest = @()
if ($args.Count -gt 1) { $rest = $args[1..($args.Count - 1)] }

$code = 1
try {
    & $cmd @rest
    $code = $LASTEXITCODE
} finally {
    foreach ($k in $saved.Keys) { [Environment]::SetEnvironmentVariable($k, $saved[$k], 'Process') }
    if ($Sandbox -like '*freebuff-auth-sandbox.*') {
        Remove-Item -Recurse -Force -LiteralPath $Sandbox -ErrorAction SilentlyContinue
    }
}
exit $code
