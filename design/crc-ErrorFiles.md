# ErrorFiles
**Requirements:** R3710-3713, R3715, R3728-3732

The error entries in `~/.ark/errors/errors-N.md`: shared plain-markdown files,
one `@ark-error:` line per entry, entries separated by blank lines.
Subsystem-neutral: it parses, adds, removes and writes entries and knows
nothing about what an error means. Edited in place with simple-dom, so every
byte it does not model survives.

## Knows
- ErrorEntry: a `sdom.Compound` spliced over one entry line; its subsystem,
  date and rest are live `*sdom.Text` fields cut by a stencil
  (`errorEntryRe`). Value() is the whole tag value; Key() is subsystem + rest,
  the date left out, which is what matching compares. (R3711, R3729)
- ErrorFile: Path, the parsed `*sdom.Doc`, its entries in order, and the lines
  that start `@ark-error:` but do not fit the stencil (Unread). (R3729)
- ErrorStore: the directory, the files in N order, which are dirty, and
  `written`: each path's content as the store last wrote it. (R3731, R3732)
- errorFileCapacity: entries per file before a new one is started. (R3728)
- errorFileHeader: the short plain header a new file starts with; an emptied
  file is deleted only when it renders to just this. (R3710, R3728)

## Does
- ParseErrorFile(path, src): parse with the markdown base, then splice an
  ErrorEntry over every line at the start of a top-level text that matches the
  stencil, each in its own mutation window; a line in a code fence is body.
  (R3729)
- ErrorFile.Add(value): append the entry as a new line, a blank line before it,
  then read back: the file is parsed again and must hold one more entry with
  that value. (R3710, R3730)
- ErrorFile.Remove(entry): remove the entry and the newlines after it, then
  read back: one fewer entry with that value. (R3713, R3730)
- LoadErrorStore(dir): parse every `errors-N.md`, in N order; a missing
  directory is an empty store. (R3731)
- ErrorStore.Entries(), Has(prefix): every entry; whether any entry's value
  starts with prefix. (R3715)
- ErrorStore.Add(value): into the lowest-numbered file with fewer than
  errorFileCapacity entries, starting `errors-N.md` from errorFileHeader when
  all are full. (R3728)
- ErrorStore.Remove(entry): from whichever file holds it. (R3713)
- ErrorStore.Flush() []errorWrite: render each dirty file (a delete when it
  has no entries and nothing besides the header), record the content in
  written, clear dirty. (R3728, R3731)
- ErrorStore.Reload(path, content, exists) bool: when content equals written
  for path, nothing (the server's own write); else re-parse it into the store,
  or drop it when it no longer exists. Reports whether the store changed.
  (R3732)
- applyErrorWrites(writes): off the actor; each write goes to a temp file and
  is renamed into place, so a reader never sees half a file. (R3731)
- OwnedBy(value, subsystem): the value's first word is subsystem. (R3712)

## Collaborators
- simple-dom (`sdom`, `sdom/schema`): the markdown base, Split, Replace,
  Insert, Remove, the stencil builder.
- ScheduleErrors: the first owner; adds and removes its own entries. (R3713)
- CLI: cmdStatus prints LoadErrorStore(dir).Entries(). (R3715)

## Sequences
- seq-schedule-errors.md
