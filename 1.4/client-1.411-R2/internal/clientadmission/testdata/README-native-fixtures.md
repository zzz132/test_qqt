# Owned Windows admission fixtures

`runtime_admission_fixture.cpp` is an exact copy of the existing
`native/qqt-features/runtime_admission_fixture.cpp`:
SHA-256 `eb085726180c77220e3d7ceb12b9367e6f0b61696aef7260fa21a7e675c84138`.
It contains two inert exported functions that return zero. The optional EXE
branch loads only the explicitly supplied owned DLL, announces readiness, and
sleeps briefly. It is neither a game nor a user-supplied sample. No production
key, catalog approval, or actual cheat-function attribution is involved.

Run from the repository root on Windows amd64 with existing LLVM-MinGW x86 and
x64 compilers. Set `QQT_TEST_CXX32` and `QQT_TEST_CXX64` to their compiler paths;
the commands do not install or download a toolchain. Use a fresh project-owned
directory and keep the fixture outside the Go test executable's directory.

```powershell
$qaSource = Join-Path $PWD 'internal/clientadmission/testdata/runtime_admission_fixture.cpp'
$qaFixtureRoot = Join-Path $PWD ('.cache/qa-admission-' + [guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $qaFixtureRoot -ErrorAction Stop | Out-Null
foreach ($qaArch in @('32', '64')) {
    $qaCxx = if ($qaArch -eq '32') { $env:QQT_TEST_CXX32 } else { $env:QQT_TEST_CXX64 }
    if (-not $qaCxx -or -not (Test-Path -LiteralPath $qaCxx -PathType Leaf)) {
        throw "Explicit owned compiler is required for $qaArch-bit fixtures"
    }
    & $qaCxx -std=c++17 -O2 -Wall -Wextra -Werror -static $qaSource `
        -shared -DQQT_RUNTIME_FIXTURE_DLL=1 -o (Join-Path $qaFixtureRoot "ordinary$qaArch.dll")
    if ($LASTEXITCODE -ne 0) { throw 'Owned DLL compile failed' }
    & $qaCxx -std=c++17 -O2 -Wall -Wextra -Werror -static $qaSource `
        -municode -o (Join-Path $qaFixtureRoot "ordinary$qaArch.exe")
    if ($LASTEXITCODE -ne 0) { throw 'Owned EXE compile failed' }
}
$env:QQT_ADMISSION_NATIVE_FIXTURES = $qaFixtureRoot
$env:GOMAXPROCS = '2'
$env:CGO_ENABLED = '0'
go test -count=1 -p=2 -parallel=2 -tags qqt_release_no_halloween `
    -run '^(TestAdmissionOutsideLoadedOwnedFixtureDoesNotBlock|TestAdmissionInstallation.*|TestRuntimeAdmissionOwnScopeRequiresExactIdentity)$' `
    ./internal/clientadmission
if ($LASTEXITCODE -ne 0) { throw 'Owned installation-scope regression failed' }
```

`TestAdmissionOutsideLoadedOwnedFixtureDoesNotBlock` deliberately fails if the
explicit fixture input is missing; do not convert that condition into a pass.
The test copies the inert DLL to its own TempDir, loads it only into the owned
test process, and checks that an out-of-installation loaded module does not
authorize disk inspection. Other directory/reparse controls use owned TempDirs.

The scanner's exported APIs must keep their installation-root restriction. A
legacy package-local native-enumeration control must pass only its explicitly
owned fixture DLL to the internal detector after verifying metadata enumeration;
it must not pass the process's entire system-module inventory to a disk reader.
No original game/third-party PE, private data, or live player process is needed.

The historically used `ordinary64.dll` was 65,024 bytes with SHA-256
`74d1c45bd8bd7d928a12bbdf606cc5838af96d62b9208e508047f8dcfcd1dec6`.
A fresh build is validated from this fixed inert source; timestamps/toolchain
metadata can change the output hash and do not make it a production component.
