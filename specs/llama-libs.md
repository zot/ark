# llama.cpp library provisioning

**Related:** `yzma-embedding.md` (the engine that loads these libs),
[config.md](config.md) (the `[embedding]` keys).

## Motivation

With the yzma engine, the ark binary is pure Go and carries no llama.cpp code;
it `dlopen`s a llama.cpp **shared library** at runtime. Rather than make a user
hunt down or build the right `.so`/`.dylib`/`.dll` for their machine, ark
provisions them itself — fetching the official prebuilt llama.cpp release for
the detected platform and chosen backend into a directory beside the database.
The user downloads one binary; ark assembles the rest.

## Behavior

### Lib directory
- `[embedding] lib_dir` (default `<dir>/lib`, beside the index) holds the
  llama.cpp shared libs. The engine loads from there at startup.
- On Windows, a DLL loaded by full path does not get its own folder searched
  for *its* dependencies (Windows looks in the executable's directory,
  System32 and `PATH`), so `lib\ggml.dll` could not find `lib\ggml-base.dll`
  or the MSVC runtime beside it. Before loading, ark therefore adds `lib_dir`
  to the process DLL search path (`SetDllDirectoryW`). This is process-wide,
  so it also covers the backend DLLs llama.cpp loads later. If the call
  fails, loading fails with an error naming `lib_dir`. Ark does not edit
  `PATH`. Other platforms need no step.

### MSVC runtime (Windows)
- Every llama.cpp DLL ark provisions on Windows imports three Microsoft
  Visual C++ runtime DLLs: `msvcp140.dll`, `vcruntime140.dll` and
  `vcruntime140_1.dll`. A clean Windows install has none of them, and
  without them `ggml.dll` fails to load. (The `api-ms-win-crt-*` imports are
  the Universal CRT, part of Windows 10 and later, and need nothing.)
- Most machines already have the runtime, so ark fetches it only when it is
  missing. On every provisioning run, including one where the llama.cpp libs
  are already present (so an existing install gets repaired), ark checks the
  system directory (`GetSystemDirectory`, normally `System32`) and `lib_dir`
  for each of the three. When any one is in neither, ark downloads its own
  published runtime zip (Microsoft-signed DLLs, a pinned version, checked
  against a pinned SHA-256) and extracts the three DLLs into `lib_dir`, where
  the DLL search path above finds them. When all three are present nothing is
  fetched, `force` included.
- A failed download or a checksum mismatch aborts provisioning with an error
  saying what failed and how to fix it: retry `ark embed install`, or install
  the Microsoft Visual C++ Redistributable (x64). Nothing from a mismatched
  download is extracted.
- Only an x64 runtime zip is published. On Windows on ARM64 the step does
  nothing, and other platforms need no step.

### Backend selection
- `[embedding] backend` chooses the llama.cpp build: `cpu`, `vulkan`, `cuda`,
  `metal`, `rocm`, or `auto`.
- `auto` detects the best available. On Linux and macOS: CUDA if present,
  else ROCm, else Metal on macOS, else Vulkan when a Vulkan device exists,
  else CPU. The Steam Deck pins `vulkan` explicitly.
- On Windows, `auto` picks Vulkan whenever a Vulkan device is present, NVIDIA
  GPUs included, and CPU otherwise. It never picks CUDA there: ark's embedding
  model is small, so CUDA's speedup over Vulkan is modest, while the CUDA
  build plus its runtime is roughly sixteen times the download (hundreds of
  MB against tens). Windows gets CUDA only from an explicit `backend = "cuda"`.

### CUDA builds
- A CUDA build only loads when the NVIDIA driver supports its CUDA version.
  The driver's maximum is the `CUDA Version: X.Y` field of plain
  `nvidia-smi` output, and ark reads it before choosing a CUDA build.
- On Windows, ggml-org publishes several CUDA builds per release. For the
  pinned release (`b12347`) these are CUDA 13.5 and CUDA 12.4. Ark picks the
  newest one the driver supports (driver 13.5 or newer gets 13.5, 12.4 or
  newer gets 12.4) and downloads two archives into `lib_dir`: the llama.cpp
  build (`llama-<build>-bin-win-cuda-<cuda>-x64.zip`) and the matching CUDA
  runtime (`cudart-llama-bin-win-cuda-<cuda>-x64.zip`, which carries
  `cudart64_<major>.dll` and the cuBLAS DLLs). The CUDA build does not load
  without that runtime.
- On Linux, CUDA builds come from the hybridgroup builder. A driver whose
  CUDA major version is 13 or newer gets the `cuda-13` build; major 12 gets
  the unnumbered `cuda` build (CUDA 12). Both exist for x64 and arm64.
- When the driver supports none of the builds, or `nvidia-smi` reports no
  CUDA version, provisioning fails with an error naming the driver's CUDA
  version (or its absence), the minimum CUDA version a build needs, and the
  alternative: set `backend = "vulkan"`.
- The CUDA build table is written for the pinned release. A `llama_version`
  set to another build uses the same asset names; when that build publishes
  different ones, the download fails with an error naming the URL it tried.

