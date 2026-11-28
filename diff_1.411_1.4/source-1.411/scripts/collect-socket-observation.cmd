@echo off
setlocal
rem Root is fixed to the parent of this tools directory.
rem Without a PID, only this Root's exact fixed Client.exe image may be selected.
rem Multiple matching instances require -TargetProcessId; no target is guessed.
"%SystemRoot%\System32\WindowsPowerShell\v1.0\powershell.exe" -NoLogo -NoProfile -ExecutionPolicy Bypass -File "%~dp0collect-socket-observation.ps1" -Root "%~dp0.." -AllChannels %*
set "qqt_collect_result=%errorlevel%"
if "%~1"=="" (
  echo.
  echo Diagnostic files are in: "%~dp0..\runtime\logs"
  pause
)
exit /b %qqt_collect_result%
