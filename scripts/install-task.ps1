# Registers StarSurge in Windows Task Scheduler for daily execution.
# Usage:
#   powershell -ExecutionPolicy Bypass -File scripts\install-task.ps1 [-Time 08:30] [-Config PATH] [-Binary PATH] [-TaskName StarSurge] [-Uninstall]
param(
    [string]$Time = "08:30",
    [string]$Config = "",
    [string]$Binary = "",
    [string]$TaskName = "StarSurge",
    [switch]$Uninstall
)
$ErrorActionPreference = "Stop"

if ($Uninstall) {
    Unregister-ScheduledTask -TaskName $TaskName -Confirm:$false
    Write-Host "Scheduled task '$TaskName' removed."
    return
}

if ([string]::IsNullOrWhiteSpace($Binary)) {
    $cmd = Get-Command starsurge -ErrorAction Stop
    $Binary = $cmd.Source
}
if (-not (Test-Path $Binary)) {
    throw "StarSurge binary not found at '$Binary'."
}
$Binary = (Resolve-Path $Binary).Path

$args = "run"
if (-not [string]::IsNullOrWhiteSpace($Config)) {
    $resolvedConfig = (Resolve-Path $Config).Path
    $args = "run --config `"$resolvedConfig`""
}

$action = New-ScheduledTaskAction -Execute $Binary -Argument $args
# Daily trigger plus a logon catch-up trigger (StarSurge skips duplicate same-day runs automatically).
$triggers = @(
    (New-ScheduledTaskTrigger -Daily -At $Time),
    (New-ScheduledTaskTrigger -AtLogOn -User "$env:USERDOMAIN\$env:USERNAME")
)
$triggers[1].Delay = "PT5M"

$settings = New-ScheduledTaskSettingsSet `
    -StartWhenAvailable `
    -AllowStartIfOnBatteries `
    -DontStopIfGoingOnBatteries `
    -ExecutionTimeLimit (New-TimeSpan -Hours 1) `
    -MultipleInstances IgnoreNew `
    -RunOnlyIfNetworkAvailable

# Interactive logon ensures local CLI subscriptions (claude/codex/gemini) can access user auth state.
$principal = New-ScheduledTaskPrincipal `
    -UserId "$env:USERDOMAIN\$env:USERNAME" `
    -LogonType Interactive `
    -RunLevel Limited

Register-ScheduledTask `
    -TaskName $TaskName `
    -Action $action `
    -Trigger $triggers `
    -Settings $settings `
    -Principal $principal `
    -Description "StarSurge daily GitHub breakout radar & release digest" `
    -Force | Out-Null

Write-Host "Scheduled task '$TaskName' installed: daily at $Time (+ logon catch-up)."
Write-Host "Test now: Start-ScheduledTask -TaskName $TaskName"
