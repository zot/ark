# Test Design: Config
**Source:** crc-Config.md

## Test: load valid config
**Purpose:** Parse a well-formed ark.toml with global and per-source patterns
**Input:** TOML with dotfiles=true, global include/exclude, two [[source]] entries
**Expected:** Config struct populated, sources have correct strategy, no errors
**Refs:** crc-Config.md

## Test: per-source include replaces default
**Purpose:** R2143, R2144 — per-source include patterns replace default_include for that source
**Input:** default_include ["*.md", "*.go"], source.Include ["*.txt"]
**Expected:** EffectivePatterns returns ["*.txt"]
**Refs:** crc-Config.md, R2143, R2144

## Test: per-source omitted inherits default
**Purpose:** R2144 — when a source omits `include`, default_include applies; setting only `exclude` preserves default_include
**Input:** default_include ["*.md", "*.go"], source.Exclude ["drafts/"], source.Include unset
**Expected:** EffectivePatterns returns includes=["*.md", "*.go"], excludes=["drafts/"]
**Refs:** crc-Config.md, R2143, R2144

## Test: per-source include.add extends default
**Purpose:** R2146 — `include.add = [...]` appends to default_include rather than replacing
**Input:** default_include ["*.md", "*.go"], source written as `include.add = ["*.lua"]`
**Expected:** EffectivePatterns returns includes=["*.md", "*.go", "*.lua"]
**Refs:** crc-Config.md, R2146

## Test: per-source exclude.add extends default
**Purpose:** R2146 — `exclude.add = [...]` appends to default_exclude rather than replacing
**Input:** default_exclude [".git/"], source written as `exclude.add = ["drafts/"]`
**Expected:** EffectivePatterns returns excludes=[".git/", "drafts/"]
**Refs:** crc-Config.md, R2146

## Test: identical include exclude is error
**Purpose:** Config validation catches identical include and exclude strings
**Input:** include ["*.md"], exclude ["*.md"]
**Expected:** Validate returns error, HasErrors() true
**Refs:** crc-Config.md, R11

## Test: write default config
**Purpose:** WriteDefault creates ark.toml with default excludes
**Input:** Empty directory path
**Expected:** File created with .git/, .env in exclude, dotfiles=true
**Refs:** crc-Config.md, R22

## Test: missing source dir not an error
**Purpose:** Config loads even if a source directory doesn't exist yet
**Input:** TOML with dir pointing to nonexistent path
**Expected:** Config loads successfully (runtime check during scan, not load)
**Refs:** crc-Config.md

## Test: add-include per-source round-trip
**Purpose:** AddInclude with sourceDir persists through SaveConfig/LoadConfig
**Input:** Config with a source, AddInclude("*.org", sourceDir), save, reload
**Expected:** Reloaded config has "*.org" in that source's Include list
**Refs:** crc-Config.md, R235

## Test: reorderArgs puts flags before positional args
**Purpose:** CLI helper ensures Go flag parsing sees all flags
**Input:** ["*.md", "--source", "/path/to/dir"]
**Expected:** Reordered to ["--source", "/path/to/dir", "*.md"]
**Refs:** crc-CLI.md, R232, R233


## Test: `**` in [[source]].dir is rejected
**Purpose:** A recursive source glob multiplies watcher events per ancestor
level, and the fault is latent — harmless until someone creates a nested
directory — so the pattern is refused at declaration rather than at expansion
**Input:** TOML with `[[source]] dir = "~/work/**"`
**Expected:** load fails with an error naming `*` as the single-level
alternative; `dir = "~/work/*"` still loads and expands normally
**Refs:** crc-Config.md, R3201, R3200

## Test: strategies honor `**` under the source-scoped context
**Purpose:** StrategyForFile matches through Matcher, so `**` finally does
something — the old `filepath.Match`-plus-basename-fallback made `**/*.md`
one-level-only while `*.md` worked at any depth
**Input:** strategies={"**/*.md": "markdown"}, sourceDir="/proj",
paths=["/proj/a.md", "/proj/docs/deep/b.md"]
**Expected:** both resolve to "markdown"; a no-slash pattern (`*.md`) still
resolves both, so the change is additive for existing configs
**Refs:** crc-Config.md, R3202, R3198

## Test: validatePattern accepts what the matcher accepts
**Purpose:** Validator and matcher agree on legality — doublestar syntax,
not `filepath.Match` syntax
**Input:** AddInclude with "**/*.{md,txt}"; then a malformed "[" pattern
**Expected:** the doublestar-legal pattern validates; the malformed one errors
**Refs:** crc-Config.md, R3203

## Test: rootless keys reach any depth
**Purpose:** `search_exclude` / `[schedule] filter_files` have no contextual
root, so a bare pattern means `**/X`, and a slash-bearing relative pattern
matches instead of silently matching nothing
**Input:** search_exclude=["*.jsonl", "specs/**"], candidate paths at several depths
**Expected:** both patterns match at any depth below any source
**Refs:** crc-Config.md, R3199, R3195

## Test: the ~/.ark allowlist agrees across its three copies
**Purpose:** R961, R962, R3278 — the spec states that `arkSourceIncludePatterns`, the commented `[[source]]` block in `install/ark.toml`, and the inventory in `source-monitoring.md` must stay in sync. A stated obligation with nothing enforcing it is how R961 drifted for months, still describing four bare globs while the constant held fourteen per-extension ones.
**Input:** the constant, parsed to a set; the quoted patterns inside install/ark.toml's commented include block, parsed to a set.
**Expected:** the sets are equal, reported per missing/extra entry in both directions. Verified to actually fail by deleting one entry from the template — a guard nobody has watched fail is not known to be awake.
**Refs:** crc-Config.md, specs/source-monitoring.md

