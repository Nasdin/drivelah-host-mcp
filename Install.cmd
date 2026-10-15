@echo off
cd /d "%~dp0"
echo Installing Drive lah MCP for your Windows account...
drivelah-host.exe install
if errorlevel 1 (
  pause
  exit /b 1
)
echo Installed. Your MCP connection details are in the folder opening next.
start "" "%LOCALAPPDATA%\Programs\DriveLahMCP"
echo Double-click "Sign in.cmd" there to finish setup.
pause

