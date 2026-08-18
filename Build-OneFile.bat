@echo off
setlocal EnableExtensions
cd /d "%~dp0"
if not exist dist mkdir dist
set GOOS=windows
set GOARCH=amd64
set CGO_ENABLED=0

go test ./...
if errorlevel 1 exit /b 1

go vet ./...
if errorlevel 1 exit /b 1

go build -trimpath -ldflags "-H=windowsgui -s -w" -o dist\LocalWorkspaceMCP-Turbo-OneFile.exe .
if errorlevel 1 exit /b 1

for %%I in (dist\LocalWorkspaceMCP-Turbo-OneFile.exe) do echo Built: %%~fI  %%~zI bytes
