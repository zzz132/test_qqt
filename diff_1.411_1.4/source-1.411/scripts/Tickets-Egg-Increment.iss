#ifndef PayloadDir
  #error PayloadDir required
#endif
#ifndef HelperExe
  #error HelperExe required
#endif
#ifndef ArtifactDir
  #error ArtifactDir required
#endif
[Setup]
AppId=QQTang14TicketsEggData20261122
AppName=QQ堂1.4门票与蓝黄蛋数据修复
AppVersion=1.4.0.0
DefaultDirName={code:GetDefaultDir}
DisableProgramGroupPage=yes
DirExistsWarning=no
UsePreviousAppDir=no
CreateAppDir=yes
DisableDirPage=no
Uninstallable=no
PrivilegesRequired=lowest
OutputDir={#ArtifactDir}
OutputBaseFilename=QQ堂1.4-门票与蓝黄蛋数据补丁-20261122
Compression=lzma2/normal
SolidCompression=yes
WizardStyle=modern
SetupLogging=yes
DisableReadyPage=no
[Languages]
Name: "chinesesimp"; MessagesFile: "{#ChineseMessages}"
[Messages]
chinesesimp.SelectDirLabel3=请选择已安装的1.4客户端目录（包含QQTang-Client.exe及runtime），并先退出该目录的游戏和启动器。
chinesesimp.ReadyLabel1=仅更新门票商城数据和蓝黄蛋资源，保留账号、画面偏好及全部程序模块。
[Files]
Source: "{#HelperExe}"; DestDir: "{tmp}"; DestName: "qqt-apply-client-data.exe"; Flags: dontcopy
Source: "{#PayloadDir}\*"; DestDir: "{tmp}\qqt-ticket-egg"; Flags: dontcopy recursesubdirs createallsubdirs
[Code]
function GetDefaultDir(Param: String): String;
var Location: String;
begin
  Result := 'E:\Games\QQTang-1.4-Test45';
  if RegQueryStringValue(HKCU, 'Software\Microsoft\Windows\CurrentVersion\Uninstall\{B51E8C67-D4CB-4F9C-AE4D-9AB9B3DA1400}_is1', 'InstallLocation', Location) then
    Result := Location
  else if RegQueryStringValue(HKLM, 'Software\Microsoft\Windows\CurrentVersion\Uninstall\{B51E8C67-D4CB-4F9C-AE4D-9AB9B3DA1400}_is1', 'InstallLocation', Location) then
    Result := Location;
end;

function RunDataTool(Apply: Boolean): Integer;
var Params: String; Code: Integer; Detail: AnsiString;
begin
  Params := '-root "' + ExpandConstant('{app}') + '" -payload "' + ExpandConstant('{tmp}\qqt-ticket-egg') + '"';
  Params := Params + ' -log "' + ExpandConstant('{tmp}\data-tool.log') + '"';
  Log('Data updater arguments: ' + Params);
  if Apply then Params := Params + ' -apply';
  if not Exec(ExpandConstant('{tmp}\qqt-apply-client-data.exe'), Params, ExpandConstant('{tmp}'), SW_HIDE, ewWaitUntilTerminated, Code) then
    Code := -1;
  Log('Data updater exit: ' + IntToStr(Code));
  if LoadStringFromFile(ExpandConstant('{tmp}\data-tool.log'), Detail) then Log(String(Detail));
  Result := Code;
end;

function PrepareToInstall(var NeedsRestart: Boolean): String;
begin
  ExtractTemporaryFile('qqt-apply-client-data.exe');
  ExtractTemporaryFiles('{tmp}\qqt-ticket-egg\*');
  Result := '';
  if RunDataTool(False) <> 0 then
    Result := '校验未通过：请退出目标目录的游戏和启动器，并确认这是支持的1.4安装目录。未知资源版本不会被覆盖。';
end;

procedure CurStepChanged(CurStep: TSetupStep);
begin
  if CurStep = ssPostInstall then
    if RunDataTool(True) <> 0 then
      RaiseException('数据补丁未完成，工具已尝试回滚本次替换。请关闭目标程序并核对客户端版本后重试。');
end;
