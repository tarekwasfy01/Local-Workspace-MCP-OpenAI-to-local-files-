@echo off
setlocal EnableExtensions
cd /d "%~dp0"
echo ========================================
echo   Local Workspace MCP Turbo - Onefile
echo ========================================
where go >nul 2>nul
if errorlevel 1 (
  echo ERROR: Go was not found in PATH.
  echo Install Go from https://go.dev/dl/ and run this file again.
  pause
  exit /b 1
)
call Build-OneFile.bat
if errorlevel 1 goto :fail
echo.
echo SUCCESS:
echo   %CD%\dist\LocalWorkspaceMCP-Turbo-OneFile.exe
echo.
echo The tunnel client, icon and runtime resources are embedded in the EXE.
pause
exit /b 0
:fail
echo.
echo BUILD FAILED.
pause
exit /b 1
