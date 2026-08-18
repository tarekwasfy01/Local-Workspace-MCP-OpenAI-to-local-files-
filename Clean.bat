@echo off
setlocal
cd /d "%~dp0"
if exist dist\LocalWorkspaceMCP.exe del /q dist\LocalWorkspaceMCP.exe
if exist *.tmp del /q *.tmp
echo Clean complete.
