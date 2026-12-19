#define MyAppName "OpenPrintCast"
; Displayed version (the tag without the leading "v"). CI passes
; /DMyAppVersion=... /DMyAppNumericVersion=... ; these defaults only apply to a
; manual compile. VersionInfo* require a purely numeric a.b.c.d.
; MyArch is the CPU the installer is for, amd64 or arm64; it picks the
; staged app directory (dist\app-<arch>), the architectures the setup
; accepts and the setup file name.
#ifndef MyAppVersion
  #define MyAppVersion "0.0.1"
#endif
#ifndef MyAppNumericVersion
  #define MyAppNumericVersion "0.0.1.0"
#endif
#ifndef MyArch
  #define MyArch "amd64"
#endif
#if MyArch == "arm64"
  #define MyArchAllowed "arm64"
#else
  #define MyArchAllowed "x64compatible"
#endif
#define MyAppPublisher "ilyasaftr"
#define MyAppExeName "OpenPrintCast.exe"

[Setup]
AppId={{B6701802-1912-48E8-89AB-66A6242ACC1B}
AppName={#MyAppName}
AppVersion={#MyAppVersion}
AppPublisher={#MyAppPublisher}
AppPublisherURL=https://github.com/ilyasaftr/OpenPrintCast
AppSupportURL=https://github.com/ilyasaftr/OpenPrintCast/issues
AppUpdatesURL=https://github.com/ilyasaftr/OpenPrintCast/releases
DefaultDirName={autopf}\OpenPrintCast
DefaultGroupName={#MyAppName}
DisableProgramGroupPage=yes
LicenseFile=LICENSE
MinVersion=10.0
WizardStyle=modern
SetupIconFile=assets\icon.ico
UninstallDisplayIcon={app}\{#MyAppExeName}
VersionInfoVersion={#MyAppNumericVersion}
VersionInfoProductVersion={#MyAppNumericVersion}
VersionInfoProductName={#MyAppName}
VersionInfoCompany={#MyAppPublisher}
OutputDir=dist
OutputBaseFilename=OpenPrintCast-Setup-{#MyAppVersion}-{#MyArch}
Compression=lzma
SolidCompression=yes
ArchitecturesAllowed={#MyArchAllowed}
ArchitecturesInstallIn64BitMode={#MyArchAllowed}
PrivilegesRequired=admin
CloseApplications=yes
CloseApplicationsFilter=*OpenPrintCast*

[Tasks]
Name: "desktopicon"; Description: "Create a desktop shortcut"; GroupDescription: "Additional shortcuts:"; Flags: unchecked
Name: "firewall"; Description: "Add Windows Firewall rules for AirPrint / IPP (TCP 631 & UDP 5353)"; GroupDescription: "Network Configuration:"

[Icons]
Name: "{group}\{#MyAppName}"; Filename: "{app}\{#MyAppExeName}"; WorkingDir: "{app}"; Comment: "Share your Windows printers with iPhone, iPad, Mac and Android"; AppUserModelID: "io.github.ilyasaftr.openprintcast"
Name: "{group}\Uninstall {#MyAppName}"; Filename: "{uninstallexe}"
Name: "{autodesktop}\{#MyAppName}"; Filename: "{app}\{#MyAppExeName}"; WorkingDir: "{app}"; Comment: "Share your Windows printers with iPhone, iPad, Mac and Android"; AppUserModelID: "io.github.ilyasaftr.openprintcast"; Tasks: desktopicon

[Files]
Source: "dist\app-{#MyArch}\*"; DestDir: "{app}"; Flags: ignoreversion recursesubdirs createallsubdirs
Source: "dist\.mygo-files-{#MyArch}"; DestDir: "{app}"; DestName: ".mygo-files"; Flags: ignoreversion

[Run]
Filename: "netsh.exe"; Parameters: "advfirewall firewall delete rule name=""OpenPrintCast - IPP (TCP 631)"""; Flags: runhidden waituntilterminated; Tasks: firewall
Filename: "netsh.exe"; Parameters: "advfirewall firewall delete rule name=""OpenPrintCast - mDNS (UDP 5353)"""; Flags: runhidden waituntilterminated; Tasks: firewall
Filename: "netsh.exe"; Parameters: "advfirewall firewall add rule name=""OpenPrintCast - IPP (TCP 631)"" dir=in action=allow protocol=TCP localport=631 remoteip=localsubnet profile=any"; Flags: runhidden waituntilterminated; Tasks: firewall
Filename: "netsh.exe"; Parameters: "advfirewall firewall add rule name=""OpenPrintCast - mDNS (UDP 5353)"" dir=in action=allow protocol=UDP localport=5353 remoteip=localsubnet profile=any"; Flags: runhidden waituntilterminated; Tasks: firewall
Filename: "{app}\{#MyAppExeName}"; Description: "Launch {#MyAppName}"; Flags: nowait postinstall skipifsilent runasoriginaluser

[UninstallRun]
; The service owns sharing and runs the same executable: stop and delete
; it first (config and logs in %ProgramData%\OpenPrintCast are kept),
; then end the tray. The sc.exe entries are a fallback if the app
; executable is already gone or damaged.
Filename: "{app}\{#MyAppExeName}"; Parameters: "service uninstall"; Flags: runhidden waituntilterminated; RunOnceId: "RemoveService"
Filename: "{sys}\sc.exe"; Parameters: "stop OpenPrintCast"; Flags: runhidden waituntilterminated; RunOnceId: "StopServiceFallback"
Filename: "{sys}\sc.exe"; Parameters: "delete OpenPrintCast"; Flags: runhidden waituntilterminated; RunOnceId: "DeleteServiceFallback"
Filename: "{sys}\taskkill.exe"; Parameters: "/F /IM {#MyAppExeName} /T"; Flags: runhidden waituntilterminated; RunOnceId: "StopApp"
Filename: "netsh.exe"; Parameters: "advfirewall firewall delete rule name=""OpenPrintCast - IPP (TCP 631)"""; Flags: runhidden waituntilterminated; RunOnceId: "RemoveFirewallIPP"
Filename: "netsh.exe"; Parameters: "advfirewall firewall delete rule name=""OpenPrintCast - mDNS (UDP 5353)"""; Flags: runhidden waituntilterminated; RunOnceId: "RemoveFirewallMDNS"
Filename: "netsh.exe"; Parameters: "advfirewall firewall delete rule name=""OpenPrintCast (IPP)"""; Flags: runhidden waituntilterminated; RunOnceId: "RemoveAppFirewallIPP"
Filename: "netsh.exe"; Parameters: "advfirewall firewall delete rule name=""OpenPrintCast (mDNS)"""; Flags: runhidden waituntilterminated; RunOnceId: "RemoveAppFirewallMDNS"

[UninstallDelete]
Type: filesandordirs; Name: "{app}\.*.old-*"

[Code]
// The Windows service always owns sharing; the tray only manages it.
// Setup therefore stops the service before replacing files (the service
// runs the same executable, and its recovery actions would restart a
// killed process), then reinstalls and starts it afterwards. The legacy per-user
// config import is not done here: setup runs elevated, possibly with
// another administrator's credentials and profile, so service repair
// only marks the import pending and the tray (launched below as the
// original user) performs it on first connect. Silent installs skip
// that launch, so they import on the first tray launch instead.
// Uninstall
// removes the service first (see [UninstallRun]).

function ServiceExists(): Boolean;
var
  ResultCode: Integer;
begin
  Result := Exec('sc.exe', 'query OpenPrintCast', '', SW_HIDE, ewWaitUntilTerminated, ResultCode)
    and (ResultCode = 0);
end;

// Stops the service and waits until it reports STOPPED (best effort).
procedure StopService();
var
  ResultCode: Integer;
  I: Integer;
  J: Integer;
  Output: TExecOutput;
begin
  if not ServiceExists() then
    Exit;
  Exec('sc.exe', 'stop OpenPrintCast', '', SW_HIDE, ewWaitUntilTerminated, ResultCode);
  for I := 1 to 60 do
  begin
    if ExecAndCaptureOutput('sc.exe', 'query OpenPrintCast', '', SW_HIDE, ewWaitUntilTerminated, ResultCode, Output) then
    begin
      for J := 0 to GetArrayLength(Output.StdOut) - 1 do
        if Pos('STOPPED', Output.StdOut[J]) > 0 then
          Exit;
    end;
    Sleep(500);
  end;
  Log('OpenPrintCast service did not report STOPPED within 30 seconds; continuing setup.');
end;

// Stops the running tray (best effort; a no-op when it is not running).
// Runs after StopService so the service process is already gone and its
// recovery actions cannot restart it mid-setup.
procedure StopRunningApp();
var
  ResultCode: Integer;
begin
  Exec('taskkill.exe', '/F /IM OpenPrintCast.exe /T', '', SW_HIDE, ewWaitUntilTerminated, ResultCode);
end;

// Installs (or reinstalls) and starts the service with the new binary,
// hidden, and surfaces a failure instead of leaving a tray with nothing
// to manage. Silent installs run this too; only the message box is
// suppressed, the failure still aborts setup.
procedure InstallService();
var
  ResultCode: Integer;
  Output: TExecOutput;
  Detail: String;
  I: Integer;
begin
  ResultCode := -1;
  if not ExecAndCaptureOutput(ExpandConstant('{app}\{#MyAppExeName}'), 'service repair', '', SW_HIDE,
      ewWaitUntilTerminated, ResultCode, Output) or (ResultCode <> 0) then
  begin
    // Surface the real error instead of guessing at administrator
    // rights: setup already runs elevated, so the captured output is
    // the only useful diagnosis. It goes to the setup log and, when
    // interactive, into the message box itself.
    Detail := '';
    for I := 0 to GetArrayLength(Output.StdOut) - 1 do
    begin
      Log('service repair: ' + Output.StdOut[I]);
      if (Trim(Output.StdOut[I]) <> '') and (Length(Detail) < 1200) then
        Detail := Detail + Output.StdOut[I] + #13#10;
    end;
    for I := 0 to GetArrayLength(Output.StdErr) - 1 do
    begin
      Log('service repair: ' + Output.StdErr[I]);
      if (Trim(Output.StdErr[I]) <> '') and (Length(Detail) < 1200) then
        Detail := Detail + Output.StdErr[I] + #13#10;
    end;
    Log('Installing the OpenPrintCast service failed with exit code ' + IntToStr(ResultCode) + '.');
    if Trim(Detail) = '' then
      Detail := 'service repair exited with code ' + IntToStr(ResultCode) + ' and no output.' + #13#10;
    if not WizardSilent() then
    begin
      MsgBox('OpenPrintCast could not install its Windows service. ' +
        'The app will still share printers while it is running, but not before anyone signs in.' + #13#10#13#10 + Detail + #13#10 +
        'Run setup again, or use Install Service in the app.', mbError, MB_OK);
      // Abort raises a silent exception: setup ends incomplete
      // without a second "Runtime error" dialog repeating the same
      // detail the message box just showed.
      Abort;
    end;
    // Silent installs get no message box, so the exception is the
    // failure signal and carries the detail into the setup log.
    RaiseException('OpenPrintCast service installation failed: ' + Trim(Detail));
  end;
end;

procedure CurStepChanged(CurStep: TSetupStep);
begin
  // Same AppId: Inno Setup upgrades in place. Stop the service and the
  // tray before files are replaced, then reinstall and start the
  // service on the new binary after.
  if CurStep = ssInstall then
  begin
    StopService();
    StopRunningApp();
  end
  else if CurStep = ssPostInstall then
    InstallService();
end;

// Deletes the "Start with Windows" Run entry of the app (and Task Manager's
// on/off state for it) for the user running the uninstaller.
procedure RemoveOpenAtLoginValue(ValueName: String);
begin
  RegDeleteValue(HKCU, 'Software\Microsoft\Windows\CurrentVersion\Run', ValueName);
  RegDeleteValue(HKCU, 'Software\Microsoft\Windows\CurrentVersion\Explorer\StartupApproved\Run', ValueName);
end;

procedure CurUninstallStepChanged(CurUninstallStep: TUninstallStep);
begin
  // Keep the user's "Start with Windows" choice on silent (scripted or managed)
  // uninstalls, and clean up only on an interactive uninstall.
  if (CurUninstallStep = usUninstall) and not UninstallSilent() then
  begin
    // mygo names the entry after the package identifier (mygo build) or, in a
    // plain "go build", after the executable name without ".exe".
    RemoveOpenAtLoginValue('OpenPrintCast');
    RemoveOpenAtLoginValue('io.github.ilyasaftr.openprintcast');
  end;
end;
