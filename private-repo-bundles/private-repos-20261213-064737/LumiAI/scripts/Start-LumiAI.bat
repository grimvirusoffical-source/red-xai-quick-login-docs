@echo off
setlocal
set "ROOT=%USERPROFILE%\LumiAI"
set "APPDIR=%~dp0.."
set "PY=%ROOT%\runtime\venv\Scripts\python.exe"
set "NODE=%ROOT%\runtime\node\node.exe"
if not exist "%PY%" (
  echo Runtime not installed yet - running setup...
  powershell -ExecutionPolicy Bypass -File "%~dp0setup.ps1" || goto :err
)
if exist "%NODE%" set "LUMIAI_NODE=%NODE%"
set "PYTHONPATH=%APPDIR%\backend"
set "LUMIAI_HUNT_ROOT=%APPDIR%\red-xai-hunt"
set HF_HUB_DISABLE_TELEMETRY=1
start "" http://127.0.0.1:7860/
"%PY%" -m toxicai --port 7860 --home "%ROOT%\data"
goto :eof
:err
echo Setup failed.
pause