## Test: the personal-patterns entry is present
**Purpose:** R3278 — singled out because its absence is silent. `ark patterns list` reads the directory rather than the index, so priming keeps working perfectly while search and recall find nothing, and no diagnostic reports the discrepancy.
**Input:** the constant.
**Expected:** contains `personal-patterns/**/*.md`.
**Refs:** crc-Config.md, specs/personal-patterns.md

## Test: the pty child's argv resolves through its three levels
**Purpose:** R3329, R3330, R3331 — `EffectiveChildArgv` is the only place the
resolution rule lives, so every branch of it is worth pinning. Cheap to test and
therefore not deferrable: the function is pure, so a zero-value `LuhmannConfig`
exercises it with no DB, server, or pty.
**Input:** a `LuhmannConfig` with, in turn: nothing set; `Model` set; `Model` set
plus an explicit parameter; `Command` set; `Command` set plus an explicit
parameter; `Command` set to an empty slice.
**Expected:** `claude --model opus` from the bare default; config's model when
only config is set; the parameter when both are; the override verbatim when
`Command` is set, with the model chain skipped; an **error** naming the rejected
model when a parameter meets an override; and fall-through to the default when
`Command` is `[]`, since an empty slice must not become an empty argv. Two
further properties: resolving with a parameter leaves `lc.Model` untouched (a
parameter never writes config, which is what makes a UI chooser safe), and
mutating the returned slice does not reach back into the loaded config.
**Refs:** crc-Config.md, R3329, R3330, R3331

## Test: the two exclude settings take built-in defaults
**Purpose:** an absent key means the default, for both settings (R3581, R3582, R3583)
**Input:** LoadConfig of an ark.toml with neither `search_exclude` nor `system_exclude`, from a temp db dir
**Expected:** `SearchExcludes()` is the tilde-expanded `~/.claude/projects/**`; `SystemExcludes()` is `<dir>/schedule/**`, the same directory `scheduleDirFor` gives the scheduler
**Refs:** crc-Config.md
**Code:** config_test.go
**Alarm:** 1
**Fire alarm:** return the raw field from `SearchExcludes()` (the pre-#165 behaviour, nil means no patterns); red names the missing default
**Inject:** config.go:Config.SearchExcludes
**Pulled:** 2026-10-25 — rang

## Test: a set list replaces the default and an explicit [] turns it off
**Purpose:** replace, never amend; empty is not absent (R3583)
**Input:** three configs: `search_exclude = ["~/notes/**"]`, `search_exclude = []`, `system_exclude = []`
**Expected:** the first yields only `~/notes/**` (no chat-log pattern added); the second and third yield empty lists, not the defaults
**Refs:** crc-Config.md
**Code:** config_test.go
**Alarm:** 2
**Fire alarm:** treat an empty slice like nil in the accessor (`len == 0` instead of `== nil`); red on the `[]` cases
**Inject:** config.go:Config.SearchExcludes, config.go:Config.SystemExcludes
**Pulled:** 2026-10-25 — rang

## Test: an explicit [] survives SaveConfig
**Purpose:** a config edit must not turn an explicitly disabled setting back on (R3583)
**Input:** load `search_exclude = []`, SaveConfig, reload
**Expected:** the saved file still carries `search_exclude = []`, and the reloaded accessor is empty
**Refs:** crc-Config.md
**Code:** config_test.go
**Alarm:** 3
**Fire alarm:** normalise an empty list to nil at the top of SaveConfig, which is what `omitempty` on a plain `[]string` did (changing the field type itself breaks the build, so it cannot ring); red, the saved file lost `search_exclude = []`
**Inject:** config.go:Config.SaveConfig
@alarm-hash: 7582b64e4f81dab4
**Pulled:** 2026-11-04 — rang — empty list normalised to nil in SaveConfig after savedSources (the merge rewrite of 2026-11-04): TestExplicitEmptyExcludeSurvivesSave red, "saved ark.toml lost the explicit empty list" and the reload got the default exclude; restored clean *Earlier —* 2026-11-04 — rang — empty list normalised to nil after allSources in SaveConfig: TestExplicitEmptyExcludeSurvivesSave red, "saved ark.toml lost the explicit empty list" and reloaded got the default exclude; restored clean *Earlier —* 2026-10-25 — rang

## Test: context_limit defaults to 80000
**Purpose:** R3743. The secretaries' recycle ceiling sits under Haiku 5.5's
100,000-token price step, where every rate, cache hits included, is five times
higher; a configured value still wins.
**Input:** a zero `LuhmannConfig`, then one with `ContextLimit` set to 120000.
**Expected:** 80000, then 120000.
**Refs:** crc-Config.md
**Code:** config_test.go
**Alarm:** 4
**Fire alarm:** put the old 150000 back as the default; red is "default
context_limit = 150000, want 80000".
**Inject:** config.go:EffectiveContextLimit
@alarm-hash: 3fd4a5d51c369813
**Pulled:** 2026-10-31 — rang: "default context_limit = 150000, want 80000", with the old default restored *Earlier —* 2026-10-31 — rang: "default context_limit = 150000, want 90000", with the old default restored
