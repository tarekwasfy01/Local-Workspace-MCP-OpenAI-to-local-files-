@echo off
setlocal EnableExtensions
cd /d "%~dp0"
call Build.bat
if errorlevel 1 exit /b 1

echo.
echo Release build is in dist\LocalWorkspaceMCP.exe
exit /b 0
