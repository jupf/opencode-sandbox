@echo off
rem Gets oc.exe and runs "oc setup", which installs it for this user -
rem the Windows twin of install.sh. No PowerShell: curl.exe and certutil come
rem with Windows 10/11.
rem
rem  * Published by CI (the download URL below is filled in): downloads
rem    oc-windows-<arch>.exe and SHA256SUMS, checks the checksum.
rem  * In a repo checkout without a download URL: builds bin\oc.exe with Go
rem    for Windows, or else in a golang container of Docker Desktop.
rem
rem   install.cmd               get oc.exe, then "oc.exe setup"
rem   install.cmd --no-pull     same, without pulling the images
rem   install.cmd --no-setup    only get or build oc.exe
rem
rem Environment: OC_DOWNLOAD_URL (where oc-windows-<arch>.exe + SHA256SUMS
rem are, set by CI), OC_DEFAULT_REGISTRY (registry built into a local build).
setlocal EnableDelayedExpansion
rem started by double-click: keep the window open at the end
set "PAUSE="
echo "%cmdcmdline%" | find /i "%~nx0" >nul && set "PAUSE=1"

rem CI replaces this placeholder when it publishes the script.
if not defined OC_DOWNLOAD_URL set "OC_DOWNLOAD_URL=__OC_DOWNLOAD_URL__"

set "ARCH=amd64"
if /i "%PROCESSOR_ARCHITECTURE%"=="ARM64" set "ARCH=arm64"

set "SETUP=1"
set "SETUP_ARGS="
for %%a in (%*) do (
  if /i "%%~a"=="--no-setup" set "SETUP="
  if /i "%%~a"=="--no-pull" set "SETUP_ARGS=--no-pull"
)

set "TMPD="
if /i "%OC_DOWNLOAD_URL:~0,4%"=="http" (
  call :download || goto :fail
) else if exist "%~dp0cmd\oc\main.go" (
  call :build || goto :fail
) else (
  echo error: no download URL configured - use the install.cmd published by your CI, set OC_DOWNLOAD_URL, or run it from a repo checkout
  goto :fail
)

"%BIN%" version || (echo error: the downloaded or built oc.exe does not run & goto :fail)
if not defined SETUP goto :done

rem setup copies oc.exe to %LOCALAPPDATA%\Programs\opencode-sandbox (also while
rem an old oc.exe runs), adds PATH and context menu, creates config, pulls images
"%BIN%" setup %SETUP_ARGS% || goto :fail
echo.
echo Close running oc sessions and "oc approvals" and start them again:
echo the approval dialog comes from the oc.exe that runs the session.

:done
if defined TMPD rd /s /q "%TMPD%" 2>nul
if defined PAUSE pause
exit /b 0

:fail
if defined TMPD rd /s /q "%TMPD%" 2>nul
if defined PAUSE pause
exit /b 1

:download
set "URL=%OC_DOWNLOAD_URL%"
if "%URL:~-1%"=="/" set "URL=%URL:~0,-1%"
where curl.exe >nul 2>nul || (echo error: curl.exe not found ^(Windows 10 1803 or newer^) & exit /b 1)
set "TMPD=%TEMP%\oc-install-%RANDOM%%RANDOM%"
mkdir "%TMPD%" || exit /b 1
set "FILE=oc-windows-%ARCH%.exe"
echo ==^> downloading %FILE% from %URL%
curl.exe -fsSL "%URL%/%FILE%" -o "%TMPD%\%FILE%" || (echo error: download failed & exit /b 1)
curl.exe -fsSL "%URL%/SHA256SUMS" -o "%TMPD%\SHA256SUMS" || (echo error: download of SHA256SUMS failed & exit /b 1)
set "WANT="
for /f "usebackq tokens=1,2" %%h in ("%TMPD%\SHA256SUMS") do if "%%i"=="%FILE%" set "WANT=%%h"
set "GOT="
for /f "skip=1 delims=" %%h in ('certutil -hashfile "%TMPD%\%FILE%" SHA256') do if not defined GOT set "GOT=%%h"
set "GOT=!GOT: =!"
if not defined WANT (echo error: %FILE% not in SHA256SUMS & exit /b 1)
if /i not "!WANT!"=="!GOT!" (echo error: checksum mismatch & exit /b 1)
set "BIN=%TMPD%\%FILE%"
exit /b 0

:build
pushd "%~dp0"
set "VERSION=dev"
for /f "delims=" %%v in ('git describe --tags --always --dirty 2^>nul') do set "VERSION=%%v"
set "PKG=github.com/jupf/opencode-sandbox/internal/oc"
set "LDFLAGS=-s -w -X %PKG%.Version=!VERSION! -X %PKG%.DefaultRegistry=%OC_DEFAULT_REGISTRY%"
if not exist bin mkdir bin
where go >nul 2>nul
if !errorlevel!==0 (
  echo ==^> building oc.exe !VERSION! ^(%ARCH%^) with local Go
  set "CGO_ENABLED=0"
  set "GOOS=windows"
  set "GOARCH=%ARCH%"
  go build -trimpath -ldflags "!LDFLAGS!" -o bin\oc.exe ./cmd/oc
) else (
  where docker >nul 2>nul || (echo error: building needs Go or Docker Desktop & popd & exit /b 1)
  rem the golang image is pinned in tools\Dockerfile
  set "GO_IMAGE="
  for /f "usebackq tokens=1,2,3,4" %%a in ("tools\Dockerfile") do if "%%a"=="FROM" if "%%d"=="go" set "GO_IMAGE=%%b"
  if not defined GO_IMAGE (echo error: no golang image in tools\Dockerfile & popd & exit /b 1)
  echo ==^> building oc.exe !VERSION! ^(%ARCH%^) in a golang container
  docker run --rm -v "%cd%:/src" -w /src -e CGO_ENABLED=0 -e GOOS=windows -e GOARCH=%ARCH% -e GOFLAGS=-buildvcs=false "!GO_IMAGE!" go build -trimpath -ldflags "!LDFLAGS!" -o bin/oc.exe ./cmd/oc
)
if errorlevel 1 (echo error: build failed & popd & exit /b 1)
set "BIN=%cd%\bin\oc.exe"
popd
exit /b 0
