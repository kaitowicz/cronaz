@echo off
rem Build the vendored LZMA SDK into lzma_sdk.obj for the CRNZ1 engine.
rem Requires MSVC Build Tools (vswhere-compatible default path below).
rem Run once before `odin build`; output is engine\third_party\lzma_sdk.obj,
rem passed to the linker via -extra-linker-flags (see STATUS.md).
setlocal
set "VSDIR=C:\Program Files (x86)\Microsoft Visual Studio\2022\BuildTools"
if not exist "%VSDIR%\VC\Auxiliary\Build\vcvars64.bat" (
    echo vcvars64.bat not found under %VSDIR% — adjust VSDIR or run from a
    echo Developer Command Prompt for VS 2022 and re-run: cl /c /O2 engine\third_party\lzma_enc_wrap.c /Foengine\third_party\lzma_sdk.obj
    exit /b 1
)
call "%VSDIR%\VC\Auxiliary\Build\vcvars64.bat" >nul
cl /nologo /c /O2 /W3 /D_CRT_SECURE_NO_WARNINGS "%~dp0third_party\lzma_enc_wrap.c" /Fo"%~dp0third_party\lzma_sdk.obj"
endlocal
