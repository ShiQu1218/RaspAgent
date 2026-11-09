; Inno Setup script for RaspAgentSetup.exe.
; Build: run scripts/bundle-node.sh and scripts/dev.sh build, then ISCC /DAppVersion=1.2.3 packaging\windows\setup.iss
; Expects dist\raspagent-windows-amd64.exe and dist\node-windows.
#ifndef AppVersion
  #define AppVersion "0.0.0"
#endif

[Setup]
; Keep the original identity so upgrades reuse the existing installation.
AppId=Raspberry Agent
AppName=RaspAgent
AppVersion={#AppVersion}
AppPublisher=RaspAgent
DefaultDirName={autopf}\RaspberryAgent
DisableProgramGroupPage=yes
PrivilegesRequired=admin
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
OutputDir=..\..\dist
OutputBaseFilename=RaspAgentSetup
Compression=lzma2
SolidCompression=yes
UninstallDisplayName=RaspAgent

[Files]
Source: "..\..\dist\raspagent-windows-amd64.exe"; DestDir: "{app}"; DestName: "raspagent.exe"; Flags: ignoreversion
Source: "..\..\dist\node-windows\*"; DestDir: "{app}\node"; Flags: ignoreversion recursesubdirs createallsubdirs
Source: "helper-task.xml"; DestDir: "{app}"; Flags: ignoreversion
Source: "configure-wake.ps1"; DestDir: "{app}"; Flags: ignoreversion
Source: "setup-agent.ps1"; DestDir: "{app}"; Flags: ignoreversion
; Extracted early so the running service and helper can be stopped before files are replaced.
Source: "setup-agent.ps1"; DestDir: "{tmp}"; Flags: dontcopy

[UninstallRun]
Filename: "powershell.exe"; Parameters: "-NoProfile -ExecutionPolicy Bypass -File ""{app}\setup-agent.ps1"" -Action Unregister -InstallDir ""{app}"""; Flags: runhidden; RunOnceId: "Unregister"

[Code]
var
  ConsentPage: TInputOptionWizardPage;

procedure InitializeWizard;
begin
  ConsentPage := CreateInputOptionPage(wpSelectDir, 'Changes to this PC',
    'Both are optional. Each changes system settings, so each needs your consent.', '', False, False);
  ConsentPage.Add('Keep Tailscale running at the login screen (tailscale set --unattended). Without it the PC is unreachable until someone signs in.');
  ConsentPage.Add('Enable Wake-on-LAN on the network adapter and turn off Fast Startup. Wake-on-LAN also needs a BIOS/UEFI setting, which this installer cannot change.');
end;

function RunPowerShell(Args: String; var Code: Integer): Boolean;
begin
  Result := Exec('powershell.exe', '-NoProfile -ExecutionPolicy Bypass ' + Args, '', SW_HIDE, ewWaitUntilTerminated, Code);
end;

function PrepareToInstall(var NeedsRestart: Boolean): String;
var
  Code: Integer;
begin
  Result := '';
  ExtractTemporaryFile('setup-agent.ps1');
  if not RunPowerShell('-File "' + ExpandConstant('{tmp}\setup-agent.ps1') + '" -Action Stop', Code) or (Code <> 0) then
    Result := 'Could not stop the running RaspAgent service or helper. Close it and run setup again.';
end;

procedure CurStepChanged(CurStep: TSetupStep);
var
  Code: Integer;
  Args: String;
begin
  if CurStep <> ssPostInstall then Exit;
  Args := '-File "' + ExpandConstant('{app}\setup-agent.ps1') + '" -Action Register -InstallDir "' + ExpandConstant('{app}') + '"';
  if ConsentPage.Values[0] then Args := Args + ' -Unattended';
  if not RunPowerShell(Args, Code) or (Code <> 0) then
  begin
    MsgBox('Setup failed (exit code ' + IntToStr(Code) + '). Check the bundled Node.js runtime and Tailscale, then run setup again.', mbError, MB_OK);
    Exit;
  end;
  if ConsentPage.Values[1] then
    if not RunPowerShell('-File "' + ExpandConstant('{app}\configure-wake.ps1') + '"', Code) or (Code <> 0) then
      MsgBox('Wake-on-LAN settings could not be changed (exit code ' + IntToStr(Code) + ').', mbError, MB_OK);
  if not RunPowerShell('-File "' + ExpandConstant('{app}\setup-agent.ps1') + '" -Action Start -InstallDir "' + ExpandConstant('{app}') + '"', Code) or (Code <> 0) then
    MsgBox('RaspAgent service could not be started (exit code ' + IntToStr(Code) + '). Check Tailscale and %ProgramData%\RaspAgent\node.log.', mbError, MB_OK);
end;
