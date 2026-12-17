@echo off
rem Starts Actilo Pilot on your desktop, without a console window.
rem Logs: %USERPROFILE%\.actilo\logs\pilot.log
cd /d "%~dp0"
start "" "%~dp0bin\actilo-gui.exe" pilot %*
