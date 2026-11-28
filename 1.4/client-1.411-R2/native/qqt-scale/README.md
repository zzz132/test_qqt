# QQTang clear scaling (x86 Direct3D 8)

This module preserves the game's logical resolution while redirecting its
original draw calls to a window-sized additional swapchain. Geometry is
rasterized at output resolution. GFX retains its original `res/GBK12.bmp` glyph
atlas; existing `res/GBK24.bmp` files do not enable a replacement font. Original
textures still need their own HD replacements. GPU point scaling remains a
compatibility fallback. No
desktop-resolution change, network traffic, game simulation
or FPS limit is added.

With HDUI enabled, HD sidecar files are prepared on a low priority Windows
thread pool callback. A 32 MiB pixel payload cache (at most 4096 entries) retains
validated immutable planes. A cache miss still performs the original complete
size/header/SHA256 checks and uploads HD synchronously; it never substitutes a
lower resolution image just because preparation is unfinished. The worker
receives only a resource folder, pixel digests and dimensions. GFX/D3D uploads,
game state and Python remain on their existing callers. Old callbacks own their
cache generation and a DLL reference until Windows finishes the callback, so
clearing a cache neither waits under a loader lock nor publishes stale data.

`hd_pixel_cache_test.cpp` checks worker isolation, cancellation and retained
upload leases. The original-GFX runtime test also checks prepared cache hits
across interface recreation and verifies that native uploads do not change the
cached bytes. `hd_pixel_cache_bench.cpp` is a read-only sidecar preparation
benchmark; its timings are not gameplay FPS or presentation measurements.

If a window remains white while the native render target contains the correct
frame, an explicit local display workaround is available in `config/HDUI.ini`:

```ini
[Renderer]
gdi=1
```

This is off by default. It reads back the already rendered native frame and
displays it through the game window's GDI DC, retaining its resolution, scene,
login controls and spectator capture. It does not save screenshots. Readback
and CPU presentation add work each frame; this is a white-screen workaround,
not a frame-rate increase. Remove the key or set it to zero and restart to
restore the regular swapchain presentation. Failed readback or GDI display
retains the regular Present fallback and logs the changed HRESULT. Fullscreen,
cropped/foreign Present and inactive native-frame paths keep their existing
behavior. `-GdiTest` verifies row pitch, pixel order and supported color formats.

Windowed output fits the original 4:3 scene into the client rectangle without
distortion. Normal window sizing keeps the client area at 4:3; any remaining
margins stay black. Rendering, dirty-tile restoration, input polling, native
overlay rectangles and mouse messages share the same centered scene rectangle.
The original logical scene and minimum client size remain 800x600.

New physical render targets are initialized black even when the first redraw is
only a dirty tile. Margin cleanup temporarily uses the full output viewport and
clears only the bars, then restores the game's viewport. Sub-viewport clears
preserve surrounding scene pixels; they must never clear the whole output.

The login BGRA generator retains the reviewed background and brand's source
pixels at 1448x1086 and 1430x1100. Its separately drawn panel retains a 1600x1200
texture. These map into the original logical rectangles; legacy DIMG dimensions
and control hit areas are unchanged. Finite-resolution textures and the original
GBK12 glyph atlas still soften when enlarged beyond their available detail.

Logical framebuffer saves resolve the current native image and retain HD dirty
tile textures for restoration. Full-frame Present, including logical dirty
regions and explicit full logical rectangles, presents the retained native COPY
chain. Cropped/foreign presentation first synchronizes the logical backbuffer.
Player-feature builds install `assets/client-config/GFX.ini` with `dirtyRect=0`:
GFX must redraw the complete scene after native output recreation on resize or
Reset; old dirty rectangles cannot initialize a newly allocated render target.

`window.cpp` maps the verified Client.exe input-polling caller of
ScreenToClient (return RVA `0x361C3`) and the two native overlay rectangle
corners (return RVAs `0x88095` and `0x880A3`). The rectangle is compared against
the logical mouse position by Client function `0x488040`. Window dragging
retains real client/screen coordinates. Conversion uses pixel centers,
signed floor division and a zero-size guard. `ScaleWindow` is per HWND.

Input v3 also translates the client-area mouse messages before forwarding to
the previous window procedure. Wheel messages retain their screen-space origin;
nonclient hit-testing remains physical. This closes a separate, previously
unmapped message path. It is a candidate fix for the reported 800x600 cursor
region; real-game acceptance remains pending. `-InputTest` runs the hidden-window
mouse-message regression, all eight minimum-size drag edges, 4:3 sizing,
scene/bar boundary input and programmatic sizing. On 2026-10-01 the GPU test
passed at 800x600, 973x730, 1024x768, 1200x900, 1590x1061, 1600x1200, 1920x1080
and 1000x1000 twice, with zero pixel mismatches. This is a synthetic
renderer test, not a complete in-game acceptance test.

The window subclass replaces the legacy sizing handler's inconsistent paths:
both NCCALCSIZE forms share the same origin; style changes preserve THICKFRAME;
nonclient clicks go to DefWindowProc; resize cursor selection is explicit;
native procedure reinstalls are recovered on Present. Eight **physical** pixels
per edge remain dedicated to sizing. Minimum client size is 800x600. The embedded
Client.exe PMv2 DPI manifest prevents a second OS bitmap scale.

