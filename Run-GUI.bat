@echo off
setlocal EnableExtensions
cd /d "%~dp0"
if not exist "dist\LocalWorkspaceMCP.exe" (
  echo The GUI has not been built yet. Running Build.bat...
  call Build.bat
  if errorlevel 1 exit /b 1
)
start "Local Workspace MCP" "dist\LocalWorkspaceMCP.exe"
