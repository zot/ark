package main

// The `ark tag` command group, migrated to the urfave/cli v3 command
// tree (Stage 2 of the CLI urfave migration). tag {list, counts, files,
// values, defs, set, get, check, verify, inspect}. Each node declares its
// flags so --help is generated; each Action keeps the existing
// server-proxy-or-cold-start bodies (seq-cli-dispatch.md).
//
// set/get/check stay in main.go (cmdTagSet/cmdTagGet/cmdTagCheck) because
// the `message` group wraps them (cmdMessageSetTags/GetTags/Check); their
// Actions here are thin adapters over c.Args().Slice(). The shared helpers
// matchPath / cmdTagFilesContext / normalizeTagName(s) also stay in main.go.
// (R122-R125, R607-R612, R615, R674, R1131-R1138, R2092-R2099, R2113-R2117;
// see crc-CLITree.md.)

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"os"
	"sort"
	"strings"

	ucli "github.com/urfave/cli/v3"
	"github.com/zot/ark"
)

// CRC: crc-CLITree.md, crc-CLI.md | Seq: seq-cli-urfave.md#3.3 | R122, R123, R124, R615, R131
func tagCommand() *ucli.Command {
	// R3204: `files` and `values` take path globs through the shared -files
	// filter stack. The stack is order-sensitive (sticky polarity, repeated
	// rows), which urfave cannot express, so both nodes SkipFlagParsing and
	// hand their raw args to parsePathFilterStack + their own flag.Parse —
	// the same arrangement `search` uses. Each therefore documents itself
	// through a hand-written Description rather than generated flag help.
	return &ucli.Command{
		Name:  "tag",
		Usage: "tag operations (list, counts, files, values, related, defs, set, get, chunk, check, verify, inspect)",
		Commands: []*ucli.Command{
			{
				Name:   "list",
				Usage:  "list all known tags with counts",
				Action: tagListAction,
			},
			{
				Name:      "counts",
				Usage:     "show count for each specified tag",
				ArgsUsage: "<tag>...",
				Action:    tagCountsAction,
			},
			{
				Name:            "files",
				Usage:           "show files containing specified tags",
				ArgsUsage:       "[-files GLOB]... [--context] <tag>...",
				SkipFlagParsing: true,
				Description: "Show files containing the specified tags.\n\n" +
					"   --context   show tag occurrences with context (line from tag to EOL)\n\n" +
					filterStackHelp,
				Action: tagFilesAction,
			},
			{
				Name:            "values",
				Usage:           "show known values for tags",
				ArgsUsage:       "[-files GLOB]... [--show-files] <tag>...",
				SkipFlagParsing: true,
				Description: "Show known values for the specified tags.\n\n" +
					"   --show-files   show file paths for each value\n\n" +
					filterStackHelp +
					"\n\nThe per-value file listing is --show-files, not --files: a boolean\n" +
					"named 'files' would be read as a filter-stack row and would swallow\n" +
					"the following TAG as its glob.",
				Action: tagValuesAction,
			},
			{
				Name:      "defs",
				Usage:     "show tag definitions (from tags.md)",
				ArgsUsage: "[TAG...]",
				Flags: []ucli.Flag{
					&ucli.BoolFlag{Name: "path", Usage: "show source file path, not deduplicated"},
				},
				Action: tagDefsAction,
			},
			{
				Name:      "set",
				Usage:     "update or add tags in a file's tag block",
				ArgsUsage: "FILE TAG VALUE [TAG VALUE ...]",
				Action:    tagSetAction,
			},
			{
				Name:      "get",
				Usage:     "read tags from a file's tag block",
				ArgsUsage: "FILE [TAG ...]",
				Flags: []ucli.Flag{
					&ucli.BoolFlag{Name: "all", Usage: "every tag in the file (union across all chunks), not just the tag block"},
					&ucli.BoolFlag{Name: "compact", Usage: "legacy tab-separated output instead of the markdown bullet list"},
				},
				Action: tagGetAction,
			},
			{
				Name:      "chunk",
				Usage:     "list tags at a file or chunk address",
				ArgsUsage: "FILE | FILE:TARGET",
				Flags: []ucli.Flag{
					&ucli.BoolFlag{Name: "all", Usage: "every tag in the file (union across all chunks)"},
				},
				Action: tagChunkAction,
			},
			{
				Name:      "check",
				Usage:     "validate tag block structure",
				ArgsUsage: "FILE [HEADING ...]",
				Action:    tagCheckAction,
			},
			{
				Name:  "verify",
				Usage: "verify ext routings, X records, and tag counts",
				Flags: []ucli.Flag{
					&ucli.BoolFlag{Name: "repair", Usage: "write corrections (default: read-only)"},
					&ucli.StringFlag{Name: "scope", Value: "all", Usage: "ext | tag-totals | all"},
				},
				Action: tagVerifyAction,
			},
			{
				Name:  "inspect",
				Usage: "dump @ext disk + in-memory state (read-only)",
				Flags: []ucli.Flag{
					&ucli.StringFlag{Name: "scope", Value: ark.ScopeExt, Usage: "ext (v1 only)"},
					&ucli.StringFlag{Name: "target", Usage: "path filter (narrow output to one file)"},
					&ucli.BoolFlag{Name: "json", Usage: "machine-readable output"},
				},
				Action: tagInspectAction,
			},
			{
				Name:      "related",
				Usage:     "tag values and terms nearest a query in meaning",
				ArgsUsage: "QUERY...",
				Description: "The related-tags lookup: the tag values, and the terms of list values,\n" +
					"nearest the query in meaning, best first. Needs the server, which holds\n" +
					"the warm embedding model.",
				Flags: []ucli.Flag{
					&ucli.IntFlag{Name: "k", Value: relatedTagsK, Usage: "how many entries"},
					&ucli.BoolFlag{Name: "json", Usage: "print the lookup's JSON"},
				},
				Action: tagRelatedAction,
			},
		},
	}
}

