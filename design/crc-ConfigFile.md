# ConfigFile
**Requirements:** R3824, R3825, R3826, R3827, R3828, R3829, R3830, R3832, R3833

The ark.toml text as a person wrote it, modelled only as far as a save needs to
edit it, so that a save rewrites the values that changed and re-emits every
other byte untouched (`configfile.go`).

## Knows
- tomlLang: a simple-dom BracketLang for TOML: `#` comments, the four string
  forms (`"""` and `'''` before `"` and `'`), `[ ]` and `{ }`. simple-dom's
  BracketParser over it is the lossless parse: it says which bytes sit inside a
  string, comment, array or inline table, which no line scan can.
- tomlDoc: the source, its logical lines (split only at newlines outside every
  group, so a multi-line array is one line), and its tables in order.
- tomlTable: the header line (none for the root), the header path, whether it is
  a repeated entry, its keys, its byte extent (header through last key line),
  and its identity: the path, with a repeated entry named by its `dir` (a
  `[[source]]`, tilde-expanded and disk-spelled as LoadConfig does), its `name`
  (a `[[chunker]]`), or its position among siblings; a sub-table's identity
  hangs from the latest entry of the repeated table its path begins with (R3829).
- tomlKey: the key's path, its logical line's span, its value's span, and its
  indent.

## Does
- parseTOML(src): the parse above. A dotted key is a key whose path has several
  parts; nothing else is special-cased.
- mergeTOML(existing, desired, undecoded): the edits that turn the existing text
  into one holding the desired document, as spans of the existing text:
  - per desired table matched by identity: an unchanged value (equal once
    decoded, strings tilde-expanded) is left; a changed one has its value span
    replaced (R3826); a missing key is a new line after the table's last key,
    indented like its first (R3827).
  - existing keys and tables absent from the desired document are removed,
    lines or header-through-last-key, unless TOML reports them undecoded
    (R3827, R3828, R3830).
  - a new table goes after the extent of the last existing table of its kind,
    or at the end; new sub-tables follow their entry (R3830).
  - comments, blank lines and every other byte are outside every span (R3825).
- splice(src, edits): applies the spans, insertions at one point in document
  order.
- verifySave(merged, desired): parses both the way LoadConfig does and compares
  their encodings; the first differing line is the error (R3832).
- writeAtomic(path, text): a sibling temp file, synced, renamed over (R3833).

## Collaborators
- Config: SaveConfig calls the merge; LoadConfig's parse and path normalization
  are what verifySave compares through.
- simple-dom (`sdom`): the bracket parser.

## Sequences
- none: one call chain, SaveConfig → parseTOML ×2 → mergeTOML → splice →
  verifySave → writeAtomic.