### Version pin
- `[embedding] llama_version` names the llama.cpp release build to provision
  (e.g. `b12347`), kept within yzma's tested range so the loaded ABI matches.
  Pinning (vs. always-latest) keeps release builds reproducible.
- The pin and the yzma version move together. yzma mirrors llama.cpp's
  parameter structs in Go and passes them to C by value, and those structs
  change shape between builds (between `b9592` and `b12347` the model
  parameters lost their mmap/mlock flags for a load mode and the context
  parameters gained fields). A binary built on one yzma loading libs from a
  build outside its range hands llama.cpp a struct of the wrong layout. The
  pinned build is the first one in yzma's tested range for the release ark
  requires: yzma v1.33.0 lists `b12347+`, and v1.33.0 was released and tested
  against `b12347`. yzma's own CI installs whatever build is newest on the day
  it runs, so a later build in an open-ended range has not been tested
  against that release.
- The Go binding yzma calls libffi through, `github.com/jupiterrider/ffi`, is
  required at **v0.8.0 or later**. yzma v1.29.0 and later require it
  themselves, and ark's `go.mod` requires it directly as well, since its
  floor test (`ffi_floor_test.go`) imports the package. Earlier
  versions hand a Go-allocated argument-type array to libffi's C `ffi_prep_cif`,
  which stores it into the Go-allocated call descriptor with no write barrier.
  When a collection is marking at that moment, it never sees the array, frees
  it, and the descriptor keeps pointing at freed memory. The process later dies
  with `fatal error: found pointer to free object`, or a call reads its argument
  types from reused memory. Every library load prepares one descriptor per
  llama.cpp function, so a load that overlaps a busy collector (startup, with
  file scans allocating) is exposed. Measured 2026-11-11 with
  `GODEBUG=gccheckmark=1`: a server built on v0.6.0 died in 4 of 31 starts, each
  time on a call descriptor whose argument-type array the mark had missed, while
  a small program preparing descriptors under a busy collector died on every run
  in under a tenth of a second and ran clean on v0.8.0 (upstream issue
  JupiterRider/ffi#19).

### Provisioning
- A provisioning step downloads the libs for `(platform, backend, version)`
  into `lib_dir`. It runs as part of `ark setup` and is also available as a
  standalone command for re-provisioning or switching backends.
- Provisioning is idempotent: if `lib_dir` already holds the libs of the
  pinned build it is skipped, unless an upgrade is requested.
- After a successful provisioning run, ark writes a **build stamp** into
  `lib_dir`: a file named `llama-build` holding the build it fetched (for
  example `b12347`). It is written last, so an interrupted run leaves none.
  The libs count as present only when the llama library is there **and** the
  stamp names the configured build (`llama_version`, else the pin). A lib dir
  with no stamp (every install provisioned before the stamp existed) or with
  another build's stamp is provisioned again, over the old files. This is
  what moves an existing install to a new pin: without it, a new ark binary
  would keep loading the old build's libs, because the llama library's file
  name does not change between builds.
- Re-provisioning over an old build leaves the old build's fully versioned
  shared-object files behind on Linux (`libggml-base.so.0.14.0` beside the new
  `libggml-base.so.0.29.0`, measured between `b9592` and `b12347`). They are
  harmless: the `.so` and `.so.0` names are replaced and point at the new
  build, and ggml's backend scan only picks up names ending in `.so`. Both
  builds ship the same set of backend libraries.
- `ark update` brings the libs to the new binary's pin. The refresh the new
  binary runs from its own bundle (the same step `update --no-exe`, the staged
  update at serve startup and the winget upgrade run) provisions the libs when
  a model is configured, after the model step, so the build that is checked is
  the new binary's pin, never the old binary's. A failure there is reported
  and does not fail the update: the executable has already been swapped, and
  loading then refuses the old libs with the error below, which names the
  command that repairs it.
- On Windows with `backend = "cuda"`, the libs count as present only when
  `lib_dir` also holds the CUDA runtime of the build the driver selects
  (`cudart64_12.dll` for the 12.4 build, `cudart64_13.dll` for 13.5). A lib
  dir with the llama.cpp libs but no runtime, or a runtime for a different
  CUDA major, is provisioned again.
- Provisioning may also fetch the GGUF embedding model when absent.

### Missing-libs behavior
- If a `model` is configured but `lib_dir` has no libs, embedding operations
  fail with a clear error naming the provisioning command — not a silent
  drop to FTS-only. (No `model` configured remains the intended FTS-only
  path.)
- Libs of another build count as missing. When `lib_dir` holds the llama
  library but its stamp is absent or names a build other than the configured
  one, loading fails before llama.cpp is touched, with an error naming the
  build found (or that none is recorded), the build this ark needs, and
  `ark embed install`. Loading them anyway would pass parameter structs of the
  wrong layout to llama.cpp.

## Out of scope
- Lazy provisioning on first embedding use (v1 provisions explicitly via the
  command / `ark setup`).
