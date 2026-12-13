@echo off
setlocal
powershell.exe -NoProfile -File "%~dp0GDSSD.ps1" %*
exit /b %ERRORLEVEL%
