@echo off
setlocal
cd /d "%~dp0"
set "OUT=%~dp0LocalWorkspaceMCP-Go-Turbo-Source.zip"
if exist "%OUT%" del /q "%OUT%"
powershell.exe -NoProfile -ExecutionPolicy Bypass -Command "$root=(Get-Location).Path; $tmp=Join-Path $env:TEMP ('LocalWorkspaceMCP-Turbo-Source-'+[guid]::NewGuid()); New-Item -ItemType Directory -Path $tmp | Out-Null; Get-ChildItem -LiteralPath $root -Force | Where-Object { $_.Name -notin @('dist','logs','build_assets','LocalWorkspaceMCP-Go-Turbo-Source.zip','rsrc_windows_amd64.syso','tunnel-client.exe') -and $_.Extension -notin @('.exe','.dll','.syso','.obj','.o','.a') } | ForEach-Object { Copy-Item -LiteralPath $_.FullName -Destination $tmp -Recurse -Force }; Get-ChildItem -LiteralPath $tmp -Recurse -File | Where-Object { $_.Extension -in @('.exe','.dll','.syso','.obj','.o','.a') } | Remove-Item -Force; Compress-Archive -Path (Join-Path $tmp '*') -DestinationPath '%OUT%' -Force; Remove-Item -LiteralPath $tmp -Recurse -Force"
if errorlevel 1 (
  echo [ERROR] Could not create source ZIP.
  pause
  exit /b 1
)
echo Created binary-free source ZIP:
echo   %OUT%
pause
