# Saving ark.toml

Language: Go. Part of ark's config layer (`config.go`).

`ark.toml` belongs to the person as much as to ark. They write comments in
it, comment keys out to try something, and order and space it as they like.
ark also writes it: `ark config` subcommands, adding or removing a source,
the server's config changes, and the answer to the emptied-source dialog all
save the config through one function, `Config.SaveConfig`. A save must never
cost the person what they wrote.

So a save changes only what changed. Every byte ark does not need to touch,
comments and blank lines included, is written back exactly as it was read.

## What a save does

`SaveConfig(path)` keeps its signature: callers hand it the whole config they
want on disk, as they always have. What happens next depends on the file.

1. **No file yet.** The config is encoded as TOML and written, as before.
2. **A file exists.** The config is encoded, and the encoded document is
   merged into the file's text:
   - **A key whose value is unchanged** keeps its bytes as they are: its
     formatting, its quoting, a comment after it on the same line.
   - **A key whose value changed** has only its value rewritten. The key, the
     spacing around `=`, and a trailing comment on its line stay.
   - **A key the config now holds that the file does not** is added as a new
     line after the last key of its table, indented like the table's other
     keys.
   - **A key the file holds that the config no longer does** is removed, with
     any continuation lines of its value. This is how a setting turned off
     goes away (most keys are omitted when they hold their default).
   - **A key ark does not know** (one that does not decode into the config,
     such as a misspelling or a key from a newer ark) is left alone.
   - **Comments, blank lines and commented-out keys** are never touched.
3. **Tables are matched, then merged the same way.** A table is matched by its
   name. Entries of a repeated table are matched by what identifies them: a
   `[[source]]` by its `dir`, a `[[chunker]]` by its `name`, and any other
   repeated table by its position among its siblings. A sub-table such as
   `[source.strategies]` belongs to the entry above it.
   - **A new table or entry** is added after the last one of its kind, or at
     the end of the file if there is none.
   - **A table or entry the config no longer holds** is removed from its
     header through its last key. Comments and blank lines around it stay,
     because nothing says whom they describe.
4. **The built-in sources are not written.** ark adds its own home and the
   Luhmann session's project directory to the sources at load, in memory.
   A save leaves them out, so a person's file never freezes the built-in
   include list as it stood on the day of some unrelated save. A built-in
   source that the file already names is the person's entry and is kept.
5. **The result is checked before it is written.** The merged text is decoded
   and compared with the config being saved. If they differ (the file uses a
   form the merge does not edit, such as dotted keys or an inline table that
   must change), the save fails with an error naming the first key that
   differs, and the file is left exactly as it was.
6. **The write is atomic.** The new text goes to a sibling file which is then
   renamed over `ark.toml`, so a crash during a save leaves either the old file
   or the new one, never half of one.

## What a save does not do

It does not reorder, reformat or re-indent anything it did not change, and it
does not normalize the file. A file ark wrote years ago and a file a person
wrote by hand are both saved by touching only the changed keys.

It does not keep a comment attached to a key or table it removes, since a
comment's subject is not knowable. Such a comment stays where it was.
