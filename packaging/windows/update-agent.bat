@echo off
setlocal
rem Replaces the installed Agent with the raspagent-agent.exe beside this file.
rem Double-click it; Windows asks for administrator approval once.

set "SOURCE=%~dp0raspagent-agent.exe"
set "TARGET=%ProgramFiles%\RaspberryAgent\raspagent-agent.exe"
set "SERVICE=RaspberryAgent"
set "HELPER=RaspberryAgentHelper"

net session >nul 2>&1
if errorlevel 1 (
    powershell -NoProfile -Command "Start-Process -FilePath '%~f0' -Verb RunAs"
    exit /b
)

if not exist "%SOURCE%" (
    echo Could not find raspagent-agent.exe next to this file.
    goto :failed
)
if not exist "%TARGET%" (
    echo RaspAgent is not installed on this computer. Run the installer first.
    goto :failed
)

echo Stopping RaspAgent...
net stop "%SERVICE%" >nul 2>&1
schtasks /End /TN "%HELPER%" >nul 2>&1
taskkill /F /IM raspagent-agent.exe >nul 2>&1
rem Windows releases the file lock shortly after the process exits.
timeout /t 2 /nobreak >nul

echo Installing the new version...
copy /Y "%TARGET%" "%TARGET%.previous" >nul
if errorlevel 1 (
    echo Could not keep a copy of the current version. Nothing was changed.
    goto :restart_failed
)
copy /Y "%SOURCE%" "%TARGET%" >nul
if errorlevel 1 (
    echo Could not install the new version. Restoring the previous one.
    copy /Y "%TARGET%.previous" "%TARGET%" >nul
    goto :restart_failed
)

rem Signed-in users may only pause and continue the service from the tray; stopping would free the port.
sc sdset "%SERVICE%" "D:(A;;CCLCSWRPWPDTLOCRRC;;;SY)(A;;CCDCLCSWRPWPDTLOCRSDRCWDWO;;;BA)(A;;CCLCSWDTLOCRRC;;;IU)(A;;CCLCSWLOCRRC;;;SU)" >nul

echo Starting RaspAgent...
net start "%SERVICE%" >nul
if errorlevel 1 (
    echo The new version did not start. Restoring the previous one.
    copy /Y "%TARGET%.previous" "%TARGET%" >nul
    goto :restart_failed
)
schtasks /Run /TN "%HELPER%" >nul

echo.
echo Done. RaspAgent is updated and running.
timeout /t 5 >nul
exit /b 0

:restart_failed
net start "%SERVICE%" >nul 2>&1
schtasks /Run /TN "%HELPER%" >nul 2>&1
:failed
echo.
pause
exit /b 1
