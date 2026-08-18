@echo off
setlocal
cd /d "%~dp0"
powershell.exe -NoProfile -ExecutionPolicy Bypass -File "%~dp0scripts\Test-MCP.ps1" -Endpoint "http://127.0.0.1:8765/mcp"
pause
