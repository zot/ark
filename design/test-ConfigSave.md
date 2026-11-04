# Test Design: ConfigSave
**Source:** crc-ConfigFile.md

## Test: a save that changes nothing changes no byte
**Purpose:** a file with comments, blank lines, odd spacing, a commented-out key, a multi-line array and an unknown key is saved back byte for byte when the config is the one it loads to (R3825, R3826, R3828)
**Input:** a hand-written ark.toml in a temp dir; LoadConfig; SaveConfig to the same path
**Expected:** the file's bytes are identical
**Refs:** crc-ConfigFile.md, R3825, R3826, R3828
**Code:** configfile_test.go
**Alarm:** 1
**Fire alarm:** rewrite every value whether or not it changed (drop the sameTOMLValue check in mergeTOML); the multi-line `default_include` becomes the encoder's one-line form and red is a lost line `"*.md",  # notes`
**Inject:** configfile.go:mergeTOML
@alarm-hash: 26ce88c149967130
**Pulled:** 2026-11-04 — rang — every value rewritten (sameTOMLValue check dropped): TestSaveKeepsUnchangedBytes red, first save lost the line `default_include = [` (the multi-line array became one line); restored clean

## Test: a changed value rewrites only that value
**Purpose:** one key changed keeps its key, spacing and trailing comment, and nothing else moves (R3826)
**Input:** the hand-written file; LoadConfig; change one top-level value and one inside a `[[source]]`; SaveConfig
**Expected:** the new file equals the old with exactly those two value spans replaced
**Refs:** crc-ConfigFile.md, R3826
**Code:** configfile_test.go
**Alarm:** 2
**Fire alarm:** let a value's span run to the end of its line, over a trailing comment (stop trimming comment bytes in parseTOMLLine); red is `# I want dotfiles` gone from the rewritten line
**Inject:** configfile.go:parseTOMLLine
@alarm-hash: bf3639f8101b2024
**Pulled:** 2026-11-04 — rang — value span run over the trailing comment in parseTOMLLine: TestSaveRewritesOnlyChangedValues red, the rewritten dotfiles line lost `# I want dotfiles`; restored clean

