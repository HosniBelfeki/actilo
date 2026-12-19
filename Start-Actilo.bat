@echo off
rem Starts Actilo Pilot on your desktop, without a console window.
rem Settings: %USERPROFILE%\.actilo\.env   Logs: %USERPROFILE%\.actilo\logs\pilot.log
cd /d "%~dp0"
if exist "%~dp0actilo-gui.exe" (
  start "" "%~dp0actilo-gui.exe" pilot %*
) else (
  start "" "%~dp0bin\actilo-gui.exe" pilot %*
)
