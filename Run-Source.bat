@echo off
setlocal
cd /d "%~dp0"
where go >nul 2>nul || (echo Go not found.& pause & exit /b 1)
echo Source mode contains no embedded tunnel-client.exe.
echo If you want the tunnel in source mode, set TUNNEL_CLIENT_PATH or place tunnel-client.exe beside this script.
call go mod download
if errorlevel 1 pause & exit /b 1
call go run . -config "%CD%\config.json"
if errorlevel 1 pause