// relatedTagsK is `ark tag related`'s default list length. R3895
const relatedTagsK = 20

// tagRelatedAction proxies the related-tags lookup and prints it as markdown
// bullets, or the raw JSON with --json. A server with no embedding model
// answers 503, which fatal reports and exits 1 on.
// CRC: crc-CLITree.md | Seq: seq-related-tags.md#2 | R3895, R3896
func tagRelatedAction(_ context.Context, c *ucli.Command) error {
	query := strings.TrimSpace(strings.Join(c.Args().Slice(), " "))
	if query == "" {
		fatal(fmt.Errorf("ark tag related: QUERY is required"))
	}
	client := requireServer("tag related")
	data, err := proxyRaw(client, "POST", "/search/related", map[string]any{"query": query, "k": c.Int("k")})
	if err != nil {
		fatal(err)
	}
	if c.Bool("json") {
		os.Stdout.Write(data)
		fmt.Println()
		return nil
	}
	var matches []ark.TagMatch
	if err := json.Unmarshal(data, &matches); err != nil {
		fatal(err)
	}
	fmt.Print(formatRelatedTags(matches))
	return nil
}

// formatRelatedTags renders related-tags entries as markdown bullets, best
// first as given: `- @tag: value (score)`, with the count of values carrying
// it when more than one does.
// CRC: crc-CLITree.md | Seq: seq-related-tags.md#2.1 | R3895
func formatRelatedTags(matches []ark.TagMatch) string {
	if len(matches) == 0 {
		return "No related tags.\n"
	}
	var b strings.Builder
	for _, m := range matches {
		if m.Count > 1 {
			fmt.Fprintf(&b, "- @%s: %s (%.2f, %d values)\n", m.Tag, m.Value, m.Score, m.Count)
		} else {
			fmt.Fprintf(&b, "- @%s: %s (%.2f)\n", m.Tag, m.Value, m.Score)
		}
	}
	return b.String()
}