## Test: keys and sources come and go in place
**Purpose:** a key turned on is added after its table's last key with its siblings' indent; a key turned off is removed; a source added lands after the last source; a source removed takes its header and keys and leaves its comment (R3827, R3829, R3830)
**Input:** the hand-written file; LoadConfig; set a new key, clear one, AddSource, RemoveSource; SaveConfig
**Expected:** the expected text, compared whole
**Refs:** crc-ConfigFile.md, R3827, R3829, R3830
**Code:** configfile_test.go
**Alarm:** 3
**Fire alarm:** never remove a table the config no longer holds (drop mergeTOML's last loop); red is `[strategies]` and the removed source still in the file
**Inject:** configfile.go:mergeTOML
@alarm-hash: 26ce88c149967130
**Pulled:** 2026-11-04 — rang, through the save check rather than the named assertion — unmatched tables never removed (mergeTOML last loop off): TestSaveAddsAndRemovesInPlace red at SaveConfig, `not saved: the merged file would not hold the config: "[strategies]" where "[[source]]" belongs`; restored clean

## Test: sources are matched by dir, not position
**Purpose:** removing the first of several sources must not rewrite the others' bodies into each other's places (R3829)
**Input:** three sources, each with a comment and a distinct include; RemoveSource on the first; SaveConfig
**Expected:** the second and third entries' lines are byte-identical to before, comments included
**Refs:** crc-ConfigFile.md, R3829
**Code:** configfile_test.go
**Alarm:** 4
**Fire alarm:** match every repeated entry by position (identityValue returns ""); removing the first source then rewrites the second and third into the first two slots, and red is the second's tight-spacing line missing
**Inject:** configfile.go:tomlDoc.identityValue
@alarm-hash: ecebf676cb83ed6d
**Pulled:** 2026-11-04 — rang — identityValue returns "" (position matching): TestSaveMatchesSourcesByDir red, the second and third sources missing from their comment-headed places; restored clean

## Test: the built-in sources are not written
**Purpose:** O254: a save leaves out the sources EnsureArkSource and EnsureLuhmannSource added, and keeps one the file already named (R3831)
**Input:** a file with one ordinary source; LoadConfig with a db path; both Ensure calls; SaveConfig. Then a file that already names the ark home; the same
**Expected:** the first file gains no source; the second keeps its ark-home entry
**Refs:** crc-Config.md, R3831
**Code:** configfile_test.go
**Alarm:** 5
**Fire alarm:** write every source again (savedSources returns allSources()), which is O254 itself; red is 5 sources written, want 3
**Inject:** config.go:Config.savedSources
@alarm-hash: e5038c51999be90a
**Pulled:** 2026-11-04 — rang — savedSources returns every source (O254 restored): TestSaveLeavesBuiltinSourcesOut red, "5 sources written, want 3" and "the ark home was written"; restored clean

## Test: a save the merge cannot place is refused
**Purpose:** when the merged text would not decode to the config, the save fails naming the line and the file is untouched (R3832)
**Input:** verifySave given a merged text that differs from the desired one in one key
**Expected:** an error naming that key's line
**Refs:** crc-ConfigFile.md, R3832
**Code:** configfile_test.go
**Alarm:** 6
**Fire alarm:** make verifySave accept anything (return nil first); red is a nil error where one naming auto_compact belongs
**Inject:** configfile.go:verifySave
@alarm-hash: d8d77be4efed6014
**Pulled:** 2026-11-04 — rang — verifySave returns nil first: TestVerifySaveRefusesAMismatch red, err = <nil>, want one naming auto_compact; restored clean

## Test: a save into a new file writes the encoding
**Purpose:** with no ark.toml, SaveConfig writes the encoded config, and no temp file is left behind (R3824, R3833)
**Input:** a temp dir with no file; SaveConfig
**Expected:** the file decodes to the config; the directory holds only ark.toml
**Refs:** crc-ConfigFile.md, R3824, R3833
**Code:** configfile_test.go
**Alarm:** 7
**Fire alarm:** copy the temp file's bytes to the target and leave the temp file instead of renaming it; red is the directory holding the `.ark.toml.save-*` file beside ark.toml
**Inject:** configfile.go:writeConfigAtomic
@alarm-hash: 933ff96b3c1e82ae
**Pulled:** 2026-11-04 — rang — rename replaced by a copy that leaves the temp file: TestSaveNewFile red, the directory holds `.ark.toml.save-<n>` beside ark.toml; restored clean

## Test: a key added after an unterminated last line
**Purpose:** a file whose last line has no newline gets the added key on a line of its own, not joined to that last line (R3827). Found by injecting past the alarm list: nothing objected when lineStartAt was disabled
**Input:** an ark.toml of one line, `dotfiles = true # no newline`, with no final newline; LoadConfig; set auto_compact; SaveConfig
**Expected:** the save succeeds, the first line is kept whole, and `auto_compact = true` is a line of its own
**Refs:** crc-ConfigFile.md, R3827
**Code:** configfile_test.go
**Alarm:** 8
**Fire alarm:** never prefix a newline (lineStartAt returns ""); the first inserted key joins the comment (`# no newlineabout_centroid_threshold = 0.3`) and red is the first line not kept whole. The save's own check does not object, because loading fills that key's default back in: a key holding its default can vanish into a comment without the check seeing it, which is why this test exists
**Inject:** configfile.go:lineStartAt
@alarm-hash: d9b6d4c3bee44744
**Pulled:** 2026-11-04 — rang — lineStartAt returns "": TestSaveAfterAnUnterminatedLastLine red, first line `dotfiles = true # no newlineabout_centroid_threshold = 0.3`; restored clean. Found by injecting past the list: before this test existed the same injection left the suite green
