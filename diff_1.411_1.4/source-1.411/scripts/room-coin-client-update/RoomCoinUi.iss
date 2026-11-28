#ifndef StageDir
  #error StageDir required
#endif
#ifndef ArtifactDir
  #error ArtifactDir required
#endif
#ifndef ChineseMessages
  #error ChineseMessages required
#endif
[Setup]
AppId=QQTang14RoomCoinUiUpdate
AppName=QQ堂1.4结算糖币显示更新
AppVersion=1.4.0.1
DefaultDirName={code:GetDefaultDir}
UsePreviousAppDir=no
DisableDirPage=no
DirExistsWarning=no
DisableProgramGroupPage=yes
PrivilegesRequired=lowest
Uninstallable=no
CreateAppDir=yes
AppendDefaultDirName=no
CloseApplications=no
RestartApplications=no
RestartIfNeededByRun=no
SetupLogging=no
OutputDir={#ArtifactDir}
OutputBaseFilename=QQTang-1.4-RoomCoin-UI-Update
Compression=lzma2
SolidCompression=yes
WizardStyle=modern
[Languages]
Name: "chinesesimp"; MessagesFile: "{#ChineseMessages}"
[Messages]
chinesesimp.SelectDirLabel3=请选择已安装的QQ堂1.4目录（包含QQTang-Client.exe及runtime）。请先自行退出该目录的游戏和启动器。
chinesesimp.ReadyLabel1=本更新只替换结算糖币显示UI及对应的一项安装清单，保留其它游戏文件和设置。未知UI来源不会被覆盖。
chinesesimp.FinishedLabel=QQ堂1.4结算糖币显示更新已完成。再次启动游戏后生效。
[Files]
Source: "{#StageDir}\UpdateUi.exe"; Flags: dontcopy
Source: "{#StageDir}\uiMain.pyc"; Flags: dontcopy
[Code]
var
  Ready: Boolean;
  SelectedRoot: String;

function LooksLikeClient(Location: String): Boolean;
begin
  Result := FileExists(AddBackslash(Location) + 'QQTang-Client.exe') and
    FileExists(AddBackslash(Location) + 'release-manifest.json');
end;

function GetDefaultDir(Param: String): String;
var
  Location: String;
begin
  Result := ExpandConstant('{localappdata}\Programs\QQTang-1.4');
  if LooksLikeClient(Result) then
    Exit;
  if RegQueryStringValue(HKCU,
    'Software\Microsoft\Windows\CurrentVersion\Uninstall\{B51E8C67-D4CB-4F9C-AE4D-9AB9B3DA1400}_is1',
    'InstallLocation', Location) then
  begin
    if LooksLikeClient(Location) then
    begin
      Result := Location;
      Exit;
    end;
  end;
  if RegQueryStringValue(HKLM,
    'Software\Microsoft\Windows\CurrentVersion\Uninstall\{B51E8C67-D4CB-4F9C-AE4D-9AB9B3DA1400}_is1',
    'InstallLocation', Location) then
  begin
    if LooksLikeClient(Location) then
      Result := Location;
  end;
end;

function RunHelper(Mode: String; var Detail: String): Boolean;
var
  Code: Integer;
  Raw: AnsiString;
  Params: String;
begin
  Code := -1;
  Detail := '无法运行本更新的校验工具。';
  Params := Mode + ' ' + AddQuotes(SelectedRoot) + ' ' +
    AddQuotes(ExpandConstant('{tmp}\uiMain.pyc'));
  Result := Exec(ExpandConstant('{tmp}\UpdateUi.exe'), Params, '',
    SW_HIDE, ewWaitUntilTerminated, Code) and (Code = 0);
  if LoadStringFromFile(ExpandConstant('{tmp}\ui-update-result.txt'), Raw) then
    Detail := UTF8Decode(Raw);
end;

function PrepareToInstall(var NeedsRestart: Boolean): String;
var
  Detail: String;
begin
  SelectedRoot := WizardDirValue;
  if not DirExists(SelectedRoot) or not LooksLikeClient(SelectedRoot) then
  begin
    Result := '所选目录必须是已经存在的QQ堂1.4安装目录，不会新建空客户端目录。';
    Exit;
  end;
  if not FileExists(AddBackslash(SelectedRoot) + 'runtime\client-patched\res\uiRes\uiMain.pyc') then
  begin
    Result := '所选目录缺少本次更新所需的UI文件。';
    Exit;
  end;
  ExtractTemporaryFile('UpdateUi.exe');
  ExtractTemporaryFile('uiMain.pyc');
  Ready := RunHelper('--check', Detail);
  if Ready then
    Result := ''
  else
    Result := '校验未通过，尚未安装：' + Detail;
end;

procedure CurStepChanged(Step: TSetupStep);
var
  Detail: String;
begin
  if Step = ssInstall then
  begin
    if not Ready then
      RaiseException('未通过安装前校验。');
    if not RunHelper('--apply', Detail) then
      RaiseException('更新未完成，已尝试回滚本次替换：' + Detail + ' 如更新曾被中断，请先关闭QQ堂，再次运行同一更新器以核对并恢复。');
  end;
end;
