; Inno Setup script for RaspAgentSetup.exe.
; Build: run scripts/bundle-node.sh, then ISCC /DAppVersion=1.2.3 packaging\windows\setup.iss
; Expects dist\raspagent-agent.exe and dist\node-windows.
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
Source: "..\..\dist\raspagent-agent.exe"; DestDir: "{app}"; Flags: ignoreversion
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
  PairPage: TInputQueryWizardPage;
  ConsentPage: TInputOptionWizardPage;

procedure InitializeWizard;
begin
  PairPage := CreateInputQueryPage(wpSelectDir, 'Pair with your Hub',
    'Enter the Hub address and the pairing code shown in the Hub setup wizard.', '');
  PairPage.Add('Hub URL (for example https://raspberrypi.your-tailnet.ts.net, no port):', False);
  PairPage.Add('Pairing code:', False);

  ConsentPage := CreateInputOptionPage(PairPage.ID, 'Changes to this PC',
    'Both are optional. Each changes system settings, so each needs your consent.', '', False, False);
  ConsentPage.Add('Keep Tailscale running at the login screen (tailscale set --unattended). Without it the PC is unreachable until someone signs in.');
  ConsentPage.Add('Enable Wake-on-LAN on the network adapter and turn off Fast Startup. Wake-on-LAN also needs a BIOS/UEFI setting, which this installer cannot change.');
end;

function NextButtonClick(CurPageID: Integer): Boolean;
var
  Url: String;
begin
  Result := True;
  if CurPageID = PairPage.ID then
  begin
    Url := Trim(PairPage.Values[0]);
    if (Pos('https://', Url) <> 1) or (Pos(':', Copy(Url, 9, MaxInt)) > 0) or (Trim(PairPage.Values[1]) = '') then
    begin
      MsgBox('Enter an https:// Hub URL without a port, and the pairing code.', mbError, MB_OK);
      Result := False;
    end;
  end;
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

function TryPair(Url, PairCode: String): Boolean;
var
  Code: Integer;
begin
  Result := Exec(ExpandConstant('{app}\raspagent-agent.exe'), 'pair "' + Url + '" "' + PairCode + '"', '', SW_HIDE, ewWaitUntilTerminated, Code) and (Code = 0);
end;

procedure PairWithRetry;
var
  PairCode: String;
  Paired: Boolean;
  Code: Integer;
begin
  PairCode := Trim(PairPage.Values[1]);
  Paired := TryPair(Trim(PairPage.Values[0]), PairCode);
  while not Paired do
  begin
    PairCode := '';
    if not InputQuery('Pairing failed',
      'The code may have expired (codes last 10 minutes and allow 5 attempts) or the Hub could not be reached over Tailscale.' + #13#10 +
      'Create a new code in the Hub setup wizard and enter it here, or Cancel to pair later.', PairCode) or (Trim(PairCode) = '') then
    begin
      MsgBox('Not paired. Later, run as administrator: "' + ExpandConstant('{app}\raspagent-agent.exe') + '" pair <hub-url> <code>', mbInformation, MB_OK);
      Exit;
    end;
    Paired := TryPair(Trim(PairPage.Values[0]), Trim(PairCode));
  end;
  RunPowerShell('-File "' + ExpandConstant('{app}\setup-agent.ps1') + '" -Action Start', Code);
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
  PairWithRetry;
end;
