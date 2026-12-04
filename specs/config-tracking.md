# Config Tracking

The database stores a copy of the full configuration so it can detect
changes, recover from accidental config corruption, and prevent silent
index staleness.

## I Records: Config Storage

Each config field gets its own index I record (`I[name] → value`),
following the same pattern as microfts2. Scalar fields store their
string representation; compound fields store JSON. Operational
non-config state (e.g. `next_tvid` counter) also lives in I records.

The known-name set, encoding per field, and schema markers
(`ec_version`, etc.) are listed in
[record-formats.md](record-formats.md) (Configuration Records section).

### Lifecycle

**Init:** Write all config fields from ark.toml to I records.

**Open:** Read I records and diff against loaded ark.toml. Classify
changes (see Change Classification below). Update I records for
benign changes.

**Config mutation** (`ark config add-source`, etc.): The existing
flow writes ark.toml. On next Open or watcher reload, the diff
detects the change and updates I records.

**Rebuild:** Clear all I records (and E records), write fresh config.
This is the hard reset.

## E: Records: Error Conditions

E: records hold persistent error or warning conditions surfaced in
`ark status`. They survive restarts and are cleared when the
condition resolves — either by config changing back, by
`ark rebuild`, or by manual `ark config` commands that fix the issue.

Record key/value layout and the disambiguating colon prefix: see
[record-formats.md](record-formats.md) (E: section). Known
condition names (`model_mismatch`, `index_stale`,
`config_catastrophe`, `source_activation`, `config_parse`) are also
listed there.

### Every condition is re-derived, never dismissed

A condition may only be recorded if it can be **re-derived from durable
state that witnesses it**. Each config load recomputes the conditions it
owns and reconciles the records to the answer: present conditions are
written, absent ones deleted. A record therefore cannot outlive the problem
it describes, and no condition ever needs dismissing. `source_activation`
works this way (see [bible-chunker.md](bible-chunker.md)): fix the source, reload, and the
record is gone. So does `config_parse`, witnessed by ark.toml itself:
fix the file and the next load deletes it.

The witness has to be chosen with care, because the obvious one is usually
wrong. Comparing the loaded config against the stored I records compares
*intent to intent*, and a condition like `index_stale` is a fact about a
built artifact rather than about either config. Accepting the change
updates the stored record, the comparison goes quiet, and the index is
still wrong-shape. So a condition that describes damage to an artifact must
be witnessed by a stamp on that artifact. The index carries the
shape-determining config it was built under, and staleness is that stamp
disagreeing with the live config. Only a rebuild rewrites the stamp, which
is exactly the operation that repairs the damage.

Where a witness exists, prefer healing to reporting. The `ec_version`
marker is the model: EC records carry the schema version they were written
under, and a mismatch at startup drops and regenerates them without ever
surfacing a condition to anyone. An error condition is what is left over
when the repair needs a human.

Two consequences. Clearing is not a user-facing operation, so `--force`
has no business clearing records; its job is accepting config changes. And
a condition nothing can produce is not a condition: a declared name with no
writer is either unimplemented or obsolete, and must be built or retired
rather than documented as though it occurs.

**This rule is not yet universally honored.** `source_activation` follows
it; the conditions that do not are each recorded as a **conformance gap**
in [design/design.md](../design/design.md), which is where to look for what remains rather than
here. Deviations belong in the gap list because that list is queryable and
gets closed; a conformance inventory written into spec prose drifts out of
date silently and cannot be found by anything.

## Change Classification

When the loaded config differs from the stored I records, classify
each changed field (two options):

### Defer (option 1): loud error, ignore change, defer to restart

- `case_insensitive` — FTS index built with different setting
- `aliases` — FTS trigrams computed differently (not currently in
  Config, but would be if added)
- `chunkers` — chunks for affected strategies are wrong
- All sources gone — likely accidental config wipe

At startup, these changes cause `ark serve` to error out — the user
must fix ark.toml, run `ark rebuild`, or pass `--force`.

At runtime (watcher reload), these changes write an E record, log a
loud warning, and do NOT update the I records for the changed fields.
The stored config remains authoritative. The E record ensures the
next startup will gate on the problem.

### Fix-minimal (option 2): loud error, small targeted fix

- `tag_model` — delete all embedding records (T vectors, EV records),
  update the I record to the new model. Embeddings regenerate on next
  reconcile. Brief delay, no stale data.

### Benign: update silently

- `sources` add/remove — scan/reconcile handles it
- `global_include` / `global_exclude` — next scan handles it
- `dotfiles` — next scan handles it
- `system_exclude` — serve-time only, no index impact
- `search_exclude` — no re-index, but it gates the embedding pass
  ([chunk-embeddings.md](chunk-embeddings.md)): a file it stops covering
  is embedded by the next pass, and vectors already stored for a file it
  starts covering stay
- `session_ttl` — runtime only
- `schedule` — runtime only
- `strategies` map — next scan assigns strategies
- `embed_cmd` / `query_cmd` — runtime only

