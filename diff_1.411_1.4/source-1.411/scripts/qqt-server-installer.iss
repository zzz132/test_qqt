; Inno Setup 6. Supply /DStageDir=... /DArtifactDir=... /DChineseMessages=...
; Optional: /DAppVersion=... /DOutputBaseFilename=...
#ifndef StageDir
  #error StageDir is required
#endif
#ifndef ArtifactDir
  #error ArtifactDir is required
#endif
#ifndef ChineseMessages
  #error ChineseMessages is required
#endif
#include "release-version.iss"
#ifndef OutputBaseFilename
  #define OutputBaseFilename "QQTang-Server-Setup"
#endif
#ifndef LocalOnly
  #define LocalOnly "0"
#endif
#ifndef EnableMinimumVictoryUpgrade
  #define EnableMinimumVictoryUpgrade "0"
#endif
#ifndef InstallerCompression
  #define InstallerCompression "lzma2/normal"
#endif
#ifndef InstallerSolidCompression
  #define InstallerSolidCompression "yes"
#endif
#if LocalOnly == "1"
  #define ReleaseAppName "堂屿旧梦本地服务端"
  #define InstallFolder "QQTang-Local-Server"
#else
  #define ReleaseAppName "堂屿旧梦服务端"
  #define InstallFolder "QQTang-Server"
#endif
#if !FileExists(StageDir + "/runtime/bin/qqt-server-local.exe")
  #error qqt-server-local.exe is required
#endif
#if !FileExists(StageDir + "/configs/network.json")
  #error configs/network.json is required
#endif

[Setup]
#ifdef InstallerAppId
AppId={#InstallerAppId}
#elif LocalOnly == "1"
AppId={{D9C0E8E7-0898-4D25-A2CA-38CD6973A1BA}
#else
AppId={{6812521F-A8F2-43EB-B791-799091FABF04}
#endif
AppName={#ReleaseAppName}
AppPublisher=堂屿旧梦玩家自制
AppVersion={#AppDisplayVersion}
AppVerName={#ReleaseAppName} v{#AppDisplayVersion}
VersionInfoVersion={#AppVersion}
VersionInfoProductVersion={#AppDisplayVersion}
DefaultDirName={code:DefaultInstallDirectory}
DefaultGroupName={#ReleaseAppName}
DisableProgramGroupPage=yes
DisableWelcomePage=no
PrivilegesRequired=lowest
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
OutputDir={#ArtifactDir}
OutputBaseFilename={#OutputBaseFilename}
Compression={#InstallerCompression}
SolidCompression={#InstallerSolidCompression}
WizardStyle=modern
CloseApplications=no
RestartApplications=no
UninstallDisplayIcon={app}\QQTang-Server.exe
UsePreviousAppDir=yes
SetupLogging=yes

[Languages]
Name: "chinesesimplified"; MessagesFile: "{#ChineseMessages}"

[Tasks]
Name: "desktopicon"; Description: "创建桌面快捷方式"; GroupDescription: "快捷方式："; Flags: unchecked

[Files]
; Update shipped files; preserve operator settings, credentials, player data and logs.
Source: "{#StageDir}\*"; DestDir: "{app}"; Excludes: "configs\*,runtime\data\*,runtime\logs\*"; Flags: ignoreversion recursesubdirs createallsubdirs
Source: "{#StageDir}\configs\*"; DestDir: "{app}\configs"; Excludes: "gm-settings.json,gm-auth.json,network.json,chat-filter.json,server-directory-local-ui*.json"; Flags: ignoreversion uninsneveruninstall recursesubdirs createallsubdirs
Source: "{#StageDir}\configs\server-directory-local-ui*.json"; DestDir: "{app}\configs"; Flags: onlyifdoesntexist uninsneveruninstall
Source: "{#StageDir}\configs\gm-settings.json"; DestDir: "{app}\configs"; Flags: onlyifdoesntexist uninsneveruninstall
Source: "{#StageDir}\configs\network.json"; DestDir: "{app}\configs"; Flags: onlyifdoesntexist uninsneveruninstall
Source: "{#StageDir}\configs\chat-filter.json"; DestDir: "{app}\configs"; Flags: onlyifdoesntexist uninsneveruninstall

[Icons]
Name: "{group}\{#ReleaseAppName}"; Filename: "{app}\QQTang-Server.exe"; WorkingDir: "{app}"
Name: "{userdesktop}\{#ReleaseAppName}"; Filename: "{app}\QQTang-Server.exe"; WorkingDir: "{app}"; Tasks: desktopicon

[Code]
function DefaultInstallDirectory(Param: String): String;
begin
  if DirExists('E:\') then
    Result := 'E:\Games\{#InstallFolder}'
  else
    Result := ExpandConstant('{localappdata}\Programs\{#InstallFolder}');
end;

function ServerProcessFromInstallDirectory(Name: String): Boolean;
var
  Locator, Services, Processes, Item: Variant;
  Index: Integer;
  ExpectedPath: String;
begin
  Result := False;
  ExpectedPath := AddBackslash(ExpandConstant('{app}')) + Name;
  try
    Locator := CreateOleObject('WbemScripting.SWbemLocator');
    Services := Locator.ConnectServer('', 'root\CIMV2');
    Processes := Services.ExecQuery('SELECT ExecutablePath FROM Win32_Process WHERE Name = ''' + ExtractFileName(Name) + '''');
    for Index := 0 to Processes.Count - 1 do begin
      Item := Processes.ItemIndex(Index);
      if not VarIsNull(Item.ExecutablePath) then
        if CompareText(Item.ExecutablePath, ExpectedPath) = 0 then begin
          Result := True;
          Exit;
        end;
    end;
  except
    { Inno's normal file-lock handling remains available if WMI is unavailable. }
  end;
end;

function PrepareToInstall(var NeedsRestart: Boolean): String;
begin
  Result := '';
  if ServerProcessFromInstallDirectory('QQTang-Server.exe') or
     ServerProcessFromInstallDirectory('runtime\bin\qqt-server-local.exe') then
    Result := '此安装目录中的服务端正在运行。请先停止服务端和管理程序，再继续安装。';
end;

#if EnableMinimumVictoryUpgrade == "1"
procedure CurStepChanged(CurStep: TSetupStep);
var
  ExitCode: Integer;
begin
  if CurStep = ssPostInstall then begin
    if not Exec(ExpandConstant('{app}\runtime\bin\qqt-launcher-core.exe'),
      '-action upgrade-minimum-victory-config -root "' + ExpandConstant('{app}') + '"',
      ExpandConstant('{app}'), SW_HIDE, ewWaitUntilTerminated, ExitCode) then
      RaiseException('最低通关时间扣经验配置未能确认启用：无法运行配置升级工具。服务未自动启动；原配置及已有备份保留在 configs 目录。');
    if ExitCode <> 0 then
      RaiseException('最低通关时间扣经验配置未能确认启用（退出码 ' + IntToStr(ExitCode) + '）。服务未自动启动；原配置及已有备份保留在 configs 目录。');
    Log('Minimum-victory XP policy configuration is enabled or already enabled; no service was started.');
  end;
end;
#endif