// CRC: crc-CLITree.md, crc-CLI.md | R122
func tagListAction(_ context.Context, _ *ucli.Command) error {
	proxyOrLocal(
		func(client *http.Client) error {
			var tags []ark.TagCount
			if err := proxyDecode(client, "GET", "/tags", nil, &tags); err != nil {
				return err
			}
			for _, t := range tags {
				fmt.Printf("%s\t%d\n", t.Tag, t.Count)
			}
			return nil
		},
		func(d *ark.DB) error {
			tags, err := d.TagList()
			if err != nil {
				return err
			}
			for _, t := range tags {
				fmt.Printf("%s\t%d\n", t.Tag, t.Count)
			}
			return nil
		},
	)
	return nil
}

// CRC: crc-CLITree.md, crc-CLI.md | R123
func tagCountsAction(_ context.Context, c *ucli.Command) error {
	tags := normalizeTagNames(c.Args().Slice())
	if len(tags) == 0 {
		fatal(fmt.Errorf("no tags specified"))
	}
	proxyOrLocal(
		func(client *http.Client) error {
			var counts []ark.TagCount
			if err := proxyDecode(client, "POST", "/tags/counts", map[string]any{"tags": tags}, &counts); err != nil {
				return err
			}
			for _, t := range counts {
				fmt.Printf("%s\t%d\n", t.Tag, t.Count)
			}
			return nil
		},
		func(d *ark.DB) error {
			counts, err := d.TagCounts(tags)
			if err != nil {
				return err
			}
			for _, t := range counts {
				fmt.Printf("%s\t%d\n", t.Tag, t.Count)
			}
			return nil
		},
	)
	return nil
}

// CRC: crc-CLITree.md, crc-CLI.md | R124, R125, R674, R3204
func tagFilesAction(_ context.Context, c *ucli.Command) error {
	if helpRequested(c.Args().Slice()) {
		return ucli.ShowSubcommandHelp(c)
	}
	filterFiles, excludeFiles, rest := parsePathFilterStack("ark tag files", c.Args().Slice())
	fs := flag.NewFlagSet("tag files", flag.ExitOnError)
	showContext := fs.Bool("context", false, "show tag occurrences with context (line from tag to EOL)")
	fs.Parse(rest)

	tags := normalizeTagNames(fs.Args())
	if len(tags) == 0 {
		fatal(fmt.Errorf("no tags specified"))
	}
	if *showContext {
		cmdTagFilesContext(tags, filterFiles, excludeFiles)
		return nil
	}
	proxyOrLocal(
		func(client *http.Client) error {
			var files []ark.TagFileInfo
			if err := proxyDecode(client, "POST", "/tags/files", map[string]any{"tags": tags}, &files); err != nil {
				return err
			}
			for _, f := range files {
				if matchPath(f.Path, filterFiles, excludeFiles) {
					fmt.Printf("%s\t%d\n", f.Path, f.Size)
				}
			}
			return nil
		},
		func(d *ark.DB) error {
			files, err := d.TagFiles(tags)
			if err != nil {
				return err
			}
			for _, f := range files {
				if matchPath(f.Path, filterFiles, excludeFiles) {
					fmt.Printf("%s\t%d\n", f.Path, f.Size)
				}
			}
			return nil
		},
	)
	return nil
}

