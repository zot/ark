# Filename case

Language: Go. Environment: the ark server and CLI, on every platform; the
behaviour below is active on Windows and a no-op elsewhere. It covers how ark
reads Windows paths: their case, their drive letters, and the `PATH` list.

Windows filesystems are case-insensitive: `Casey.md`, `CASEY.md` and
`casey.MD` name one file. Ark keeps one name per file (see the Path identity
theme in [index.md](index.md)), and without care a case-insensitive filesystem
gives a file several. Measured 2026-10-26: renaming `Casey.md` to `CASEY.md`
left the file indexed under both names, both came back from search, and no
refresh or scan dropped the old one, because a stat of the old spelling still
succeeds.

## One spelling: the one on disk

On Windows, every path arriving from outside is rewritten to its **on-disk
spelling** before ark uses it: each component takes the case the filesystem
stores for it. This happens at the same places link resolution happens
([symlinks.md](symlinks.md)), so a CLI argument, an `@ext` target, a content
URL and the wildcard-free prefix of a search filter all arrive spelled the
way the disk spells them. Watcher events and each `[[source]].dir` are
rewritten too: those do not pass through link resolution, and everything a
scan or watch produces descends from them.

The rewrite stops at the first component that does not exist, and at the
first component holding a glob character (`*`, `?`, `[`), keeping the rest as
written. A missing path stays what it was, so it is reported as not found in
the usual way, and a glob is never mistaken for the file it happens to match
first.

Because every path inside ark is then spelled one way, ark's own path-keyed
state (records keyed by path, in-memory path sets, source-root matching,
the link table) needs no case handling of its own.

The cost is one filesystem lookup per path component at entry, on Windows
only. Elsewhere the rewrite returns the path unchanged.

## A respelled path is a gone path

A path is live only if it exists **under that spelling**. On a
case-insensitive filesystem a stat of the old spelling of a renamed file still
succeeds, so the usual existence test would keep the old name forever. So an
unresolved-file record or a recorded directory link whose stored spelling no
longer matches the disk is treated exactly as if its file had vanished, and
dropped the same way.

## The index folds what it keys on

A database ark creates on Windows sets microfts2's case-insensitive filenames
option (microfts2 [specs/filename-case.md](filename-case.md), Bill, 2026-10-26). microfts2 then
keys each file on its path uppercased and keeps the spelling as given, so a
case-only rename reaches the same file record, keeping its chunks, tags and
embeddings, and updates its spelling (the last spelling written wins). With
the on-disk rewrite, the spelling written is always the current one, so an
event for the old name cannot restore it.

A case-only rename changes neither a file's content nor its modification time,
so ark's skip for unchanged content would never reach the index to respell it.
That skip therefore also requires the stored spelling to match: a file whose
spelling changed is re-indexed, which stores the new spelling and keeps the
ids of its unchanged chunks. Measured 2026-10-26: without this the rename left
one entry, still under the old spelling.

A refresh of a stale file starts from the path the index stored, so that path
is spelled as the disk spells it before the refresh begins. Otherwise a renamed
file that was also re-saved would refresh, and stay, under its old name.

The option is fixed when the database is created. A Windows index created
before it keeps the old behaviour until it is rebuilt.

## Drive letters

On Windows an absolute path may start with a drive: a single letter, a colon,
and a separator (`C:\`, `C:/`). That colon is part of the path, and ark has
several grammars that split at a colon: an `@ext` target and its anchor
([at-ext-parsing.md](at-ext-parsing.md)), a `path:range` locator, and others.
So each of them skips a drive at the start of the path before looking for its
own colon (Bill, 2026-10-26). The shape is fixed and positional, so one
definition serves every site: at offset 0, a letter, `:`, then `\` or `/`.

- A split at the **first** colon (the `@ext` target/anchor split) searches
  after the drive.
- A split at the **last** colon (a `path:range` locator) counts only a colon
  after the drive. Without this, a path with no range, `C:\x.md`, has exactly
  one colon, the drive's, and splits into the path `C` and the range `\x.md`.
- A content URL keeps the drive behind a slash, `/content/C:/Users/me/x.md`,
  and the route drops that slash (the URL form is
  [content-fetching.md](content-fetching.md)'s). Found by Bill 2026-10-27 in
  the desktop run: every builder glued the prefix onto the path, giving
  `/contentC:/…`, which no route matches, so search result links and content
  previews failed. The content-view tests had built their URLs the same way
  and called the handler directly, which is why they passed. A URL with the
  drive left out (`/content/Users/…`) does resolve, against the current
  drive, and would miss a source on another one.
- An `@ext` mirror's directory name, the source path turned into a slug,
  drops the drive's colon, which a Windows filename cannot hold:
  `C:\Users\me\notes` becomes `C-Users-me-notes`. Found 2026-10-26, one step
  past the target split: every Windows mirror write failed on the name.

The rule is active on Windows only. Elsewhere `C:/x` is an ordinary relative
path and is read exactly as before. Measured 2026-10-26: before this, every
absolute `@ext` target on Windows resolved the path `C` and routed nothing,
and the content view rejected every file.

A file's text encoding is a separate question, not a path one: a UTF-16
file, which Windows PowerShell 5 writes by default, is covered by
[file-encoding.md](file-encoding.md).

## The PATH list

ark puts its home directory into `PATH` so its companion programs are found
ahead of the system's. The list is split and joined with the platform's own
separator: `:` on Unix, `;` on Windows. Splitting a Windows `PATH` at `:` would
break it at every drive letter.

