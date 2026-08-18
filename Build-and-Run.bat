@echo off
setlocal EnableExtensions
cd /d "%~dp0"
call Build-OneFile.bat
if errorlevel 1 exit /b 1
start "Local Workspace MCP Turbo" "dist\LocalWorkspaceMCP-Turbo-OneFile.exe"
