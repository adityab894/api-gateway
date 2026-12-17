# Run in a child PowerShell from the repository root. Zig 0.13 Windows x64.
$ErrorActionPreference = 'Stop'
$env:Path = "$(Join-Path $PWD 'bin\zig-toolchain\ziglang');$env:Path"
$env:CC = 'zig cc'
$env:GOTMPDIR = Join-Path $PWD 'bin'
$env:ZIG_GLOBAL_CACHE_DIR = Join-Path $PWD 'bin\zig-cache'
$definition = 'bin/zig-toolchain/ziglang/lib/libc/mingw/lib-common/api-ms-win-core-synch-l1-2-0.def'
if (!(Test-Path $definition)) { throw 'Install the local Zig toolchain as described in ops/README.md' }
zig dlltool -m i386:x86-64 -d $definition -l bin/synch.lib
if ($LASTEXITCODE) { throw 'Windows synchronization import library creation failed' }
go test -race -ldflags '-extldflags=bin/synch.lib' -count=1 ./internal/... ./cmd/... ./telemetry/...
exit $LASTEXITCODE
