@echo off
setlocal
cd /d "%~dp0"

echo ============================================
echo  Building bulk_card_reader (Native Messaging host)
echo  Output folder: ..\idcard_setting
echo ============================================
echo.

where go >nul 2>nul
if errorlevel 1 (
    echo [ERROR] Not found Go. Download and install from https://go.dev/dl/ first.
    pause
    exit /b 1
)

if not exist "..\idcard_setting" mkdir "..\idcard_setting"

echo [1/3] Downloading Go module dependencies (first run only)...
go mod tidy
if errorlevel 1 (
    echo [ERROR] go mod tidy failed. Check your internet connection.
    pause
    exit /b 1
)

echo [2/3] Building bulk_card_reader.exe ...
go build -ldflags "-s -w -H windowsgui" -o "..\idcard_setting\bulk_card_reader.exe" .
if errorlevel 1 (
    echo [ERROR] Build failed.
    pause
    exit /b 1
)

echo [3/3] Building register.exe (GUI) ...
go build -ldflags "-s -w -H windowsgui" -o "..\idcard_setting\register.exe" ./register
if errorlevel 1 (
    echo [ERROR] Build failed.
    pause
    exit /b 1
)

echo.
echo ============================================
echo  Build success!
echo    ..\idcard_setting\bulk_card_reader.exe
echo    ..\idcard_setting\register.exe  (double-click to register)
echo ============================================
pause
