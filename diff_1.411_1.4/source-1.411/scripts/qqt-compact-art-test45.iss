; Inno Setup 6.7.3. Supply /DStageDir=... /DArtifactDir=... /DChineseMessages=...
; Optional: /DAppVersion=... /DOutputBaseFilename=...
; Chinese messages: scripts/ChineseSimplified.isl
#ifndef StageDir
  #error StageDir is required
#endif
#ifndef ArtifactDir
  #error ArtifactDir is required
#endif
#ifndef ChineseMessages
  #error ChineseMessages is required
#endif
#ifndef ArtHelperDir
  #error ArtHelperDir is required
#endif
#include "release-version.iss"
#ifndef OutputBaseFilename
  #define OutputBaseFilename "QQTang-Client-Setup"
#endif
#ifndef LocalOnly
  #define LocalOnly "0"
#endif
#ifndef InstallerCompression
  #define InstallerCompression "lzma2/normal"
#endif
#if LocalOnly == "1"
  #define ReleaseAppName "堂屿旧梦本地客户端"
  #define InstallFolder "QQTang-Local-Client"
#else
  #define ReleaseAppName "堂屿旧梦1.4测试服"
  #define InstallFolder "QQTang-1.4-Test45"
#endif
#if !FileExists(StageDir + "/runtime/client-patched/QQTMsgData.bin")
  #error QQTMsgData.bin is required native protocol data, never a cache file
#endif

