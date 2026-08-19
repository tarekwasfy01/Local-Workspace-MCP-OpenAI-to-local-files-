@echo off
setlocal EnableExtensions EnableDelayedExpansion
cd /d "%~dp0"
if not exist dist mkdir dist
set GOOS=windows
set GOARCH=amd64
set CGO_ENABLED=0

set "TUNNEL_SRC=%TUNNEL_CLIENT_PATH%"
if not defined TUNNEL_SRC if exist "%~dp0tunnel-client.exe" set "TUNNEL_SRC=%~dp0tunnel-client.exe"
if not defined TUNNEL_SRC if exist "%USERPROFILE%\Desktop\Local-Workspace-MCP-Go\dist\tunnel-client.exe" set "TUNNEL_SRC=%USERPROFILE%\Desktop\Local-Workspace-MCP-Go\dist\tunnel-client.exe"

if not defined TUNNEL_SRC (
  echo ERROR: No tunnel-client.exe was found.
  echo.
  echo No tunnel-client.exe was found next to the source.
  echo Put your verified tunnel-client.exe next to Build-OneFile.bat
  echo or set TUNNEL_CLIENT_PATH to its full path, then build again.
  exit /b 1
)
if not exist "%TUNNEL_SRC%" (
  echo ERROR: TUNNEL_CLIENT_PATH does not exist: %TUNNEL_SRC%
  exit /b 1
)

if exist build_assets rmdir /s /q build_assets
mkdir build_assets
copy /y "%TUNNEL_SRC%" "build_assets\tunnel-client.exe" >nul
if errorlevel 1 exit /b 1

rem Generate the Windows icon resource locally instead of shipping a precompiled .syso.
if exist rsrc_windows_amd64.syso del /q rsrc_windows_amd64.syso
echo Preparing Windows icon resource...
go run github.com/akavel/rsrc@latest -ico embedded\app.ico -o rsrc_windows_amd64.syso
if errorlevel 1 goto :cleanup_fail

echo Resolving WebView2 Go binding...
go get github.com/jchv/go-webview2@master
if errorlevel 1 goto :cleanup_fail

go test ./...
if errorlevel 1 goto :cleanup_fail

go vet ./...
if errorlevel 1 goto :cleanup_fail

go build -tags embedtunnel -trimpath -ldflags "-H=windowsgui -s -w" -o dist\LocalWorkspaceMCP-Turbo-OneFile.exe .
if errorlevel 1 goto :cleanup_fail

for %%I in (dist\LocalWorkspaceMCP-Turbo-OneFile.exe) do echo Built: %%~fI  %%~zI bytes
call :cleanup
exit /b 0

:cleanup_fail
set "RC=%ERRORLEVEL%"
call :cleanup
exit /b %RC%

:cleanup
if exist build_assets rmdir /s /q build_assets
if exist rsrc_windows_amd64.syso del /q rsrc_windows_amd64.syso
exit /b 0