// CRC: crc-CLITree.md, crc-CLI.md | R1133, R1134, R1135, R1136, R1137, R1138, R3204, R3206
func tagValuesAction(_ context.Context, c *ucli.Command) error {
	if helpRequested(c.Args().Slice()) {
		return ucli.ShowSubcommandHelp(c)
	}
	filterFiles, excludeFiles, rest := parsePathFilterStack("ark tag values", c.Args().Slice())
	fs := flag.NewFlagSet("tag values", flag.ExitOnError)
	// R3206: --show-files, not --files. parsePathFilterStack normalizes
	// `--files` to `-files` before flag.Parse ever runs, so a boolean named
	// `files` would be consumed as a filter row and would take the following
	// TAG as its glob — a silent misparse, not an error. `search` hit the
	// same collision and renamed its boolean to --file-content.
	showFiles := fs.Bool("show-files", false, "show file paths for each value")
	fs.Parse(rest)

	tags := normalizeTagNames(fs.Args())
	if len(tags) == 0 {
		// R3206: `--files TAG` normalizes to `-files TAG`, so the TAG was
		// eaten as a glob and there is nothing left. Name the likely cause
		// rather than leaving the user staring at "no tags specified".
		if len(filterFiles) > 0 || len(excludeFiles) > 0 {
			fatal(fmt.Errorf("no tags specified — did you mean --show-files?\n" +
				"  --files is a filter-stack row and consumed the following argument as a glob"))
		}
		fatal(fmt.Errorf("no tags specified"))
	}
	filtering := len(filterFiles) > 0 || len(excludeFiles) > 0
	withFiles := *showFiles || filtering

	// emitFiles/emitCounts format both arms identically. R3001
	emitFiles := func(tag string, values []ark.TagValueFileInfo) {
		for _, v := range values {
			matched := v.Files
			if filtering {
				matched = nil
				for _, f := range v.Files {
					if matchPath(f, filterFiles, excludeFiles) {
						matched = append(matched, f)
					}
				}
				if len(matched) == 0 {
					continue
				}
			}
			fmt.Printf("%s\t%s\t%d\n", tag, v.Value, len(matched))
			if *showFiles {
				for _, f := range matched {
					fmt.Printf("\t%s\n", f)
				}
			}
		}
	}
	emitCounts := func(tag string, values []ark.TagValueCount) {
		for _, v := range values {
			fmt.Printf("%s\t%s\t%d\n", tag, v.Value, v.Count)
		}
	}

	// R3001, R3003: /tags/values proxies (files flag → file-resolved
	// variant); the same DB methods run locally with no server.
	proxyOrLocal(
		func(client *http.Client) error {
			for _, tag := range tags {
				if withFiles {
					var values []ark.TagValueFileInfo
					if err := proxyDecode(client, "POST", "/tags/values", map[string]any{"tag": tag, "files": true}, &values); err != nil {
						return err
					}
					emitFiles(tag, values)
				} else {
					var values []ark.TagValueCount
					if err := proxyDecode(client, "POST", "/tags/values", map[string]any{"tag": tag}, &values); err != nil {
						return err
					}
					emitCounts(tag, values)
				}
			}
			return nil
		},
		func(d *ark.DB) error {
			for _, tag := range tags {
				if withFiles {
					values, err := d.TagValuesWithFiles(tag, "")
					if err != nil {
						return err
					}
					emitFiles(tag, values)
				} else {
					values, err := d.TagValues(tag, "")
					if err != nil {
						return err
					}
					emitCounts(tag, values)
				}
			}
			return nil
		},
	)
	return nil
}

// CRC: crc-CLITree.md, crc-CLI.md | R506, R507, R508, R509
func tagDefsAction(_ context.Context, c *ucli.Command) error {
	showPath := c.Bool("path")
	tags := normalizeTagNames(c.Args().Slice())

	printDefs := func(defs []ark.TagDefInfo) {
		if showPath {
			sort.Slice(defs, func(i, j int) bool {
				if defs[i].Path != defs[j].Path {
					return defs[i].Path < defs[j].Path
				}
				if defs[i].Tag != defs[j].Tag {
					return defs[i].Tag < defs[j].Tag
				}
				return defs[i].Description < defs[j].Description
			})
			for _, d := range defs {
				path := strings.ReplaceAll(d.Path, " ", "\\ ")
				fmt.Printf("%s %s %s\n", path, d.Tag, d.Description)
			}
		} else {
			sort.Slice(defs, func(i, j int) bool {
				if defs[i].Tag != defs[j].Tag {
					return defs[i].Tag < defs[j].Tag
				}
				return defs[i].Description < defs[j].Description
			})
			seen := make(map[string]bool)
			for _, d := range defs {
				key := d.Tag + "\t" + d.Description
				if seen[key] {
					continue
				}
				seen[key] = true
				fmt.Printf("%s %s\n", d.Tag, d.Description)
			}
		}
	}

	proxyOrLocal(
		func(client *http.Client) error {
			var defs []ark.TagDefInfo
			if err := proxyDecode(client, "POST", "/tags/defs", map[string]any{"tags": tags}, &defs); err != nil {
				return err
			}
			printDefs(defs)
			return nil
		},
		func(d *ark.DB) error {
			defs, err := d.TagDefs(tags)
			if err != nil {
				return err
			}
			printDefs(defs)
			return nil
		},
	)
	return nil
}

