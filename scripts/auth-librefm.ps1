[CmdletBinding()]
param(
    [string]$CliampPath = '.\cliamp.exe'
)

$ErrorActionPreference = 'Stop'
$cliampCommand = Get-Command $CliampPath -CommandType Application -ErrorAction Stop
$cliampExecutable = $cliampCommand.Source
$temporaryPlayer = $null

try {
    $null = & $cliampExecutable status 2>&1
    if ($LASTEXITCODE -eq 0) {
        throw 'Close the running cliamp player first, then run this setup command again. This ensures authorization uses the settings you save.'
    }

    Write-Host 'Set Libre.fm enabled to true in the Scrobbler plugin. Save with Ctrl+S, then exit the setup screen.'
    & $cliampExecutable setup scrobbler
    if ($LASTEXITCODE -ne 0) { throw 'cliamp setup did not complete successfully.' }

    $null = & $cliampExecutable status 2>&1
    if ($LASTEXITCODE -eq 0) {
        throw 'A cliamp player started during setup. Close it and run this command again.'
    }

    Write-Host 'Starting a temporary cliamp session for Libre.fm authorization...'
    $temporaryPlayer = Start-Process -FilePath $cliampExecutable -ArgumentList '--daemon' -WindowStyle Hidden -PassThru
    $ready = $false
    for ($attempt = 0; $attempt -lt 40; $attempt++) {
        Start-Sleep -Milliseconds 250
        $temporaryPlayer.Refresh()
        if ($temporaryPlayer.HasExited) { throw 'The temporary cliamp session exited before it was ready.' }
        $null = & $cliampExecutable plugins call scrobbler ping 2>&1
        if ($LASTEXITCODE -eq 0) { $ready = $true; break }
    }
    if (-not $ready) { throw 'Scrobbler did not start. Check that it is installed, approved and enabled.' }

    Write-Host 'Requesting Libre.fm authorization...'
    $authOutput = & $cliampExecutable plugins call scrobbler librefm-auth-start 2>&1
    if ($LASTEXITCODE -ne 0) { throw "Could not start Libre.fm authorization: $authOutput" }
    $authText = ($authOutput | Out-String).Trim()
    $urlMatch = [regex]::Match($authText, 'https://libre\.fm/api/auth/\?[^\s"'']+')
    if (-not $urlMatch.Success) { throw 'Libre.fm authorization did not return the expected browser URL.' }
    $authorizationUrl = $urlMatch.Value
    Write-Host 'Opening Libre.fm. Sign in and approve the application in your browser.'
    try { Start-Process $authorizationUrl -ErrorAction Stop | Out-Null }
    catch { Write-Host "Open this URL in your browser: $authorizationUrl" }

    while ($true) {
        $response = Read-Host 'After approving, press Enter to finish (or type q to cancel)'
        if ($response -match '^(q|quit)$') { Write-Host 'Authorization cancelled.'; return }
        $finishOutput = & $cliampExecutable plugins call scrobbler librefm-auth-finish 2>&1
        if ($LASTEXITCODE -eq 0) {
            Write-Host ($finishOutput | Out-String).Trim()
            Write-Host 'Libre.fm is connected. You can now start cliamp normally.'
            break
        }
        Write-Warning (($finishOutput | Out-String).Trim())
        Write-Host 'If you have not approved the request yet, complete it in your browser and try again.'
    }
}
finally {
    if ($null -ne $temporaryPlayer) {
        $temporaryPlayer.Refresh()
        if (-not $temporaryPlayer.HasExited) {
            Stop-Process -Id $temporaryPlayer.Id -ErrorAction SilentlyContinue
            $temporaryPlayer.WaitForExit(5000) | Out-Null
        }
        $temporaryPlayer.Dispose()
    }
}
