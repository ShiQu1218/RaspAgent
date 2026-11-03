#Requires -RunAsAdministrator
# Prepares this PC for Wake-on-LAN. Changes system settings, so the installer runs it only with consent.
#   - enables magic-packet wake on physical Ethernet adapters that are up
#   - turns off Fast Startup (a hybrid shutdown does not reliably wake)
# The BIOS/UEFI Wake-on-LAN setting cannot be changed from software.
$ErrorActionPreference = 'Stop'

$adapters = Get-NetAdapter -Physical | Where-Object { $_.Status -eq 'Up' -and $_.PhysicalMediaType -match '802\.3|Ethernet' }
if (-not $adapters) { Write-Warning 'No active wired adapter found; wake settings were not changed.' }
foreach ($nic in $adapters) {
    try {
        Set-NetAdapterPowerManagement -Name $nic.Name -WakeOnMagicPacket Enabled -ErrorAction Stop
    } catch {
        # Some drivers expose only the advanced property.
        Set-NetAdapterAdvancedProperty -Name $nic.Name -RegistryKeyword '*WakeOnMagicPacket' -RegistryValue 1
    }
    Write-Output "Magic-packet wake enabled on $($nic.Name)"
}

$power = 'HKLM:\SYSTEM\CurrentControlSet\Control\Session Manager\Power'
Set-ItemProperty -Path $power -Name HiberbootEnabled -Value 0 -Type DWord
Write-Output 'Fast Startup turned off'
