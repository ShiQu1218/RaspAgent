#Requires -RunAsAdministrator
# Install-time helper for RaspAgentSetup.exe. Run elevated.
#   -Action Stop        stop the old and new services and any running helper (they lock the binary)
#   -Action Register    remove legacy service/task, write node.yaml, create RaspAgent service, logon task and firewall rule; optional -Unattended
#   -Action Start       start the service and helper task
#   -Action Unregister  remove all of the above
param(
    [Parameter(Mandatory)][ValidateSet('Stop', 'Register', 'Start', 'Unregister')][string]$Action,
    [string]$InstallDir = (Join-Path $env:ProgramFiles 'RaspberryAgent'),
    [switch]$Unattended
)
$ErrorActionPreference = 'Stop'
$OldServiceName = 'RaspberryAgent'
$OldTaskName = 'RaspberryAgentHelper'
$OldFirewallName = 'Raspberry Agent (Tailscale)'
$ServiceName = 'RaspAgent'
$TaskName = 'RaspAgentHelper'
$FirewallName = 'RaspAgent (Tailscale)'
$NodePort = 8443
$Exe = Join-Path $InstallDir 'raspagent.exe'
$ProgramDataDir = if ($env:ProgramData) { $env:ProgramData } else { 'C:\ProgramData' }
$ConfigDir = Join-Path $ProgramDataDir 'RaspAgent'
$ConfigPath = Join-Path $ConfigDir 'node.yaml'
$DataDir = Join-Path $ConfigDir 'data'

function Stop-Agent {
    foreach ($svcName in @($OldServiceName, $ServiceName)) {
        $svc = Get-Service -Name $svcName -ErrorAction SilentlyContinue
        if ($svc -and $svc.Status -ne 'Stopped') { Stop-Service -Name $svcName -Force }
    }
    foreach ($task in @($OldTaskName, $TaskName)) {
        Get-ScheduledTask -TaskName $task -ErrorAction SilentlyContinue | Stop-ScheduledTask -ErrorAction SilentlyContinue
    }
    Get-Process -Name 'raspagent-agent', 'raspagent' -ErrorAction SilentlyContinue | Stop-Process -Force
    # Wait for the file lock to clear.
    $deadline = (Get-Date).AddSeconds(15)
    while ((Get-Process -Name 'raspagent-agent', 'raspagent' -ErrorAction SilentlyContinue) -and (Get-Date) -lt $deadline) {
        Start-Sleep -Milliseconds 250
    }
}

function Remove-LegacyAgent {
    $oldSvc = Get-Service -Name $OldServiceName -ErrorAction SilentlyContinue
    if ($oldSvc) {
        if ($oldSvc.Status -ne 'Stopped') { Stop-Service -Name $OldServiceName -Force }
        & sc.exe delete $OldServiceName | Out-Null
    }
    if (Get-ScheduledTask -TaskName $OldTaskName -ErrorAction SilentlyContinue) {
        Stop-ScheduledTask -TaskName $OldTaskName -ErrorAction SilentlyContinue
        Unregister-ScheduledTask -TaskName $OldTaskName -Confirm:$false -ErrorAction SilentlyContinue
    }
    Remove-NetFirewallRule -DisplayName $OldFirewallName -ErrorAction SilentlyContinue
    $oldExe = Join-Path $InstallDir 'raspagent-agent.exe'
    if (Test-Path $oldExe) { Remove-Item -LiteralPath $oldExe -Force -ErrorAction SilentlyContinue }
}

function Register-Agent {
    if (-not (Test-Path $Exe)) { throw "Missing $Exe" }
    $nodeDir = Join-Path $InstallDir 'node'
    & (Join-Path $nodeDir 'node.exe') -e 'process.exit(parseInt(process.versions.node) >= 22 ? 0 : 1)'
    if ($LASTEXITCODE -ne 0) { throw 'Bundled Node.js 22 or newer is required; run setup again' }
    & (Join-Path $nodeDir 'npx.cmd') --version
    if ($LASTEXITCODE -ne 0) { throw 'Bundled npx could not run; run setup again' }

    Remove-LegacyAgent

    New-Item -ItemType Directory -Path $ConfigDir -Force | Out-Null
    New-Item -ItemType Directory -Path $DataDir -Force | Out-Null
    if (-not (Test-Path $ConfigPath)) {
        Set-Content -LiteralPath $ConfigPath -Encoding UTF8 -Value @(
            "data_dir: $DataDir",
            '# Optional plugins; remove the leading # to switch one on, then restart the RaspAgent service.',
            '# plugins:',
            '#   monitor: true          # show this computer''s CPU and memory',
            '#   wol:',
            '#     interface: Ethernet  # wake other computers on this LAN'
        )
    }

    # New-Service/Set-Service avoid Windows PowerShell 5.1 dropping the quotes sc.exe needs in binPath=.
    $binPath = "`"$Exe`" service"
    if (Get-Service -Name $ServiceName -ErrorAction SilentlyContinue) {
        Set-Service -Name $ServiceName -StartupType Automatic -DisplayName 'RaspAgent'
        $key = "HKLM:\SYSTEM\CurrentControlSet\Services\$ServiceName"
        Set-ItemProperty -LiteralPath $key -Name ImagePath -Value $binPath
        Set-ItemProperty -LiteralPath $key -Name ObjectName -Value 'LocalSystem'
    } else {
        New-Service -Name $ServiceName -BinaryPathName $binPath -DisplayName 'RaspAgent' -StartupType Automatic | Out-Null
    }

    # Register-ScheduledTask -Xml rejects the UTF-8 declaration when given a string.
    $xml = (Get-Content -Raw -Encoding UTF8 (Join-Path $InstallDir 'helper-task.xml')) -replace '^\s*<\?xml[^>]*\?>', ''
    Register-ScheduledTask -TaskName $TaskName -Xml $xml -Force | Out-Null

    # The node listens on its tailnet address only; the rule is limited to the Tailscale interface.
    Remove-NetFirewallRule -DisplayName $FirewallName -ErrorAction SilentlyContinue
    New-NetFirewallRule -DisplayName $FirewallName -Direction Inbound -Action Allow -Protocol TCP `
        -LocalPort $NodePort -InterfaceAlias 'Tailscale' | Out-Null

    if ($Unattended) {
        # Keeps the PC reachable at the login screen; only requested with the user's consent.
        & tailscale set --unattended
        if ($LASTEXITCODE -ne 0) { throw 'tailscale set --unattended failed; is Tailscale installed and signed in?' }
    }
}

function Start-Agent {
    Start-Service -Name $ServiceName
    Start-ScheduledTask -TaskName $TaskName -ErrorAction SilentlyContinue
}

function Unregister-Agent {
    Stop-Agent
    Remove-LegacyAgent
    if (Get-Service -Name $ServiceName -ErrorAction SilentlyContinue) { & sc.exe delete $ServiceName | Out-Null }
    Unregister-ScheduledTask -TaskName $TaskName -Confirm:$false -ErrorAction SilentlyContinue
    Remove-NetFirewallRule -DisplayName $FirewallName -ErrorAction SilentlyContinue
}

switch ($Action) {
    'Stop' { Stop-Agent }
    'Register' { Register-Agent }
    'Start' { Start-Agent }
    'Unregister' { Unregister-Agent }
}
