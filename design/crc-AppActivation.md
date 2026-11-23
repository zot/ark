# AppActivation
**Requirements:** R3515, R3517, R3525, R3999

An app is active when `~/.ark/lua/<app>` links to `~/.ark/apps/<app>`; that
one link is the whole on/off bit (the runtime reads everything through it).
Making, removing, listing and repairing those links is Frictionless's
`applink` package, called with `~/.ark` as its base directory by CLI, Updater
and Server (R3999); ark holds no activation link code. This card names the
apps ark's bundle ships and computes viewdef conflicts between active apps.

## Knows
- bundleAppsDir: `apps` — the bundle directory whose children are apps

## Does
- BundledAppNames(): the top-level directories under the bundle's `apps/`;
  empty for an unbundled binary (R3515, R3517)
- AppNamesInListing(files): the same names from a listing a caller already
  holds (the updater, reinstall-over-data) (R3517)
- builtinAppNames(files): the pure listing → names step (R3515)
- ViewdefConflicts(arkDir): the ui-engine resolver (`cli.ResolveViewdefCollisions`)
  over `arkDir` with BundledAppNames as the built-ins; computed from disk, the
  same code a starting server runs (R3525)

## Collaborators
- applink (Frictionless, external): `Activate`, `Deactivate`, `Repair`,
  `Command` with `~/.ark` as baseDir; owns the link's form and rules (R3999)
- CLI: setup activates bundled apps; `ark ui linkapp`
- Updater: activates apps a refresh extracts for the first time
- Server: repairs before starting the ui-engine; passes BundledAppNames as
  `flib.Config.BuiltinApps`

## Sequences
- seq-install.md