The native caption close button preserves Client.exe's `WM_CLOSE` cleanup and
then posts `WM_QUIT`. Client.exe otherwise only hides the window and leaves the
process running.

All COM methods not explicitly overridden are mechanically forwarded. Reset
and final device Release dispose private resources first. Render target, depth
surface, viewport and state block are restored after every scaling pass, also
on failure. Fullscreen, unsupported multisampling, cropped/foreign Present and
lost-device paths retain native presentation. Scaling errors log once per changed
HRESULT and retry at most once per second; they do not crash the game to force
the new renderer. Native fallback can be blurred, so examine `qqt-scale.log`.

## Build/test

### Map art at fractional scales

With HDUI enabled, `[Map] pixel_edges=1` is the default. Verified original
RGB565/alpha32 map planes retain both the original texture and a 3x palette-only
edge texture. Fractional output scales such as 1200x900 use the latter; integer
scales such as 800x600 and 1600x1200 keep the original texture. Resize selects
between them again. `pixel_edges=0` disables this treatment.

Source hashes in `map_pixel_pins.h` restrict the treatment to the audited map
planes. Transparent boundaries and outer pixel rows remain exact. DIMG offsets,
scene coordinates and draw order are unchanged, including the foreground hero
brick covering the gold pillar's foot. `[Map] hero_floor_lift=0` keeps original
brightness. Existing flame-edge coverage is preserved through both synchronous
and asynchronous GFX loading, with cache ownership released on unload.

`scripts/test-practice-map-clarity.py` audits the installed map archive and loose
overrides, then renders original-GFX hidden-window scenes at 800/1200/1600 pixels
wide, including resize and both loader paths. `scripts/test-flame-seams.py`
checks the same loader paths at seven output sizes. These checks require a
compatible original client and desktop Direct3D access; they are not live-match
acceptance. Pixel filtering reduces fractional-scale softness but creates no
new source-art detail. The optional `[Text] smooth=1` treatment also remains
available for the original GBK12 atlas at fractional scales.

### Toolchain and renderer checks

Use `scripts/build-client-scale.ps1` with MSVC C++ x86 + Windows SDK, or set
`QQT_SCALE_CXX` / `-Compiler` to LLVM-MinGW's `i686-w64-mingw32-clang++.exe`.
Python 3 generates forwarding methods; pefile is used by the installer.
`-Test` runs a hidden-window GPU self-test at eight dimensions, checks every
output pixel, restores sentinel render state, tests hit regions, resets and
releases twice. It is not a substitute for manual in-match testing.
`-NativeTest` checks direct rasterization at seven dimensions over two device
cycles. `-LoginTest` needs generated `object/ui/login` assets in its output
directory and checks fitted scene edges, all black-bar pixels, control states
and cursor tiles at wide/square output sizes.

The verified portable compiler was LLVM-MinGW 20260616 UCRT x86_64 (targets
i686); archive SHA256
`b9b68a4d276e16fa25802aaba458e4638f64b3884c290aaccdc2d87083b6ca35`.
Official source/download: https://github.com/mstorsjo/llvm-mingw/releases/tag/20260616
Compiler files are outside the game package. No compiler is needed by players.

## Third-party declarations and runtime

`third_party/d3d8*.h` are unmodified Wine/MinGW-w64 declarations from the locally
installed WinLibs distribution, Copyright 2002 Jason Edmeades, LGPL 2.1 or later.
They and generated forwarding declarations remain available in source form.
The complete LGPL text is in `COPYING.LIB`. No Wine renderer is incorporated:
the DLL loads the user's Windows system d3d8.dll by absolute system path.
LLVM-MinGW runtime and LLVM/libc++ notices are included alongside the headers;
install/release scripts copy them into `runtime/licenses/qqt-scale`.

## Recovery

`install-client-scale.py` requires a new backup directory and records exactly
which files existed. Restore the recorded Client.exe, metadata, DLL/evidence
and licenses together. If d3d8.dll did not exist before installation, remove only
that newly added DLL when reverting. Do not overwrite an unrelated graphics
wrapper: the installer rejects unrecognized existing d3d8.dll files.

## Global presentation clarity

`frame_clarity.h` applies a mild 18.75% unsharp mask at the common D3D8
presentation boundary, after the game UI and overlays. It covers native-size,
native-resolution and fallback scaled output without per-page Python changes.
The ps.1.1 four-sample GPU pass preserves flat colours and alpha. Three balanced
neighbour offsets estimate local blur; no CPU screenshot readback is used.
Letterbox bars and the outermost scene pixel are preserved.

The unfiltered frame is copied back after presentation, including failed
presentation, so retained dirty rectangles do not accumulate sharpening.
Render targets, depth, viewport and device state are restored; resources are
released on Reset. Unsupported shaders, multisampling or unavailable copy
resources use the original presentation. This cannot recover missing detail in
low-resolution assets and real-game visual acceptance is still required.

Run `scripts/build-client-scale.ps1 -ClarityTest` for GPU pixel, repeated-frame,
resize, state-restoration and Reset checks; `-NativeTest` covers integration with
native scaling and retained dirty rectangles.
