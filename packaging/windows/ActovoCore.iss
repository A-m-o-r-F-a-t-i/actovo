[Setup]
AppId={{F34A2845-2B13-4EA6-B55D-3162FCB9DDD5}
AppName=ACTOVO Core
AppVersion={#AppVersion}
AppPublisher=ACTOVO
AppPublisherURL=https://github.com/A-m-o-r-F-a-t-i/actovo
DefaultDirName={localappdata}\ACTOVO Core
DisableProgramGroupPage=yes
PrivilegesRequired=lowest
UninstallDisplayIcon={app}\share\actovo\actovo.ico
SetupIconFile=assets\actovo.ico
OutputDir={#OutputDir}
OutputBaseFilename=ACTOVO-Core-Setup-windows-{#TargetArchitecture}-v{#AppVersion}
Compression=lzma2
SolidCompression=yes
WizardStyle=modern
#ifdef WindowsARM64
ArchitecturesAllowed=arm64
ArchitecturesInstallIn64BitMode=arm64
#else
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
#endif
#ifdef SignedBuild
SignTool=agentdock-sign
#endif

[Files]
Source: "{#CorePayloadDir}\actovo.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#CorePayloadDir}\actovo-migrate.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#CorePayloadDir}\share\*"; DestDir: "{app}\share"; Flags: ignoreversion recursesubdirs createallsubdirs
