@echo off
rem Builds oc.exe from this checkout and installs it (oc setup).
rem Needs Go for Windows, or else Docker Desktop (builds in a golang container).
rem
rem   build-windows.cmd               build bin\oc.exe, then run "bin\oc.exe setup"
rem   build-windows.cmd --no-setup    only build
rem
rem Optional: set OC_DEFAULT_REGISTRY=<registry> before, to build a team registry in.
setlocal
cd /d "%~dp0"
rem started by double-click: keep the window open at the end
set "PAUSE="
echo "%cmdcmdline%" | find /i "%~nx0" >nul && set "PAUSE=1"

set "VERSION=dev"
for /f "delims=" %%v in ('git describe --tags --always --dirty 2^>nul') do set "VERSION=%%v"

set "ARCH=amd64"
if /i "%PROCESSOR_ARCHITECTURE%"=="ARM64" set "ARCH=arm64"

set "PKG=github.com/jupf/opencode-sandbox/internal/oc"
set "LDFLAGS=-s -w -X %PKG%.Version=%VERSION% -X %PKG%.DefaultRegistry=%OC_DEFAULT_REGISTRY%"

if not exist bin mkdir bin

where go >nul 2>nul
if %errorlevel%==0 (
  echo ==^> building oc.exe %VERSION% ^(%ARCH%^) with local Go
  set "CGO_ENABLED=0"
  set "GOOS=windows"
  set "GOARCH=%ARCH%"
  go build -trimpath -ldflags "%LDFLAGS%" -o bin\oc.exe ./cmd/oc
) else (
  where docker >nul 2>nul || (echo error: neither Go nor Docker found & (if defined PAUSE pause) & exit /b 1)
  echo ==^> building oc.exe %VERSION% ^(%ARCH%^) in a golang container
  docker run --rm -v "%cd%:/src" -w /src -e CGO_ENABLED=0 -e GOOS=windows -e GOARCH=%ARCH% -e GOFLAGS=-buildvcs=false golang:1.27 go build -trimpath -ldflags "%LDFLAGS%" -o bin/oc.exe ./cmd/oc
)
if errorlevel 1 (echo error: build failed & (if defined PAUSE pause) & exit /b 1)

bin\oc.exe version
if /i "%~1"=="--no-setup" exit /b 0

rem setup copies bin\oc.exe to %LOCALAPPDATA%\Programs\opencode-sandbox (also
rem while an old oc.exe runs) and creates missing config
bin\oc.exe setup
if errorlevel 1 ((if defined PAUSE pause) & exit /b 1)
echo.
echo Close running oc sessions and "oc approvals" and start them again:
echo the approval dialog comes from the oc.exe that runs the session.
echo.
echo This script builds only oc.exe. The images (sandbox, proxy, fetcher)
echo come from "oc build" (own build) or "oc pull" (registry), then
echo "oc down" and "oc up" to restart proxy and fetcher.
if defined PAUSE pause
