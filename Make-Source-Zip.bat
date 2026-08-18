@echo off
setlocal
cd /d "%~dp0"
set "OUT=%~dp0LocalWorkspaceMCP-Go-Turbo-Source.zip"
if exist "%OUT%" del /q "%OUT%"
powershell.exe -NoProfile -ExecutionPolicy Bypass -Command "$root=(Get-Location).Path; $tmp=Join-Path $env:TEMP ('LocalWorkspaceMCP-Turbo-Source-'+[guid]::NewGuid()); New-Item -ItemType Directory -Path $tmp | Out-Null; Get-ChildItem -LiteralPath $root -Force | Where-Object { $_.Name -notin @('dist','logs','LocalWorkspaceMCP-Go-Turbo-Source.zip') -and $_.Extension -ne '.exe' } | ForEach-Object { Copy-Item -LiteralPath $_.FullName -Destination $tmp -Recurse -Force }; New-Item -ItemType Directory -Path (Join-Path $tmp 'dist') | Out-Null; New-Item -ItemType Directory -Path (Join-Path $tmp 'logs') | Out-Null; Compress-Archive -Path (Join-Path $tmp '*') -DestinationPath '%OUT%' -Force; Remove-Item -LiteralPath $tmp -Recurse -Force"
if errorlevel 1 (
  echo [ERROR] Could not create source ZIP.
  pause
  exit /b 1
)
echo Created:
echo   %OUT%
pause
