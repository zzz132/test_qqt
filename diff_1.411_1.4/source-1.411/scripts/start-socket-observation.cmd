@echo off
"%SystemRoot%\System32\WindowsPowerShell\v1.0\powershell.exe" -NoProfile -ExecutionPolicy Bypass -File "%~dp0receive-preflight-ab.ps1" -Root "%~dp0.." -Mode B -ObserveSockets -ObserveRegistrations -ObserveReceiveProgress
if errorlevel 1 pause
