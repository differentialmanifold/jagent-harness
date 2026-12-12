@echo off
setlocal
node "%~dp0..\start.mts" local
set "status=%errorlevel%"
if not "%status%"=="0" pause
exit /b %status%