// tagSetAction / tagGetAction / tagCheckAction are thin adapters: the
// bodies (cmdTagSet/cmdTagGet/cmdTagCheck) stay in main.go because the
// `message` group wraps them. urfave intercepts -h/--help before the
// Action, so the handlers receive clean positionals via c.Args().Slice().

// CRC: crc-CLITree.md, crc-CLI.md | R607
func tagSetAction(_ context.Context, c *ucli.Command) error {
	cmdTagSet(c.Args().Slice())
	return nil
}

// CRC: crc-CLITree.md, crc-CLI.md | R608, R609, R3088
func tagGetAction(_ context.Context, c *ucli.Command) error {
	if c.Bool("all") {
		args := c.Args().Slice()
		if len(args) < 1 {
			fatal(fmt.Errorf("usage: ark tag get FILE -all [TAG ...]"))
		}
		runAllTagsForFile(args[0], normalizeTagNames(args[1:]))
		return nil
	}
	cmdTagGet(c.Args().Slice(), c.Bool("compact"))
	return nil
}

// CRC: crc-CLITree.md, crc-CLI.md | R610, R611, R612
func tagCheckAction(_ context.Context, c *ucli.Command) error {
	cmdTagCheck(c.Args().Slice())
	return nil
}

// CRC: crc-CLITree.md, crc-CLI.md | R2092, R2093, R2099
func tagVerifyAction(_ context.Context, c *ucli.Command) error {
	repair := c.Bool("repair")
	scope := c.String("scope")
	switch scope {
	case "ext", "tag-totals", "all":
	default:
		fmt.Fprintf(os.Stderr, "error: invalid --scope %q (want ext, tag-totals, or all)\n", scope)
		os.Exit(2)
	}

	if client := serverClient(arkDir); client != nil {
		fmt.Fprintln(os.Stderr, "error: ark tag verify requires the server to be stopped (it needs a write transaction on the index)")
		fmt.Fprintln(os.Stderr, "       run 'ark stop' first")
		os.Exit(2)
	}

	var result ark.VerifyResult
	var verifyErr error
	withDB(func(d *ark.DB) {
		result, verifyErr = d.Verify(ark.VerifyOptions{Repair: repair, Scope: scope}, os.Stdout)
	})
	if verifyErr != nil {
		fmt.Fprintf(os.Stderr, "verify failed: %v\n", verifyErr)
		os.Exit(2)
	}
	if result.Issues > result.Repaired {
		os.Exit(1)
	}
	return nil
}

// CRC: crc-CLITree.md, crc-CLI.md | R2113, R2115, R2116, R2117
func tagInspectAction(_ context.Context, c *ucli.Command) error {
	scope := c.String("scope")
	target := c.String("target")
	asJSON := c.Bool("json")
	if scope != ark.ScopeExt {
		fmt.Fprintf(os.Stderr, "error: invalid --scope %q (only %q supported in v1)\n", scope, ark.ScopeExt)
		os.Exit(2)
	}

	emit := func(rep *ark.ExtInspectReport) {
		if asJSON {
			if err := rep.WriteJSON(os.Stdout); err != nil {
				fatal(err)
			}
			return
		}
		rep.WriteText(os.Stdout)
	}

	proxyOrLocal(
		func(client *http.Client) error {
			var rep ark.ExtInspectReport
			body := map[string]any{"scope": scope}
			if target != "" {
				body["target"] = absClientPath(target) // R3403: resolve the path filter against the client cwd
			}
			if err := proxyDecode(client, "POST", "/tags/inspect", body, &rep); err != nil {
				return err
			}
			emit(&rep)
			return nil
		},
		func(d *ark.DB) error {
			rep, err := d.InspectExt(ark.InspectOptions{Scope: scope, Target: target})
			if err != nil {
				return err
			}
			rep.ServerSide = false
			rep.UnavailNote = "ExtMap state unavailable — server not running. Disk view only."
			rep.InMemory = nil
			emit(rep)
			return nil
		},
	)
	return nil
}

