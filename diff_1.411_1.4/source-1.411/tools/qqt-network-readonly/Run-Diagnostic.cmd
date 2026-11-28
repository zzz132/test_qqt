@echo off
set "QQT_PS=%SystemRoot%\System32\WindowsPowerShell\v1.0\powershell.exe"
if exist "%SystemRoot%\Sysnative\WindowsPowerShell\v1.0\powershell.exe" set "QQT_PS=%SystemRoot%\Sysnative\WindowsPowerShell\v1.0\powershell.exe"
"%QQT_PS%" -NoProfile -ExecutionPolicy Bypass -File "%~dp0Read-QqtNetwork.ps1"
pause