[Setup]
#ifdef InstallerAppId
AppId={#InstallerAppId}
#elif LocalOnly == "1"
AppId={{4F7F2A98-55C0-4DD4-8943-2B61952E0A2C}
#else
AppId={{B51E8C67-D4CB-4F9C-AE4D-9AB9B3DA1400}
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
SetupIconFile=../build-assets/installer/欢聚一堂.ico
WizardImageFile=../build-assets/installer/welcome.png
LicenseFile=../build-assets/installer/许可.txt
Compression={#InstallerCompression}
#ifdef InstallerDictionarySize
LZMADictionarySize={#InstallerDictionarySize}
#endif
SolidCompression=yes
LZMANumBlockThreads=1
WizardStyle=modern
CloseApplications=no
RestartApplications=no
UninstallDisplayIcon={app}\QQTang-Client.exe
UsePreviousAppDir=yes
SetupLogging=yes

[Languages]
Name: "chinesesimplified"; MessagesFile: "{#ChineseMessages}"

[Tasks]
Name: "desktopicon"; Description: "创建桌面快捷方式"; GroupDescription: "快捷方式："; Flags: unchecked

[InstallDelete]
Type: files; Name: "{app}\runtime\client-patched\琳琅天上官网.url"
Type: files; Name: "{app}\runtime\client-patched\object\ui\bg\bg_logo.img"
Type: files; Name: "{app}\runtime\client-patched\object\ui\login\img_lago.img"
Type: files; Name: "{app}\runtime\client-patched\object\ui\login\img_logo.img"
Type: files; Name: "{app}\runtime\client-patched\res\qqt-hd\pixels\52112bd9791607988b5d570e48d3013fa75bef5f1d9dc53cb3dbfb4f7b794db7.bin"
Type: files; Name: "{app}\runtime\client-patched\res\qqt-hd\pixels\a50df2cfe41553e0abfecaf7df5a4b19ad4f8057cae967644d20ff1f86e9b608.bin"
Type: files; Name: "{app}\runtime\client-patched\res\qqt-hd\pixels\d286a7615ac3c8a3ea737a77741d244c48ff05fcf1392cb140dd06c8df1cce9f.bin"

Type: files; Name: "{app}\runtime\client-patched\object\ui\login\qqt_background_hd.bgra"
Type: files; Name: "{app}\runtime\client-patched\object\ui\login\qqt_brand_hd.bgra"
Type: files; Name: "{app}\runtime\client-patched\object\ui\login\qqt_panel_hd.bgra"
Type: files; Name: "{app}\runtime\client-patched\object\ui\login\qqt_notice_hd.bgra"
Type: files; Name: "{app}\runtime\client-patched\object\ui\login\qqt_panel_hd.png"
Type: files; Name: "{app}\runtime\client-patched\object\ui\login\qqt_panel_hd.json"
Type: files; Name: "{app}\runtime\client-patched\res\qqt-hd\stretch\index.bin"

[Files]
Source: "{#StageDir}\*"; DestDir: "{app}"; Excludes: "configs\*,runtime\client-patched\profile\*,runtime\client-patched\devConfig.txt,runtime\client-patched\LoginInfo.ini,runtime\client-patched\QQTLiveUpdateLogFile.log,runtime\client-patched\config\GameCFG.ini"; Flags: ignoreversion recursesubdirs createallsubdirs
#if LocalOnly == "1"
Source: "{#StageDir}\configs\*"; DestDir: "{app}\configs"; Excludes: "network.json"; Flags: onlyifdoesntexist uninsneveruninstall recursesubdirs createallsubdirs
Source: "{#StageDir}\configs\network.json"; DestDir: "{app}\configs"; Flags: ignoreversion uninsneveruninstall
#else
Source: "{#StageDir}\configs\*"; DestDir: "{app}\configs"; Excludes: "network.json"; Flags: onlyifdoesntexist uninsneveruninstall recursesubdirs createallsubdirs
Source: "{#StageDir}\configs\network.json"; DestDir: "{app}\configs"; Flags: ignoreversion uninsneveruninstall
#endif
Source: "{#StageDir}\runtime\client-patched\profile\*"; DestDir: "{app}\runtime\client-patched\profile"; Flags: onlyifdoesntexist uninsneveruninstall recursesubdirs createallsubdirs skipifsourcedoesntexist
Source: "{#StageDir}\runtime\client-patched\devConfig.txt"; DestDir: "{app}\runtime\client-patched"; Flags: onlyifdoesntexist uninsneveruninstall
Source: "{#StageDir}\runtime\client-patched\LoginInfo.ini"; DestDir: "{app}\runtime\client-patched"; Flags: onlyifdoesntexist uninsneveruninstall skipifsourcedoesntexist
Source: "{#StageDir}\runtime\client-patched\QQTLiveUpdateLogFile.log"; DestDir: "{app}\runtime\client-patched"; Flags: onlyifdoesntexist uninsneveruninstall
Source: "{#StageDir}\runtime\client-patched\config\GameCFG.ini"; DestDir: "{app}\runtime\client-patched\config"; Flags: onlyifdoesntexist uninsneveruninstall
Source: "{#StageDir}\runtime\client-patched\config\GameCFG.ini"; DestDir: "{tmp}"; DestName: "QQTang-GameCFG-update.ini"; Flags: ignoreversion deleteafterinstall; AfterInstall: MergeGameCatalog


; Each generated file is registered by Inno for normal uninstall/upgrade handling.
Source: "{#ArtHelperDir}\*"; DestDir: "{tmp}\qqt-small"; Excludes: "media\*,ingredients\installation.json"; Flags: ignoreversion recursesubdirs createallsubdirs uninsneveruninstall
Source: "{#ArtHelperDir}\media\*.xz"; DestDir: "{tmp}\qqt-small\media"; Flags: ignoreversion nocompression uninsneveruninstall
Source: "{#ArtHelperDir}\ingredients\installation.json"; DestDir: "{tmp}\qqt-small\ingredients"; Flags: ignoreversion uninsneveruninstall; AfterInstall: RestoreClientArt
Source: "{tmp}\qqt-extra\*"; DestDir: "{app}\runtime\client-patched"; ExternalSize: {#RestoredNativeBytes}; Flags: external ignoreversion recursesubdirs createallsubdirs
Source: "{tmp}\qqt-generated\*.bin"; DestDir: "{app}\runtime\client-patched\res\qqt-hd\pixels"; ExternalSize: {#RestoredArtBytes}; Flags: external ignoreversion

[Icons]
Name: "{group}\{#ReleaseAppName}"; Filename: "{app}\QQTang-Client.exe"; WorkingDir: "{app}"
Name: "{userdesktop}\{#ReleaseAppName}"; Filename: "{app}\QQTang-Client.exe"; WorkingDir: "{app}"; Tasks: desktopicon

[Code]

procedure RestoreClientArt;
var
  ToolDir, Args, Previous: String;
  Status: Integer;
begin
  ToolDir := ExpandConstant('{tmp}\qqt-small');
  Previous := WizardForm.StatusLabel.Caption;
  WizardForm.StatusLabel.Caption := '正在还原并校验高清素材，请稍候…';
  Args := '-I -S -B "' + ToolDir + '\restore_art.py" render "' +
          ExpandConstant('{app}') + '" "' + ExpandConstant('{tmp}\qqt-generated') +
          '" "' + ExpandConstant('{tmp}\qqt-extra') + '" --report "' +
          ExpandConstant('{tmp}\qqt-art-result.json') + '"';
  if not Exec(ToolDir + '\python.exe', Args, ToolDir, SW_HIDE, ewWaitUntilTerminated, Status) then
    RaiseException('无法启动安装包中的素材还原工具。');
  if Status <> 0 then
    RaiseException('客户端素材还原校验失败，错误码 ' + IntToStr(Status) + '。请保留安装日志。');
  WizardForm.StatusLabel.Caption := Previous;
end;

procedure MergeGameCatalog;
var
  Lines: TStringList;
  Index, EqualsPos: Integer;
  Line, Section, Key, Value, Target: String;
begin
  Target := ExpandConstant('{app}\runtime\client-patched\config\GameCFG.ini');
  Lines := TStringList.Create;
  try
    Lines.LoadFromFile(ExpandConstant('{tmp}\QQTang-GameCFG-update.ini'));
    Section := '';
    for Index := 0 to Lines.Count - 1 do begin
      Line := Trim(Lines[Index]);
      if (Length(Line) > 2) and (Line[1] = '[') and
         (Line[Length(Line)] = ']') then
        Section := Copy(Line, 2, Length(Line) - 2)
      else if (Pos('battlefield_', Section) = 1) or
              (Section = 'prop') or (Section = 'pvedata') then begin
        EqualsPos := Pos('=', Line);
        if EqualsPos > 1 then begin
          Key := Trim(Copy(Line, 1, EqualsPos - 1));
          Value := Trim(Copy(Line, EqualsPos + 1, Length(Line)));
          if GetIniString(Section, Key, '', Target) <> Value then
            if not SetIniString(Section, Key, Value, Target) then
              RaiseException('无法更新游戏资源配置，请检查安装目录是否可写。');
        end;
      end;
    end;
  finally
    Lines.Free;
  end;
end;

function DefaultInstallDirectory(Param: String): String;
begin
  if DirExists('E:\') then
    Result := 'E:\Games\{#InstallFolder}'
  else
    Result := ExpandConstant('{localappdata}\Programs\{#InstallFolder}');
end;

function PrepareToInstall(var NeedsRestart: Boolean): String;
var
  Locator, Services, Processes, Item: Variant;
  Index: Integer;
  GamePath, LauncherPath: String;
begin
  Result := '';
  GamePath := AddBackslash(ExpandConstant('{app}')) + 'runtime\client-patched\Client.exe';
  LauncherPath := AddBackslash(ExpandConstant('{app}')) + 'QQTang-Client.exe';
  try
    Locator := CreateOleObject('WbemScripting.SWbemLocator');
    Services := Locator.ConnectServer('', 'root\CIMV2');
    Processes := Services.ExecQuery('SELECT ExecutablePath FROM Win32_Process WHERE Name = ''Client.exe'' OR Name = ''QQTang-Client.exe''');
    for Index := 0 to Processes.Count - 1 do begin
      Item := Processes.ItemIndex(Index);
      if not VarIsNull(Item.ExecutablePath) then
        if (CompareText(Item.ExecutablePath, GamePath) = 0) or
           (CompareText(Item.ExecutablePath, LauncherPath) = 0) then begin
          Result := '此安装目录中的游戏或启动器正在运行。请先退出游戏及启动器，再继续安装。';
          Exit;
        end;
    end;
  except
    { Inno's normal file-lock handling remains available if WMI is unavailable. }
  end;
end;
