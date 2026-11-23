@echo off
setlocal EnableDelayedExpansion
chcp 65001 >nul 2>&1
title magpie service

cd /d "%~dp0"

set "MAGPIE_EXE=%~dp0magpie.exe"
set "WEB_PORT=3430"
set "GW_PORT=3425"

echo ============================================================
echo   magpie - one gateway for every agent
echo ============================================================
echo.

REM ---- build when magpie.exe is missing or older than the sources ----
set "NEED_BUILD=0"
if not exist "%MAGPIE_EXE%" set "NEED_BUILD=1"
if "%NEED_BUILD%"=="0" (
  for %%F in ("%~dp0go.mod") do (
    for %%X in ("%MAGPIE_EXE%") do if "%%~tF" GTR "%%~tX" set "NEED_BUILD=1"
  )
)
if "%NEED_BUILD%"=="1" goto :build
goto :run

:build
where go >nul 2>&1
if errorlevel 1 (
  echo [ERROR] magpie.exe is missing and no Go toolchain was found on PATH.
  echo         Install Go 1.26+ from https://go.dev/dl/ and run this file again.
  echo.
  pause
  exit /b 1
)
echo [build] compiling magpie.exe - first build takes a few minutes...
echo.
set CGO_ENABLED=0
go build -tags nogui -trimpath -ldflags="-s -w" -o magpie.exe .
if errorlevel 1 (
  echo.
  echo [ERROR] build failed - see the output above.
  echo.
  pause
  exit /b 1
)
echo.
echo [build] ok: %MAGPIE_EXE%
echo.

:run
REM ---- do not start a second copy on the same port ----
for /f "tokens=5" %%P in ('netstat -ano ^| findstr /c:"LISTENING" ^| findstr /c:":%GW_PORT% "') do (
  echo [ERROR] port %GW_PORT% is already taken by PID %%P - magpie is probably running.
  echo         Stop it first:  taskkill /F /PID %%P
  echo.
  pause
  exit /b 1
)

REM ---- a stable web key, so the link survives restarts ----
if "%MAGPIE_WEB_KEY%"=="" (
  for /f "usebackq delims=" %%K in (`powershell -NoProfile -Command "[guid]::NewGuid().ToString('N')"`) do set "MAGPIE_WEB_KEY=%%K"
)
set "WEB_URL=http://127.0.0.1:%WEB_PORT%/?k=%MAGPIE_WEB_KEY%"

echo   Gateway  http://127.0.0.1:%GW_PORT%
echo     OpenAI     OPENAI_BASE_URL=http://127.0.0.1:%GW_PORT%/v1      OPENAI_API_KEY=magpie
echo     Anthropic  ANTHROPIC_BASE_URL=http://127.0.0.1:%GW_PORT%        ANTHROPIC_API_KEY=magpie
echo     Gemini     GOOGLE_GEMINI_BASE_URL=http://127.0.0.1:%GW_PORT%    GEMINI_API_KEY=magpie
echo   Web UI   !WEB_URL!
echo.
echo   Ctrl+C stops the service.
echo.

REM ---- open the page once the port answers (the page itself needs the key) ----
start "" /b powershell -NoProfile -WindowStyle Hidden -Command ^
  "for($i=0;$i -lt 80;$i++){ if(Test-NetConnection -ComputerName 127.0.0.1 -Port %WEB_PORT% -InformationLevel Quiet -WarningAction SilentlyContinue){ break }; Start-Sleep -Milliseconds 500 }; Start-Process '!WEB_URL!'"

"%MAGPIE_EXE%" serve --web
set "RC=%ERRORLEVEL%"

echo.
echo [exit] magpie stopped, code %RC%.
pause
endlocal
