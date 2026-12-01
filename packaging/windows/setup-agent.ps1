#Requires -RunAsAdministrator
# Install-time helper for RaspAgentSetup.exe. Run elevated.
#   -Action Stop        stop the service and any running helper (they lock the binary)
#   -Action Register    create the service, logon task and firewall rule; optional -Unattended
#   -Action Start       start the service
#   -Action Unregister  remove all of the above
param(
    [Parameter(Mandatory)][ValidateSet('Stop', 'Register', 'Start', 'Unregister')][string]$Action,
    [string]$InstallDir = (Join-Path $env:ProgramFiles 'RaspberryAgent'),
    [switch]$Unattended
)
$ErrorActionPreference = 'Stop'
$ServiceName = 'RaspberryAgent'
$TaskName = 'RaspberryAgentHelper'
$FirewallName = 'Raspberry Agent (Tailscale)'
$AgentPort = 8765
$Exe = Join-Path $InstallDir 'raspagent-agent.exe'

function Stop-Agent {
    $svc = Get-Service -Name $ServiceName -ErrorAction SilentlyContinue
    if ($svc -and $svc.Status -ne 'Stopped') { Stop-Service -Name $ServiceName -Force }
    Get-ScheduledTask -TaskName $TaskName -ErrorAction SilentlyContinue | Stop-ScheduledTask -ErrorAction SilentlyContinue
    Get-Process -Name 'raspagent-agent' -ErrorAction SilentlyContinue | Stop-Process -Force
    # Wait for the file lock to clear.
    $deadline = (Get-Date).AddSeconds(15)
    while ((Get-Process -Name 'raspagent-agent' -ErrorAction SilentlyContinue) -and (Get-Date) -lt $deadline) { Start-Sleep -Milliseconds 250 }
}

function Register-Agent {
    if (-not (Test-Path $Exe)) { throw "Missing $Exe" }
    $nodeDir = Join-Path $InstallDir 'node'
    & (Join-Path $nodeDir 'node.exe') -e 'process.exit(parseInt(process.versions.node) >= 22 ? 0 : 1)'
    if ($LASTEXITCODE -ne 0) { throw 'Bundled Node.js 22 or newer is required; run setup again' }
    & (Join-Path $nodeDir 'npx.cmd') --version
    if ($LASTEXITCODE -ne 0) { throw 'Bundled npx could not run; run setup again' }
    if (Get-Service -Name $ServiceName -ErrorAction SilentlyContinue) {
        & sc.exe config $ServiceName binPath= "`"$Exe`" service" start= auto DisplayName= 'RaspAgent' | Out-Null
    } else {
        & sc.exe create $ServiceName binPath= "`"$Exe`" service" start= auto DisplayName= 'RaspAgent' | Out-Null
    }
    if ($LASTEXITCODE -ne 0) { throw 'Could not create the RaspberryAgent service' }
    # Signed-in users (IU) may only pause and continue the service from the tray; stopping would free the port for a squatter.
    & sc.exe sdset $ServiceName 'D:(A;;CCLCSWRPWPDTLOCRRC;;;SY)(A;;CCDCLCSWRPWPDTLOCRSDRCWDWO;;;BA)(A;;CCLCSWDTLOCRRC;;;IU)(A;;CCLCSWLOCRRC;;;SU)' | Out-Null
    if ($LASTEXITCODE -ne 0) { throw 'Could not set the RaspberryAgent service permissions' }

    # Register-ScheduledTask -Xml rejects the UTF-8 declaration when given a string.
    $xml = (Get-Content -Raw -Encoding UTF8 (Join-Path $InstallDir 'helper-task.xml')) -replace '^\s*<\?xml[^>]*\?>', ''
    Register-ScheduledTask -TaskName $TaskName -Xml $xml -Force | Out-Null

    # The Agent listens on its tailnet address only; the rule is limited to the Tailscale interface.
    Remove-NetFirewallRule -DisplayName $FirewallName -ErrorAction SilentlyContinue
    New-NetFirewallRule -DisplayName $FirewallName -Direction Inbound -Action Allow -Protocol TCP `
        -LocalPort $AgentPort -InterfaceAlias 'Tailscale' | Out-Null

    if ($Unattended) {
        # Keeps the PC reachable at the login screen; only requested with the user's consent.
        & tailscale set --unattended
        if ($LASTEXITCODE -ne 0) { throw 'tailscale set --unattended failed; is Tailscale installed and signed in?' }
    }
}

function Unregister-Agent {
    Stop-Agent
    if (Get-Service -Name $ServiceName -ErrorAction SilentlyContinue) { & sc.exe delete $ServiceName | Out-Null }
    Unregister-ScheduledTask -TaskName $TaskName -Confirm:$false -ErrorAction SilentlyContinue
    Remove-NetFirewallRule -DisplayName $FirewallName -ErrorAction SilentlyContinue
}

switch ($Action) {
    'Stop' { Stop-Agent }
    'Register' { Register-Agent }
    'Start' { Start-Service -Name $ServiceName }
    'Unregister' { Unregister-Agent }
}
