@echo off
setlocal EnableExtensions
cd /d "%~dp0"
call Build-OneFile.bat
if errorlevel 1 exit /b 1
echo Release build: dist\LocalWorkspaceMCP-Turbo-OneFile.exe
exit /b 0
