@echo off
setlocal
cd /d "%~dp0"
where go >nul 2>nul || (echo Go not found.& pause & exit /b 1)
call go mod download
if errorlevel 1 pause & exit /b 1
call go run . -config "%CD%\config.json"
if errorlevel 1 pause