Benign changes update the I records immediately and proceed normally.

## Startup Behavior

On `ark serve` startup:

1. Load ark.toml → Config
2. Read I records → stored config
3. Diff each field
4. If any E records exist from prior run, check if condition resolved
5. If deferred changes or unresolved E records detected: error out,
   print diagnostic showing stored vs current config for the affected
   fields, suggest `ark rebuild` or `--force`
6. `--force` on startup: clear E records, accept current config,
   update all I records, apply fix-minimal where applicable. The user
   is saying "I know what I'm doing."
7. If fix-minimal changes detected: apply fix, update I records, warn
8. Benign changes: update I records, proceed

## Runtime Behavior (Watcher Reload)

The watcher already reloads ark.toml on file change. After reload:

1. Diff new config against I records
2. Deferred changes: write E record, log error, keep running with
   stored config for those fields
3. Fix-minimal changes: apply fix, update I records, log warning
4. Benign changes: update I records, proceed

## Announcing a config change

Anything that keeps its own copy of the configuration, such as the ark
app's source list, has to learn when the running config changes. A
watcher reload after a hand edit, a CLI mutation (`config add-source`
and the rest), and the schedule-suppress reload all change it while the
app sits idle, and before this the app showed the new state only after
a restart.

So the server announces every installed config on ark's own pub/sub
plane rather than through a UI call: it rewrites the tmp:// document
`tmp://ark/config.md` with one line, `@config-changed: N`, where N
counts the configs this server has installed. The document is replaced,
not appended, so each change fires exactly one new tag value to
subscribers. Any subscriber can listen with a file filter on that path:
the ark app, `ark subscribe`, a monitor, a test.

The announcement carries no content beyond the count. A listener re-reads
the config (`ark config`, or `GET /config`) when it fires. The count
starts again with each server, and one user action can announce more than
once (schedule-suppress writes ark.toml and reloads, and the watcher then
reloads the same file again), so a listener treats the value only as
"changed since you last looked".

Only a running server announces. A CLI process with no server installs
configs too, but nobody can be subscribed to it.

## Status Display

`ark status` shows E record conditions after the normal output:

```
warnings:
  model_mismatch: tag_model changed from "nomic-v1.5" to "bge-small"
    embeddings may be stale — run "ark rebuild" to regenerate
  index_stale: case_insensitive changed
    FTS index was built case-sensitive — run "ark rebuild" to reindex
```

When no E records exist, nothing extra is printed.

The warnings travel in the status **response**, so a status answered by
a running server carries the same warnings a local one does. They used
to be read from the index in whatever local open `ark status` happened
to make, which meant the plain proxied form printed none at all —
a condition serious enough to warrant a warning was invisible in exactly
the state ark normally runs in.

## An ark.toml that does not load

A malformed ark.toml is an error, never a reason to use defaults. A
command that quietly carried on with something else would show the
user the wrong data with no hint why.

Every CLI execution checks ark.toml before it runs its command. If the
file exists and does not load, the command prints the error, names the
repair (fix the file, or run `ark config recover`), and exits
non-zero. A missing ark.toml is not an error: a fresh install has none.

Four exemptions, so a user who has broken the file can still fix it and
get ark back:

- help, at any level;
- `ark stop`;
- `ark status`, which reports the error as a `config_parse` warning. With
  a server running it prints the server's status too, since the server
  keeps its last good config. With none it cannot read the index, which
  needs the config to open, so it says so and exits non-zero;
- `ark config recover`.

`ark patterns` uses its default collection only when ark.toml is
missing. Any other failure to load the file is an error.

A running server rereads ark.toml when its file watcher sees an edit, and
when a command rewrites the file for it. If that reread fails, the server
keeps running on its last good config and records a `config_parse`
condition: the error, when it happened, and that the server is still on
the last config that loaded. Fixing the file is the repair, since the
watcher rereads it. The witness is the file itself, so every successful
load of ark.toml deletes the record: server startup, a reread, or a CLI
command that opens the index without a server.

While a server is running, `ark status` shows the server's `config_parse`
record in preference to its own check, because the server's says what is
true of the running config. The CLI's check fills in only when the server
has not recorded one, for instance in the moment before its watcher
rereads the file.

## Recovery

`ark rebuild` is the universal fix: it deletes the database, re-runs
init (which writes fresh I records from ark.toml), then re-scans and
re-indexes everything. All E records are gone because the database
was recreated.

If ark.toml is corrupted or missing, `ark config recover` reads the
stored config from the I records and writes it to ark.toml. This is the
disaster recovery path, so it reads the I records without loading
ark.toml: opening the full database needs the config, and that is the
one thing a recovery cannot assume. An existing ark.toml that does not
load is renamed to `ark.toml.broken` first, and recover says where it
went, so the user's edit survives for them to merge back. Like the
other exclusive-access commands it refuses while a server is running.
