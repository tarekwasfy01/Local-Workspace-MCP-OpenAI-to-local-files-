@echo off
setlocal EnableExtensions
cd /d "%~dp0"
if not exist "dist\LocalWorkspaceMCP-Turbo-OneFile.exe" (
  echo Turbo GUI has not been built yet. Running Build-OneFile.bat...
  call Build-OneFile.bat
  if errorlevel 1 exit /b 1
)
start "Local Workspace MCP Turbo" "dist\LocalWorkspaceMCP-Turbo-OneFile.exe"
