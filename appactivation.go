package ark

// CRC: crc-AppActivation.md | R3515, R3517, R3525, R3999
//
// App activation: an app is active when ~/.ark/lua/<app> links to
// ~/.ark/apps/<app>. Making, removing and repairing that link is Frictionless's
// applink package, called with ~/.ark as its base directory (R3999); this file
// names the apps ark's bundle ships and computes viewdef conflicts.

import (
	"sort"
	"strings"

	"github.com/zot/ui-engine/cli"
)

// bundleAppsDir is the bundle directory whose children are apps.
const bundleAppsDir = "apps"

// BundledAppNames lists the apps ark's bundle ships: the top-level
// directories under the bundle's apps/. Empty for an unbundled binary.
// CRC: crc-AppActivation.md | R3515, R3517
func BundledAppNames() []string {
	files, err := cli.BundleListFilesRecursive(bundleAppsDir)
	if err != nil {
		return nil
	}
	return builtinAppNames(files)
}

// ViewdefConflicts computes the live viewdef-name conflicts from disk with
// the ui-engine's own resolver, ranking ark's bundled apps as built-ins.
// CRC: crc-AppActivation.md | R3525
func ViewdefConflicts(arkDir string) []cli.ViewdefCollision {
	return cli.ResolveViewdefCollisions(arkDir, BundledAppNames())
}

// AppNamesInListing is builtinAppNames for callers outside the package that
// already hold a bundle listing (the updater).
// CRC: crc-AppActivation.md | R3517
func AppNamesInListing(files []string) []string { return builtinAppNames(files) }

// builtinAppNames returns the distinct top-level directory names under
// apps/ in a bundle listing, sorted.
// CRC: crc-AppActivation.md | R3515
func builtinAppNames(files []string) []string {
	prefix := bundleAppsDir + "/"
	seen := map[string]bool{}
	var names []string
	for _, f := range files {
		rest, ok := strings.CutPrefix(f, prefix)
		if !ok {
			continue
		}
		name, _, isNested := strings.Cut(rest, "/")
		if !isNested || name == "" || seen[name] {
			continue
		}
		seen[name] = true
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}
