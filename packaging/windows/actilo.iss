; Actilo installer for Windows (Inno Setup). Built by the release workflow:
;   ISCC /DAppVersion=0.1.0 /DArch=x64 /DBinDir=..\..\build\windows-x64 packaging\windows\actilo.iss

#ifndef AppVersion
  #define AppVersion "0.0.0-dev"
#endif
#ifndef Arch
  #define Arch "x64"
#endif
#ifndef BinDir
  #define BinDir "..\..\build\windows-" + Arch
#endif

[Setup]
AppId={{0A74C5EA-F795-4CC6-A0FD-E93BAD044D61}
AppName=Actilo
AppVersion={#AppVersion}
AppVerName=Actilo {#AppVersion}
AppPublisher=Actilo
AppPublisherURL=https://actilo.github.io
AppSupportURL=https://github.com/HosniBelfeki/actilo/issues
AppUpdatesURL=https://github.com/HosniBelfeki/actilo/releases
AppCopyright=Copyright (c) Actilo contributors, MIT License
VersionInfoVersion={#Copy(AppVersion, 1, Pos("-", AppVersion + "-") - 1)}
VersionInfoProductName=Actilo
VersionInfoDescription=Actilo setup
DefaultDirName={autopf}\Actilo
DefaultGroupName=Actilo
DisableProgramGroupPage=yes
DisableWelcomePage=no
; Installs for the current user without admin rights; an admin can choose all users.
PrivilegesRequired=lowest
PrivilegesRequiredOverridesAllowed=dialog
ChangesEnvironment=yes
CloseApplications=yes
LicenseFile=..\..\LICENSE
SetupIconFile=..\icons\actilo.ico
UninstallDisplayIcon={app}\actilo.ico
UninstallDisplayName=Actilo
WizardStyle=modern
Compression=lzma2/ultra64
SolidCompression=yes
MinVersion=10.0
OutputDir=..\..\installers
OutputBaseFilename=Actilo-Setup-{#AppVersion}-{#Arch}
#if Arch == "arm64"
ArchitecturesAllowed=arm64
ArchitecturesInstallIn64BitMode=arm64
#else
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
#endif

[Languages]
Name: "english"; MessagesFile: "compiler:Default.isl"
Name: "french"; MessagesFile: "compiler:Languages\French.isl"

[Tasks]
Name: "desktopicon"; Description: "{cm:CreateDesktopIcon}"; GroupDescription: "{cm:AdditionalIcons}"; Flags: unchecked
Name: "addtopath"; Description: "Add actilo to PATH, to use it from a terminal"; GroupDescription: "Command line:"

[Files]
Source: "{#BinDir}\actilo.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#BinDir}\actilo-gui.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\icons\actilo.ico"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\..\LICENSE"; DestDir: "{app}"; DestName: "LICENSE.txt"; Flags: ignoreversion
Source: "..\..\README.md"; DestDir: "{app}"; Flags: ignoreversion

[Icons]
Name: "{autoprograms}\Actilo"; Filename: "{app}\actilo-gui.exe"; Parameters: "pilot"; IconFilename: "{app}\actilo.ico"; Comment: "Talk to your PC. It does the work."
Name: "{autoprograms}\Actilo settings"; Filename: "{app}\actilo-gui.exe"; Parameters: "settings"; IconFilename: "{app}\actilo.ico"; Comment: "Add your model key and options"
Name: "{autodesktop}\Actilo"; Filename: "{app}\actilo-gui.exe"; Parameters: "pilot"; IconFilename: "{app}\actilo.ico"; Tasks: desktopicon

[Registry]
Root: HKCU; Subkey: "Environment"; ValueType: expandsz; ValueName: "Path"; ValueData: "{olddata};{app}"; Tasks: addtopath; Check: NeedsAddPath(ExpandConstant('{app}'))

[Run]
Filename: "{app}\actilo-gui.exe"; Parameters: "settings"; Description: "Open settings to add your model key"; Flags: nowait postinstall skipifsilent unchecked
Filename: "{app}\actilo-gui.exe"; Parameters: "pilot"; Description: "Start Actilo"; Flags: nowait postinstall skipifsilent

[UninstallRun]
Filename: "{sys}\taskkill.exe"; Parameters: "/F /IM actilo-gui.exe /T"; Flags: runhidden; RunOnceId: "StopActilo"

[Code]
function NeedsAddPath(Dir: string): Boolean;
var
  Paths: string;
begin
  if not RegQueryStringValue(HKCU, 'Environment', 'Path', Paths) then
  begin
    Result := True;
    exit;
  end;
  Result := Pos(';' + Uppercase(Dir) + ';', ';' + Uppercase(Paths) + ';') = 0;
end;

procedure RemoveFromPath(Dir: string);
var
  Paths: string;
  P: Integer;
begin
  if not RegQueryStringValue(HKCU, 'Environment', 'Path', Paths) then
    exit;
  P := Pos(';' + Uppercase(Dir) + ';', ';' + Uppercase(Paths) + ';');
  if P = 0 then
    exit;
  if P = 1 then
    Delete(Paths, 1, Length(Dir) + 1)
  else
    Delete(Paths, P - 1, Length(Dir) + 1);
  RegWriteExpandStringValue(HKCU, 'Environment', 'Path', Paths);
end;

procedure CurUninstallStepChanged(CurUninstallStep: TUninstallStep);
begin
  if CurUninstallStep = usPostUninstall then
    RemoveFromPath(ExpandConstant('{app}'));
end;