// tagChunkAction lists the tags at a file or chunk address (R3084). The
// address granularity picks the tag scope: `FILE -all` is the file-wide
// union (R3086); a bare FILE is the file-block reader, identical to
// `tag get` (R3085); a chunk address (FILE:TARGET, a bare chunkID, ...)
// lists that chunk's tag union (R3087). Index-backed forms dispatch via
// proxyOrLocal (R3089).
// CRC: crc-CLITree.md, crc-CLI.md | R3084, R3085, R3086, R3087, R3089
func tagChunkAction(_ context.Context, c *ucli.Command) error {
	args := c.Args().Slice()
	if len(args) < 1 {
		fatal(fmt.Errorf(`usage: ark tag chunk FILE | FILE -all [TAG ...] | FILE:TARGET`))
	}
	if c.Bool("all") {
		runAllTagsForFile(args[0], normalizeTagNames(args[1:]))
		return nil
	}
	// A chunk address resolves to a non-empty range; a bare FILE does not and
	// falls through to the file-block reader (== tag get). Only the first
	// positional is the address.
	path, rng, _, err := resolveChunksTarget(args[:1])
	if err != nil || rng == "" {
		cmdTagGet(args[:1], false) // bare FILE fallthrough → bullet default
		return nil
	}
	runAllTagsForChunk(path, rng)
	return nil
}

// printTagValues emits tag<TAB>value per line, optionally narrowed to the
// named tags (R3088). R3084
func printTagValues(tvs []ark.TagValue, filter []string) {
	var fset map[string]bool
	if len(filter) > 0 {
		fset = make(map[string]bool, len(filter))
		for _, f := range filter {
			fset[f] = true
		}
	}
	for _, tv := range tvs {
		if fset != nil && !fset[tv.Tag] {
			continue
		}
		fmt.Printf("%s\t%s\n", tv.Tag, tv.Value)
	}
}

// runAllTagsForFile prints the file-wide tag union (R3086), narrowed by an
// optional tag filter (R3088). Proxies to POST /tags/chunk when a server
// holds the index, else resolves against a cold DB (R3089).
func runAllTagsForFile(path string, filter []string) {
	proxyOrLocal(
		func(client *http.Client) error {
			var tvs []ark.TagValue
			// R3403: absolutize against the client cwd before crossing the socket.
			if err := proxyDecode(client, "POST", "/tags/chunk", map[string]any{"path": absClientPath(path)}, &tvs); err != nil {
				return err
			}
			printTagValues(tvs, filter)
			return nil
		},
		func(d *ark.DB) error {
			tvs, err := d.AllTagsForFilePath(path)
			if err != nil {
				return err
			}
			printTagValues(tvs, filter)
			return nil
		},
	)
}

// runAllTagsForChunk prints the addressed chunk's tag union (R3087). Proxies
// to POST /tags/chunk when a server holds the index, else resolves against a
// cold DB (R3089).
func runAllTagsForChunk(path, rng string) {
	proxyOrLocal(
		func(client *http.Client) error {
			var tvs []ark.TagValue
			// R3403: absolutize against the client cwd before crossing the socket.
			if err := proxyDecode(client, "POST", "/tags/chunk", map[string]any{"path": absClientPath(path), "range": rng}, &tvs); err != nil {
				return err
			}
			printTagValues(tvs, nil)
			return nil
		},
		func(d *ark.DB) error {
			tvs, err := d.AllTagsAtLocation(path, rng)
			if err != nil {
				return err
			}
			printTagValues(tvs, nil)
			return nil
		},
	)
}
