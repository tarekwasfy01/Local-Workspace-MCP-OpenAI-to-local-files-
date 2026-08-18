@echo off
setlocal
cd /d "%~dp0"
if exist dist\LocalWorkspaceMCP-Turbo-OneFile.exe del /q dist\LocalWorkspaceMCP-Turbo-OneFile.exe
if exist *.tmp del /q *.tmp
echo Clean complete.
