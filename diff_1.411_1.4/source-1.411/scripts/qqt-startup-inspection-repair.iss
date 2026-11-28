; Targeted repair for the 2026-10-20 152-test client; it is not a full installer.
; Required: /DControllerFile /DRepairSHA256 /DArtifactDir /DChineseMessages
#ifndef ControllerFile
  #error ControllerFile is required
#endif
#ifndef RepairSHA256
  #error RepairSHA256 is required
#endif
#ifndef ArtifactDir
  #error ArtifactDir is required
#endif
#ifndef ChineseMessages
  #error ChineseMessages is required
#endif

[Setup]
AppId=QQTang152StartupInspectionRepair20261021
AppName=堂屿旧梦152测试服启动修复
AppVersion=2026.10.21.1
DefaultDirName={localappdata}\Programs\QQTang-Test-Client
AppendDefaultDirName=no
DisableDirPage=no
DisableProgramGroupPage=yes
DisableWelcomePage=no
DirExistsWarning=no
UsePreviousAppDir=no
Uninstallable=no
PrivilegesRequired=lowest
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
CloseApplications=no
RestartApplications=no
SetupMutex=QQTang152StartupInspectionRepair20261021
OutputDir={#ArtifactDir}
OutputBaseFilename=QQ堂-152测试服-启动校验修复-20261021
Compression=lzma2/normal
SolidCompression=yes
WizardStyle=modern

[Languages]
Name: "chinese"; MessagesFile: "{#ChineseMessages}"

[Messages]
WelcomeLabel2=本补丁修复客户端首次启动时的文件检查超时。%n%n适用于10月20日发布的152测试服整合客户端。请先关闭游戏和启动器，再选择客户端安装文件夹。
FinishedLabel=启动修复已完成。请重新打开堂屿旧梦。

[Files]
Source: "{#ControllerFile}"; Flags: dontcopy

[Code]
const
  OriginalSHA256 = 'd32586bcdd2c7faa272b6ec4378476043e588ce1666dc78b94019a30e45cd46b';
  UpdatedSHA256 = '{#RepairSHA256}';

var
  AlreadyApplied: Boolean;

function MoveFileEx(ExistingFile, NewFile: String; Flags: Cardinal): Boolean;
  external 'MoveFileExW@kernel32.dll stdcall';

function CurrentProcessID: Cardinal;
  external 'GetCurrentProcessId@kernel32.dll stdcall';

function Matches(const Filename, Expected: String): Boolean;
begin
  Result := False;
  if not FileExists(Filename) then Exit;
  try
    Result := CompareText(GetSHA256OfFile(Filename), Expected) = 0;
  except
    Result := False;
  end;
end;

function CorePath: String;
begin
  Result := ExpandConstant('{app}\runtime\bin\qqt-launcher-core.exe');
end;

function PrepareToInstall(var NeedsRestart: Boolean): String;
var
  GameRoot, Backup: String;
begin
  Result := '';
  AlreadyApplied := Matches(CorePath, UpdatedSHA256);
  if AlreadyApplied then Exit;
  if not Matches(CorePath, OriginalSHA256) then begin
    Result := '所选目录不是本补丁适用的152测试服客户端，或启动器正在使用中。请关闭游戏和启动器，选择今晚整合客户端的安装文件夹。';
    Exit;
  end;
  GameRoot := ExpandConstant('{app}\runtime\client-patched\');
  if not (Matches(GameRoot + 'MFC42.DLL', '82bbc5cf4fd1caa18022a16d455be6251a0f88d1ef21533442c176e3673c76c8') and
          Matches(GameRoot + 'qqtfeatures.pyd', '8afd07e792ff374ad622bcfdf9dc56b07f59df884c5f6796f14f193a793dbfe7') and
          Matches(GameRoot + 'd3d8.dll', '9d202385e844bb301a48f7e778ad14ec6f7e87172a3b96bf6f1f12c3e0745709')) then begin
    Result := '客户端版本不匹配，请选择10月20日152测试服整合客户端的安装文件夹。';
    Exit;
  end;
  Backup := CorePath + '.before-startup-check-20261021';
  if FileExists(Backup) and not Matches(Backup, OriginalSHA256) then
    Result := '原启动器的回退文件不匹配，未进行覆盖。请联系维护人员。';
end;

procedure CurStepChanged(CurStep: TSetupStep);
var
  Target, Backup, Staged, Extracted: String;
  StagedOwned: Boolean;
begin
  if (CurStep <> ssInstall) or AlreadyApplied then Exit;
  Target := CorePath;
  Backup := Target + '.before-startup-check-20261021';
  ExtractTemporaryFile('qqt-launcher-core.exe');
  Extracted := ExpandConstant('{tmp}\qqt-launcher-core.exe');
  if not Matches(Extracted, UpdatedSHA256) then
    RaiseException('修复文件校验失败，请重新获取补丁。');
  if not Matches(Target, OriginalSHA256) then
    RaiseException('启动器文件刚刚发生变化，本次修复已停止。请重新打开补丁。');
  if not FileExists(Backup) then begin
    if not FileCopy(Target, Backup, True) then
      RaiseException('无法保存原启动器，请关闭游戏和启动器后重试。');
  end;
  if not Matches(Backup, OriginalSHA256) then
    RaiseException('原启动器回退文件校验失败，本次修复已停止。');
  Staged := Target + '.startup-repair-' + IntToStr(CurrentProcessID) + '.tmp';
  StagedOwned := False;
  try
    if not FileCopy(Extracted, Staged, True) then
      RaiseException('无法准备修复文件，请检查安装目录的写入权限。');
    StagedOwned := True;
    if not Matches(Staged, UpdatedSHA256) then
      RaiseException('修复文件写入校验失败，本次修复已停止。');
    if not Matches(Target, OriginalSHA256) then
      RaiseException('启动器文件刚刚发生变化，本次修复已停止。');
    // Same-directory replacement; no cross-volume copy/delete or reboot queue.
    if not MoveFileEx(Staged, Target, 1 or 8) then
      RaiseException('启动器正在使用中或安装目录不可写，请关闭游戏和启动器后重试。');
    Staged := '';
    if not Matches(Target, UpdatedSHA256) then
      RaiseException('修复后的文件校验失败，请联系维护人员。原启动器回退文件已保留。');
  finally
    if StagedOwned and (Staged <> '') and FileExists(Staged) then DeleteFile(Staged);
  end;
end;
