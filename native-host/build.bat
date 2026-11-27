@echo off
setlocal
cd /d "%~dp0"

echo ============================================
echo  Building bulk_card_reader (Native Messaging host)
echo ============================================
echo.

where go >nul 2>nul
if errorlevel 1 (
    echo [ERROR] Not found Go. Download and install from https://go.dev/dl/ first.
    pause
    exit /b 1
)

echo [1/3] Downloading Go module dependencies (first run only)...
go mod tidy
if errorlevel 1 (
    echo [ERROR] go mod tidy failed. Check your internet connection.
    pause
    exit /b 1
)

echo [2/3] Building bulk_card_reader.exe ...
go build -ldflags "-s -w -H windowsgui" -o bulk_card_reader.exe .
if errorlevel 1 (
    echo [ERROR] Build failed.
    pause
    exit /b 1
)

echo [3/3] Building register.exe (GUI) ...
go build -ldflags "-s -w -H windowsgui" -o register.exe ./register
if errorlevel 1 (
    echo [ERROR] Build failed.
    pause
    exit /b 1
)

echo.
echo ============================================
echo  Build success!
echo    bulk_card_reader.exe
echo    register.exe  (double-click to register)
echo ============================================
pause
