# Bundle and Asset Commands

Ark ships as a single binary with UI assets grafted on as a zip
appendix (ui-engine's bundle system). These commands manage the
embedded assets.

## Bundle Mechanism

The ui-engine `bundle` package appends a zip archive to the end of a
Go binary. The binary remains executable — the OS ignores the
trailing zip data. At runtime, the bundle functions read from the
running executable to find and extract the zip.

This replaces `//go:embed`. The zip-graft approach lets the Makefile
pipeline layer assets from multiple sources (ui-engine, frictionless,
ark's own app) without recompilation.

## Commands

### `ark bundle -o <output> [-src <binary>] <dir>`

Graft a directory onto a binary as a zip appendix.

- `-o` is required — the output path for the bundled binary
- `-src` specifies the source binary (default: current executable)
- The positional argument is the directory to bundle
- The source binary must exist
- The directory must exist
- On success, prints "Created bundled binary: <output>"

This is a build-time command used by the Makefile, not by end users.

The bundle ships **no symlinks**: apps are activated at install time by
links made on the user's machine through Frictionless's `applink` (a
junction on Windows, where a standard user cannot create a symlink). `ark bundle` refuses a directory that contains a
symlink, naming it, and refuses one where two apps under `apps/` ship a
viewdef of the same file name, naming the viewdef and both apps, so the
built-in app set is collision-free by construction.

### `ark ls`

List embedded assets in the running binary.

- If the binary is not bundled, print an error and exit 1
- Lists one file per line
- Symlinks show as `path -> target`

### `ark cat <file>`

Print an embedded file to stdout.

- If the binary is not bundled, print an error and exit 1
- The file path must match an entry in the bundle
- Output is raw bytes (no trailing newline added)

### `ark cp <pattern> <dest-dir>`

Extract embedded files matching a glob pattern to a directory.

- If the binary is not bundled, print an error and exit 1
- Pattern matches against both basename and full path
- Creates destination directories as needed
- Preserves file permissions from the bundle
- Recreates symlinks as symlinks (not copies)
- Removes existing files/symlinks before writing (allows overwrite)
- Reports each copied file
- If no files match, print an error and exit 1

## Upstream Dependency

Ark calls ui-engine's exported bundle functions directly:
- `cli.IsBundled` — check if running binary has a bundle
- `cli.BundleListFilesWithInfo` — list with metadata (symlinks, mode)
- `cli.BundleReadFile` — read a single file from the bundle

Two functions need to be re-exported from ui-engine for ark's use:
- `bundle.CreateBundle(src, dir, output)` — graft zip onto binary
- `bundle.ExtractBundle(targetDir)` — extract all files

## Makefile Asset Pipeline

The build pipeline layers assets from three sources:

0. Build ark's web components (`markdown-editor`, `ark-search`, `pdf-chunk`,
   `tag-overview`, `luhmann-terminal`), each into its own `dist/`, before
   anything is layered, so the cache takes this build's components. Built
   after the cache, they reach the bundle only on a later build, and then only
   if something else re-layers the cache.

   A component's bundle is rebuilt only when an input to it changed, so a
   build with nothing new leaves `dist/` untouched and the cache is not
   layered again. The inputs are exactly the files esbuild read for the last
   build, which it reports in a metafile: a small helper turns that report
   into a make dependency file under the component's `.deps/` (outside
   `dist/`, so the cache never copies it), with an empty rule per input so a
   deleted file is a change rather than an error. Inputs under `node_modules/`
   are covered by the component's install stamp instead of being listed. A
   component with no dependency file yet is rebuilt, since nothing then
   records what it read. Writing the inputs down by hand would miss the ones
   that cross directories: the editor bundle compiles ark-search's sources.
1. Build frictionless (which already bundles ui-engine assets)
2. Use frictionless's `cp` command to extract its assets into a cache, then
   remove the apps ark does not ship: `claude-panel` (outdated; Bill,
   2026-11-12)
3. Layer ark's own assets (apps/ark/) on top, then delete every symlink
   from the cache (the frictionless image ships activation links; ark
   activates its apps at install time)
4. Patch the bundled themes: each `theme-patches/THEME-patch.css` is
   prepended to the cache's `html/themes/THEME.css`, so ark can reach every
   page through the theme links it already loads (every page links all the
   theme files, `base.css` included) without forking Frictionless's themes. A
   patch is prepended because it carries `@import`s, which CSS honors only at
   the head of a sheet; so a patch holds imports only, never rules, which would
   void a theme's own leading `@import` of its fonts. `base-patch.css` imports
   `/ark-content.css` (from `install/html/`, served at the html root rather than
   under `themes/`, where Frictionless would list it as a theme), which holds
   ark's rules. A patch naming a theme the cache does not have fails the build
   rather than being skipped (Bill, 2026-10-26).
5. Build the ark Go binary
6. Use `ark bundle` to graft the cache onto the binary

This produces one binary that contains the full UI stack.

Layering starts from an empty cache: the step removes `cache/` before
extracting into it, so the cache holds exactly what its sources hold now. A
file deleted or renamed in a source stops shipping on the next layering,
rather than surviving in the cache until someone clears it by hand. The source
directories are prerequisites of the layering as well as the files in them:
removing a file changes nothing a file's time can show, but it changes its
directory's, so a deletion alone is enough to re-layer. Every directory the step
copies from counts, `apps/mcp` included. Measured
2026-11-23 (gap O291): with layering copying over the old cache, a stylesheet
whose copy step had been removed kept shipping until `cache/` was deleted.

The cache carries a stamp (`cache/.cached`) whose time is when the cache was
last layered, and the cache is layered again whenever a source it copies,
component `dist/` files included, is newer than the stamp. Grafting keeps the
stamp out of the bundle by setting it aside and putting it back unchanged,
never by deleting and re-creating it: a re-created stamp is newer than every
component the same build produced, so the next build skips the cache and ships
the old components again. Measured 2026-11-23 (gap O272), when the Makefile
built the components after the cache and re-created the stamp: in a fresh
checkout, three consecutive `make` runs produced a bundle with none of the five
components' scripts, and a component change made after the first run never
reached it.

## Spec Update: ark install

The existing install spec (in main.md) describes `//go:embed` for UI
assets. The actual mechanism is the bundle system described here.
`ark install` should use `bundle.ExtractBundle` to extract assets to
`~/.ark/` rather than go:embed directives. The install flow is
otherwise unchanged.
