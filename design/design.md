# Ark Design

Orchestration layer over microfts2 (trigram) and the Librarian/EC
embedding pipeline (vector). Digital zettelkasten with hybrid search.

## Intent

Ark coordinates two search engines (trigram + vector) through a single
interface. Files on disk are the source of truth; the database is just
an index. The CLI and HTTP API expose identical operations. A
long-running server keeps the embedding model warm; the CLI proxies to
it or falls back to cold-start.

V2 adds model-free recall: chunk/file content retrieval (JSONL), @tag
tracking with vocabulary, and JSONL chunking for conversation logs.
Tags + FTS give fully functional recall on any hardware.

The managed pty session lets `ark serve` host a Claude Code session in a pty
(the Luhmann orchestrator first): it holds the pty master, runs `claude` as a
child, and fans the byte stream out to any number of attached clients (a CLI
client over the unix socket, a browser over a `GET /luhmann/pty` websocket),
while `launch` confirms the session came up through content-free
signals and `stop` tears it down cleanly. See specs/managed-pty.md.

## Cross-cutting Concerns

### DB Concurrency (Closure Actor)
All DB operations are serialized through a closure actor (ChanSvc)
on `ark.DB`. Three concurrent accessors — watcher goroutine, HTTP
handler goroutines, Lua/UI goroutine — send closures to the actor
instead of calling DB methods directly. bbolt handles its own
concurrency via MVCC; the actor protects the Go-side caches above
it (pathCache, pathToID, frecordCache). Watcher mutations use
fire-and-forget (Svc). HTTP/CLI operations use synchronous calls
(SvcSync). The former reconcileLoop merges into the actor.
Call direction is always session → DB, never the reverse.

**Delivery is ordered per posting goroutine** (R3344), across both post
kinds, which is what makes "post the follow-up behind the message"
a valid substitute for synchronizing against it. Two things hold that
up: the post is a direct send on the calling goroutine, and the actor's
loop goroutine never runs a caller's closure — each runs in its own
goroutine and posts back on completion. This was not true before
2026-07-31: the post spawned a goroutine to send, so two posts raced.
Fire-and-forget from inside a running closure is safe; synchronous is
not, and still deadlocks (R3349).

**Read/Write Separation:** Reads execute directly in the actor and
return immediately (bbolt MVCC provides consistent snapshots). Writes
are queued and processed one at a time in a goroutine: Copy() creates
a cache-less DB copy, the goroutine indexes off the actor, then sends
a reconcile closure back. The actor invalidates caches, commits, and
dequeues the next write. Config files (ark.toml) bypass the queue and
index synchronously in the actor. See seq-write-actor.md.

### Actor-Resident I/O — Baton and Sewing

Two named patterns sit on top of the closure actor above, and the pty output path
(crc-PtyHost.md, seq-pty-attach.md#1.3, R3333–R3343) is where both appear at
once. Naming them here rather than only describing the mechanism is deliberate:
the shape recurs wherever an actor has to own state that streaming I/O touches,
and a reader who has the two words recognises the whole design from them.

**Baton — an object with exactly one holder, by construction.** A baton is a
*thing* that moves between actors and goroutines, never a shared one. The pty
read buffer is the canonical instance: one allocation serves a hosted session for
its whole life, and it is handed read goroutine → actor → successor goroutine,
with each holder terminating as it passes the baton on. Being the goroutine that
exists and holding the buffer are the same fact, so ownership needs no lock, no
atomic, and above all no comment asserting it. That last part is the reason the
pattern earns its place: the bug it replaces (O185) was a comment claiming sole
ownership that had quietly stopped being true, and the reasoning behind it was
spread across four functions where nothing broke when it went stale.

**Sewing — serialized control passed between actors as posted continuations.**
The rule is *post, don't call*. Control enters an actor as a closure, does the
part of the work that belongs to that actor's state, and posts the next step
onward, so at no instant does an operation hold two things and there is no lock
ordering to get wrong. The pty write cycle is one loop of it: actor → write
goroutine (the blocking transport write, off the actor) → actor, with the
continuation clearing the writing flag or spawning the next write. The specific
deadlock this avoids is calling synchronously from inside one actor into another,
which is exactly what `finalizeLocked` exists to prevent on the EOF path.

**They are orthogonal and here they compose.** Sewing can carry nothing (control
threading through state that is already actor-resident); a baton can move with no
sewing at all (independent objects migrating between subsystems). On this path
they travel together in both directions — the read buffer rides the closure into
the actor, and the emptied write buffer rides the continuation back out. Neither
requires the other; recognising which one is doing the work is what keeps the
reasoning straight.

**Actor Queue Ordering is the individual stitch.** When something must happen
after a message is delivered, post it behind that message rather than
synchronizing against it. The successor read is spawned from inside the closure
that finished with the buffer, so "the buffer is free again" is expressed by
queue position instead of by a flag anyone could read at the wrong moment.

### Index Lifecycle
microfts2 owns the `*bbolt.DB`. Ark opens microfts2 first
(which opens the database), then opens its own `ark` bucket; the Store
and the Librarian (EC chunk embeddings) share that `*bbolt.DB` (R1910).
The `ark` bucket lives alongside microfts2's `fts` bucket in the same
file — no separate vector bucket (R2975). Closing follows reverse order.

### File Identity
microfts2 allocates fileids and is the single source of truth for
path→fileid mapping. The ark bucket references files by fileid;
chunk embeddings (EC records) are keyed by chunkid (R1914).

### Pattern Matching
Doublestar glob patterns (`github.com/bmatcuk/doublestar/v4`) with
ark-level semantic modifiers: trailing `/` for directory-only, no
trailing `/` for file-only. Unanchored patterns match at any depth
(prepend `**/`). Dotfile filtering is a post-match check. Used
throughout: source config, CLI remedy commands, scan classification,
strategy mapping.

### Error Reporting
Config errors (identical include/exclude) are reported on every
operation until resolved. Unresolved files are persisted and surfaced
through status and listing commands; a file found missing is removed
from the index at reconcile (R3803).

### Tag Tracking
@tags (format: `@word:`) are extracted from file content during
add and refresh. Stored in the ark bucket with T (global count)
and F (per-file count) prefix keys. Tag names are the portion between
@ and :, stored lowercase. The tag vocabulary file (`~/.ark/tags.md`)
documents definitions using `@tag: name -- description` format.

### Tag Source Parity (R2344)
Tags reach the index from three sources: **inline** (T/F/V records in
the index, extracted from chunk text), **ext-routed virtual** (ExtMap entries
written by `@ext:` directives, originating in inline files via X records
or in tmp:// documents via overlay routings — both merge into the same
in-memory maps), and **tmp:// overlay** (TmpTagStore mirror of T/F/V
semantics for tmp:// content). A read API that enumerates tag names, tag
values, tag counts, or per-target tag sets unions all three. The only
exception is tag definitions (D records), which are structurally inline-
only — virtual and overlay tags have no defining text. Explicitly inline-
only read APIs (e.g. `Store.TagsForChunk`) name themselves as such and a
parallel all-sources variant (e.g. `Store.AllTagsForChunk`) exists for
the canonical union. Referenced from [crc-Store.md](crc-Store.md), [crc-ExtMap.md](crc-ExtMap.md),
and [crc-TmpTagStore.md](crc-TmpTagStore.md).

### Chunk/File Retrieval
Search results can include content via `--chunks` (JSONL per chunk)
or `--files` (JSONL per file, deduplicated). This enables the
permission end-run: indexed content emitted without per-file prompts.
Content is read from disk at query time using offsets from microfts2.

### Stale Chunks (R3571-R3575)
A chunk the file's current chunker no longer produces comes back from
microfts2 `GetChunks` with `Missing` set: range and index kept, `Content`
empty, stored `Attrs` still attached. Ark ignores those Attrs as well as
the text. The check costs nothing only where a caller already re-chunks the
file, so it is made there and nowhere else:
- **Read as absent** (R3571): `DB.chunkContent` (UUID anchor filter) answers
  not-found; the ext string/regex anchor walk, `ChunkStats`,
  `SuggestExtLocator` (a missing target is an error naming the stale file)
  and `chunkForVerse` skip it; `ChunkAttrs` returns nil; the search PDF
  attrs fill sets none.
- **Shown as the placeholder** (R3572, R3574): `StaleChunkPlaceholder(path)`
  is the one text. The content view's chunk loops, the single-chunk view
  (which checks `DB.ChunkMissing` before refusing the range as no chunk, R3935),
  and `ark chunks --wrap` use it; `ark chunks` JSONL carries microfts2's
  `"missing": true`, its attrs cleared by `FetchChunkContent`. `renderPdfChunksByPage` instead skips a missing
  chunk: no overlay, since its rects are stale and the page shows the file.
- **Dropped** (R3573): `Searcher.FillChunksUsing` and Recall's result build
  (when content is requested) drop a hit whose `ChunkText` is unavailable.
- **Not embedded** (R3575): `BatchEmbedChunks` skips and counts it, with no
  EC record, so it is re-queued until the file is re-chunked.

What only the index holds (V records, EC vectors, trigram postings) is not
checked; those clear when the file is re-chunked.

### Embedded UI Engine
Frictionless runs in-process via the `flib` facade package
(`github.com/zot/frictionless/flib`), which wraps the ui-engine.
`cfg.Server.Dir` points to `~/.ark/`, where UI assets (html/, lua/,
viewdefs/, apps/) coexist with ark data (index.db, ark.toml,
ark.sock). Two listeners: the unix socket serves both ark API and
Frictionless `/api/*` routes (via `flib.RegisterAPI`); the HTTP port
(written to `ui-port`) serves the browser UI. If the ui-engine fails
to start, the ark API server continues — UI is optional. On shutdown,
`flib.Shutdown()` runs before the `*bbolt.DB` closes.

### Sessions
Named closure actors that carry state (currently a ChunkCache)
across commands. Server-side only. Each session has a TTL
(configurable via `session_ttl` in ark.toml, default 30s) — the
cache is evicted on TTL expiry or when a search query diverges
from the previous query (not a prefix). Sessions are autocreated
on first use by any source (CLI `--session`, HTTP `session` field,
Lua `session` opt). The session is the Closure Actor pattern
applied to cross-query caching.

### Temporary Documents
Ephemeral, in-memory documents with `tmp://` path prefix. Indexed
alongside persistent files via microfts2's in-memory overlay.
Search includes them by default; `--no-tmp` / `WithNoTmp()` opts out.
CLI detects tmp:// prefix on add/remove and proxies to server.
Search without `--session` uses `onlyIfTmp` to avoid proxying when
no tmp docs exist (HTTP 204 = proceed locally). Tags extracted
from tmp content using the same regex as persistent files.
Lifetime = server lifetime.

### Host API Boundary (TypeScript — Markdown Editor)
All ark communication flows through the HostAPI interface (R1326–R1328).
The viewer imports nothing from ark or Frictionless. Every CRC card
that needs ark data receives it via HostAPI injection at construction.

### Packaging (R1329)
Built assets (JS bundle, CSS) are placed in ~/.ark/html/ by the
build process. No npm runtime dependency. This is a build/install
concern, not a runtime component — no CRC card needed.

### Read/Edit Mode (TypeScript — Markdown Editor)
A shared EditorState field tracks the current mode (R1348–R1349). All
extensions that produce interactive widgets check this field —
widgets are active in read mode, standard CM6 editing in edit mode.

## Artifacts

### CRC Cards
- [ ] crc-DB.md → `db.go`, `locator.go`, `compact.go`, `util.go`, `memory.go`, `indexstate.go`, `tagless.go`
- [x] crc-ConfigVendor.md → `config_vendor.go`
- [x] crc-Config.md → `config.go`, `ptyhost.go`
- [x] crc-ClaudeLocator.md → `claude_locate.go`
- [x] crc-LuhmannSetup.md → `luhmann_setup.go`
- [x] seq-luhmann-setup.md → `luhmann_setup.go`, `pty_server.go`, `cmd/ark/luhmann_attach.go`
- [x] crc-ConfigFile.md → `configfile.go`
- [x] crc-Matcher.md → `match.go`
- [ ] crc-TagMatcher.md → `tagmatch.go`
- [x] crc-Store.md → `store.go`, `vec_int8.go`
- [x] crc-Scanner.md → `scanner.go`, `emptyfiles_test.go`
- [ ] crc-LinkTable.md → `links.go`
- [x] crc-Indexer.md → `indexer.go`, `ext.go`, `ext_insert.go`
- [x] crc-FileScanActor.md → `db.go`, `indexer.go`
- [x] crc-FilenameCase.md → `pathcase.go`, `pathcase_windows.go`, `pathcase_other.go`, `links.go`, `watcher.go`, `config.go`, `store.go`, `db.go`, `indexer.go`, `ext.go`, `recall_agent_builder.go`, `server.go`, `cmd/ark/main.go`
- [x] crc-FileEncoding.md → `encoding.go`
- [x] crc-Patterns.md → `patterns.go`
- [ ] crc-ExtMap.md → `extmap.go`
- [x] crc-Searcher.md → `search.go`, `shellterms.go`
- [ ] crc-Server.md → `server.go`, `watcher.go`, `recall.go`, `embed_debounce.go`, `contentlinks.go`, `ui_port.go`, `proc.go`, `proc_windows.go`, `proc_other.go`
- [x] crc-ChatVoice.md → `chatvoice.go`, `install/html/ark-content.css`, `theme-patches/base-patch.css`
- [x] crc-HTTPOperation.md → `httpop.go`
- [x] crc-CLI.md → `cmd/ark/main.go`, `cmd/ark/configcheck.go`, `cmd/ark/bundlecheck.go`, `dm.go`, `verbose.go`, `cmd/ark/chats.go`, `chats.go`, `cmd/ark/flat_cli.go`, `connections_doc.go`, `cmd/ark/stop_fallback_unix.go`, `cmd/ark/stop_fallback_windows.go`, `cmd/ark/detach_windows.go`, `cmd/ark/detach_other.go`, `cmd/ark/message_cli.go`, [.claude/skills/ark/hermes-messaging.md](../.claude/skills/ark/hermes-messaging.md), [.claude/agents/ark-messenger.md](../.claude/agents/ark-messenger.md), `cmd/ark/check_index_cli.go`, `cmd/ark/emptied_dialog.go`, `cmd/ark/emptied_dialog_windows.go`, `cmd/ark/emptied_dialog_linux.go`, `cmd/ark/emptied_dialog_other.go`, `Makefile`, `markdown-editor/Makefile`, `pdf-chunk/Makefile`, `tag-overview/Makefile`, `luhmann-terminal/Makefile`, `scripts/esbuild-deps.js`
- [x] crc-Checkpoint.md → `cmd/ark/checkpoint.go`
- [x] crc-CLITree.md → `cmd/ark/main.go`, `cmd/ark/session_identity.go`, `cmd/ark/link_view.go`, `cmd/ark/connections_cli.go`, `cmd/ark/monitoring_cli.go`, `cmd/ark/embed_cli.go`, `cmd/ark/discussed_cli.go`, `cmd/ark/tag_cli.go`, `cmd/ark/config_cli.go`, `cmd/ark/schedule_cli.go`, `cmd/ark/message_cli.go`, `cmd/ark/ui_cli.go`, `cmd/ark/pubsub_cli.go`, `cmd/ark/flat_cli.go`, `cmd/ark/search_cli.go`, `cmd/ark/bloodhound_cli.go`, `cmd/ark/ext_cli.go`, `cmd/ark/patterns_cli.go`
- [x] crc-TagBlock.md → `tagblock.go`
- [x] crc-Session.md → `session.go`
- [x] crc-SearchCmd.md → `server.go`, `session.go`
- [x] crc-PubSub.md → `pubsub.go`
- [x] crc-EventScheduler.md → `scheduler.go`
- [x] crc-ErrorFiles.md → `errorfiles.go`
- [x] crc-ScheduleErrors.md → `schedule_errors.go`
- [x] crc-TmpTagStore.md → `tmp_tag_store.go`
- [x] crc-TvidMap.md → `tvid_map.go`
- [x] crc-TagVerify.md → `cmd/ark/main.go`, `verify.go`
- [x] crc-TagInspect.md → `cmd/ark/main.go`, `inspect.go`, `server.go`, `store.go`, `extmap.go`
- [x] crc-Curation.md → `curation.go`, `server.go`
- [x] crc-Librarian.md → `librarian.go`, `embed.go`, `connections.go`, `recall.go`
- [x] crc-LlamaLibs.md → `llamalibs.go`, `dllpath_windows.go`, `dllpath_other.go`
- [x] crc-RecallWatcher.md → `recall_watcher.go`, `recall_watcher_cli.go`, `recall_routing.go`
- [x] crc-TranscriptReader.md → `transcript.go`
- [x] crc-RecallAgentBuilder.md → `recall_agent_builder.go`, `recall_agent_handlers.go`, `recall_next.go`, `server.go`, `cmd/ark/main.go`, [.claude/skills/recall/SKILL.md](../.claude/skills/recall/SKILL.md), [.claude/skills/bloodhound/SKILL.md](../.claude/skills/bloodhound/SKILL.md)
- [x] crc-RecallAgent.md → [.claude/agents/ark-recall-agent.md](../.claude/agents/ark-recall-agent.md), `.claude/skills/ark/recall-agent-guard.sh`, [.claude/skills/ark/ark-recall.md](../.claude/skills/ark/ark-recall.md)
- [ ] crc-Monitor.md → `monitoring.go`, `cmd/ark/main.go`, `server.go`
- [x] crc-LuhmannCLI.md → [.claude/skills/luhmann/SKILL.md](../.claude/skills/luhmann/SKILL.md), `monitoring.go`, `cmd/ark/main.go`, `server.go`, `recall_next.go`
- [x] crc-LuhmannSend.md → `luhmann_send.go`
- [x] crc-LuhmannEvents.md → `luhmann_events.go`
- [x] crc-ArkOp.md → `arkop.go`
- [x] crc-PtyHost.md → `ptyhost.go`, `pty_server.go`
- [x] crc-PtyBackend.md → `pty_backend.go`, `pty_backend_unix.go`, `pty_backend_windows.go`
- [x] crc-PtyAttach.md → `cmd/ark/luhmann_attach.go`, `cmd/ark/luhmann_detach.go`, `cmd/ark/luhmann_winch_unix.go`, `cmd/ark/luhmann_winch_windows.go`
- [x] crc-PtyBrowser.md → `pty_browser.go`
- [x] crc-DirLink.md → `dirlink.go`, `dirlink_unix.go`, `dirlink_windows.go`
- [x] crc-AppActivation.md → `appactivation.go`
- [x] crc-Updater.md → `cmd/ark/update.go`, `cmd/ark/release_asset_cli.go`, `cmd/ark/update_windows.go`, `cmd/ark/update_unix.go`, `install_manifest.go`, `modelprovision.go`
- [x] crc-Registration.md → `cmd/ark/registration.go`, `cmd/ark/registration_windows.go`, `cmd/ark/registration_other.go`
- [x] crc-WingetInstall.md → `cmd/ark/winget_install.go`, `cmd/ark/winget_land.go`, `cmd/ark/winget_land_windows.go`, `cmd/ark/winget_land_other.go`
- [x] crc-Opener.md → `opener.go`
- [x] crc-UIOpener.md → `cmd/ark/ui_open.go`, `cmd/ark/ui_open_windows.go`, `cmd/ark/ui_open_other.go`
- [x] seq-ui-open.md → `cmd/ark/ui_open.go`, `cmd/ark/main.go`
- [x] crc-Uninstaller.md → `cmd/ark/uninstall.go`, `cmd/ark/selfdelete_windows.go`, `cmd/ark/selfdelete_other.go`, `cmd/ark/install_lifecycle.go`
- [x] crc-StagedUpdate.md → `cmd/ark/staged_update.go`, `cmd/ark/staged_update_unix.go`, `cmd/ark/staged_update_windows.go`, `cmd/ark/update.go`, `cmd/ark/main.go`
- [x] crc-UpdateBridge.md → `update_bridge.go`, `server.go`
- [x] test-VecInt8.md → `vec_int8_test.go`
- [x] test-Scan.md → `scan_test.go`
- [x] test-UnresolvedBatch.md → `unresolved_batch_test.go`
- [x] test-IndexDurability.md → `indexstate_test.go`, `index_format_test.go`
- [x] test-ContainsTerms.md → `contains_terms_test.go`, `cmd/ark/filterstack_terms_test.go`, `shellterms_test.go`
- [ ] test-Compact.md → `compact_test.go`
- [x] test-StopCommand.md → `cmd/ark/stop_test.go`, `cmd/ark/stop_fallback_unix_test.go`, `cmd/ark/stop_fallback_windows_test.go`, `shutdown_race_test.go`
- [x] test-PtyHost.md → `ptyhost_test.go`
- [x] test-PtyBrowser.md → `pty_browser_test.go`
- [x] test-DirLink.md → `dirlink_test.go`
- [x] test-LlamaLibs.md → `llamalibs_test.go`, `dllpath_windows_test.go`
- [x] test-Setup.md → `cmd/ark/setup_test.go`
- [x] test-InstallLifecycle.md → `cmd/ark/install_lifecycle_test.go`, `cmd/ark/winget_land_test.go`, `cmd/ark/registration_test.go`, `cmd/ark/setup_test.go`
- [x] test-ConfigErrors.md → `cmd/ark/configcheck_test.go`, `configparse_test.go`
- [x] crc-WSLBridge.md → `cmd/ark/wsl.go`, `cmd/ark/wsl_windows.go`, `cmd/ark/wsl_other.go`
- [x] test-WSLBridge.md → `cmd/ark/wsl_test.go`
- [x] test-PtyAttach.md → `cmd/ark/luhmann_detach_test.go`
- [x] test-Updater.md → `cmd/ark/update_test.go`
- [x] test-StagedUpdate.md → `cmd/ark/staged_update_test.go`, `update_bridge_test.go`

### Sequences
- [x] seq-schedule-errors.md → `schedule_errors.go`, `indexer.go`, `db.go`
- [x] seq-patterns-derive.md → `patterns.go`, `indexer.go`
- [x] seq-add.md → `scanner.go`, `indexer.go`, `store.go`
- [x] seq-search.md → `search.go`
- [x] seq-server-startup.md → `server.go`, `scanner.go`, `indexer.go`
- [x] seq-http-operation.md → `httpop.go`
- [x] seq-cli-dispatch.md → `cmd/ark/main.go`, `server.go`
- [x] seq-cli-urfave.md → `cmd/ark/main.go`, `cmd/ark/connections_cli.go`, `cmd/ark/monitoring_cli.go`, `cmd/ark/embed_cli.go`, `cmd/ark/discussed_cli.go`, `cmd/ark/tag_cli.go`, `cmd/ark/config_cli.go`, `cmd/ark/schedule_cli.go`, `cmd/ark/message_cli.go`, `cmd/ark/ui_cli.go`, `cmd/ark/pubsub_cli.go`, `cmd/ark/flat_cli.go`, `cmd/ark/search_cli.go`
- [x] seq-config-mutate.md → `config.go`, `cmd/ark/main.go`, `server.go`
- [x] seq-sources-check.md → `config.go`, `db.go`, `cmd/ark/main.go`, `server.go`
- [x] seq-install.md → `cmd/ark/main.go`, `cmd/ark/update.go`, `dirlink.go`, `cmd/ark/staged_update.go`, `update_bridge.go`, `cmd/ark/winget_install.go`, `cmd/ark/uninstall.go`, `cmd/ark/install_lifecycle.go`, `cmd/ark/registration.go`, `cmd/ark/winget_land.go`
- [x] seq-wsl.md → `cmd/ark/wsl.go`, `cmd/ark/main.go`
- [x] seq-reconcile.md → `server.go`, `db.go`
- [x] seq-parallel-refresh.md → `indexer.go`
- [x] seq-db-close.md → `db.go`, `server.go`, `librarian.go`
- [x] seq-file-change.md → `server.go`, `watcher.go`, `indexer.go`, `search.go`, `store.go`
- [x] seq-file-scan-actor.md → `db.go`, `indexer.go`, `server.go`
- [x] seq-pty-launch.md → `ptyhost.go`, `pty_server.go`, `cmd/ark/luhmann_attach.go`
- [x] seq-pty-attach.md → `ptyhost.go`, `pty_server.go`, `cmd/ark/luhmann_attach.go`, `pty_browser.go`
- [ ] seq-link-resolve.md → `links.go`
- [ ] seq-ext-tag-retrieval.md → `extmap.go`, `server.go`
- [x] seq-message.md → `cmd/ark/main.go`, `tagblock.go`
- [x] seq-session-search.md → `session.go`, `server.go`, `search.go`, `cmd/ark/main.go`
- [x] seq-tmp-documents.md → `db.go`, `server.go`, `cmd/ark/main.go`, `search.go`
- [x] seq-pubsub.md → `pubsub.go`, `scheduler.go`, `server.go`, `indexer.go`, `cmd/ark/main.go`
- [x] seq-scheduling.md → `scheduler.go`, `store.go`, `indexer.go`, `server.go`, `config.go`, `cmd/ark/main.go`
- [x] seq-write-actor.md → `db.go`, `svc.go`, `indexer.go`, `server.go`
- [x] crc-ChanSvc.md → `svc.go`
- [x] test-DBReconcile.md → `reconcile_coalesce_test.go`
- [x] test-ReconcileWalk.md → `reconcile_walk_test.go`
- [x] test-Scanner.md → `scanner_test.go`
- [x] test-Status.md → `status_test.go`
- [x] test-ChanSvc.md → `svc_test.go`
- [ ] test-LinkTable.md → `links_test.go`, `config_test.go`, `link_view_test.go`, `cmd/ark/link_view_test.go`
- [ ] test-ExtAssumptions.md → `ext_assumptions_test.go`
- [x] seq-rebuild-read-serve.md → `cmd/ark/main.go`, `server.go`, `db.go`
- [x] seq-editor-endpoints.md → `server.go`, `search.go`
- [x] seq-tag-value-index.md → `store.go`, `indexer.go`, `server.go`
- [x] seq-content-fetching.md → `server.go`
- [x] seq-filter-stack.md → `cmd/ark/main.go`, `server.go`, `search.go`
- [x] seq-bible-resolve.md → `biblechunker.go`, `db.go`
- [x] crc-PDFChunker.md → `pdfchunker.go`
- [x] crc-BibleChunker.md → `biblechunker.go`
- [x] crc-BibleRenderer.md → `bibleview.go`, `install/html/content-markdown.html`
- [x] seq-related-tags.md → `librarian.go`, `server.go`, `cmd/ark/tag_cli.go`, `ark-search/src/ark-search-element.ts`
- [x] seq-search-hunt.md → `ark-search/src/ark-search-element.ts`, `install/html/content-markdown.html`, `install/html/content-plain.html`
- [x] seq-tag-embed.md → `librarian.go`, `store.go`, `server.go`
- [x] seq-suggest-tags.md → `librarian.go`
- [x] seq-chunks-for-tag.md → `librarian.go`
- [x] seq-hot-correlations.md → `librarian.go`, `store.go`
- [x] seq-chunk-embed.md → `librarian.go`, `store.go`, `server.go`, `config.go`
- [x] seq-pdf-chunk.md → `pdfchunker.go`
- [x] seq-empty-file-skip.md → `scanner.go`, `db.go`, `emptyfiles.go`
- [x] seq-pdf-chunk-retrieval.md → `pdfchunker.go`, `store.go`
- [x] seq-embed-validate.md → `cmd/ark/main.go`, `store.go`
- [x] seq-tmp-tag-overlay.md → `db.go`, `store.go`, `tmp_tag_store.go`, `indexer.go`
- [x] seq-tvid-overlay.md → `tvid_map.go`, `store.go`, `tmp_tag_store.go`, `db.go`
- [x] seq-ext-routing.md → `extmap.go`, `indexer.go`, `store.go`
- [ ] seq-tag-verify.md → `cmd/ark/main.go`, `verify.go`, `extmap.go`, `store.go`, `db.go`
- [x] seq-tmp-subscription.md → `pubsub.go`, `db.go`, `server.go`
- [x] seq-find-connections.md → `connections.go`, `server.go`, `cmd/ark/main.go`
- [x] seq-find-connections-substrate.md → `connections.go`, `connections_substrate.go`, `server.go`, `cmd/ark/main.go`
- [ ] seq-recall.md → `cmd/ark/main.go`, `server.go`, `recall.go`
- [x] seq-discussed.md → `cmd/ark/main.go`, `server.go`, `recall.go`, `store.go`
- [x] seq-derived-tags.md → `recall.go`, `store.go`, `cmd/ark/main.go`, `server.go`
- [x] seq-recall-watcher.md → `recall_watcher.go`, `recall_routing.go`, `indexer.go`, `server.go`, `cmd/ark/main.go`
- [x] seq-recall-agent.md → `recall_watcher.go`, `recall_agent_builder.go`, `recall_agent_handlers.go`, `recall_next.go`, `server.go`, `cmd/ark/main.go`, [.claude/agents/ark-recall-agent.md](../.claude/agents/ark-recall-agent.md)
- [ ] seq-ext-author.md → `db.go`, `ext.go`, `server.go`, `extmap.go`, `indexer.go`, `cmd/ark/ext_cli.go`
- [ ] seq-suggest-locator.md → `db.go`, `server.go`
- [ ] seq-luhmann-supervisor.md → `cmd/ark/main.go`, `monitoring.go`, `server.go`, `recall_agent_builder.go`
- [x] seq-luhmann-send.md → `luhmann_send.go`, `cmd/ark/monitoring_cli.go`, `cmd/ark/chats.go`
- [x] seq-luhmann-events.md → `luhmann_events.go`, `cmd/ark/monitoring_cli.go`, `recall_next.go`, `server.go`
- [x] seq-bloodhound-cli.md → `cmd/ark/bloodhound_cli.go`, `recall_watcher.go`, `recall_agent_builder.go`, `recall_next.go`, `server.go`, `cmd/ark/monitoring_cli.go`
- [ ] seq-subscriber-presence.md → `pubsub.go`, `recall_watcher.go`, `recall_agent_builder.go`, `server.go`
- [ ] seq-chimes.md → `scheduler.go`, `server.go`, `config.go`, `pubsub.go`
- [ ] seq-spec-change.md → `scheduler.go`, `config.go`, `indexer.go`, `server.go`
- [ ] seq-tmp-audit-trim.md → `scheduler.go`, `db.go`

### CRC Cards (TypeScript — Ark Search Component)
- [x] crc-SearchAPI.md → `ark-search/src/search-api.ts`
- [x] crc-ArkLink.md → `ark-search/src/ark-link.ts`, `ark-search/src/link-batch.ts`
- [x] crc-ArkSearchElement.md → `ark-search/src/ark-search-element.ts`, `ark-search/src/mode-menu.ts`, `ark-search/src/filter-polarity.ts`, `pdf-chunk/src/pdf-host.ts`, `ark-search/Makefile`
- [x] crc-ContentHost.md → `install/html/content-markdown.html`, `install/html/content-plain.html`
- [x] crc-ArkTagElement.md → `install/html/content-markdown.html`, `install/html/content-plain.html`
- [ ] crc-CuratePinButton.md → `install/html/content-markdown.html`, `install/html/content-plain.html`
- [x] crc-PdfChunkElement.md → `pdf-chunk/src/pdf-chunk-element.ts`

### CRC Cards (TypeScript — Tag Overview)
- [ ] crc-TagOverviewSidebar.md → `tag-overview/src/tag-overview.ts`
- [ ] crc-ArkExtTagsElement.md → `tag-overview/src/tag-overview.ts`

### Sequences (Tag Overview)
- [ ] seq-tag-overview-load.md → `server.go`, `tag-overview/src/tag-overview.ts`
- [ ] seq-tag-overview-click.md → `tag-overview/src/tag-overview.ts`

### Sequences (TypeScript — PDF Chunk Element)
- [x] seq-pdf-chunk-render.md → `pdf-chunk/src/pdf-chunk-element.ts`, `ark-search/src/ark-search-element.ts`
- [x] seq-pdf-slice.md → `pdf-chunk/src/pdf-chunk-element.ts`, `ark-search/src/ark-search-element.ts`

### CRC Cards (TypeScript — Luhmann Terminal)
- [x] crc-PtyProtocol.md → `luhmann-terminal/src/pty-protocol.ts`
- [x] crc-LuhmannTerminalElement.md → `luhmann-terminal/src/luhmann-terminal-element.ts`

### Sequences (TypeScript — Luhmann Terminal)
- [x] seq-luhmann-terminal.md → `luhmann-terminal/src/luhmann-terminal-element.ts`, `luhmann-terminal/src/pty-protocol.ts`

### UI Layouts
- [x] ui-luhmann-terminal-page.md → `install/html/luhmann-terminal.html`
- [x] ui-luhmann-setup-page.md → `install/html/luhmann-setup.html`
- [x] ui-ark-search.md → `ark-search/src/ark-search-element.ts`

### CRC Cards (TypeScript — Markdown Editor)
- [x] crc-ArkTagParser.md → `markdown-editor/src/ark-tag-parser.ts`
- [x] crc-TagWidget.md → `markdown-editor/src/tag-widget.ts`
- [x] crc-TagCompletion.md → `markdown-editor/src/tag-completion.ts`
- [x] crc-ArkSearchBlock.md → `markdown-editor/src/ark-search-block.ts`
- [x] crc-SearchResultView.md → `markdown-editor/src/search-result-view.ts`
- [x] crc-HostAPI.md → `markdown-editor/src/host-api.ts`
- [x] crc-ModeToggle.md → `markdown-editor/src/mode-toggle.ts`
- [x] crc-HighlightExtension.md → `markdown-editor/src/highlight-extension.ts`
- [x] crc-InkArkEditor.md → `markdown-editor/src/ink-spike.ts`, `markdown-editor/src/appearance.ts`

### Sequences (TypeScript — Markdown Editor)
- [x] seq-tag-click.md → `markdown-editor/src/tag-widget.ts`, `markdown-editor/src/search-result-view.ts`, `ark-search/src/ark-search-element.ts`
- [x] seq-tag-completion.md → `markdown-editor/src/tag-completion.ts`
- [x] seq-ark-search-render.md → `markdown-editor/src/ark-search-block.ts`, `markdown-editor/src/search-result-view.ts`
- [x] seq-mode-toggle.md → `markdown-editor/src/mode-toggle.ts`, `markdown-editor/src/ark-search-block.ts`
- [x] seq-save.md → `markdown-editor/src/mode-toggle.ts`
- [x] seq-ark-tag-click.md → `install/html/content-markdown.html`, `install/html/content-plain.html`

### Test Designs
- [x] test-DisplayTags.md → `display_tags_test.go`
- [x] test-TmpStrategy.md → `tmp_tag_store_test.go`
- [x] test-CrashLog.md → `crash_log_test.go`
- [x] test-Opener.md → `opener_test.go`
- [x] test-TranscriptReader.md → `transcript_test.go`, `chat_chunker_test.go`, `role_test.go`
- [x] test-FileScanActor.md → `filescan_test.go`
- [x] test-BuiltinApps.md → `builtinapps_test.go`
- [x] test-AppActivation.md → `appactivation_test.go`, `cmd/ark/bundlecheck_test.go`, `cmd/ark/conflicts_test.go`, `cmd/ark/update_test.go`, `cmd/ark/linkapp_test.go`
- [x] test-EmbedOffSlot.md → `embed_offslot_test.go`
- [x] test-Patterns.md → `patterns_test.go`, `cmd/ark/patterns_cli_test.go`
- [x] test-checkpoint.md → `cmd/ark/checkpoint_test.go`
- [x] test-PtyProtocol.md → `luhmann-terminal/src/pty-protocol.test.ts`
- [x] test-HTTPOperation.md → `httpop_test.go`
- [x] test-SearchRequestValidation.md → `httpop_test.go`
- [x] test-DateParseGuards.md → `scheduler_test.go`
- [x] test-Recurrence.md → `scheduler_test.go`
- [x] test-ScheduleErrors.md → `schedule_errors_test.go`, `errorfiles_test.go`, `cmd/ark/status_errors_test.go`, `reschedule_test.go`
- [x] test-Config.md → `config_test.go`
- [x] test-UIPort.md → `ui_port_test.go`, `cmd/ark/ui_status_line_test.go`
- [x] test-LuhmannSetup.md → `luhmann_setup_test.go`, `cmd/ark/luhmann_setup_cli_test.go`
- [x] test-HiddenCommand.md → `proc_test.go`, `proc_windows_test.go`
- [x] test-UIOpener.md → `cmd/ark/ui_open_test.go`
- [x] test-ClaudeLocator.md → `claude_locate_test.go`, `config_test.go`
- [x] test-TaglessChunker.md → `tagless_test.go`
- [x] test-ConfigSave.md → `configfile_test.go`
- [x] test-ExtMirror.md → `ext_mirror_test.go`
- [x] test-ContentView.md → `contentview_test.go`
- [x] test-ExtAnchor.md → `ext_anchor_test.go`
- [x] test-BibleChunker.md → `biblechunker_test.go`
- [x] test-VerseResolution.md → `verse_resolution_test.go`
- [x] test-BibleRender.md → `bibleview_test.go`
- [x] test-Matcher.md → `match_test.go`, `match_windows_test.go`
- [x] test-Searcher.md → `search_test.go`, `search_tag_funnel_test.go`, `search_nildb_test.go`, `chunkfilter_files_test.go`
- [x] test-ChatVoice.md → `chatvoice_test.go`
- [x] test-Store.md → `store_test.go`
- [x] test-FileRemoval.md → `file_removal_test.go`
- [x] test-Unresolved.md → `store_test.go`, `cmd/ark/main_test.go`
- [x] test-Tags.md → `indexer_test.go`, `store_test.go`, `ext_test.go`, `ext_insert_test.go`
- [x] test-Refresh.md → `refresh_force_test.go`
- [x] test-ChunkRetrieval.md → `search_test.go`
- [x] test-TagBlock.md → `tagblock_test.go`
- [x] test-Sweep.md → `db_test.go`
- [x] test-DisabledSources.md → `disabled_sources_test.go`, `cmd/ark/config_feedback_test.go`
- [x] test-EmptiedSource.md → `emptied_source_test.go`, `cmd/ark/emptied_dialog_test.go`
- [x] test-TagDefEmbed.md → `store_test.go`
- [x] test-SuggestTagNames.md → `librarian_test.go`
- [x] test-ChunksForTag.md → `librarian_test.go`
- [x] test-HotCorrelations.md → `librarian_test.go`, `store_test.go`
- [x] test-VectorFreshness.md → `store_test.go`
- [x] test-TmpSubscription.md → `pubsub_test.go`, `tmp_subscription_test.go`
- [x] test-FindConnections.md → `connections_test.go`
- [x] test-FindConnectionsSubstrate.md → `connections_substrate_test.go`
- [x] test-Recall.md → `recall_test.go`, `cmd/ark/embed_cli_test.go`
- [x] test-RelatedTags.md → `related_tags_test.go`, `cmd/ark/tag_cli_test.go`
- [x] test-RecallScope.md → `recall_scope_test.go`
- [x] test-PubSub.md → `pubsub_test.go`
- [x] test-TagValuePaths.md → `tagvalue_paths_test.go`
- [x] test-ChunkerVersion.md → `chunker_version_test.go`
- [x] test-MemoryRelease.md → `memory_test.go`, `cmd/ark/status_memory_test.go`
- [x] test-StaleChunk.md → `stale_chunk_test.go`, `cmd/ark/chunks_stale_test.go`
- [x] test-EmbedPriority.md → `embed_priority_test.go`
- [x] test-EmbedDebounce.md → `embed_debounce_test.go`
- [x] test-OffActorReads.md → `contentview_race_test.go`
- [x] test-Discussed.md → `store_test.go`, `recall_test.go`, `cmd/ark/main_test.go`
- [ ] test-DerivedTags.md → `store_test.go`, `recall_test.go`, `derived_tags_test.go`, `derived_flip_test.go`, `cmd/ark/main_test.go`
- [x] test-Anchor.md → `locator_test.go`
- [x] test-SurfaceCooldown.md → `store_test.go`
- [x] test-Secretary.md → `recall_secretary_test.go`
- [x] test-LuhmannCLI.md → `luhmann_next_test.go`, `cmd/ark/inspect_exit_test.go`
- [x] test-LuhmannSend.md → `luhmann_send_test.go`
- [x] test-LuhmannEvents.md → `luhmann_events_test.go`
- [x] test-BloodhoundCLIFixer.md → `bloodhound_cli_test.go`
- [x] test-ClueMention.md → `clue_mention_test.go`
- [x] test-FFIFloor.md → `ffi_floor_test.go`
- [x] test-AddScan.md → `add_scan_test.go`, `cmd/ark/add_failures_test.go`
- [x] test-ScanOffActor.md → `scan_offactor_test.go`, `cmd/ark/add_failures_test.go`
- [x] test-RefreshOffActor.md → `refresh_offactor_test.go`, `cmd/ark/add_failures_test.go`
- [x] test-SaveOffActor.md → `save_offactor_test.go`
- [x] test-TmpTiming.md → `tmp_timing_test.go`
- [x] test-BloodhoundWatermarkPool.md → `bloodhound_watermark_pool_test.go`
- [x] test-BloodhoundCLI.md → `cmd/ark/bloodhound_cli_test.go`
- [x] test-FilterStack.md → `cmd/ark/main_test.go`
- [x] test-LocalOpenBound.md → `cmd/ark/main_test.go`
- [x] test-ProxyThenLocal.md → `cmd/ark/main_test.go`, `store_test.go`
- [x] test-AbsClientPath.md → `cmd/ark/absclientpath_test.go`
- [x] test-DBAdd.md → `add_relative_test.go`
- [x] test-CLIUsageError.md → `cmd/ark/usage_error_test.go`
- [x] test-ArkOp.md → `arkop_test.go`
- [x] test-ScheduleSuppression.md → `scheduler_test.go`
- [x] test-ChatTranscript.md → `cmd/ark/chats_test.go`, `chats_render_test.go`
- [x] test-InboxTree.md → `cmd/ark/message_cli_test.go`
- [x] test-MessageCreated.md → `cmd/ark/message_cli_test.go`, `tagblock_test.go`
- [x] test-PidPath.md → `pid_path_test.go`
- [x] test-TagOutput.md → `cmd/ark/tag_output_test.go`
- [x] test-SourcePairing.md → `source_pairing_test.go`
- [x] test-ConnectionsCLI.md → `cmd/ark/main_test.go`
- [x] test-TagSourceParity.md → `tag_source_parity_test.go`
- [x] test-Curation.md → `curation_test.go`
- [x] test-WatchCoverage.md → `watch_coverage_test.go`
- [x] test-WatchConfig.md → `watch_config_test.go`
- [x] test-CloseDrain.md → `close_drain_test.go`, `cmd/ark/stop_drain_test.go`
- [x] test-ConfigClone.md → `config_clone_test.go`
- [x] test-ConfigAnnounce.md → `config_announce_test.go`
- [x] test-ConfigFeedback.md → `config_defaults_test.go`, `cmd/ark/config_feedback_test.go`
- [x] test-Appearance.md → `markdown-editor/src/appearance.test.ts`
- [x] test-ArkLink.md → `ark-search/src/link-batch.test.ts`
- [x] test-ModeMenu.md → `ark-search/src/mode-menu.test.ts`
- [x] test-FilterPolarity.md → `ark-search/src/filter-polarity.test.ts`
- [x] test-FileOpen.md → `fileopen_test.go`
- [x] test-DocsRoute.md → `docsroute_test.go`
- [x] test-ContentLinks.md → `contentlinks_test.go`
- [x] test-FilenameCase.md → `pathcase_test.go`, `pathcase_windows_test.go`, `drive_windows_test.go`, `cmd/ark/locator_windows_test.go`, `contentview_test.go`, `contenturl_test.go`
- [x] test-FileEncoding.md → `encoding_test.go`
- [x] test-StatusDBLabels.md → `status_db_labels_test.go`
- [x] test-BoltStats.md → `status_db_bolt_test.go`, `cmd/ark/status_bolt_test.go`
- [ ] test-RecallWatcher.md → `recall_watcher_test.go`
- [x] test-AmbientRouting.md → `ambient_routing_test.go`
- [x] test-FileListing.md → `file_listing_test.go`, `recall_dispatch_actor_test.go`
- [x] test-ConfigVendor.md → `config_vendor_test.go`
- [x] test-MentionScan.md → `mention_scan_test.go`
- [ ] test-ReconcileClassify.md → `reconcile_classify_test.go`, `reconcile_classify_unix_test.go`
- [x] test-ContextDiscovery.md → `context_discovery_test.go`
- [x] test-SessionIdentity.md → `cmd/ark/session_identity_test.go`

### CRC Cards (Nano)
- [x] crc-Nano.md → `nano.go`
- [x] crc-NanoOllamaClient.md → `nano.go`
- [x] crc-NanoShellTool.md → `nano.go`
- [x] crc-NanoApprover.md → `nano.go`
- [x] crc-NanoSystemPromptBuilder.md → `nano.go`
- [x] crc-NanoSessionStore.md → `nano.go`
- [x] crc-NanoCLI.md → `cmd/ark/nano.go`
- [x] crc-NanoPicker.md → `cmd/ark/nano.go`

### Sequences (Nano)
- [x] seq-nano-run-loop.md → `nano.go`
- [x] seq-nano-repl-turn.md → `nano.go`, `cmd/ark/nano.go`
- [x] seq-nano-session-resume.md → `cmd/ark/nano.go`
- [x] seq-nano-shell-exec.md → `nano.go`

### Test Designs (Nano)
- [ ] test-Nano.md → `nano_test.go`
- [ ] test-NanoShellTool.md → `nano_test.go`
- [ ] test-NanoApprover.md → `nano_test.go`
- [ ] test-NanoSessionStore.md → `nano_test.go`
- [ ] test-NanoCLI.md → `cmd/ark/nano_cli_test.go`

## Gaps

- [x] O1: Test files not yet written: config_test.go, match_test.go, search_test.go, store_test.go, tags_test.go
- [ ] O2: serverClient TOCTOU race — probe can succeed but actual request fails if server dies between. Acceptable for v1
- A1: IndexBuilt field removed from StatusInfo during simplification — spec still mentions it, update spec
- A2: MissingRecord.FileID always serializes as 0 in stored JSON (populated from the index key on read)
- [ ] O3: Integration tests need live microfts2 + the Librarian/EC pipeline: merge/intersect (test-Searcher), FillChunks/FillFiles (test-ChunkRetrieval)
- [ ] O4: Fetch uses O(n) StaleFiles scan — add direct path lookup to microfts2 when performance matters
- [ ] O5: ark stop does not verify process is ark (PID rollover could kill wrong process) — check /proc/PID/cmdline on Linux
- A3: R187 (vector search) deferred to V4 — no design artifact needed until then
- A4: R214 (negative requirement — no separate lock file) — verified by absence, no design artifact needed
- [ ] O6: JSONL chunks flood search results — single conversation file produces hundreds of score-1.0 chunks, burying small .md files. Mitigated by --filter-files/--exclude-files filtering.
- A5: microfts2 WithOnly/WithExcept — implemented in microfts2 dependency. Searcher.resolveFilters uses WithOnly (negatives subtracted into the set); the about/centroid pre-filter (computeCentroidFilters) uses both WithOnly (Early) and WithExcept (Late, "without" rows)
- A6: R231 (no backward compatibility for --source/--not-source) — verified by removal, no design artifact needed
- A7: R235 (test for per-source add-include round-trip) — covered in test-Config.md
- [ ] O7: Shutdown race: signal handler calls db.Close() while reconcileLoop and watchLoop goroutines may still be running. watcher.Close() stops watchLoop, but reconcileLoop can still be mid-Scan/Refresh against the index. Need to close reconcileCh and wait for goroutine to drain before db.Close().
- [x] D1: R338-R339 (EnsureArkSource) — designed in crc-Server.md but not implemented. Server should ensure ~/.ark is a source on every startup, before reconciliation.
- [x] D2: R340 (RemoveSource guard for ~/.ark) — designed in crc-Config.md line 25 but not implemented. Config.RemoveSource should reject the ark database directory. **RESOLVED 2026-07-27 (#75), and the gap's premise was wrong in an instructive way:** the guard *was* implemented (config.go, `if c.dbPath != "" && dir == c.dbPath`), but `dbPath` was only ever set by `DB.Open`, so on the cold-start CLI path — the one `ark config remove-source` actually uses — it was empty and the guard silently no-opped. Implemented-but-inert reads identically to never-implemented from the design side, which is why this sat as a D-gap. `LoadConfig` now sets `dbPath` from the config file's directory (R3268's requirement, since server-less commands need db-relative defaults), which arms it. Verified: `ark --dir T config remove-source T` refuses with "hardcoded source" and leaves the entry in place.
- [x] O8: ark install UI asset extraction not yet implemented — R276-R281 designed, bundle commands (R297-R318) implemented, install needs to call ExtractBundle
- [x] O9: ~/.ark/mcp shell script (R283) not yet created — needs adaptation of .ui/mcp pattern for ~/.ark/ paths
- A8: R294 (zip-graft allows layering without recompilation) — build process property, no code artifact
- A9: R296 (re-export CreateBundle/ExtractBundle from ui-engine) — upstream change in ui-engine/cli/exports.go, done
- A10: R303 (bundle is build-time command) — inferred, covered by R297 implementation
- A11: R319-R322 (Makefile asset pipeline) — Makefile infrastructure, not Go code
- [x] O10: Self-triggered ark.toml events — configMutate saves ark.toml, watcher fires, watchLoop reloads config + triggers a second reconcile. Harmless (idempotent) but wasteful. Could suppress with a short debounce or write-flag.
- [ ] O11: No tests for watcher/throttle — the throttle state machine is testable (inject clock, mock watcher channels) but untested
- [x] D3: Phase C (R360-R369, append detection) blocked on microfts2 — needs FileLength in N record, AppendChunks API, chunker offset support. Requests in ~/work/microfts2/UPDATES.md items 2-4
- [ ] O12: Append detection assumes clean chunk boundaries — all current strategies (lines, chat-jsonl) produce clean boundaries. For markdown strategy, derive boundary cleanliness from last chunk end vs file length. When unclean, implement back-seek from last chunk to find match point and WithReplaceFrom in microfts2.AppendChunks
- [ ] O13: AppendFile reads full file twice (once in DetectAppend for prefix hash, once in AppendFile for new bytes + full hash). Acceptable because savings come from avoiding re-chunking/re-indexing old content. Could optimize with hash state passing if profiling shows it matters.
- A12: R376-R381, R384 (markdown chunker) — implemented in microfts2 as MarkdownChunkFunc
- [x] D4: R415-R416, R541-R546 RegisterLuaFunctions — mcp:indexing(), mcp:search_grouped(), mcp:open() all registered. HTTP endpoints removed.
- A13: R423-R428 (MCP event pulse indicator) — pure Lua/CSS in Frictionless status bar, no ark Go code needed
- A14: R418 (browser reconnect on reload) — handled by ui-engine WebSocket reconnect logic, no ark code
- A15: R421-R422 (second tab detection) — ui-engine/Frictionless concern, not ark Go code
- [x] D5: R420 (preferred port on restart) — needs flib.Config.Port field in Frictionless upstream
- [ ] D6: R438-R439 (browser count) — flib.Runtime doesn't expose WebSocket connection count. UIStatus reports running/port/indexing but not browser count. Needs flib API addition.
- [x] O14: (resolved by yzma migration, see T159) SIGILL on Zen 2 (Steam Deck) was a gollama static-build artifact — its bundled llama.cpp compute graph used unsupported instructions. yzma sidesteps this entirely: it dlopens prebuilt llama.cpp shared libs provisioned by `ark embed install`, so the backend is selected at runtime rather than baked in at compile time.
- [ ] O15: No unit tests for SearchMulti — needs test with mock microfts2 DB or integration test
- [ ] O16: QueryTrigramCounts + BM25Func open two separate Views for overlapping data — could be one transaction with a BM25FuncFromQuery helper in microfts2
- [ ] O17: --proximity only works with --multi currently — spec says it composes with any search mode (R597)
- [ ] O18: No unit tests for Session actor — testable with injected clock/mock FTS
- A16: SearchCmd has no separate code file — command object is implicit in session closures (server.go, session.go). CRC card documents the concept.
- [ ] O19: No unit tests for tmp:// operations — AddTmpFile, RemoveTmpFile, onlyIfTmp probe, --no-tmp flag
- [x] O20: ark files does not yet list tmp:// documents (R671 — needs handleFiles update)
- [x] O21: ark status does not yet report tmp:// document count (R676)
- A17: R703 (QueryBigramCounts return type) — superseded, bigrams removed from microfts2
- A18: R704-R705 (bigrams on by default, rebuild needed) — superseded, bigrams removed
- A19: R706 (ark rebuild recreates v3 format) — superseded, DB reverted to v2
- A20: R707 (index size impact) — superseded, no bigram index
- A21: R717 (--unmatched implies request-only) — inferred, behavior falls out of the filter logic naturally
- [x] O22: R737: flib.Config needs Verbosity field to propagate ark verbosity to ui-engine cfg.Logging.Verbosity — requires cross-project change to frictionless/flib
- [ ] O23: No unit tests for SearchFuzzy — testable with mock microfts2 DB
- [x] C1: search_grouped mode dispatch — added "fuzzy" case (opts.Fuzzy=true, query stays). UI replaces "about" button with "fuzzy".

- A22: R753 (tagPattern/tagblock regexes unchanged) — verified by absence, no design artifact needed
- [ ] O24: Pubsub: SessionID on ScheduledEvent not used in fire() delivery — events fire to all sessions, not per-subscriber. Wire per-session filtering when needed.
- [ ] O25: Pubsub: writerID always empty string — self-notification exclusion (R798) cannot trigger. Wire actual session ID through indexer when session-aware indexing exists.
- [x] O26: Pubsub: ExtractTagValues only matches first tag per line on compound tags — subsequent tags in compound lines won't fire subscriptions. Needs RE2-compatible non-greedy or two-pass approach.
- [ ] O27: Pubsub: ErrorReporter uses nil — tmp:// append now available (R909), wire TmpErrorReporter to use it.
- [x] O28: Pubsub: Watchdog results not persisted — Watchdog() returns results but no caller writes them to tmp:// yet. Wire when tmp:// append lands.
- [ ] O29: Pubsub: No unit tests for PubSub, EventScheduler, Watchdog, or CLI commands
- [x] O30: Lua dead code: Source:makeNode() no longer called after mcp.listSource migration. Source._missingPaths also unused. Safe to remove.
- [ ] O31: Inherited new() on ui-engine prototypes captures root prototype in closure — creates Object type instead of target type. Workaround: use rawget to detect type-specific new(), fall back to session:create. See R846-R848.
- [ ] O32: No unit tests for mcp.listSource — testable with mock Config
- [ ] O33: No unit tests for scheduling: ParseDateValue, log file read/write, EnsureUpcoming, ScanScheduleLogs, crankForward
- [x] O34: (obsolete) day-bucket Store wiring abandoned — event management taken out of the DB; the indexer arms the in-memory priority queue via EnsureUpcoming. See schedule-record-only.md.
- [x] O35: Lua APIs now registered (2026-06-25): mcp.scheduled, mcp.reschedule, mcp.tagComplete, mcp.fileStatus (R893-R896, server.go:registerLuaFunctions); mcp.subscribe (R897-R898) was already live at server.go:5647
- [ ] O36: Event payload does not yet carry IsScheduledFire flag (R878) — publisher delivers same Event type for both scheduled fires and tag changes
- [ ] O37: R892 — no dedicated Lua/mcp API for gap-detection results. Gap detection itself IS implemented via the @check-gap: lifecycle: fire writes @check-gap:, ResolveCheckGapsFromAcks compares vs @ack: (AckCoversDate), ScanCheckGaps(7) surfaces unresolved within lookback → tmp://watchdog/missed-events at startup (server.go:399). R889/R890/R891 anchored there 2026-06-30 (rescued from this gap's stale "not implemented" wording). Open: is R892 satisfied by Franklin reading that tmp doc via the existing mcp:search/fetch Lua bindings (→ NATURAL), or does it want a dedicated gap binding? Deferred for Bill.
- [ ] O38: No unit tests for: ParseAcks, AckCoversDate, handleScheduleSearch, handleScheduleChange, CheckScheduleConfig, cmdSchedule
- [ ] O39: handleScheduleChange uses strings.Replace matching trimmed value in untrimmed line — fragile for lines with unusual leading content
- A23: R980 (calendar virtual items from recurrence specs) — deferred to Lua/UI work
- [ ] O40: No unit tests for write actor: enqueueWrite, startNextWrite, ScanAsync, RefreshAsync
- [ ] O41: R1066: deferred-schedule pattern (pendingSchedule/DrainSchedule) not yet removed — schedule I/O still deferred rather than running in write goroutine
- [ ] O42: No unit tests for editor endpoints: handleSearchGrouped, handleTagComplete, handleTagValues, handleSave, handleSetTags
- [x] O43: handleTagValues reads files to extract values — O(files) I/O on each completion request. Store tag values in the index during indexing for O(1) lookup when this becomes slow.
- [ ] O44: handleSave allows writing to any indexed file — no authorization check. Acceptable for local use; revisit if ark ever serves untrusted clients.
- A24: R1098 (CORS) — same-origin, no explicit headers needed for localhost. Revisit if editor loaded from file:// origin.
- [ ] O45: No unit tests for V record Store methods: UpdateTagValues, AppendTagValues, RemoveTagValues, QueryTagValues, TagValueChunks
- [ ] O46: RemoveTagValues scans all V keys to find one fileid — O(total V records). Add reverse index (VF prefix) if profiling shows this is slow.
- A25: R1107 (V records rebuilt by ark rebuild) — rebuild already regenerates T/F/D; V follows same pattern, no separate design artifact needed
- A26: R1112 (Lua mcp:tagComplete should use V records) — deferred until Lua-side tag completion is implemented
- [ ] O47: R1115: WithAppendChunkCallback not yet wired in append paths — tags still extracted from tagWindowForAppend (R1127). Wire when the append path gains incremental chunk re-embedding (EC records)
- [ ] O48: Editor JS bundle not in release pipeline — Makefile must copy ark-markdown-editor.js to zip-graft for ark install
- [ ] O49: No unit tests for content fetching: handleContentFetch, handleContentView, handleContentRaw, contentPath
- A27: handleContentView reads file even for markdown (only needs path validation) — acceptable, keeps contentPath shared
- [ ] O50: No unit tests for content view/edit toggle: renderMarkdownForContent, contentLinkRewriter, ink-mde integration
- A28: R1200-R1215, R1222-R1224 (tag search panel UI) — TypeScript-only, no Go CRC card. Traced to specs/tag-search-panel.md
- A29: R1255-R1265 (spectral search UI — two-phase results, toggle, throttling) — TypeScript-only, no Go CRC card. Traced to specs/spectral-search.md
- [ ] O51: No unit tests for handleShowInFolder endpoint
- [ ] O52: No unit tests for Librarian: QueueExpand, DrainPending, WaitForRequest, WaitForResult, FuzzyMatchTags, fuzzyMatch, fuzzyMatchWords, trigrams
- [ ] O53: No unit tests for expansion CLI subcommands: --wait, --fuzzy, --search, --result, --error
- [x] D7: R1317-R1325 (use vs mention filtering for tag embeddings) — designed in spec and requirements but not yet implemented in ExtractTagValues or EV record writing
- [x] D8: R1317-R1325 (use vs mention filtering) — four heuristics: no preceding space, odd quote count (all strategies), fenced code blocks, indented code (markdown only). Skip mentioned tags during extraction — no V, T, F, or EV records.
- [ ] O54: Tag search panel UI not yet implemented (TagSearchWidget fires search but has no panel to display results)
- [ ] O55: innerHTML for non-markdown previews — sanitize if content is untrusted
- [ ] O56: No search deduplication/cancellation for in-flight requests
- A30: R1329 (packaging) is a build concern — documented in design.md cross-cutting, no CRC card needed

- A31: R1368-R1371 (package structure) — build/config concern, no CRC card needed
- A32: R1374-R1376 (extraction scope — what stays in markdown-editor) — verified by absence of move, no design artifact needed
- [ ] O57: No unit tests for Store.MatchTagNames, Store.MatchTagValues
- [x] O58: No unit tests for TagContainsChunkFilter or tag-contains mode in BuildChunkFilters — both retired in the sigil-syntax migration (T65), no longer applicable
- [ ] O59: No integration test for resolveTagChunks + GroupTagChunks end-to-end (structured tag query → V-record chunkIDs → direct chunk lookup)
- [ ] O60: No unit tests for wrapTagElements — tag pattern matching, idempotency, HTML attribute avoidance
- [ ] O61: ark-search-element.js symlink not in install/release pipeline — must be added to Makefile like ark-markdown-editor.js
- A33: R1500 (markdown path unchanged) — verified by absence, no design artifact needed
- A34: R1502 (/raw/ unchanged) — verified by absence, no design artifact needed
- A35: R1503 (/fetch unchanged) — verified by absence, no design artifact needed
- [ ] O62: No unit tests for DB.AllChunks
- [ ] O63: No unit tests for chunked content rendering in handleContentView — **narrowed 2026-07-20** (#41 piece 4): test-ContentView.md → `contentview_test.go` now covers the markdown chunk walk, the `?range=` single-chunk view, the non-markdown chunk loop, the ranged unchunked wrapper, and the unindexed fallback, driven through the real handler. Still uncovered, each needing a fixture disproportionate to write today: PDF page aggregation (`renderPdfChunksByPage`) and PDF single-chunk preview (`renderPdfPreview`) need a real PDF; the chat-jsonl role-grouping loop (`openRoleGroup`/`closeRoleGroup`) needs chunks carrying `role` attrs, which only the JSONL chunker produces.
- [ ] O64: No unit tests for ChunkStats, NewTokenizer, printChunkStats
- [x] O65: Embedding model not tracked in DB — switching the `[embedding] model` in ark.toml silently mixes vectors from different models. Store model filename in the index, detect mismatches on startup.
- [ ] O66: No unit tests for DiffConfig, ApplyConfigChanges, config recover, server startup gate
- [ ] O67: No unit tests for cmdFiles --status, --detail, percentileInts (the `matchBaseSet` half retires into Matcher under #51 — its coverage lands in test-Matcher.md / test-FilterStack.md instead)
- [ ] O68: No unit tests for Store EC/EF record methods: WriteChunkEmbedding, WriteChunkEmbeddingBatch, ReadChunkEmbedding, WriteFileCentroid, ReadFileCentroid, ScanFileCentroids, RemoveFileChunkEmbeddings, DropChunkEmbeddings
- [ ] O69: No unit tests for Librarian BatchEmbedChunks, embedWithTierCtx, flushBucket, multi-context ensureModel/unloadModel
- [x] O70: Crash-orphan centroid drift: if EC records are written but EF centroid write is interrupted, the centroid will be stale on next run. The seeded-from-EF path trusts efCount, missing any orphan EC records beyond that count
- [ ] O71: Per-chunk ReadChunkEmbedding for partially-embedded files is O(N) index reads. Could use prefix scan with EC+fileID to batch-check existing chunk indices
- [ ] O72: AllChunks internally calls CheckFile — a variant accepting pre-resolved fileID would eliminate one redundant lookup per file in BatchEmbedChunks
- [x] O73: PDF chunker: paragraph gap threshold (1.5x) too strict for tightly-spaced documents like cover letters
- [x] O74: PDF chunker: CJK text extraction unverified with seehuhn library
- [ ] O75: PDF chunker: no test design (test-PDFChunker.md)
- [ ] O76: Overlay search broken for all tmp:// documents (pre-existing, not PDF-specific)
- [x] O77: PDF chunker: truncated PDFs with recoverable xref tables fail seehuhn's strict xref parser (error: 'xref: table at byte N: strconv.ParseInt: parsing "trailer <<"'). pdftotext and other tolerant parsers recover these. Currently surfaced as one log line per scan via FileChunks; the empty-file-set doesn't help because the files are non-empty. Needs a fallback parser strategy.
- [x] O78: PDF chunker: contiguous heading lines produce separate heading chunks instead of being merged into one. Resumes with multi-line section titles fragment.
- [x] O79: PDF chunker: heading + following paragraph should merge into one chunk (spec R1632/R1633 says 'a heading and the body text following it form a heading chunk' but the implementation splits on heading/body transition). Search UX suffers when many short heading-only chunks surface as long, thin result rows.
- A36: R1624, R1625, R1626, R1627, R1628, R1629, R1631, R1632, R1634, R1636 (PDF span-level extraction and structure detection) — superseded by pdftext. R1624 → R1729 (library swap); R1625–R1634, R1636 → R1730 (pdftext's Blocks replace our in-house structure detection)
- A37: R1652, R1653, R1654, R1655, R1656, R1657, R1658, R1660 (byte-stream salvage codepath) — superseded by R1734 (pdftext emits Salvage as a BlockKind inline with structured blocks; no separate in-ark salvage path)
- A38: R1661, R1662, R1663, R1664 (blank-line filtering for ONLYOFFICE-style PDFs) — superseded by R1729 (line-level layout handling is pdftext's responsibility)
- A39: R1669, R1674 (tag rect from line spans, first-line-only for wraps) — superseded by R1735, R1736 (tag scan uses Block.Chars; rect unions all covered glyph BBoxes including wrapped lines)
- A40: R1723, R1657, R1658 (salvage at page 0 with no rect) — superseded by R1737 (salvage keyed at actual page, carries Block.BBox)
- [ ] O80: No unit tests for parseFilterStack, formatFilterStack, or -parse output. **Partly discharged 2026-07-21 by #51:** `parsePathFilterStack` — the path-only subset the five non-search commands use — is covered by test-FilterStack.md → cmd/ark/main_test.go (polarity, pass-through, double-dash normalization, negative-only, anchoring idempotence, pointing-error message). What remains is the search walker itself: `parseFilterStack`'s mode vocabulary and bare-term coalescing, `formatFilterStack`, and the `-parse` round-trip.
- [ ] O81: No unit tests for files mode in BuildChunkFilters
- A41: -about as chunk filter (AboutChunkFilter) not yet implemented — requires embedding model in filter path. -about works as primary search only.
- [x] O82: About chunk filter requires configured embed_cmd/query_cmd in ark.toml — currently `[embedding] model` is set (Librarian path) but query-time embedding path is not. vec.Search fails silently.
- [ ] O83: About filter in CLI local path (no server) silently skips — Librarian only available when server is running
- A42: R547-R562 (ark vec bench) superseded by R1790-R1801 (ark embed subcommands)
- A43: R1302-R1305, R1587 (ark embed flat flags) superseded by R1790-R1801 (ark embed subcommands)
- A44: R1834 (old EC key format superseded by R1833) — no design artifact needed
- A45: R1861 (R1598/R1607 superseded by R1833/R1849) — no design artifact needed
- A46: R1817-R1829, R1832 (embed dedup high-water tracking) superseded by R1847 (chunkID dedup)
- A47: R1868-R1872 are deferred or scope-negative requirements from the microfts2-abi-catchup migration: they declare what this catch-up does NOT do (use Locator field, implement AppendAwareChunker, consume FileIDCount.Count, etc.). No inline code coverage is expected; the deferrals are owned by the chunkid-tag-store migration. The migration spec body documents the intentional non-implementations.
- T1: R1598 retired by R1833 (EC key moved from (fileID, chunkIdx) to chunkID via ec-rekey migration)
- T2: R1600 retired by R1836 (WriteChunkEmbedding signature changed to single chunkID arg via ec-rekey)
- T3: R1601 retired by R1838 (ReadChunkEmbedding signature changed to single chunkID arg via ec-rekey)
- T4: R1607 retired by R1849 (EC deletion on re-index moved to microfts2 callback path (per-chunkID); see also R1850 R1851)
- T5: R1802 retired (Orphan EC check reworded post-rekey: chunkID with no C record in microfts2 (per R1855); old fileID/chunkIdx framing obsolete)
- T6: R1803 retired (EF/EC count mismatch reworded post-rekey: count must match unique chunkIDs in file's F-record list (per R1857); old per-file EC framing obsolete)
- T7: R1804 retired (Missing EC check reworded post-rekey: chunkIDs with C records but no EC record (per R1856); old per-file framing obsolete)
- T8: R1099 retired by R1281 (V record key gained trailing tvid varint via tag-embeddings work (pre-migration-workflow); landed in tag-embeddings.md)
- T9: R1110 retired by R1309 (Direct (tag,value) lookup is no longer possible without tvid; prefix scan now returns the one record with tvid in key suffix (pre-migration-workflow))
- T10: R1083 retired by R1876 (T count semantic shifted from files-with-tag to chunks-with-tag (chunkid migration))
- T11: R126 retired by R1899 (File removal no longer touches F directly; orphan-chunkid callback drives F/V/T cleanup)
- T12: R1100 retired by R1873 (V record value: packed chunkids instead of fileids)
- T13: R1281 retired by R1873 (V key kept its tvid suffix; value semantic shifted fileids→chunkids)
- T14: R1311 retired by R1875 (F record value layout preserved but key shifted from F[fileid][tag] to F[chunkid][tag])
- T15: R1312 retired by R1899 (Cleanup driven by orphan-chunkid callback, not file-removal F-scan)
- T16: R1313 retired by R1900 (Per-chunkid V cleanup, not per-fileid)
- T17: R1314 retired by R1900 (removeFileidByTvids removed; orphan-chunkid callback handles cleanup)

- T18: R2 retired (2026-04-28 microvec-to-ec-search)
- T19: R5 retired (2026-04-28 microvec-to-ec-search)
- T20: R32 retired (2026-04-28 microvec-to-ec-search)
- T21: R39 retired (2026-04-28 microvec-to-ec-search; covered by R1832-R1845 EC path)
- T22: R40 retired (2026-04-28 microvec-to-ec-search; chunkid is the embedding key now)
- T23: R42 retired (2026-04-28 microvec-to-ec-search; covered by R1899-R1901 callback cleanup)
- T24: R44 retired (2026-04-28 microvec-to-ec-search; covered by R1899-R1901 callback cleanup)
- T25: R1125 retired (2026-04-28 microvec-to-ec-search; no microvec append path)
- T26: R1897 retired (2026-04-28 microvec-to-ec-search; no vec.AddFile)
- T27: R7 retired by R1911 (2026-04-28 microvec-to-ec-search)
- T28: R30 retired by R1912 (2026-04-28 microvec-to-ec-search)
- T29: R48 retired by R1915 (2026-04-28 microvec-to-ec-search)
- T30: R52 retired by R1916 (2026-04-28 microvec-to-ec-search)
- T31: R1116 retired by R1913 (2026-04-28 microvec-to-ec-search)
- T32: R1906 retired by R1926 (2026-04-28 microvec-to-ec-search)
- [ ] O84: EmbedCmd/QueryCmd config fields are vestigial post-microvec removal — should be deleted from Config, Store I records, and CLI flags
- T33: R1927 retired (2026-04-28 about-multi-search amendment; only one request kind (top-K) needed)
- T34: R1933 retired (2026-04-28 about-multi-search amendment; centroid + chunk filter use different shapes (threshold vs top-K))
- A48: R523, R524 are negative requirements (no changes to microfts2 API / fsnotify coordination) — un-anchorable by design. Their fulfillment is the absence of changes, not the presence of an artifact.
- T35: R701 retired (bigram strategy removed)
- T36: R702 retired (bigram strategy removed)
- T37: R808 retired by R853 (schedule moved to ark.toml config + day-bucket indexing (R853-R855))
- T38: R826 retired by R868 (scheduler reads day buckets at startup, not subscription-triggered (R868-R870))
- T39: R827 retired by R853 (zero overhead unless tag is in ark.toml [schedule])
- T40: R828 retired by R868 (scheduler fires to all listening sessions, not per-subscription)
- T41: R1028 retired (day bucket LMDB indexing replaced by month buckets (obsolescence marker for R866))
- T42: R1029 retired (TF reverse index for deletion no longer needed (obsolescence marker for R871))
- T43: R1030 retired (TD JSON array no longer needed (obsolescence marker for R911))
- T44: R1031 retired (ack status embedded in day buckets no longer needed (obsolescence marker for R912))
- T45: R1032 retired (dayBucketsFromLogFile no longer needed (obsolescence marker for R1019))
- T46: R1042 retired (@ark-event-fired: log entries no longer needed for gap detection (obsolescence marker for R870))
- [x] I1: R1951 (shared tvid map) — to be resolved when crc-TvidMap.md lands. Subpoint 3 specifies the shared resolver ([specs/tvid-map-overlay.md](../specs/tvid-map-overlay.md), R1953–R1969); TmpTagStore moves from `(tag, value)` strings to tvids in the same change.
- [ ] O85: ExtMap state mutation isn't transactional with the `db.Update` — if microfts2's commit aborts, the in-memory maps may be briefly inconsistent. Convergence is restored by ExtMap.Rebuild on next DB.Open. Acceptable per design (.scratch/EXT-V-F.md, multi-file batch convergence).
- [ ] O86: No tests for @ext storage layer — test-ExtMap.md and integration coverage of multi-set V, X record CRUD, and the canonical re-resolution flow not yet written. **Narrowed 2026-07-20** (#41 Pass 2a): test-ExtAnchor.md → `ext_anchor_test.go` now covers one end-to-end slice — author an anchored `@ext`, index, Rebuild, and read the routing back through `ExtRoutingsForTargetChunk` — which is the path that would have caught the always-empty `TargetAnchor`. Multi-set V, X record CRUD, and re-resolution remain uncovered.
- [x] O87: @ext targets that resolve to overlay (tmp://) chunkids are logged-and-skipped in applyIndexExt. Full support needs (a) in-memory overlay E-records parallel to TmpTagStore — diagnostics that live and die with the session, since persisting them would outlive the context that produced them — (b) overlay-aware chunkFileID via Store.filesForChunk, (c) ExtMap state for overlay chunkids in chunkToTargets/fileidToTvids/targetToChunk, rebuildable from session state on startup. Tracked in PLAN.md.
- [ ] O88: No tests yet for @ext overlay (tmp://) target routing — covers four routing scopes, overlayRoutings/overlayValues lifecycle, lock-flap-free per-target dispatch, TmpTagStore→ExtMap cleanup hook, and the ark errors API. Belongs alongside O86.
- [ ] O89: ark errors CLI command not yet implemented. ExtMap exposes RecordOverlayError/AddOverlayError/OverlayErrors/ClearOverlayErrors per R2030; CLI surface (PLAN.md V2.5) needs to consume them via dump/clear/add subcommands.
- [ ] O90: Multi-source tvid_ext edge case predates overlay routing: two source chunks with identical @ext value text share a tvid_ext, so cleanup of one source incorrectly clears the other's contributions from targetToChunk and the overlay maps. Pre-existing — not regressed by overlay work — but visible in overlay flows when persistent and overlay sources happen to write the same @ext line.
- T47: R2077 retired (pdftext.Block.BBox already provides heading rects; PDFChunker already emits rect in chunk Attrs. No upstream pdftext change needed.)
- [ ] O91: Tag-overview routing emission regression: fresh @ext routings stopped registering after several restart + cleanup cycles in dev DB. Pristine pre-implementation binary has same behavior — accumulated index state, not code. Workaround: ark rebuild. Investigate if reproducible from clean state.
- [ ] I2: R2063 R2064 width persistence uses localStorage as Stage B substrate — HostAPI/I-record swap deferred (Go endpoint work needs its own mini-spec pass). Functional persistence works; per-machine instead of per-DB.
- [ ] I3: R2032-R2064 R2065-R2072 R2081-R2084 tag-overview frontend Rs are referenced in tag-overview/src/tag-overview.ts via range comments rather than per-Rn inline refs. Coverage exists; granularity coarser than minispec validate expects.
- [ ] O92: Touch peek (R2042, R2044) deferred — desktop hover peek lands; touch tap conflicts with row-click scroll. Needs separate tap target (long-press, peek-toggle icon) or mode-specific hit area.
- [ ] O93: R2082 PDF body indicator positioning is a stub — server emits <ark-ext-tags rect=...> but the bundle does not yet position the indicator over the <pdf-chunk> canvas at the rect coordinates. Heading-overlay positioning works; ext-tags overlay does not. Needs <pdf-chunk> coordination.
- [ ] O94: ExtRoutingsForTargetChunk per-chunk read txn — handleContentView and renderPdfChunksByPage call it inside a per-chunk loop, opening N read txns. Cheap individually; for 100+ chunk files worth batching to one txn per request via an ExtRoutingsForTargetChunks([]uint64, *DB) variant.
- [ ] O95: No automated tests for tag-overview frontend — verified manually via Playwright across modes, filter, category, resize, peek, autotrack. Vitest/Jest harness for tag-overview.ts plus a Go test for renderExtTagsBlock and assignSidebarIDs would lock in behavior.
- A49: R2103-R2107 are document-level requirements about specs/cli-commands.md itself (canonical inventory, exhaustive flag tables, verification target). They have no implementation in code — the spec is the artifact. Same pattern as record-formats.md, which is anchored in design but has no R-numbers.
- T48: R21 retired by R2133 (2026-05-04 pattern-anchoring (single/double slash semantics for filesystem-absolute vs source-anchored))
- T49: R342 retired by R2138 (2026-05-04 reconcile-sweep (cycle gains sweep step before scan))
- T50: R2134 retired (2026-05-04 shadow-rule-incoherent (include wins per R10, so blanket excludes are valid))
- T51: R2135 retired (2026-05-04 shadow-rule-incoherent)
- T52: R2136 retired (2026-05-04 shadow-rule-incoherent)
- T53: R2137 retired (2026-05-04 shadow-rule-incoherent)
- T54: R12 retired by R2143 (2026-05-04 default-replace-semantics (top-level patterns are defaults; per-source patterns replace them))
- T55: R13 retired by R2144 (2026-05-04 default-replace-semantics (per-source replaces, not adds))
- T56: R26 retired by R2145 (2026-05-04 default-replace-semantics (TOML keys renamed to default_include/default_exclude))
- [ ] O96: Librarian-level ED tests (rebuild regenerates ED, BatchEmbed writes ED for missing pairs) require a real GGUF model and are not run by 'go test'. Store-level ED tests in store_test.go cover R2151-R2162 at the store layer; the model-side path is exercised manually after each model swap.
- A50: R2246: Lua API mcp.sweepHotCorrelations() deferred — CLI subcommand 'ark sweep correlations' lands the invocation surface for 1E; the Lua wrapper will land alongside the curation view UI (Phase 1F) when the Lua binding is needed.
- A51: R2248: Cron-via-tag triggering deferred to a follow-up slice (the 'small extension' described in CURATION-VIEW.md). Sweep invocation in 1E is direct (CLI / Lua / Go); scheduler integration arrives separately.
- T57: R237 retired by R2271 (2026-05-11 chat-jsonl emit-all: lines without extractable text now emit raw-line chunks instead of being dropped)
- A52: R2306: (scope boundary) no event-history buffer; current state is in tmp:// doc tags at subscribe time, subscribers see live events only
- A53: R2307: (scope boundary) HTTP POST /subscribe and ark subscribe CLI surfaces are unchanged; they consume the centralized publish via R2281 without surface-contract changes
- A54: R2310: (scope boundary) compression is intra-batch only; events for the same (path, tag) in successive Listen batches are not coalesced
- A55: R2311: (scope boundary) subscribe-before-doc-exists is valid; events fire on first AddTmpFile after subscription registration
- A56: R2280: (scope/historical) internal callers that previously skipped publishing — bug surface closed by R2281 centralization, no separate code artifact needed
- A57: R2301: (lifecycle) server shutdown stops listening goroutines via existing flib shutdown path — no new explicit code, falls out of WithLua + listening-goroutine teardown
- A58: R2305: monitor 'since' semantics reuse existing Store.RecordSerial and Store.WalkRecordsSinceSerial (R2174-R2193); no new code in this slice
- A59: R2308: (scope boundary) no handle-based cancellation exposed from Lua — replace-by-(session,tag) via re-subscribe is the cancel; no code artifact
- A60: R2309: (scope boundary) Go PubSub.Subscribe/Cancel APIs unchanged — append semantics + value-pattern cancel preserved for HTTP and direct Go callers; no code change required
- A61: R2312: test-as-subscriber pattern — codified in test-TmpSubscription.md and exercised by the test files; no production-code artifact
- A62: R2314 ark-connections agent file lives at .claude/agents/ark-connections.md (external to Go code)
- A63: R2335-R2338 are scope-boundary requirements (deferred 1G work) — intentionally have no implementation
- A64: R2339-R2343 are test-only requirements covered by connections_test.go (validator scans non-test files for impl coverage)
- [x] O97: Tag source parity — unit tests deferred. Live verification via UI search 'shopping' in contains-name mode confirmed 2 expected hits. Methods touched: ListTags, TagCounts, QueryTagValues, FileTagValues, MatchTagNames, MatchTagValues, AllTagsForChunk plus ExtMap.VirtualTagNames/VirtualTagValues/RoutedTagsForChunk and TmpTagStore.TagNames/TagValuesForTag/TagCounts. Tests should cover each method picking up an ext-only tag, a tmp-only tag, and an inline tag with parity.
- T58: R1987 retired by R2366 (narrower forms formalized in R2365–R2379 (specs/at-ext-parsing.md grammar))
- T59: R1995 retired by R2380 (extByAnchor keys by BASE only — narrower stored alongside tvid_ext for resolve-time evaluation)
- [ ] I4: R2379 (workshop UI surfaces non-conforming range strings loudly) awaits the /ui-thorough pass — Go primitives already expose the needed state (locator falls back to bare or string-fallback when range is non-conforming, surfaced via mcp.suggestExtLocator).
- [ ] O98: R2402-R2403 ChunkTextByID does two index+file-read passes — ChunkInfo and ChunkText each call db.fts.NewChunkCache() which re-reads the underlying file. Acceptable at workshop cadence (per-card, low frequency); revisit if profiling shows this dominates.
- [ ] O99: R2408-R2409 SweepHotCorrelationsAsync frees the Lua VM but the inner closure still holds db.writing=true for the entire sweep (16s from-scratch). Pre-existing property of the sync sibling bridge — fix requires re-architecting SweepHotCorrelations to enqueue per-tag closures rather than running the whole sweep inside one enqueueWrite. Workshop UI mutations queue behind in-flight sweeps.
- [ ] O100: R2402-R2410 No unit tests yet for the four new bridges (mcp.chunkText / mcp.parseTagBlock / mcp.tmp_get / mcp.sweepHotCorrelationsAsync) and their backing Go methods (DB.ChunkTextByID, DB.TmpContent, Librarian.SweepHotCorrelationsAsync). Live verification deferred to the upcoming /ui-thorough pass when the workshop's slice B/C consumes them.
- [ ] O101: R2416-R2420 curate-pin inline JS and CSS duplicated between install/html/content-markdown.html and install/html/content-plain.html (~85 lines each). Extraction to install/html/curate-pin.js + curate-pin.css served from ~/.ark/html/ deferred; v1 keeps templates self-contained while the feature is exercised. Re-evaluate when a third content template arrives or when divergence appears.
- [ ] O102: R2415 handleContentView's new fileID lookup (db.fts.CheckFile(path)) plus the existing ChunkIDsForPath call each open a separate microfts2 read pair (CheckFile + FileInfoByID). A combined ChunkIDsAndFileIDForPath(path) helper would cut one read pair on the full-file and JSONL rendering paths. Workshop cadence makes the current cost acceptable; revisit if profiling shows content-view dominates.
- [x] O103: R2419 PDF chunks (rendered as <pdf-chunk> rather than <div class="ark-chunk">) currently get no curate-pin button. A parallel hook in pdf-chunk-element.ts would mirror the content-view selector. Out of scope for v1 of the curate buttons.
- [ ] O104: R2423 PDF chunk hover-outline shows transparent border by default and reveals dashed outline on :hover. The 1px outline may obscure tight ark-tag overlays at the page rect edges. If reports of cluttered overlap arrive, switch to a lighter affordance (focus ring on the pin button only, or rely on the existing ark-tag border on hover).
- [ ] O105: R2421-R2422 ark-curate-region positioning re-runs only on render() — no rescaleBand re-run hook yet. PdfChunkElement.handleResize switches scaleBand → re-renders; the regions get repositioned implicitly. If scaleBand-stable resizes start drifting visibly, expose positionRegions to the CSS-only resize path the same way positionHitRegions is.
- [ ] O106: R2428 PDF stale-index migration was manual (Bill removed all PDFs and let the watcher rescan after the fix landed). No automated detection or rebuild trigger for the missing-attrs state. A startup check that scans for PDFs with missing content_offset/content_len attrs and queues a refresh would prevent future installs from carrying the same staleness past an upgrade.
- [ ] O107: R2428 The microfts2 collectChunks dispatch policy 'prefer Chunker over FileChunker when both are implemented' is a footgun: any binary chunker that registers both interfaces (for tmp documents + indexed files) will silently drop FileChunks-specific persistence. PDFChunker's current fix is in-house — it makes Chunks persist too — but the underlying dispatch contract upstream remains a sharp edge for future binary chunkers. Worth filing a microfts2 request for either a marker interface (BinaryChunker / PreferFileChunker) or a dispatch policy that prefers FileChunker when both are implemented.
- [ ] O108: R2426-R2429 No unit tests yet. mcp.extractTagValues behavior (mid-chunk inline tags, @id lines, strategy plumbing) is exercised by the curation workshop UI but lacks a Go-side test. tagValueRegex post-colon gap regression test (an explicit assertion that '@e:\n@c: d' parses as two tags, not one) is missing. PDFChunker.Chunks persistence contract (sealPageBlob runs at index time regardless of dispatch interface) has no test either. Live-verified via 'ark search daneel' timing drop ~10 s -> ~0.4 s after fix + reindex.
- T60: R498 retired by R2431 (2026-05-18 inbox -project broadened)
- [ ] O109: R2432-R2440 No unit tests yet for the new value-aware ExtractResultTags or printTagsBabyFood printer. Suppression-flag combinatorics (hideName, hideValue, noValues/noChunks/noFiles) live-verified only. A small table-driven test (handful of SearchResultEntry fixtures, expected []TagResult; and printer cases for each cfg combination) would lock in the extraction shape and the bullet output.
- [x] O110: R2433-R2434 ExtractResultTags uses 'markdown' strategy for ALL chunks regardless of source. Go/Lua/JSON chunks technically over-include @tag mentions inside comments (no fenced-code skip applies). Acceptable for an agent overview but a per-chunk strategy lookup would tighten correctness. SearchResultEntry would need either a Strategy field populated at FillChunks time or a fileID->strategy map passed through to the extractor.
- T61: R779 retired by R2458 (subscribe --value flag absorbed into sigil syntax (T:V / T=V / T~V))
- T62: R780 retired by R2458 (subscribe --value flag retired)
- T63: R788 retired by R2458 (subscribe --value cancel narrowing replaced by sigil cancel)
- T64: R1469 retired by R2442 (structured tag query (name_tokens/value_tokens/name_match) replaced by primary_tag_query sigil form)
- T65: R1470 retired by R2442 (tag-contains chunk-filter mode retired in favor of unified tag mode with sigil syntax)
- T66: R1472 retired by R2442 (client-side structured tag fields retired in favor of sigil-form primaryTagQuery)
- T67: R1473 retired by R2442 (tag-contains mode retired)
- T68: R1474 retired by R2442 (client name/value match modes encoded in sigil)
- T69: R2128 retired by R2445 (TokenizeTagValue removed; ValueContains uses strings.Fields on lowercased value)
- T70: R409 retired (orphaned numbering gap)
- T71: R413 retired (orphaned numbering gap)
- T72: R832 retired (orphaned numbering gap)
- T73: R833 retired (orphaned numbering gap)
- T74: R834 retired (orphaned numbering gap)
- T75: R1818 retired by R1848 (high-water tracking replaced by chunkID-based EC dedup)
- T76: R1819 retired by R1848 (high-water tracking replaced by chunkID-based EC dedup)
- T77: R1820 retired by R1848 (high-water tracking replaced by chunkID-based EC dedup)
- T78: R1821 retired by R1848 (high-water tracking replaced by chunkID-based EC dedup)
- T79: R1822 retired by R1848 (high-water tracking replaced by chunkID-based EC dedup)
- T80: R1823 retired by R1848 (high-water tracking replaced by chunkID-based EC dedup)
- T81: R1824 retired by R1848 (high-water tracking replaced by chunkID-based EC dedup)
- T82: R1825 retired by R1848 (high-water tracking replaced by chunkID-based EC dedup)
- T83: R1826 retired by R1848 (high-water tracking replaced by chunkID-based EC dedup)
- T84: R1827 retired by R1848 (high-water tracking replaced by chunkID-based EC dedup)
- T85: R1828 retired by R1848 (incremental centroid seeding replaced by full recompute)
- T86: R1829 retired by R1848 (incremental centroid seeding replaced by full recompute)
- T87: R716 retired by R2484 (2026-05-19 --unmatched global pair lookup)
- [ ] D9: Nano test files not yet implemented: test-Nano.md, test-NanoShellTool.md, test-NanoApprover.md, test-NanoSessionStore.md, test-NanoCLI.md (carried over from nano-go's original D1)
- T88: R2515 retired (2026-05-20 nano-env-to-flags: OLLAMA_MODEL fallback dropped; model is set via -m only)
- T89: R2516 retired by R2561 (2026-05-20 nano-env-to-flags: OLLAMA_BASE_URL → --base-url)
- T90: R2517 retired by R2562 (2026-05-20 nano-env-to-flags: NANO_MAX_STEPS → --max-steps)
- T91: R2518 retired by R2563 (2026-05-20 nano-env-to-flags: NANO_APPROVE → --approve-all)
- [ ] O111: R2579 single-shared-View-txn not implemented: substrate helpers (EmbedQuery, ReadChunkEmbedding, ScanTagDefEmbeddings, ListTagDefs, SearchChunks, SearchFuzzy) each open their own txn. Refactor for a single shared txn once profiling justifies the perf cost.
- [ ] O112: 1G doc-body migration: apps/ark/curation.lua still parses legacy ## Themes / ## Shared Tag Candidates sections. The renderer emits both shapes in turbo mode (R2597) but the duplicate emission should be removed after a /ui-thorough pass switches the Lua workshop to the unified ## Proposals section.
- [ ] O113: ark-connections sidecar guard script (.claude/agents/ark-connections.md or equivalent) needs updating to allow sidecar-wait/fetch/result/error positional invocations; old --wait/--fetch/--result/--error flags now exit non-zero.
- T92: R2587 retired by R2643 (2026-05-22 trigram-normalize-jaccard)
- T93: R2621 retired by R2643 (2026-05-22 trigram-normalize-jaccard)
- [ ] O114: discussed-tags: deferred tests from test-Discussed.md — Lua sys.recall + sys.discussed bridge tests, ark.toml TTL config defaults/override/invalid warning, substrate-is-read-only-on-RD snapshot test. Behavior is exercised end-to-end via Go-level tests; add Lua tests when test-Recall.md's Lua harness pattern earns another instance.
- A65: RP/RPE/RR record prefixes reserved for LLM-driven definition proposals (ARK-STATE.md item 1, agent layer). This slice (item 2) covers statistical attach-proposals only (RC/RJ later re-keyed from chunkID+tagname to source_tvid+target_chunkid — R3058/R3059; RF stays chunkid-keyed). Definition proposals (tagname+value+definition keyed, with embedding + reasoning) require an LLM and land with the recall agent. Letters chosen now to avoid collision; record-formats.md notes the reservation.
- [ ] O115: Recall --propose substrate scan: derivation iterates every recalled chunk × every ED record to compute per-tag max cosine. For an N-chunk corpus with M tag values this is O(N·M) cosine compares per --propose invocation. Acceptable at current scale (Bill: "simple first"). Since #36 retired the RF freshness skip, every --propose call recomputes; the compute set is bounded by the surfaced + injected-conversation chunks, not the whole corpus (see O148). Revisit if interactive latency degrades when N·M grows; vector index (HNSW or similar) is the obvious lever.
- [ ] O116: Lua bridge for AcceptDerived / RejectDerived not yet wired — Store API exists (per Bill's front-load-Go-for-UI preference, [[feedback_frontload-go-for-ui]]) and sys.recall surfaces proposed tags via the Lua bridge, but the write-side bridge (sys.acceptProposal / sys.rejectProposal or similar) lands in the next /ui-thorough pass alongside the curation-view accept/reject UI. No mini-spec/frictionless thrash needed when that pass starts.
- A66: R2699 — watcher relies on substrate self-exclusion (R2645); no code anchor by design (delegated non-feature)
- [ ] O117: RecallWatcher integration tests deferred — test-RecallWatcher.md lists ~15 pipeline scenarios (cooldown gate, similarity gate, mark-on-send, propose passthrough, source-dir whitelist, live config reload). Unit tests in recall_watcher_test.go cover pure helpers + SourceQualifies; pipeline scenarios need DB + librarian + chat-jsonl chunk scaffolding.
- T94: R2691 retired (turn-boundary firing makes a separate per-session cooldown redundant (2026-05-25 simple-recall revision))
- T95: R2697 retired by R2734 (per-chunk trigger replaced by turn_duration-armed debounce (2026-05-25 simple-recall revision))
- T96: R2702 retired by R2748 (2026-05-26 simple-recall v2 — curation-doc header @ark-secretary-work replaces DM @ark-recall-fire line)
- T97: R2703 retired (2026-05-26 simple-recall v2 — DM instruction block gone; bias-to-silence is now the recall agent's persona (R2769))
- T98: R2704 retired by R2749 (2026-05-26 simple-recall v2 — '## Recalled for chunk' DM section shape replaced by curation-doc '# Source Chunk:' + '## Candidate:')
- T99: R2707 retired (2026-05-26 simple-recall v2 — DM emission gone; Layer 1 @dm-subject pre-triage no longer applicable)
- T100: R2709 retired (2026-05-26 simple-recall v2 — DM instruction block gone; Layer 3 bias-to-silence is now the recall agent's persona briefing)
- T101: R2710 retired by R2763 (2026-05-26 simple-recall v2 — Layer 4 @ark-recall-acted instrumentation replaced by ~/.ark/monitoring/recall.jsonl)
- A67: The recall assistant/agent-persona control flow that is external to ark's Go codebase: R2890 (per-session secretary spawned + respawned by the session's own assistant via /recall, with session+nonce delivered in prompt + Task description), R2855 (the same assistant running the value-scoped ark-recall-result=<self> consumer subscription), R2866 (the /recall skill that starts both roles), and R2860/R2895 (the secretary persona that drives the loop and judges against the injected conversation). The contract is documented in specs/simple-recall.md; enforcement lives in the .claude/agents/* + skill files (ark-recall-agent.md, recall-agent-guard.sh, recall/SKILL.md), anchored via crc-RecallAgent.md. No Go CRC owns these. The loop machinery itself — subscribe / poll / fire-ordering / content / context-gate / conversation-inject — lives server-side in `ark connections recall next` (R2857/R2858/R2888–R2891, Go-owned in crc-RecallAgentBuilder), shrinking this external surface. (Originally scoped R2775/R2776 → retired T128/T129; daemon-loop reqs R2852/R2853/R2854 → retired T130/T131/T132; seam-3a retired the Luhmann-spawned-daemon reqs R2850/R2851 → R2890, T135/T136.)
- T102: R2700 retired by R2747 (2026-05-26 simple-recall v2 — composeDM call replaced by RecallCurationBuilder write)
- T103: R2701 retired by R2748 (2026-05-26 simple-recall v2 — DM recipient/subject/sender identity replaced by curation-doc head tags)
- T104: R2737 retired by R2749 (2026-05-26 simple-recall v2 — DM ## Recalled for paragraph grouping replaced by curation-doc # Source Chunk / ## Candidate)
- T105: R2738 retired by R2749 (2026-05-26 simple-recall v2 — DM section excerpt blockquote replaced by curation-doc Source Chunk excerpt)
- T106: R2694 retired (2026-05-26 simple-recall v2 — [recall].agent_cmd reservation retired; recall agent is invoked by the assistant via the Task tool, not by a configured command)
- T107: R810 retired by R2783 (2026-05-27 chime-convention (AddChime hardcoded 15m replaced by @chime-15m as one of six standard cadences routed through normal [schedule] path))
- T108: R853 retired by R2830 (2026-05-28 schedule-record-only: tag declaration via per-tag blocks)
- T109: R854 retired by R2831 (2026-05-28 schedule-record-only: default_duration moves to per-tag block)
- T110: R855 retired by R2833 (2026-05-28 schedule-record-only: IsScheduleTag now block-presence-based)
- T111: R856 retired by R2830 (2026-05-28 schedule-record-only: adding/removing tag means adding/removing block)
- T112: R858 retired by R2831 (2026-05-28 schedule-record-only: defaults table relocates)
- T113: R869 retired (2026-05-28 schedule-record-only: day buckets computed from specs, not from removed @ark-event-upcoming)
- T114: R874 retired by R2818 (2026-05-28 schedule-record-only: ScanScheduleLogs is audit-only)
- T115: R875 retired by R2819 (2026-05-28 schedule-record-only: queue populated by EnsureUpcoming pass exclusively)
- T116: R876 retired by R2818 (2026-05-28 schedule-record-only: no @ark-event-upcoming to convert)
- T117: R902 retired by R2819 (2026-05-28 schedule-record-only: EnsureUpcoming computes single next, not forward window)
- T118: R903 retired (2026-05-28 schedule-record-only: @ark-event-upcoming removed; use source @remove)
- T119: R904 retired (2026-05-28 schedule-record-only: @ark-event-upcoming removed; use ark schedule change + @add/@remove)
- T120: R905 retired (2026-05-28 schedule-record-only: @ark-event-upcoming removed; no duplicate check needed)
- T121: R924 retired (2026-05-28 schedule-record-only: no @ark-event-upcoming entry to update)
- T122: R957 retired by R2822 (2026-05-28 schedule-record-only: lifecycle is per-tag)
- T123: R958 retired by R2822 (2026-05-28 schedule-record-only: lifecycle is per-tag)
- T124: R959 retired by R2825 (2026-05-28 schedule-record-only: lifecycle=false fires through pubsub)
- T125: R960 retired by R2822 (2026-05-28 schedule-record-only: lifecycle is per-tag literal)
- [x] O118: (Resolved by #192, 2026-10-30: each malformed value becomes an `@ark-error:` entry in `~/.ark/errors/`; specs/scheduling.md "Schedule parse errors".) Malformed schedule values (ambiguous mm/dd, date+timezone-no-time, and unparseable recurrence rules, formerly O242) are silently skipped during the source-file scan (scheduler.go ParseDateValue callers return/continue on error). Previously they fired at midnight; now they don't fire at all. Could surface to tmp://watchdog/possible-typos so the user notices the typo. Not blocking — R2846 normalization rescues the common dash-form case; only genuinely malformed values are skipped.
- A68: @ark-event-start:/@ark-event-end: marker reads (scheduler.go:656/660) call dateparse.ParseLocal directly, bypassing parseDateTrimmingRaw's malformed-datetime guards (R2846-R2848). Intentional: these parse the scheduler's own machine-written canonical ISO markers, not user input, so the dash-typo and mm/dd-ambiguity guards don't apply. All user-facing parse paths (ParseDateValue, ExtractBounds, @ack:) do go through parseDateTrimmingRaw.
- T126: R2770 retired by R2853 (2026-05-29 retire-oneshot-recall — daemon guard allowlist adds subscribe/listen/context)
- T127: R2773 retired by R2854 (2026-05-29 retire-oneshot-recall — bootstrap skill is recall-loop.md, delegating to ark-recall.md)
- T128: R2775 retired by R2855 (2026-05-29 retire-oneshot-recall — assistant runs result subscription only; daemon owns curate)
- T129: R2776 retired by R2850 (2026-05-29 retire-oneshot-recall — daemon spawned once per generation by orchestrator, not per-fire by assistant)
- T130: R2852 retired by R2857 (2026-05-29 recall-next — agent subscribe+listen+fire-derivation absorbed into ark connections recall next)
- T131: R2853 retired by R2859 (2026-05-29 recall-next — guard allowlist shrinks to next+surface/recommend/close)
- T132: R2854 retired by R2860 (2026-05-29 recall-next — loop condenses to persona; recall-loop.md retired as loop driver)
- [ ] O119: R2872 SurfaceItem own-session gate has no dedicated unit test (needs DB-backed ChunkInfo); the pure predicate sessionFromJSONLPath is covered by TestSessionFromJSONLPath, and the gate is exercised by live recall runs
- T133: R2764 retired by R2874 (2026-06-01 recall-judgment: v2 reject-counter value superseded by v3 signed score)
- T134: R2683 retired by R2881 (2026-06-01 recall-judgment: monotonic-sticky RJ superseded by signed bidirectional axis)
- [ ] O120: ark connections clean has no CLI/handler-level test (RC/RD/RF/RJ/RM wiping in cmdConnectionsClean + handleConnectionsClean). Pre-existing; RM wiring mirrors RD exactly and the Store mechanism (Clear*SurfaceCooldown) is covered by test-SurfaceCooldown.md.
- [ ] O121: ark status -db omits the recall record family (RC/RD/RF/RJ via unrecognized two-byte prefix in recordPrefixOf -> lumped under unlabeled 'R'; HC under 'H'). Pre-existing; RM was added to recordPrefixOf + arkLabels in seam 2, but RC/RD/RF/RJ/HC remain invisible. Add their cases + labels in a status-db cleanup.
- T135: R2850 retired by R2890 (2026-06-01 secretary-pipeline: shared Luhmann-spawned daemon -> per-session assistant-spawned secretary)
- T136: R2851 retired by R2890 (2026-06-01 secretary-pipeline: Luhmann nonce delivery -> assistant delivers session+nonce)
- [ ] O122: Stubborn-recall-next deferred coverage: (1) redial (R2903) and session-keyed-subscription-collision (R2902) lack automated tests — redial is CLI-level and the collision is integration-level; the per-session fire dir-seed (R2901) is unit-tested (TestRecallWatcher_FireSeed). (2) RM surface-cooldown stays chunkid-keyed (resolved loc→chunkID JIT); re-keying it on path:range so the cooldown survives a rebuild is a separate record-format migration, not done here.
- T137: R2749 retired by R2898 (2026-06-02 stubborn-recall-next: curation doc references path:range, not chunkid)
- T138: R2751 retired by R2899 (2026-06-02 stubborn-recall-next: result doc references path:range, not chunkid)
- T139: R2752 retired by R2901 (2026-06-02 stubborn-recall-next: fire counter per-session, dir-seeded, not global)
- T140: R2756 retired by R2900 (2026-06-02 stubborn-recall-next: surface/recommend take -loc path:range, not -chunk N)
- T141: R2904 retired by R2913 (2026-06-03 content-transform rollback — trigram is full-text (tags kept), strip only at EC embed, dedup hash over original content)
- [ ] O123: R2913 test coverage: (1) full-text trigram keeps tags — an indexed chunk with a literal @tag: is found by FTS search; (2) BatchEmbedChunks skips an all-@tag (empty-after-strip) chunk. (1) is harness-only; (2) needs the embedding model. TestStripArkTags already covers the strip primitive.
- [x] O124: crc-Store.md UpdateTagValues/AppendTagValues/RemoveTagValues inline (Rxxx) refs still cite pre-chunkid-migration requirements (some retired: R1099/R1100/R1110/R1311-R1314). Signatures+prose corrected during the TagValueFiles->TagValueChunks reconciliation, but inline refs left as-is to avoid destabilizing minispec coverage. Reconcile to the live code refs (R1873-R1876/R1883 for Update, R1884/R1947 for Append, R1899/R1900/R1947 for Remove) in a focused pass after confirming how validate treats retired-requirement coverage.
- [x] O125: R1102 'Count of files with a given (tag,value) = number of varints' is semantically stale post-chunkid-migration: the V blob is a chunkid multi-set, so the varint count is chunk-contributions, not distinct files (and QueryTagValues' returned Count inherits this). Needs a deliberate semantic correction (files->chunk-contributions), distinct from the fileid->chunkid wording swaps already applied to R1101/R1103/R1105/R1143.
- [x] O126: Recall tag-axis part 2 interim ranking: tagAxisInternalK hardcoded at 50; trigramJaccardWithFloor's 0.1 query-coverage floor weakens the no-model tag-trigram leg on long inputs; normalizeCos's 0.5 floor lets tag-pulled chunks compete at >=0.5 in the single interim pool (Option A fold). All transient — part 3's 2x2 grid + R2912 [recall] config resolve them.
- [ ] O127: Recall 2×2 (part 3): specs/config.md mirror of the new [recall].per_cell_count key is deferred to the migration on-completion fold (recall-substrate-v3.md folding plan step 5). Design notes for tuning: opts.K caps the flat output at min(4×perCell, K); backfill is round-robin across cells (fairness) rather than strict global-score order.
- [ ] O128: Tag-axis tuning knobs (standing; informed by the now-landed R2909 per-cell logging): tagAxisInternalK hardcoded at 50 (top tag-values pulled per input); the shared trigramJaccardWithFloor 0.1 query-coverage floor can zero the tag-trigram leg for short values against long inputs (the vector leg compensates when a model is present). Revisit if the per-cell logs show distortion.
- [ ] O129: Recall chat sub-chunk locator (part 4): the snippet anchor (matched paragraph's first line, capped 60) resolves to the FIRST sub-chunk containing it; a rare collision (two paragraphs sharing that line) resolves to the first — the ext [N] modifier would disambiguate but is deferred with the offset locator (specs/future.md, R2914). Funnel embeds on-the-fly only with a model; no-model path is trigram-only. specs/recall.md algorithm/stencil fold deferred to migration on-completion (after part 5).
- [ ] O130: Part 5 EV leg: enrichProposedTags recomputes display scores for fresh-skip chunks via bestEDSim (ED-only), so an EV-leg-derived proposal shows its ED similarity (possibly 0) rather than its EV similarity. This-call derivations carry the correct EV-inclusive score; the propose decision itself is EV-correct. Display-only, fresh-skip path.
- [ ] O131: Ext-routing threads a raw nilable *bbolt.Tx through runExtRouting/runOverlayExtRouting/applyIndexExt/chunkFileID; a wrong nil reaches fts.ReadCRecord and panics (the R2915 crash). Enhancement: model the transaction as a scope object (Monadic Wrapper) constructed only inside an actor closure, so 'inside a txn' is non-nilable by construction and this whole bug class disappears. Also covers librarian.go flushNow, which today relies on a documented 'call me from the write goroutine' contract rather than a local guard.
- T142: R1302 retired by R1791 (2026-06-07 cli-urfave: ark embed text subcommand)
- T143: R1303 retired by R1792 (2026-06-07 cli-urfave: ark embed bench tags subcommand)
- T144: R1304 retired by R1792 (2026-06-07 cli-urfave: ark embed bench chunks subcommand)
- T145: R1305 retired (2026-06-07 cli-urfave: embed uses local Librarian via withDB, no server (was false))
- T146: R1587 retired by R1793 (2026-06-07 cli-urfave: ark embed bench --ctx subcommand flag)
- T147: R1621 retired by R1792 (2026-06-07 cli-urfave: ark embed bench chunks --parallel subcommand flag)
- T148: R1622 retired by R1792 (2026-06-07 cli-urfave: ark embed bench output (subcommand))
- T149: R2930 retired (2026-06-08 cli-urfave migration complete: legacyDispatch + migratedCommands name-routing deleted; root Action owns unknown-command handling)
- [ ] O132: Bloodhound integration tests deferred: the full OnAppend->jobs->dispatchBloodhound->task-doc path and next's bloodhound-before-curation dispatch priority (both kinds pending) are unit-covered piecewise (scanBloodhounds, RecallBloodhoundOpen/FindingItem/closeBloodhound round-trip) but not end-to-end. R2935/R2936/R2939.
- T150: R2933 retired by R2947 (2026-06-08 level-decoupling: bloodhound gated on its own @ark-bloodhound-result sub, not the shared activation gate)
- [x] O133: Per-capability gate decoupling lacks an integration test: secretaryPresent/bloodhoundEnabled/ambientEnabled gate OnAppend recognition vs ambient-arming independently, but the helpers short-circuit to true when pubsub is nil (the test harness), so verifying 'bloodhound fires without ambient and vice versa' needs a pubsub+subscription harness. R3279 (was R2947)/R2949. **Blocker discharged 2026-07-28 (#80): the harness now exists** — `newPoolWatcher` + `subscribeFinding` in `bloodhound_watermark_pool_test.go` wire a live `PubSub` onto `setupRecall`'s DB (`db.SetPubSub(NewPubSub(...))`) and subscribe a session to a result tag, which is exactly what the nil-pubsub short-circuit was hiding. What remains is writing the gate assertions against it, not building the fixture. Re-scope rather than re-plan when picked up.
- T151: R1274 retired by R2964 (2026-06-11 yzma-embedding: tag_model -> [embedding] model)
- T152: R1588 retired by R2965 (2026-06-11 yzma-embedding: embed_tiers -> [embedding] tiers)
- T153: R1595 retired by R2962 (2026-06-11 yzma-embedding: gollama context API -> yzma ContextParams)
- A69: R2971-R2972 (Makefile pure-Go CGO_ENABLED=0 build + cross-platform release target) — Makefile build/release infrastructure, not Go code (mirrors A11)
- [ ] D10: R2971/R2972 (CGO_ENABLED=0 build + frictionless-style release sweep) deferred — blocked on the LMDB->BBolt migration: lmdb-go links C in BOTH ark's store and microfts2. Makefile left untouched until that lands.
- [x] O134: yzma migration prose-supersede sweep done: residual tag_model/embed_tiers key names + gollama engine descriptions across the docs now reflect the yzma runtime-provisioning model (`[embedding] model`/`tiers`, `ark embed install` for prebuilt llama.cpp libs). Covers recall.md, derived-tags.md, config-tracking.md, vector-freshness.md, vec-bench.md, tag-embeddings.md (static-link note reworded), tag-def-embeddings.md, seq-tag-embed.md, main.md, and the CRC/seq/test design artifacts. Summary specs + ark.toml examples were reconciled earlier.
- [ ] O135: LlamaLibs model auto-fetch (R2969 permits but does not require fetching the GGUF when absent) not implemented — slim downloader fetches libs only; model is configured separately.
- [ ] O136: Rebuild read-only serve (R2984-R2990): no automated test yet — verified empirically (status/search return live + growing counts during rebuild ~30-66ms vs ~14s block; writes refused 503; exit-on-idle). Add a test for WaitWritesIdle and the read-only window.
- [ ] O137: No automated test for the NUL-byte embed guard (R2991/R2992): the path needs a loaded embedding model (GGUF + llama.cpp libs), unavailable in CI. Verified by construction (single tokenize chokepoint strips NUL before yzma) + live re-run of the rebuild that crashed.
- T154: R103 retired by R2975 (2026-06-17 lmdb-to-bbolt: LMDB subdatabase 'ark' -> bbolt 'ark' bucket)
- T155: R249 retired by R2982 (2026-06-17 lmdb-to-bbolt: status map-usage -> file size)
- T156: R251 retired by R2982 (2026-06-17 lmdb-to-bbolt: map-usage computation -> file size)
- T157: R2086 retired by R2981 (2026-06-17 lmdb-to-bbolt: CopyCompact -> bolt WriteTo)
- T158: R1911 retired by R2978 (2026-06-17 lmdb-to-bbolt: MaxDBs/subDB allocation removed (bbolt has no named-DB limit))
- T159: R1306 retired by R2969 (2026-06-17 yzma-embedding: gollama Vulkan/SIGILL-on-Zen2 moot — yzma provisions prebuilt libs)
- T160: R1307 retired by R2961 (2026-06-17 yzma-embedding: local gollama workspace dep retired — yzma binds llama.cpp at runtime)
- T161: R1308 retired by R2967 (2026-06-17 yzma-embedding: CPU gollama build moot — [embedding] backend selects cpu)
- A70: R3003 dispatch-via-proxyOrLocal exceptions (deliberate): cmdStatus + cmdFiles use a proxied-or-local if/else with shared output and fall-through state (convertible later, left for risk); messageInbox falls back to local when the proxy errors (proxyOrLocal would fatal); scheduleSearch is server-required with a non-fallback withDB side-effect; tagVerify refuses with os.Exit(2) when a server holds the index. All are guarded and hang-free.
- T162: R1243 retired by R1379 (2026-06-25 expand-to-curate rename — POST /search/expand renamed to /search/curate, mode field dropped)
- T163: R1244 retired by R1382 (2026-06-25 expand-to-curate rename — immediate curated-results return replaced by requestId + poll (GET /search/curate/result/{id}))
- T164: R1245 retired by R1378 (2026-06-25 expand-to-curate rename — all-in-one server-side pipeline replaced by separate curation step)
- A72: R1 (Ark is written in Go) — meta requirement, not code-anchorable
- [ ] I5: ~235 requirements have design coverage but no inline Rn code anchor (234 genuinely unanchored + R672 false positive) — the genuine anchoring/disposition bucket. Trajectory: 1015 raw → 700 (mini-spec v2.11.0 range + alternation harvest fix removed the tool artifact) → 658 (bucket-(a) anchored the 41 anchored-but-not-harvested refs, plus 2 bonus) → 652 (bucket-(d) implemented + anchored the mcp: D-gaps R893-R898) → 621 (bucket-(b) anchoring pass started: 31 pre-`Rn`-convention impls reclaimed — R3/R4 + 29 main.go command handlers) → 613 (bucket-(b) lane-2: anchored R1904/R933/R1596/R952, retired R1104/R1105/R1117/R1118 with confirmed-implemented overrides) → 608 (lane-2 C/D: A-gapped R1124/R1126 [A73, NEGATIVE], retired R1127→R1895, R1010→R2813, R1011→R2818) → 604 (lane-2 D: retired R979/R976/R977→R2818, anchored R1542 at db.go; R878 left as D-gap/O36) → 602 (E/F tail: anchored R1536 allocIDInTxn, R1762 parseSegmentsAttribute) → 596 (Parallel Indexing R517-R522 folded onto RefreshStale; Haiku-verified, Daneel-gated) → 573 (Search Filtering: all 23 dispositioned, all anchored — R215-R227 + R512-R516 cluster at resolveFilters, plus R228/R229/R943/R945/R946 at owning sites; R227's "WithExcept if only negatives" prose was an unrealized optimization, reconciled at source [search-filtering.md, R219/R227, seq-search, crc-Searcher] since resolveFilters always returns WithOnly(included); stage-1 verify now deterministic code [verify-feature.py], not a Haiku agent) → 551 (Tag Tracking: 20 anchored across indexer/store/db/server/tag_cli; R120 retired→R1874 [T218, chunkid-tag-store F re-key fileid→chunkid]; R130 A-gapped [A74, NEGATIVE — new-tags-emerge-by-use is non-enforcement, no positive site]; record-formats.md already chunkid-correct, but crc-Store.md:37-41 + seq-add.md:60 still name removed UpdateTags/RemoveTags, flagged as separate chunkid-migration residue) → 542 (Chunk Retrieval: all 9 anchored — R108/R115/R116 on FillChunks, R109/R111 on FillFiles, R112/R113 on ChunkResult/FileResult structs, R110 on the mutual-exclusion guard, R114 on the fill dispatch; flag rename --files→--file-content reconciled at source [requirements.md R109-R114, specs/search.md] — no released-doc drift, cli-commands.md was already correct; R112 schema startLine/endLine→range reconciled) → 530 (Config Mutation CLI: all 12 anchored, all clean — R148/R151 on Config.AddSource+AddInclude, R149 on AddInclude/AddExclude, R150 on RemovePattern, R157/R158 on ShowWhy [crc-Config]; R152-R156/R160 on the handleConfig* server handlers [crc-Server]; no retires/AGAPs/rewords) → 525 (Fetch: all 5 anchored, all clean — R161/R162/R163 on DB.Fetch [crc-DB: index-gate then ReadFile = read-approval], R164/R165 on handleFetch [crc-Server], R165 also on cmdFetch [crc-CLI: raw stdout half]) → 517 (Server Lifecycle: 7 anchored + 1 AGAP — R170/R171 on cmdServe, R172/R173/R174/R176 on cmdStop, R175 on the server.go SIGTERM handler; R174 [stop -f → SIGKILL] rescued from a false design-only flag; R177 [remove the defer os.Remove(pidPath)] banked A75 NEGATIVE — satisfied migration action, defer removed in V2.5, no positive site, invariant R176 anchored) → 510 (Fuzzy Search: all 7 anchored, all clean — R738 on DB.SearchFuzzy, R739/R741/R742/R743 on the runSearch primaryFuzzy dispatch [--fuzzy is a primary mode; positional query + filters/proximity/-k/--chunks/--file-content/--tags/--scores/--no-tmp compose via shared opts], R747 on Searcher.SearchGrouped opts.Fuzzy branch, R749 on handleSearch req.Fuzzy branch) → 502 (Enhanced Status: all 8 anchored, all clean — R252/R253/R254/R258 on DB.Status [chunk total, per-strategy tally, source count], R250/R255/R256 on printStatus [output order + MB/GB formatBytes], R257 on handleStatus) → 494 (Sessions: all 7 — R654/R655/R656 on the `ark search --session` flag [proxy-routed, server-required], and the SearchCmd cluster R649/R650/R651/R662 anchored as renamed→SearchOpts per Bill: SearchCmd never existed in code [pickaxe-confirmed; A16 already noted it conceptual], realized by SearchOpts [params+Session+Cache, built CLI/HTTP/Lua, →microfts2 searchConfig via With* in defaultSearchOpts], "submit to session"=Cache threading R1139/R1140; crc-SearchCmd.md + specs/sessions.md + seq-session-search.md all reconciled to realized state) → 456 (Source Monitoring: 36 anchored + 2 retired, 4 deferred per Bill — anchored Phase A ~/.ark source [R338/R339/R341 EnsureArkSource, R340 RemoveSource guard rescued from a false design-only flag], Reconcile lifecycle [R343 startup, R344 configMutate, R345/R346 reconcile() actor-queue dispatch, R347 doReconcile idempotent], Phase B watching [R348/R352-R357/R387/R389-R395 on watchLoop, R349 watchSourceDirs, R350 watchDirRecursive, R359 startup watch-before-reconcile, R388/R392 IsIndexable], Phase C append [R360-R362 DetectAppend, R364/R368 prepareRefresh, R365/R367 executeRefresh — AppendFile confirmed dead so live path anchored], R370 chat-jsonl rename; retired R369/R385→R2273 [T219/T220 — clean-boundary reporting realized by microfts2 AppendAwareChunker, not ark-side per-strategy; crc-Indexer refs removed + source-monitoring.md Phase C prose reconciled]; deferred R363/R366/R386 [append back-seek under open O12] + R371 [generic non-chat JSONL never built → D-gap] — disposition deferred per Bill 2026-06-27) → 427 (Multisearch: 29 anchored, 10 deferred per Bill — anchored multi-strategy search [R585/R591 *multi dispatch, R592 the --multi+about/regex/like-file guard at main.go:1186, R586/R604 buildStrategies, R587/R588/R589/R593/R594/R595/R596/R598/R601/R602 Searcher.SearchMulti, R603 SearchGrouped opts.Multi branch] + messaging-v2 inbox [R525 readInboxFields ark-request/ark-response identity, R530-R534/R539/R540 the inbox CLI post-filter flags --from/--all/--counts, R537/R538 --counts output, R501/R535/R536 the proxy-then-cold-start + --include-archived fetch]; deferred for Bill's call: messaging-v1 @msg cluster R495/R496/R497/R499/R500 [superseded by v2 @status/@ark-request, heir R525 now anchored — retire/reconcile candidate], passive reference tags R526/R527/R528/R529 [documented conventions, no code by design per R529 — A-gap/D-gap], R597 [--proximity "composes with any mode" overclaim: only --multi and --fuzzy honor opts.Proximity, not plain combined/split — reword or implement]) → 416 (Glob Sources: all 11 anchored, all clean — R194 IsGlob, R195/R201 AddSource [globs stored as-is, os.Stat skipped for glob patterns], R200 RemoveSource FromGlob guard, R196/R197/R198/R199/R203 ResolveGlobs [expand+diff, auto-add new dirs, MIA-flag-not-remove, orphan report, filepath.Glob post-tilde], R202 handleSourcesCheck, R204 doReconcile startup sources-check; R196/R201 rescued from false design-only flags) → 411 (Global Strategy Mapping: all 5 anchored, all clean — R205/R206/R207/R208 on StrategyForFile [merge global+per-source, longest-match tiebreaker, per-source precedence, "lines" default], R209 on AddFile [unregistered strategy rejected by microfts2 at scan time]) → 405 (Temporary Documents: 6 anchored, 5 deferred per Bill — anchored R665/R668 on AddTmpFile [in-memory overlay lifetime + tag counts, no LMDB], R683/R684 on defaultSearchOpts WithNoTmp [skips overlay, cheaper than WithExcept], R681 on the --session flag [always proxies], R693 on GetChunks [tmp:// handled inside microfts2]; deferred for Bill's call: onlyIfTmp protocol R677/R678/R679/R680 [superseded — nothing sets OnlyIfTmp; CLI always proxies when a server is up (main.go:1206), and server.go's OnlyIfTmp/204 path is now dead code — retire/reconcile + dead-code removal], R675 [--filter-files/--exclude-files matching tmp:// paths unverified: resolveFilters matches against persistent FileIDPaths, not the overlay — confirm or D-gap]) → 398 (Chat Transcript: all 7 anchored, all clean — R1044/R1048 cmdChats, R1050 findJSONLFiles, R1045/R1047/R1049 renderChat [❯/● markers, ⚙ tools, sidechain filter], R1046 printWrapped word-wrap; **harvest-trap found+fixed**: cmd/ark/chats.go was mapped to no Artifact, so minispec never scanned it for inline Rn refs — the anchors were present but didn't harvest. Added chats.go + connections_doc.go to crc-CLI.md's Artifacts mapping. Repo-wide audit (rederive scans all code, mapped or not): only R672 [known false positive — cites microfts2's R672] is hidden, so the remaining ~398 is real debt, not harvest artifact) → 310 (**ark core CLI feature — all 87 reqs dispositioned**: 86 anchored + R107 retired→R1571 [T221]. Anchored across server.go (HTTP routes R65/R89/R90-R102; serve lifecycle R61-R70 — socket-bind-is-the-lock Highlander, PID-outside-dir, exclusive bbolt lock, reconcile guard), cmd/ark/main.go (CLI command bodies R71-R88, search flags R53-R60, R51 filepath:range output, R29 defaultDB, R88 proxyOrLocal), match.go (glob semantics R9/R10/R15-R20 on Matcher.Classify/Match), config.go (R8/R11/R14/R22/R23/R25/R27 on Config/Source/validate/WriteDefaultConfig/LoadConfig), db.go (R28/R31/R33/R34 init+aliases, R35/R41/R43/R45 Add/Remove/Refresh, R24 ConfigPath, R63 exclusive open), store.go (R6 OpenStore ark bucket, R104-R106 missingKey/unresolvedKey/CleanUnresolved, R1571 IGet/IPut heir), librarian.go (R64 ensureModel warm), search.go (R46/R47 SearchCombined, R49/R50 merge, R53-R56 SearchSplit, R57 intersect), indexer.go (R36/R37/R38 AddFile); R107 [monolithic I-settings JSON blob, sourceConfig+dotfiles] retired→R1571 [per-field IGet/IPut; GetSettings/PutSettings gone] — heir anchored, test-Store.md round-trip + crc-Store.md reconciled. Clean-anchor batch, hybrid cadence — only R107 needed Bill's retire call; Bill stages) → 302 (**Chunk Embeddings — all 8 dispositioned**: R1602/R1603/R1606 on WriteFileCentroid/ReadFileCentroid/DropChunkEmbeddings, R1619 on ScanFileCentroids [centroid = sum/count], R1608/R1618 on the BatchEmbedChunks recompute loop [from-scratch re-sum; running-sum storage], R1604 on the inlined missing-detection [former MissingChunkEmbeddings() now a Pass-1 ReadChunkEmbedding check]. Two judgment calls (Bill): R1618 **reworded** [dropped the never-built O(1)-incremental/remove-subtract claim — git confirms no `sum -=` ever existed; kept running-sum storage + recompute, reconciled requirements.md + chunk-embeddings.md] then anchored; R1623 **retired→R3004** [T222 — file-level `efCount == len(chunkLens)` fast-skip never in any .go file, only req text; oversized-not-requeued goal met by R3004's per-chunk nil-sentinel EC]) → 295 (**Chunk Context Expansion — all 7 dispositioned**: R481/R482 on emitChunkResult [JSONL, one ChunkResult per chunk with path/range/content/index], R483/R484/R488 on db.go GetChunks [direct microfts2.GetChunks, opaque range label, positional order], R486 on FetchChunkContent [error if file not indexed]. R485 **reworded** [claimed "cold-start withDB, no server proxy needed" — code dispatches via proxyOrLocal: proxies to POST /chunks when a server holds the single-process index, else cold-starts; reconciled requirements.md + chunk-context.md + the crc-CLI.md `withDB` prose trap] then anchored at the cmdChunks dispatch) → 286 (**Tag Value Embeddings — all 9 anchored, all clean**: R1285/R1287/R1288 on the librarian.go tag-name embed block [hyphens→spaces, embedding inline in T via WriteTagNameEmbedding, no ET prefix], R1286/R1288 on the tag-value block ["tag: value", colon preserved], R1283 on store.go addChunkIDToVRecord [stable tvid — Lookup-reuse else alloc], R1282 on allocIDInTxn [next_tvid as I record], R1275/R1276 on the librarian.go model-path setup [dbPath-relative; empty/missing → modelPath "" → disabled, trigram fallback], R1279 on resetModelTimer [TTL→unloadModel, next query reloads]. No retires/rewords) → 276 (**Tag Extraction Fixes + Tag Pubsub — both fully dispositioned**, 12 reqs: 7 anchored, 3 retired, 2 D-gapped. Tag Extraction Fixes: R751 on tagRegex [matches anywhere, no `^`], R752 on tagDefRegex [keeps `(?:^|\n)` line-start], R757 on fileLevelTags [full refresh scans whole file]; R754/R755/R756 **retired→R1895** [T223/T224/T225 — the append `tagWindowForAppend` window-backup was removed, boundary handling moved to microfts2's chunker append protocol; tag-extraction-fixes.md "Append-detection tag boundary" section reconciled + crc-Indexer refs removed]. Tag Pubsub: R829/R830/R831 on the Publish @mute check [silences all events, before subscription matching, pubsub-only], R812 on ScanScheduleLogs [in-memory es.pushed cleared on restart, startup re-scan re-fires due]; R813 **D-gapped D11** [variable-date holiday Lua function — planned for ark's apps/ark/init.lua, not yet written; app-layer Lua, out of Go scope; pubsub.md section marked planned], R825 **D-gapped D12** [@ended: event-stop never in any .go file (git-confirmed), only req+spec; pubsub.md section marked planned/unimplemented]. The 2 D-gaps stay in the count as banked-not-pending) → 266 (**scheduling — 10 of 17 anchored, 7 deferred for Bill**: anchored R906 on the fireLogMutate log_cap trim [logs rotatable], R1009 on writeDateIndex [skips ~/.ark/schedule/* to prevent index cascade], R1012 on Config.MatchesScheduleFilterForTag [global excludes always apply, per-tag narrows], R1014 on the reconcile() onWriteComplete wiring [schedule processing deferred outside the DB actor, drained after scan, goroutine], R1015 on handleScheduleSearch [ParseDateValue = same date grammar as schedule tags], R1016 on scheduleParseAction, R1017 on ScheduleTagSummary [tags/defaults/lifecycle/filters], R1020 on util.go ParseDate [2006-01-02 15:04 form — **util.go newly mapped to crc-DB.md**, discharging the harvest-trap latent on it], R1021 on ReloadConfig [updates indexer.config], R1040 on crankForwardAndEnqueue [source spec authority, computed after @remove: exceptions]; all clean ANCHOR — the verifier's "design-only" flags on R1015/R1016/R1017 were false [it greps the literal help string, which lives only in .md]. **Deferred for Bill's call** (genuine judgment, the in-memory/query-time-vs-retired-design tension): R907/R908 [schedule logs are regular indexed ~/.ark files — property, anchor-at-writeDateIndex-skip vs AGAP-NATURAL], R912/R913 [index-time acked/ackText event array never built — no such struct fields exist; realized as query-time QueryRange @ack: merge — retire→R1041/R1043 or D-gap], R1006/R1008 [forward-window @ark-event-upcoming: materialization retired by T117/R2809/R2813 — R1006 retire→R2820; R1008 retire-or-reword: the bound-respect survives in crankForwardAndEnqueue but the upcoming-entry framing is dead], R1013 [tmp:// log path tmp://schedule/HASH.md superseded by R2824's tmp://schedule/TAG/SOURCE-ENCODED — retire→R2824 or reword]) → 261 (**Schedule Lifecycle — 5 of 12 anchored, 7 deferred for Bill**: anchored the @check-gap: gap-detection pipeline — R889/R891 on ScanCheckGaps [unresolved @check-gap: = staleness signal; lookbackDays default 7 at server.go:399], R890 on ResolveCheckGapsFromAcks [compare fired @check-gap: dates vs @ack: via AckCoversDate], R974 on ResolveCheckGap [ack resolution subscription-driven not polled; @check-gap: presence=unresolved, absence=handled] — these three **rescued from O37's stale "gap detection not implemented"** [O37 reworded to cover only R892's surfacing question]; R968 on fire()'s lifecycle=none branch [non-lifecycle tags publish but skip all log writing]. **Note:** the mid-line `CRC:` harvest trap bit again — `// Called at startup. CRC: …` did not harvest R891 [CRC: must lead the comment after `//`]; split onto its own line. **Deferred for Bill's call:** R878 [IsScheduledFire event-nature flag never built — confirmed D-gap O36; crc-EventScheduler `## Does` line 37 overclaims "Event carries IsScheduledFire=true", needs reconcile], R892 [gap-results surfacing — NATURAL via Franklin reading tmp://watchdog/missed-events through mcp:search/fetch vs a dedicated binding — O37], R963 [~/.ark/schedule-archive/ never built → D-gap], R964/R966/R967 [the @ark-event-upcoming: log-materialization lifecycle — convert-upcoming→fired, append-upcoming-NEXT, re-index-log→queue — all retired by R2809/R2813/R2818: the log is pure audit now, the in-memory queue is authoritative via armChunk/crankForwardAndEnqueue, and writeDateIndex skips the log (R1009) → retire→R2818/R2820/R2823], R978 [only-next-occurrence "materialized in the schedule log" — the single-next behavior is live but lives in the queue, not the log → reword→R2820 or retire]) → 258 (**Context Wrapping — 3 of 5 anchored, 2 deferred**: R178/R181 on printSearchResults [ark search --wrap <name> XML output; works with --chunks and --files] + R178 on the cmdFetch wrap block [fetch/files form], R180 on writeEscaped [</tag> → &lt;/tag> escaping keeps wrap XML valid]. Deferred for Bill: R179 [format spec says chunk form is `lines="start-end"` but code emits `range=%q` — same rename as R112's startLine/endLine→range; reword requirements.md + specs/search.md then anchor], R182 [memory/knowledge is an unenforced naming convention — --wrap takes any string → AGAP-NATURAL]) → 235 (**2026-07-01 clean-anchor search.md flag families + verbose/logging — 22 anchored + 1 retired, all Bill-approved where non-anchor**: Tag-only Search [R189 on the `if *tags` dispatch, R190/R193 on ExtractResultTags (tag vocab from results; ExtractTagValues = the indexing extractor), R192 on printTagsBabyFood (--scores → best-score in tag header); R191 **retired→R2433** [T226] — the flat "one tag per line with count" TSV output is superseded by tags-baby-food.md's markdown bullet tree (heir confirmed in code), search.md "Tag-only search" prose reconciled at source]; Scoring Strategy [R573/R579 on the `--score` mode switch (three modes + unknown→error+exit), R577 on the escalation `score=="" || "auto"` gate (auto-only), R578 on the --like-file always-density block]; File Similarity [R183/R184/R186/R188 on the like-file block in SearchSplit (query-time read, content-as-density-FTS, feeds split's FTS side intersected with --about vector), R185 on validateSearchFlags (mutual-exclusion with --contains/--regex)]; Verbose Flags [R730 on Logv (log.Printf → default-logger MultiWriter); R731-R734 **reworded to reality** — the spec's fixed per-level taxonomy (L1=lifecycle, L2=HTTP, L3=indexing, L4=full-values) was never honored (only Logv 0/1/2 ever called, no L3/L4 sites, server.go zero Logv); reframed as a graded dial (higher = strictly more verbose via the single `verbosity >= level` gate, no fixed category), reconciled verbose-flags.md §Behavior + requirements.md, anchored R731/R732 at representative Logv(1)/Logv(2) call sites (indexer.go executeFullRefresh / prepareRefresh) and R733/R734 at the verbose.go gate that realizes deeper tiers]; File Logging [R210-R213 on setupLogging: creates logs dir, truncates ark.log 10MB→last-1MB on startup, routes default logger through io.MultiWriter(stderr, file)]. Build + gofmt + validate clean) — see .scratch/impl-recs/lane2-table.md. NOT obsolete: the genuinely-superseded clusters from completed migrations are already retired (167 Tn entries). Residual is a mix of legitimately-AGAP top-level TypeScript web components (~214: <ark-search>, <pdf-chunk>, tag-overview, …), MORE pre-// CRC: Go ANCHOR impls still to reclaim (bucket (b), three lanes — see .scratch/IMPL-COVERAGE.md), and externals (microfts2/pdftext). Validate keeps surfacing these as the methodology tracking the debt; disposition proceeds by feature (PENDING #21 b). Analysis + regen recipe: .scratch/IMPL-COVERAGE.md; feature listing .scratch/impl-recs/UNREFERENCED-659.md
- T165: R489 retired by R525 (2026-06-25 messaging-v2 — @msg ack/close replaced by @status single-lifecycle (R525+))
- T166: R490 retired by R525 (2026-06-25 messaging-v2 — @msg ack/close replaced by @status single-lifecycle (R525+))
- T167: R491 retired by R525 (2026-06-25 messaging-v2 — @msg ack/close replaced by @status single-lifecycle (R525+))
- T168: R492 retired by R525 (2026-06-25 messaging-v2 — @msg ack/close replaced by @status single-lifecycle (R525+))
- T169: R493 retired by R525 (2026-06-25 messaging-v2 — @msg ack/close replaced by @status single-lifecycle (R525+))
- T170: R494 retired by R525 (2026-06-25 messaging-v2 — @msg ack/close replaced by @status single-lifecycle (R525+))
- T171: R1570 retired by R1571 (2026-06-25 config per-field I records — ArkSettings blob replaced by per-field iGet/iPut)
- T172: R1814 retired by R1791 (2026-06-25 embed-subcommands — ark vec bench removed, superseded by ark embed text)
- T173: R1815 retired by R1791 (2026-06-25 embed-subcommands — vecbench.go deleted, superseded by ark embed text)
- T174: R1816 retired by R1791 (2026-06-25 embed-subcommands — vec-bench supersession record, see R1791-R1801)
- T175: R1843 retired by R2115 (2026-06-25 ec-rekey — RemoveFileChunkEmbeddings removed, per-chunkid deletion)
- T176: R2867 retired by R2947 (2026-06-25 subscriber-presence superseded by per-capability gates)
- T177: R230 retired (2026-06-25 pre-T-gap removal record — --source/--not-source removed)
- T178: R543 retired (2026-06-25 pre-T-gap removal record — POST /search/grouped removed)
- T179: R544 retired (2026-06-25 pre-T-gap removal record — POST /open removed (converted from A71))
- T180: R545 retired (2026-06-25 pre-T-gap removal record — GET /indexing removed (converted from A71))
- T181: R879 retired (2026-06-25 event-out-of-DB — ark subscribe --scheduled/--recurring removed)
- T182: R880 retired (2026-06-25 event-out-of-DB — ScheduleMode type/constants removed)
- T183: R881 retired (2026-06-25 event-out-of-DB — ScanForSub removed)
- T184: R882 retired (2026-06-25 event-out-of-DB — RemoveForSession removed)
- T185: R1018 retired by R2819 (2026-06-25 event-out-of-DB — TD/TF day-bucket records removed; queue+log model)
- T186: R1019 retired by R2819 (2026-06-25 event-out-of-DB — WriteDayBucketsForFile removed; queue+log model)
- T187: R1022 retired by R2819 (2026-06-25 event-out-of-DB — day-bucket writes at DB open removed; queue+log model)
- T188: R1023 retired (2026-06-25 month buckets chucked — never landed; priority-queue + schedule-log model is current)
- T189: R1024 retired (2026-06-25 month buckets chucked)
- T190: R1025 retired (2026-06-25 month buckets chucked)
- T191: R1026 retired (2026-06-25 month buckets chucked)
- T192: R866 retired by R2810 (2026-06-25 event-out-of-DB — TD/TF day-bucket record model removed; schedule-record-only log model (R2810+))
- T193: R867 retired by R2810 (2026-06-25 event-out-of-DB — TD/TF day-bucket record model removed; schedule-record-only log model (R2810+))
- T194: R868 retired by R2810 (2026-06-25 event-out-of-DB — TD/TF day-bucket record model removed; schedule-record-only log model (R2810+))
- T195: R870 retired by R2810 (2026-06-25 event-out-of-DB — TD/TF day-bucket record model removed; schedule-record-only log model (R2810+))
- T196: R871 retired by R2810 (2026-06-25 event-out-of-DB — TD/TF day-bucket record model removed; schedule-record-only log model (R2810+))
- T197: R872 retired by R2810 (2026-06-25 event-out-of-DB — TD/TF day-bucket record model removed; schedule-record-only log model (R2810+))
- T198: R873 retired by R2810 (2026-06-25 event-out-of-DB — TD/TF day-bucket record model removed; schedule-record-only log model (R2810+))
- T199: R911 retired by R2810 (2026-06-25 event-out-of-DB — TD/TF day-bucket record model removed; schedule-record-only log model (R2810+))
- T200: R914 retired by R1027 (2026-06-25 event-out-of-DB — schedule search no longer queries day buckets; QueryRange computes from specs+logs)
- T201: R920 retired by R1027 (2026-06-25 event-out-of-DB — ack now merged from source @ack: in QueryRange, not day-bucket record)
- T202: R929 retired by R2836 (2026-06-25 event-out-of-DB — config-change day-bucket re-materialization removed; priority queue re-arms (R2836))
- T203: R930 retired by R2836 (2026-06-25 event-out-of-DB — config-change day-bucket re-materialization removed; priority queue re-arms (R2836))
- T204: R931 retired by R2836 (2026-06-25 event-out-of-DB — config-change day-bucket re-materialization removed; priority queue re-arms (R2836))
- T205: R932 retired by R2836 (2026-06-25 event-out-of-DB — config-change day-bucket re-materialization removed; priority queue re-arms (R2836))
- T206: R934 retired by R1027 (2026-06-25 event-out-of-DB — @ack check during day-bucket write removed; ack merged at query time (QueryRange))
- T207: R935 retired by R1027 (2026-06-25 event-out-of-DB — DayBucketEvent acked field removed; ack merged at query time)
- T208: R1104 retired by R1884 (2026-06-26 chunkid migration (R1873-R1908): pre-chunkid append V-record req superseded by chunkid-keyed AppendTagValues)
- T209: R1105 retired by R1899 (2026-06-26 chunkid migration (R1873-R1908): pre-chunkid remove V-record req superseded by orphan-chunkid V cleanup)
- T210: R1117 retired by R1904 (2026-06-26 chunkid migration (R1873-R1908): per-chunk callback value extraction now indexedCallback)
- T211: R1118 retired by R2913 (2026-06-26 chunkid migration (R1873-R1908): per-chunk callback def extraction obsolete; defs now file-level via fileLevelTags)
- T212: R1127 retired by R1895 (2026-06-26 chunkid migration (R1873-R1908): R1127 claimed append tag extraction unchanged via tagWindowForAppend, but R1895 removed that helper — append tags now ride the callback)
- A73: R1124, R1126 — NEGATIVE/removal reqs (splitChunks removed from executeFullRefresh; prepareRefresh no longer extracts tags for full refresh — full-refresh tags ride the callback). Current truth verified by absence; no positive code site to anchor. Source: chunk-callback.md (carries superseded banner).
- T213: R1010 retired by R2813 (2026-06-26 schedule migration (006): @ark-event-upcoming log marker eliminated — in-memory priority queue is authoritative)
- T214: R1011 retired by R2818 (2026-06-26 schedule migration (006): crank-forward materialization is now ScanScheduleLogs queue-arming via crankForwardAndEnqueue; @ark-event-upcoming marker gone (R2813))
- T215: R979 retired by R2818 (2026-06-26 schedule migration (006): startup missed-events materialization subsumed by ScanScheduleLogs queue-arming (R2818); no missed-events surfacing in current model)
- T216: R976 retired by R2818 (2026-06-26 schedule migration (006): filter-change scope re-eval subsumed by ScanScheduleLogs drop-out-of-scope (R2818a/b) + EnsureUpcoming arm (R2819))
- T217: R977 retired by R2818 (2026-06-26 schedule migration (006): lifecycle check-gap re-eval subsumed by ScanScheduleLogs check-gap scan (R2818e) + out-of-scope drop)
- T218: R120 retired by R1874 (chunkid-tag-store: F record re-keyed fileid->chunkid)
- A74: R130 — NEGATIVE: new tags emerge by use; the vocabulary file documents meanings, not enforces them. Tag extraction is pure tagRegex pattern matching with no allowlist/validation (any @word: becomes a tag). No positive code site to anchor — the property is the absence of enforcement. Same shape as A73. Source: tags.md.
- [ ] O138: crc-Store.md:37-41 and seq-add.md:60 describe removed methods UpdateTags(fileid)/RemoveTags(fileid) — chunkid-tag-store (migration 003) residue. F-record writes now go through writeChunkTagValuesInTxn / RemoveTagValuesInTxn (chunkid-keyed). Reconcile the CRC ## Does bullets and the seq-add step to the chunkid methods. Surfaced during Tag Tracking R120 retire (#21).
- A75: R177 (NEGATIVE -- migration action): 'remove the defer os.Remove(pidPath)' is a satisfied negative -- the defer was removed in V2.5 (os.Remove(pidPath) last seen ff1edb9/4c3d5b4); server.go now only writes the PID (server.go:154) and never removes it, so there is no positive code site by nature. Steady-state invariant R176 is anchored on cmdStop (server never removes PID; stale PIDs safe because ark stop verifies the process).
- T219: R369 retired by R2273 (2026-06-27 source-monitoring: chunker clean-boundary reporting realized by AppendAwareChunker (R2273), not ark-side per-strategy reporting)
- T220: R385 retired by R2273 (2026-06-27 source-monitoring: 'no chunker reporting needed' superseded by AppendAwareChunker (R2273) chunker-level boundary handling)
- T221: R107 retired by R1571 (2026-06-28 per-field-I-records — monolithic JSON settings blob (sourceConfig, dotfiles) replaced by per-field IGet/IPut)
- T222: R1623 retired by R3004 (2026-06-28 chunk-embeddings — file-level efCount==len(chunkLens) fast-skip never built; oversized-not-requeued goal met by R3004 per-chunk nil-sentinel EC)
- T223: R754 retired by R1895 (2026-06-29 tag-extraction — append tag-scan-window backup superseded; tagWindowForAppend removed, boundary handling moved to microfts2 chunker append protocol)
- T224: R755 retired by R1895 (2026-06-29 tag-extraction — widened-window-both-extractors superseded by tagWindowForAppend removal (R1895))
- T225: R756 retired by R1895 (2026-06-29 tag-extraction — tag-scan-window-vs-AppendChunks-bytes distinction moot after tagWindowForAppend removal (R1895))
- [ ] D11: R813: variable-date holiday computation — planned Lua function for ark's apps/ark/init.lua (each Frictionless app may optionally include an init.lua; ark's is not yet written). Would write a tmp:// file with @ark-event: tags at startup. App-layer Lua, outside Go mini-spec scope.
- [ ] D12: R825: @ended: [REASON] event-stop — designed but never implemented in Go (git-confirmed: only requirements.md + pubsub.md ever carried it). The scheduler does not skip chunks containing both a scheduled tag and @ended:.
- T226: R191 retired by R2433 (2026-07-01 tags-baby-food: -tags output changed from flat TSV tag\tcount to markdown bullet tree)
- T227: R1235 retired by R1380 (2026-07-03 spectral co-process removal: Haiku expansion is driven via the Gen-2 sidecar queue, not a spawned claude --print co-process)
- T228: R1236 retired (2026-07-03 spectral co-process removal: --system-prompt-file/--tools were co-process-only flags; the sidecar agent carries its own persona + guard)
- T229: R1237 retired (2026-07-03 spectral co-process removal: no co-process session to --resume; the sidecar agent is a persistent subagent)
- T230: R1238 retired (2026-07-03 spectral co-process removal: no per-expansion spawn / prompt-cache; the sidecar agent is warm)
- T231: R1239 retired (2026-07-03 spectral co-process removal: no co-process session / TTL)
- T232: R1240 retired (2026-07-03 spectral co-process removal: no co-process session cache)
- T233: R1241 retired (2026-07-03 spectral co-process removal: no claude invocation to fail/clear)
- T234: R1242 retired (2026-07-03 spectral co-process removal: no closure-actor co-process; the sidecar queue serializes via a plain mutex)
- T235: R1247 retired (2026-07-03 spectral co-process removal: no co-process to 503 on; unavailability gates endpoint registration via the R1248 PATH check)
- T236: R1253 retired (2026-07-03 spectral co-process removal: no spawn reads ~/.ark/searching/CLAUDE.md (now vestigial))
- T237: R1254 retired (2026-07-03 spectral co-process removal: no spawn for CLAUDE.md changes to take effect on)
- T238: R1268 retired (2026-07-03 spectral co-process removal: --system-prompt-file was a co-process flag)
- T239: R1269 retired (2026-07-03 spectral co-process removal: --tools disabling was a co-process flag)
- [x] O139: specs/spectral-search.md still describes the dead Gen-1 claude --print co-process (§The Librarian, §Endpoints, §Searching Directory, §Availability); supersede-at-source spec-prose fix DEFERRED per Bill 2026-07-03 (leave the spec intact until the Gen-2 sidecar is removed). The retired reqs (T227-T239) already forward, and the code is the sidecar, so the trap is low-risk. Reconcile when the sidecar is torn out.
- [ ] O140: Dead-sidecar migration onto the Luhmann secretary pool (reworded 2026-11-08, Bill: a migration, not a teardown). Two LLM-in-a-loop sidecars are replaced by pool work, and their own queues, verbs and agents go. (1) **LANDED 2026-11-12 (#26), differently from the plan below:** spectral's queue, endpoints, CLI, agent, skill and spec are gone, and the fast lookup is per-term nomic vectors (`EW`, `POST /search/related`, `ark tag related`), not `FuzzyMatchTags` + Recall: measured 2026-11-12, the vocabulary match given only the user's words found nothing for "religion" (its 11-08 success had used hand-fed synonyms), while per-term vectors found theology, judaeo-christian and the rest. `<ark-search>` gained the related row and a `bloodhound` mode; `FuzzyMatchTags` retired with it. The plan as written: **Gen-2 spectral expansion's role splits in two** (Bill, 2026-11-08): a fast **Go-only related-tags lookup** for the tag-search panel, combining the vocabulary match (`FuzzyMatchTags`, V records) with `Librarian.Recall` (the four substrates the bloodhound seed uses), no LLM; and the existing `bloodhound` class for the deep ask, whose hunts can also deposit the missing tag. Only spectral's Haiku expand and curate steps retire; the vocabulary match and Recall stay. Measured 2026-11-08, one run each, warm server, wall-clock with CLI startup: `ark connections recall` 0.7-2.1 s, the vocabulary match under 1 s, a bloodhound hunt 82-124 s; on a coined name (`lotto-tube`) Recall found it and the vocabulary match did not, on an ordinary synonym (religion) the vocabulary match found all 4 `@topic:` values and Recall 1. Goes: the Librarian ExpandRequest queue, `/search/curate` + `/search/expand`, the cmd/ark/main.go:1632-1759 CLI family, the `ark-expansion` agent, the `search-expansion` skill; R1246/R1270-R1273/R1378-R1383/R1248-R1252 retire to the bloodhound, and spectral-search.md folds and retires. Its spectral-toggle UI (R1255-R1265) was never built, so what moves is the role, not a live caller. (2) **Find Connections turbo mode** (the 1G `ark-connections` agent) is DEFERRED (Bill, 2026-11-12) to [carves/forge-turbo.md](../carves/forge-turbo.md): the Tag Forge has never been used in earnest, so turbo stays wired in until the forge shows whether it needs a forge-side hunt, its own pool class, or nothing. When that carve decides, what goes either way: the Librarian's connections queue (QueueConnectionsRequest/DrainPendingConnections/WaitForConnectionsRequest, ConnectionsAvailable), the `ark connections sidecar-*` verbs and `GET /connections/wait`, `/connections/fetch`, `POST /connections/result`, `/connections/error`, the `ark-connections` agent and `connections-guard.sh`; R2313-R2339, the turbo half of R2567 and R2615's removed-flag hints retire. The entry points stay and are re-pointed: `mcp.findConnections`/`sys.findConnections` turbo dispatch, and normal mode (the substrate, R2567 normal, `/connections/find`, `/connections/list`, the `tmp://connections` doc) is untouched. Availability changes meaning: the Go-only lookup needs no LLM and is always available; pool work needs the Luhmann seat held, and ark never starts Luhmann on its own, so a hunt's "available" becomes "the seat is held", not "a claude exists"; the `locateClaude()` call in NewLibrarian (R1248/R1250, since 2026-11-08) goes, and ClaudeLocator stays (Luhmann's launch uses it). Prerequisites: the Go-only lookup is built into the tag-search panel before the sidecar goes, so the panel's expansion role is covered (why Bill DEFERRED this 2026-07-03); and, should turbo become a class, the pool goes generic, each class naming the skill its secretaries read (cleanup Item 1, DECIDED 2026-11-08).
- [ ] O141: CLI-bloodhound result docs (tmp://BLOODHOUND-CLI-RESULT/<id>) linger until server restart — no clean signal for when the waiting CLI has read the result, so BloodhoundCLIAddDone removes the request doc but not the result doc. tmp:// is per-process (wiped on restart) and each doc is small, so this is minor; add a TTL/reaper if it ever matters. (bloodhound-CLI S4, R3027)
- [ ] O142: sweepRequests reap is pending-only (R3041): a request whose secretary crashes mid-hunt leaves its cliPool.requests entry + request doc until a server bounce — DeregisterPoolSecretary drops the secretary+inflight but not the request record, and the reap never scans in-flight/orphaned requests. Bounded (crash-only, rare) and cleared on bounce; mid-flight-hunt recovery is out of scope per R3034. Deliberate, not an oversight.
- [ ] O143: Multi-idea seed (R3043): the clue-split, K-scaling, and payload helpers (clueOf/seedInputs/seedK/resolveClue/buildSearchPayload) are unit-tested, and Recall's per-input union is its own existing coverage — but the end-to-end composition (paragraph A → chunk X, paragraph B → chunk Y, both in the unioned seed) is not tested against a live corpus. Disproportionate: needs a tuned fixture where distinct paragraphs match distinct chunks. Covered by its parts.
- [ ] O144: ext authoring DB/CLI/server layer (DB.SetExtTag/AddExtTag/RemoveExtTag, ark ext {set,add,remove}, POST /ext/*) has no automated test — the pure line-mutation logic (mutateExtLine/applyExtMirrorEdit) is fully unit-tested (R2395/R2396/R3047), but the DB methods write to the real ~/.ark home via arkHomeDir (hardcoded os.UserHomeDir+/.ark), so a DB-level test would pollute the live home or need HOME injection. Verified live 2026-07-07: cold (exclusive DB) + warm (server proxy) paths, all three verbs, multi-value add, exact-dup no-op, collapse-all set, value-filtered + all-value remove, zero residue after cleanup. (R3048, R3049)
- [ ] O145: Pass A @ext-candidate authoring glue verified live, not unit-tested: DB CandidateExtTag/AcceptExtTag/RejectExtTag file-I/O + resolveExtMirror path resolution, POST /ext/{candidate,accept,reject} handlers, and ark ext {candidate,accept,reject} CLI dispatch. Live-driven end-to-end (candidate w/ insight-first, accept drops insight, reject tag-name-only; spacey path; zero residue). Pure logic (parsing, class-aware mutation, transitions, line builders) is unit-tested in ext_test.go; the wrappers need a config-source + ~/.ark mirror fixture disproportionate to unit-test (O144 precedent for Layer 1).
- T240: R2664 retired by R3058 (2026-07-09 tag-derived-subsystem)
- T241: R2665 retired by R3059 (2026-07-09 tag-derived-subsystem)
- T242: R2673 retired by R3070 (2026-07-09 tag-derived-subsystem)
- T243: R2674 retired by R3075 (2026-07-09 tag-derived-subsystem)
- T244: R2678 retired by R3067 (2026-07-09 tag-derived-subsystem)
- T245: R2679 retired by R3071 (2026-07-09 tag-derived-subsystem)
- T246: R2680 retired by R3069 (2026-07-09 tag-derived-subsystem)
- T247: R2877 retired by R3069 (2026-07-09 tag-derived-subsystem)
- T248: R3053 retired by R3075 (2026-07-09 tag-derived-subsystem)
- T249: R2875 retired by R3075 (2026-07-09 tag-derived-subsystem)
- T250: R2876 retired by R3059 (2026-07-09 tag-derived-subsystem)
- T251: R2878 retired by R3070 (2026-07-09 tag-derived-subsystem)
- [ ] O146: ark chunks mode-flags (-status, -anchor) substitute for subcommands: chunks is a leaf command taking positional args (CHUNKID / PATH RANGE), so a subcommand token would be ambiguous with a positional — flags are the only mode selector. Diverges from the ark ext/tag subcommand-group convention; accretes as modes grow. Revisit the command shape if the mode count keeps rising (e.g. require an explicit leading subcommand that frees the positional slot).
- T252: R3068 retired by R3079 (2026-07-11 recall-proposals-for-display: pass computes for display, authors no @ext-candidate)
- T253: R3076 retired by R3079 (2026-07-11 recall-proposals-for-display: no authoring, no sync-materialize)
- T255: R3072 retired (2026-07-11 recall-proposals-for-display: RF removed from the pass)
- T256: R2666 retired (2026-07-11 recall-proposals-for-display: RF record class no longer written)
- T257: R2669 retired (2026-07-11 recall-proposals-for-display: RF read/skip/write removed)
- T258: R2675 retired (2026-07-11 recall-proposals-for-display: pass writes no RC/RF)
- T259: R2682 retired (2026-07-11 recall-proposals-for-display: RF lazy cleanup moot)
- [ ] O147: RF full teardown (#36 recall-proposals-for-display): RF is dormant after the compute-for-display reversal — no writer or reader. Retained pending teardown: Store methods ReadDerivedFreshness/WriteDerivedFreshness + MaxEDSerial/MaxEVSerial (no callers), the RF record class in record-formats.md, the ark status -db RF label (R3078), and ClearAllDerivedFreshness / the clean -all RF wipe (R2744). Remove all together in a focused teardown pass; also removes the dormant-RF guard tests.
- [ ] O148: KeepTagless propose recompute (#36): with the RF freshness skip retired, --propose recomputes cosine for the full scored set every call, and R2668 still forces KeepTagless=true so unsurfaced tagless chunks are computed too. For recall latencies this is cheap (~100-200ms cold). If it bites, align the compute set to surfaced-candidates + injected-conversation-chunks (retire R2668's forcing) rather than the full tagless set.
- [x] I6: R3108 (bloodhound secretary proposes connecting tags) is the agent-def/crank-handle PROMPT = #38 item 6, deferred at scoping (Bill 2026-07-12). R3110 (<BLOODHOUND notags>) + R3112 (<RECALL notags/>) are the opt-outs for that proposing: they have no live behavioral consumer until item 6 makes the secretary propose, so building their watcher plumbing now is dead scaffolding. Deferred to ride with item 6 as one 'proposing + its opt-outs' slice. Apply half (R3104-R3107) + recommend routing/backtick (R3109/R3111) landed this session with tests.
- [ ] O149: Managed-PTY launch/attach/stop end-to-end is integration-level, not unit-tested (test-PtyHost.md covers the deterministic fan-out logic only). The launch confirmation protocol (R3126) needs a real `claude` binary + a live server + the seat lease; drive it once the browser slice lands or as a scripted CLI smoke test. Also note a pathological launch↔stop race (Stop mid-launch can leave a stale seat owner) — acceptable for phase 1, revisit if it bites. **Widened 2026-07-31 (#101):** the socket transport this gap covers no longer buffers at all — its bounded channel, drain goroutine, 8ms flush ticker and bufio writer are gone, replaced by one blocking write on the host's per-connection goroutine (R3341). So the untested surface is not merely the same as before; it is a different mechanism carrying every byte. See O190.
- A76: R3128 trust-dialog acceptance assumes Claude Code renders the option in stream order (number before the 'Yes … trust' label). It fails safe on a non-match (no key sent; launch fails visibly at the seat claim). If a future renderer backtracks with cursor addressing, escalate to a virtual screen (track cursor into a grid, read the grid) instead of scraping the raw stream.
- [ ] O150: luhmann send end-to-end is integration-level, not unit-tested: the full path (enqueue command → LuhmannNext delivers the crank-handle → the hosted orchestrator runs a turn → the marker + turn_duration land in its JSONL → tailSendWindow brackets → the CLI renders) needs a live hosted orchestrator (a paid claude session) + a live server + the seat lease. The deterministic pieces ARE unit-tested (test-LuhmannSend.md: scanSendWindow open/close/pre-marker cases, tailSendWindow happy-path + timeout against a temp JSONL, the request/nonce builder, the no-orchestrator gate). Drive the true end-to-end as a scripted CLI smoke test alongside O149, or verify live against the running Luhmann session before committing. **Verified live 2026-07-14** (session 6276ba08: `send` → command delivered → single-turn reply bracketed marker→turn_duration → rendered with tools, exit 0, ~16s; the no-orchestrator 409 gate also confirmed; R3135 auto-index source present at startup). Automated smoke test still deferred (needs the paid session). R3129/R3132/R3133.
- [ ] O151: attach-client interactive additions are raw-terminal code, driven live not unit-tested (like O149): the bottom-row detach prompt (showDetachPrompt, R3138), the on-connect repaint request (R3137), and the Ctrl-]-cancel repaint request. The host side IS unit-tested (TestPtyHostForceRepaint, TestPtyRepaintFrameRoundTrip, TestFilterChildEnvManagedMarker). Verify live: attach → full screen appears at once (R3137); Ctrl-] → prompt shows; press a non-d key → prompt wiped by the child repaint (R3138); d → detach. **Verified live 2026-07-14** (Bill: repaints properly on attach and on Ctrl-] cancel). The initial failure was SIGWINCH coalescing — a synchronous shrink-then-restore was invisible to the child; fixed by holding the shrink `ptyRepaintNudge` (100ms) so the intermediate size is observed. **R3140 (full terminal restore) also verified live** — the intermittent raw-mode-stuck after detach was DEC private modes (cursor / bracketed-paste / mouse) that `term.Restore` does not undo; fixed with a sanitizing exit sequence, no more manual `reset`. Detach deliberately keeps the rendered frame on screen (Bill: good for copying / scrollback). R3136/R3137/R3138/R3140.
- [ ] O152: Browser websocket transport wiring (the gorilla upgrade, first-frame-resize precondition, Attach/read-loop/Detach in handleLuhmannPty, and — **until 2026-07-31** — `wsPtyClient.writeLoop`, which #101 deleted along with the client's bounded channel; the browser now receives one blocking `WriteMessage` per host buffer on the host's per-connection write goroutine, R3341, so read that name as history and see O190) is driven live, not unit-tested — like the socket transport (O149) and the attach-client interactive additions (O151); it needs a real browser or websocket client plus a hosted session. The deterministic control-frame parser (parsePtyControl) IS unit-tested (test-PtyBrowser.md). Fold into the automated smoke test (PENDING #40).
- [ ] O153: Frictionless event routing live wiring (the pump's in-process /wait poll against a real flib session, a Lua app's mcp.pushState() reaching the tube, and the gate refusing a live `ark ui event`) is driven live, not unit-tested — like the socket/browser pty transports (O149, O152); it needs a running UI session plus a hosted orchestrator holding the seat. The deterministic cores ARE unit-tested against a fake /wait mux (test-LuhmannEvents.md): seat gate, claim/release, pump idempotency, batch fan-out, 204/404/undecodable wait conditions, cancel, full-queue non-block, the gate's refuse/pass/other-paths matrix, and the no-inheritance clear. Fold into the automated smoke test (PENDING #40). R3145-R3148.
- [x] O154: Pre-existing data race (found 2026-07-15 during #35's event-tube pass; NOT introduced by it — reproduced under `-race` at clean HEAD caed1b3 in a detached worktree). `Librarian.computeSubstrate` (connections_substrate.go:257) reads `db.FileIDPaths` off-actor while the write actor's `startNextWrite` (db.go:470) calls microfts2's `InvalidateCaches` (microfts2/db.go:1277) — concurrent read/write of the same cache field. Surfaced by TestSubstrate_FindConnectionsCompletesPendingToDone under -race; the non-race suite is green, so it has been latent. Violates the project's all-mutation-through-the-write-actor rule on the read side. Needs its own pass: route the substrate's FileIDPaths read through the actor (Sync) or have microfts2 guard the cache.
- [ ] O155: `<luhmann-terminal>`'s DOM/socket surface is driven live, not automated — the client-side counterpart of O152's server-side wiring. FULLY VERIFIED LIVE 2026-07-15 in a real browser (Playwright) against a running ark and a real hosted session (`b7f33e7a`, launched with Bill's explicit go-ahead and stopped after): asleep→no socket opened + state=asleep; connect handshake (resize-first-then-repaint) with the repaint restoring a screen painted *before* the element existed — the proof R3152/R3137 earn their place, since ark holds no screen (R3115); the live Ink TUI rendering with full color; input as binary (`h`→[104], `i`→[105]) echoed back by the child; Ctrl-] forwarded as [29] with no detach (R3156); resize 92x22→131x38 debounced to exactly ONE control frame (R3154); socket-drop reconnect walking waiting(0)→connecting(1)→connected(0) with the session id held and the screen repainted (R3157); and session-stop→asleep with the loop then provably silent for 8s — zero probes, zero sockets, zero events (R3157/R3158). What remains is *automation*, not verification: this is hand-driven, and re-driving it needed a paid `claude` launch, so fold it into the automated smoke test (PENDING #40) alongside O152. **That blocker is gone as of R3330 (2026-07-30):** the pty child's argv is configurable, so `[luhmann] command` can put a throwaway stand-in in the pty and the automation no longer has to spend to run. The launch still fails at the seat-claim gate with a stand-in (nothing claims the seat), which bounds the window but does not prevent exercising the socket surface. (The old line reference `ptyhost.go:196` in this gap was stale by ~120 lines; the fork now resolves an argv rather than naming a binary, so the anchor is `LaunchReserved`, not a line.) The deterministic core IS unit-tested (test-PtyProtocol.md, 17 tests via `node --test`): endpoint derivation, control frames, both input encodings, probe classification, backoff, theming. R3150-R3162.
- [ ] O156: Remaining off-actor bare-fts cache readers race InvalidateCaches — same class as O154, fixed for the substrate by the substrateOp/fts.Copy pilot (R3163). Migrated since: BuildFetchPayload (#46-1, copy-read via withFTS) and Recall — recallOp covering Recall + chatFunnel + the shared normalizeInputs helper + FindConnections' enqueue-time normalization (#46-2, R3163). Also migrated: the off-actor HTTP read handlers — handleContentView and the Librarian's HandleExpandSearch each bind one withFTS(fts.Copy()) view at the top of the handler and thread it through their subtree (#46-3, R3165). PREMISE CORRECTED 2026-07-18: the Searcher's cache readers (search.go) were counted here as pending work, but they are reached only from handlers already inside Sync(srv.db, …), and InvalidateCaches runs only on the actor — so they are serialized by construction and need no migration. Raciness follows the calling goroutine, not the reader call site; the unit to inventory is off-actor ENTRY POINTS plus their reachable subtrees. SCOPED 2026-07-19 (#46-4, Bill's call): the handler-wrapper conversion is adopted **incrementally, not as a sweep**. The generic front door is built — handle(srv, someOp{}) with an HTTP-agnostic run() and semantic error classes (R3166-R3170, httpop.go, specs/http-operations.md) — with three worked examples covering the axes a new op needs: statusOp (query param + actor read), fetchOp (decoded body + a not-found class the wrapper maps to 404), and expandSearchOp (decoded body + its own fts.Copy() read view bound in init). Remaining handlers stay ordinary http.HandlerFunc and convert opportunistically as they are touched; handlers writing non-JSON bodies are permanently outside the pattern. The one-grep audit property (every srv.db use is an op binding or a bug) therefore arrives only at full adoption, and the srv.db audit is deferred until then — weighed against a 115-handler mechanical refactor across a 6.5k-line file with no known racy entry point remaining, the sweep did not earn itself. Queued as PENDING #46.
- A77: R3170 (incremental, opportunistic adoption of the operation wrapper) is a NEGATIVE/NATURAL requirement — it records a decision NOT to do something (the 115-handler mechanical sweep), so its realization is the absence of that sweep and there is no positive code site to anchor. Kept as a requirement rather than dropped because a future agent reading crc-HTTPOperation.md would otherwise read the three worked examples as an unfinished migration and 'finish' it; O156 carries the same guard. Re-examine only if adoption ever does approach completeness, at which point the srv.db one-grep audit becomes meaningful and R3170's premise expires.
- A78: Appends deliberately keep the single whole-append PrepareAppend compute (R3428, indexing-latency #131) rather than the SplitAppend->PrepareChunk->AssembleAppend per-chunk loop the carve sketched. Reason: the public SplitAppend drops WithBaseLine, so ark-side per-chunk assembly would lose the line-range offset PrepareAppend applies, silently mis-ranging appended chunks. An append is additive and usually one new chunk, so per-chunk preemption/reuse buys ~nothing, and a superseded append is already dropped whole at the changeNum redo-escape (R3422). The baseLine-aware split seam now exists (microfts2 added `WithBaseLine` to `SplitAppend`, 2026-09-18; `AssembleAppend` already existed), so this is unblocked — appends stay whole by decision (the buys-~nothing reason above), not by dependency.
- [ ] O157: A ranged view of a file with no indexed chunks emits its ark-chunk wrapper without an <ark-ext-tags> block, so @ext routings on that chunk are invisible in that one case — every chunk-walking case attaches them via chunkDiv. Pre-existing (predates the #41 piece-4 case-split, which preserved it byte-for-byte); surfaced by the extraction, which put the two paths side by side. Fix is to route the wrapper through chunkDiv, which also adds the trailing newline the current wrapper omits — a rendering-only difference, but it changes output, so it needs its own change rather than riding a behavior-preserving refactor.
- [ ] C2: crc-Server.md's wrapTagElements bullet claims it 'Skips tags already inside <ark-tag>', but the implementation (server.go) skips only matches preceded by a backtick or sitting inside a <code> element — there is no <ark-tag> containment check. Harmless today because nothing passes <ark-tag> markup into wrapTagElements: it is applied to goldmark output and to HTML-escaped text, neither of which contains one, and the per-chunk <ark-ext-tags> block is written outside it by chunkDiv. It becomes load-bearing the moment any caller embeds ext markup in content before wrapping — a routed tag VALUE containing an @word: pattern (ordinary for ark compound tags) would be re-wrapped into a nested <ark-tag> inside a <value>. The bible verse render (R3182) deliberately preserves the invariant by inserting verse ext blocks AFTER wrapTagElements rather than relying on the documented-but-absent skip. Resolve by either implementing the skip (a no-op for every current caller) or correcting the CRC bullet to describe what the code does.
- [x] O158: **THREE** path-glob mechanisms with confusingly similar names, not two (corrected 2026-07-20; the original entry generalized from the two examined during #48): (a) ark.Matcher via matchBaseSet/matchPath/ChunkStats.matcher — files, status --chunks, tag files, tag values, and [schedule] config; prefixes **/ to any unanchored pattern. (b) pubsub.go anchorGlob+doublestar — subscribe; prefixes **/ ONLY when the pattern contains no slash at all, so 'specs/**' matches nothing (see O160). (c) search.go pathMatchesGlob, preceded by client-side cwd anchoring — search -files and, by design, bloodhound hunt scopes. Measured divergence is narrow: only a bare no-slash glob ('*.md') differs between (a) and (c), and only a relative with-slash glob ('specs/**') between (a) and (b). Resolution decided 2026-07-20 (Bill): unify on (c) — cwd-anchored, '/**/*' for any-dir — switching files/status/tag/subscribe to the -with/-without + -files stack. Now owned by PENDING #51. R3192
- [ ] O159: The "tmp://" prefix is a bare literal at 7+ sites (db.go x4, scheduler.go, search.go AnchorGlobToDir, recall paths) rather than a named constant, against the project's named-constants preference. Hygiene sweep, no behavior change.
- [x] O160: BUG: 'ark subscribe --filter-files GLOB' silently matches nothing for any relative glob containing a slash ('specs/**', 'design/*.md'). pubsub.go anchorGlob only prefixes **/ when the pattern has no slash at all, so 'specs/**' is matched verbatim against absolute indexed paths and never hits. The same glob works on 'ark files'. Failure is invisible: a subscription matching nothing is indistinguishable from a quiet corpus. Verified empirically 2026-07-20. Fix rides PENDING #51 (unify on the -files cwd-anchored matcher), which resolves it by construction; a subscription re-resolves on next subscribe. Also reachable from Lua (server.go:6559 sub.FilterFiles), so specs/lua-api.md moves with it.
- T260: R2133 retired by R3196 (2026-07-21 glob-unification #51)
- T261: R782 retired by R3204 (2026-07-21 glob-unification #51)
- T262: R783 retired by R3204 (2026-07-21 glob-unification #51)
- T263: R784 retired by R3204 (2026-07-21 glob-unification #51)
- T264: R1131 retired by R3204 (2026-07-21 glob-unification #51)
- T265: R1132 retired by R3204 (2026-07-21 glob-unification #51)
- T266: R1573 retired by R3204 (2026-07-21 glob-unification #51)
- T267: R1515 retired by R3204 (2026-07-21 glob-unification #51)
- T268: R942 retired by R3204 (2026-07-21 glob-unification #51)
- T269: R944 retired by R3204 (2026-07-21 glob-unification #51)
- [ ] O161: `ark unresolved` advertises `[PATTERN...]` in its help and ArgsUsage but `cmdUnresolved` never applies the patterns — it prints every unresolved path regardless. Pre-existing (predates #51), found 2026-07-21 while confirming which commands `filterPaths` actually serves; measured: `ark unresolved`, `ark unresolved '*.md'`, and `ark unresolved '/**/*.md'` all return the same 9601 lines. Related, and deliberately left alone by #51: `refresh`/`resolve`/`remove`/`dismiss` hand their patterns onward to be matched server-side (RefreshStale already uses db.matcher, so R3195 holds), which means those keep the rootless any-depth reading while `files`/`stale`/`missing` positionals are now cwd-anchored (R3208). Decide whether unresolved should filter (and if so, anchored like R3208) or whether the help should stop promising it.
- [ ] O162: `ark search --help` prints a hand-written `fs.Usage` from the handler body, while `ark help search` renders the node's urfave `Description` — two help texts for one command, the shape R2918 forbids. It is the last `SkipFlagParsing` node not routed through `helpRequested` + `ShowSubcommandHelp`; #51 fixed the other five (files, status, tag files, tag values, subscribe) and left this one alone because search's usage block is long-standing and hand-tuned, so collapsing it to one source is an editorial pass on the text, not a mechanical change. Found 2026-07-21 while verifying #51's help output.
- T270: R3174 retired by R3210 (2026-07-21 bible-xhtml #49 — verse identity read from XHTML ids, not backtick marks)
- [ ] O163: Book-index records are reconciled per *source* (R3221) but not per *file*: deleting a bible file, or an edition revision that drops a chapter from one file, leaves that (source, book, chapter) record pointing at a file that no longer holds it. Benign today — resolution reads the chunk's `chapter` attribute, so a stale entry lands on a file whose chunks do not match and returns nothing (R3180's answer anyway) — but it is a lie in the index. Fix by having the file-removal path drop the file's B records, which needs a value-side or reverse lookup the current key shape (source, book, chapter → path) does not support cheaply.
- [x] O164: R3219 says the per-source hook "fails the source's load" on a real BIBLE/ collision; activateSourceChunkers instead logs an ERROR and leaves the source indexed with its virtual namespace unregistered. Dropping the source from cfg.Sources — the literal reading — would make DiffConfig report a sources change against the stored I record on every boot and could trip the all-sources-gone catastrophe check, so the literal reading is unsafe as written. Decide between reconciling R3219's wording to "the source's bible addressing fails to load, loudly" and adding a persistent E record so `ark status` surfaces the collision rather than only the log.
- [ ] D13: R3223 conformance: `index_stale` is diff-derived, not witness-derived. Accepting a deferred change with `--force` writes the new value into the stored I record, so the next DiffConfig sees no difference and the condition clears itself — while the index is still wrong-shape, because nothing rebuilt it. Needs an artifact stamp instead: an I record holding the shape-determining config the index was actually built under (the Alibi Stamp pattern; `classifyField`'s ActionDefer set names the fields — `case_insensitive`, `chunkers`), written at rebuild and compared at load. Only a rebuild rewrites it, which is exactly the operation that repairs the damage. PENDING #55.
- [ ] D14: R3223 conformance: `ark serve --force` still calls ClearERecords (server.go ~234, ~249), clearing every condition including ones the user was never shown. R3223 supersedes that clause of R1558 — clearing is not a user-facing operation, and --force's job is accepting config changes. Blocked on D13 and D15: --force cannot stop clearing until each condition re-derives, or a real one would become unclearable. **Repairing this gap includes striking the clearing clause from R1558's text** — the requirement carries a forward note saying so, and leaving it would restore --force clearing on the next reader who takes R1558 at face value. PENDING #55.
- [ ] D15: R3223 conformance: two declared E conditions have no writer in production code. `ECondModelMismatch` appears only in store_test.go; `ECondConfigCatastrophe` has none at all — DiffConfig appends a ConfigChange whose field is `sources_catastrophe` (db.go ~2905), which is neither an E record nor the same name, and a comment at server.go:3449 asserts ReloadConfig writes a `sources_catastrophe` E-record, which it does not. specs/record-formats.md documents both as though they occur. Implement or retire each, and fix the stale comment. PENDING #55.
- [ ] O165: R3172 requires the bible strategy be mapped per-source (`[[source]].strategies`), but no CLI command writes that map: `ark config add-strategy` writes only the global `strategies` table (config.go AddStrategy) and takes no --source. So the one config shape the feature needs must be hand-edited into ark.toml, which also defeats the proxy-through-the-server rule for config mutation. Add --source to add-strategy (and to the /config/add-strategy handler), or a sibling verb.
- [x] O166: The rendered bible page shows no chapter number anywhere. renderBibleXHTML strips `chapter-num` as apparatus (R3211/R3183), which is right for the indexed text but leaves the reader unable to tell which chapter they are in — consecutive psalms run together separated only by a stanza gap, since editorial headings are dropped too (R3213). The chapter number is structure a reader navigates by, not reference apparatus like a footnote marker. Decide whether the renderer should emit it (as its own element, so it is display-only and still absent from chunk text) — the index/display split R3211 already draws makes that possible.
- [ ] O167: R3233's running head is browser behaviour (sticky positioning, scroll tracking, the body-overflow restoration) with no automated test — ark has no JS test harness, the same reason recorded in O95 for the tag-overview frontend. Verified by Playwright this session: the head pins at top 0, tracks forward and backward across chapters, and a non-bible markdown page gains neither the class nor the head. The Go half (the <ark-chapter> element itself) is covered by test-BibleRender.md.
- [x] O168: mcp.extAccept/extRemove Lua bindings, POST /ext/remove disposition dispatch, and ark ext remove --internal CLI dispatch are glue verified at build/help level only — the Lua/HTTP layers need the config-source + mirror fixture disproportionate to unit-test (O144/O145 precedent). The pure stencil, DB verbs, and applied-disposition return ARE unit/fixture-tested (ext_insert_test.go, derived_flip_test.go, curation_test.go). Live end-to-end verification lands with the #65 follow-on /ui-fast curation.lua rewire, which exercises both bindings through the workshop fire path. **Resolved 2026-07-24:** all four cells fired live through the rewired `PinnedChunk:fireWidget` (internal add — stencil insert + positive `@ext-judgment`; internal remove — inline line deleted, no degrade; external add — `@ext` routing + judgment; external remove — routing dropped, judgments retained). File writes and mirror-ledger trail confirmed on a scratch fixture.
- [ ] O169: Stale LMDB prose in Go comments (~20 sites: indexer.go ×9 incl. :492 'read-only env.View', db.go, emptyfiles.go, tmp_tag_store.go, inspect.go). Load-bearing: they explain WHY concurrency code is shaped as it is, in terms of a database replaced by bbolt at v0.5.0. Found 2026-07-26 while auditing read-only assertions.
- [x] O170: ~~@ext routing backlog needs a rebuild~~ — **WRONG, retracted same day (2026-07-26).** There is no backlog: the live corpus contains **zero** mirror files, so under R3264 there are no authorized authors and nothing to re-derive. The 14 `V[ext]` records that prompted this are the `@ext` tag indexed as an ordinary tag value — precisely what R3264 specifies for a non-mirror file ("searchable, visible, inert") — not routings. X records are 0. Mis-banked by reading a tag-value count as a routing count.
- [x] O171: ~~Gate does not sweep records from now-unauthorized sources~~ — **empty in practice (2026-07-26).** X=0 and RC=0 after one `ark connections clean`, so there is no residue to sweep on this index. The general concern (a source losing authority leaves its records behind) is real but has no instance; reopen if one appears. Targeted repair, if ever needed, is `ark remove <path|pattern>` + `ark scan` rather than a full rebuild.
- [ ] O172: Zero-chunk appends: 'APPENDED 51613 bytes → 0 new chunk(s)' is common on chat/workflow JSONLs (152 appends observed, most yielding 0). Probably correct — the chat-jsonl chunker skips tool_use/tool_result/planContent per R240-R243 — but unverified, and now visible thanks to R3266. Confirm the skip accounts for all of it.
- [ ] O173: specs/bible-chunker.md recommends ext_mirror for a scripture source and explains why the non-writable strategy needs it, but nothing defaults or enforces it: add a bible source without the line and its annotations land in ~/.ark/external, contradicting the spec's stated intent. Decide whether a non-writable strategy should default ext_mirror.
- [ ] O174: Lua mcp.* bindings have no real test coverage. Reaching a registered binding needs srv.uiRuntime (the embedded ui-engine LuaRuntime), so it is disproportionate today — but the existing precedent is worse than absent: recall_test.go:493 builds a bare lua.NewState() and RE-IMPLEMENTS the binding body in the test, so it exercises code production never runs. Same anti-pattern as the withFTS hand-wiring found 2026-07-26. Affects R3260-R3262 (extReject/extAmend/extPending), unverified as of #67, and consumed by #9. Fix if it recurs: extract binding bodies as named func(*lua.LState) int so a bare LState can register the REAL closures.
- T271: R2947 retired by R3279 (2026-07-28 watermark-pool-fallback: recognition no longer requires a session-local secretary)
- [x] O175: Pool-served watermarks lose the tag-recommend half: enhanceRequestDoc forces notags=true for every request-doc hunt (recommends have no in-session builder to land in, R3110), so a watermark served by the pool returns findings only, while the same watermark served by the session's own secretary also proposes connecting tags (R3109). Asymmetry is correct today but undocumented at the call site; revisit if the raw relay ever grows a recommend channel. R3280, R3281.
- [x] O176: R3282's not-served report covers dispatch-time unservability only. sweepRequests reaps a pending request past request_ttl_seconds and notifies nobody — correct for a CLI client that already exited, but a watermark-origin hunt's session is alive and blocked on listen, so the silence R3282 removed at the gate reappears at the reaper. Reap knows the cliRequest and therefore the origin; a watermark-origin reap should emit the not-served finding with a strand-specific reason. Also revisit whether poolCanServe should count room-to-grow as servable when growth is operator-driven. PENDING #84, carves/done/bloodhound-pool-fallback.md. R3281, R3282.
- [ ] O177: mcp:chatSessions / mcp:chatTranscript are not exercised end-to-end from a running Frictionless app (R3291). The option marshalling IS tested against the production parsers (test-SourcePairing.md), and the listing/rendering below it is tested, so what remains unautomated is only the lua-VM-to-binding hop — which needs the UI runtime, not a fake. #71's chat panel is the first real caller and will exercise it; fold an assertion into that pass rather than standing up a Frictionless harness here.
- T272: R2949 retired by R3294 (2026-07-28 ambient borrows the pool — arming no longer requires a session-local secretary)
- T273: R3295 retired by R3303 (2026-07-29 recall pool class — the watcher addresses work, so no role is declared)
- [ ] O178: Secretary-pool primitives still live in recall_watcher_cli.go, a file named for the bloodhound CLI. secretary-pools.md now specs them as shared across two classes (R3298), and the type was renamed cliPool→secretaryPool, but poolSec/pickFreeLocked/pump/prune/poolMax/cooldown and the Register/Deregister pair still sit in the CLI-hunt file. Extraction to its own file was deliberately deferred out of #90 to keep the behavioral change reviewable; the structure/concept mismatch is the same one #90 repaired one level down.
- [ ] O179: test-AmbientRouting.md's last case (a routed doc carries the ORIGIN's conversation, not the curator's) is only partly covered: TestDispatchMatchesAddressNotPath asserts lowestPendingCuration reports the origin, which is what selects the injection, but not the injected text itself. injectConversation needs real chat-jsonl files on disk with turn records, which is the fixture cost the cheap-case rule exempts. The decision logic it guards is covered; the string-assembly is not.
- T274: R2760 retired by R3306 (2026-07-29 context-discovery — the server cannot read the agent's environment)
- [ ] O180: Recall records written before R3307 carry no 'unmeasured' flag, so the ~88 historical zero-token records in recall.jsonl are still counted as measured and still drag monitor averages toward zero — visible right after the fix as avg_context_tokens 6495 with measured_fires 20. Deliberately NOT back-filled by inference: a record with context_tokens 0 and outcome result-emitted is *probably* a gap, but treating 'probably a gap' as 'is a gap' is the same conflation of unknown-with-zero that R3307 exists to end, and it would bake a guess into the audit trail. The window is 20 records, so this self-heals after 20 new fires; until then the number is wrong in the already-documented direction.
- [ ] O181: The /ark and /diag skills still carry a captured sessionid=${CLAUDE_SESSION_ID} header (R3312 scoped them out). Neither feeds a session-scoped verb: /ark uses it for a message-filename suffix, /diag for a diagnostic line, so a stale value misnames a file rather than silently killing recall. Left deliberately rather than swept along, because the requirement should claim only the harm it can show. The open question is whether the pattern itself should go — a future skill copying the header inherits a hazard those two do not have — which argues for removal on style even where the consequence is small.
- T275: R3309 retired by R3314 (2026-07-29 client-session-identity: identity is a declared node property resolved from --force-session/env, not a flag)
- T276: R3310 retired (2026-07-29 client-session-identity: with no identity flag there is no flag/env disagreement to report; --force-session is an explicit override, so warning on it would be noise in the one case it exists for)
- T277: R3311 retired by R3313 (2026-07-29 client-session-identity: the verb enumeration is replaced by a per-node declaration; the tube-is-not-identity reasoning survives in R3318)
- [x] O182: RESOLVED 2026-07-30 — `$CLAUDE_CODE_SESSION_ID` inside a subagent reports the **parent's** id, so the retired R2760 claim R3305 is built on holds. Verified twice on deliberately different harness versions (2.1.150 on 2026-05-26, from a subagent that had dumped its whole environment; 2.1.220 on 2026-07-30, from a subagent spawned to answer this), with the parent known each time by a route that did not go through the value being tested — so it is evidence of stability across seventy point releases, not just of a value. Consequence for R3316: the one hypothetical caller for `--force-session` neither of us could rule out, a subagent acting as itself, is **impossible** rather than merely unexercised — a subagent has no session UUID at all, only an `agentId` in a namespace no session-scoped verb accepts. Its real callers are a human or script outside an agent shell, and deliberate cross-session use. The same probe confirmed `printenv CLAUDE_SESSION_ID` exits non-zero, i.e. the template substitution is genuinely not an env var. Recorded in specs/session-identity.md, which also names the canary: this is an undocumented dependency no ark test can assert, and R3307's `unmeasured` flag is what would surface a future harness changing it.
- [x] O183: Hosted pool secretaries are never exit-recorded on a child SELF-exit: RecordHostedExits is reached only from PtyHost.Stop (ptyhost.go:520), not from readLoop->finalize. The subagents die with the process but stay in the roster, consuming pool_max and drawing work to dead tubes — the exact harm the R3298 note at pty_server.go:80 describes as fixed for the wrong-class case. Found 2026-07-30 while establishing that no DB record could settle whether ark's child survived a daemon re-host. RESOLVED 2026-07-30 by **R3323**: both teardown obligations (seat release, exit recording) moved onto `finalize`, the one chokepoint both paths down pass through and already idempotent on the master identity — so the self-exit path cannot skip them and a racing stop cannot double-record. **R3324** additionally makes the record say *which* way the session went down (`luhmann-stopped` vs `luhmann-exited`), which is what the originating investigation actually lacked: the secretaries' records are frequently the only trace, since a child that dies abruptly writes no exit record of its own. Bounded deliberately — it reaches every exit ark can *observe*, not a child ark has lost custody of (the daemon re-host itself), which remains R3321's business by design. Three unit tests in test-PtyHost.md; both new ones verified to fail without the change.
- [x] O184: The pool-secretary tube address is typed by the model, not resolved: the stand-up directive (recall_next.go luhmannWorkPrompt) dictates '--tube <your-session>-<nonce>' and reserve-nonce prints only the bare nonce (cmd/ark/connections_cli.go:614), though it already sends parent_session to the server. The server holds nonce->class, nonce->parent and the live LuhmannOwner, and 'connections recall next' already transmits client_session + nonce — so the address is derivable from what the call already carries. A stale typed id fails silently: the secretary blocks forever on a tube nobody publishes to. /luhmann SKILL.md:229 also references <sessionid> with nothing in the skill defining it, since git 7484392 removed the header that used to.
- [x] O185: RESOLVED 2026-07-30 by R3327 — the trust-dialog accepter was three fields on PtyHost, guarded by a comment claiming readLoop was their sole owner. Untrue: finalize clears h.master inside the actor but hands the master to gracefulShutdown, which holds it open for up to ptyStopGrace, so the departing readLoop keeps draining; Reserve consults only master/launching, both already clear, so a launch started in that window ran a second readLoop alongside the first. Two goroutines appended to one h.trustBuf (an unguarded slice race), and the departing reader could win the CAS and close the ARRIVING launch's trustDone from the dying session's output — reporting a dialog acceptance that never happened. Narrow (needs isNewClaudeProject true, so realistically a failed first launch retried promptly on a fresh box) but widened by R3325's UI Launch button making that retry a click. Fixed by ownership rather than a lock: a per-launch trustAccepter object owned by one readLoop, so the hazard is unreachable rather than handled. Found by Bill asking whether the async launch used a closure actor.
- [x] O186: RESOLVED 2026-07-30 by R3328 — the pty reader allocated a fresh 32KB buffer per read and paid a synchronous actor round-trip per chunk, both regardless of whether anyone was attached. A pty read returns whatever arrived, tens of bytes for a TUI spinner, so the buffer was ~3 orders of magnitude oversized per read; and a detached session (the ordinary state — R3121 makes zero clients valid, and draining is required either way so the child does not block) threw every one of them away, plus a channel and two closures for the actor hop, to iterate an empty map. Fixed by reusing one scratch buffer, copying to an exact size only when the client set is non-empty, and skipping the fan-out call via a lock-free client-count mirror when it is empty. Found by Bill asking, in order, what the reader actually reads, whether the buffer could be reused, whether clients have their own storage, and finally why we were throwing the buffer away with nothing connected. **Superseded 2026-07-31 (#101): R3328 is retired (T278) and the mechanism described above is gone.** The goal survives and is met more completely — the read buffer is now one allocation for the life of the session and the steady-state fan-out allocates nothing at all — but by ownership hand-off (R3333) rather than by an exact-size copy, and the client-count mirror is deleted because the hand-off is asynchronous (R3335), so there is no synchronous round-trip left for it to help anyone skip. Read the sentence above as a record of what was true between 2026-07-30 and 2026-07-31, not as a description of the code.
- [ ] O187: R3329 model parameter: the resolution rule is fully unit-tested (test-Config.md, 8 cases), but the pass-through that carries the parameter from CLI flag to fork is not — luhmannLaunchAction body field, handleLuhmannLaunch decode, Server.LuhmannChildArgv, the sys.luhmannLaunch second argument. Deferred rather than written because each link needs a live server and a real fork to observe, which is the automated-smoke-test shape (PENDING #40), not a fake-and-zero-value test. The links are thin assignments with no branching; the branching all lives in EffectiveChildArgv, which is covered. Cheapest close: fold into #40, which R3330 just made affordable by removing its paid-launch requirement. **VERIFIED LIVE BY HAND 2026-07-31 (PENDING #104) for the CLI path — three checks against a server restarted on the current binary.** (1) R3331: `luhmann launch --model sonnet` with `[luhmann] command` set was refused **409 in 83 ms**; the speed is the evidence, since it places the refusal in `EffectiveChildArgv` before the fork, so no child is started and nothing needs unwinding. (2) R3330: with a stand-in `["/usr/bin/yes","ark-model-test"]`, a plain launch forked (child's PPID *was* the server pid), was drained, streamed to `luhmann attach`, then failed at the seat gate and tore down clean — **2m33.091s and 2m33.095s across two runs, so `ptyLaunchSeatTimeout` is deterministic to milliseconds.** (3) The paid check, run once on Bill's explicit go-ahead and stopped immediately after: `--model sonnet` claimed the seat in 11.8 s, and the hosted session's own JSONL carries `"model":"claude-sonnet-5"` six times **and no other model value**. That is conclusive rather than suggestive because `[luhmann] model` was unset and the compiled default is `opus`, so absent the flag the session would have been opus — the flag is what took. **Three of the four links are therefore exercised; the fourth is not.** `sys.luhmannLaunch`'s second argument (R3332) is untouched, because all three checks travel CLI → HTTP → fork and none enters through Lua. So this gap is now "not automated" for the CLI path and still "not exercised" for the Lua path — #40 must cover both, and a smoke test that drives only the CLI would leave R3332 exactly where it is today. **Method note for whoever writes #40: the server says nothing *about* a pty launch even at `-vv`.** Measured over a launch window containing fork, child, two attaches and teardown: **42 lines logged, every one of them source-indexing, and zero matching `pty|fork|child|seat|attach|launch`.** The server is awake and logging throughout — it simply does not narrate this path. So the child must be observed out-of-band (`ps` for the fork, `luhmann attach` for the stream); a test that greps the log will pass vacuously. (Stated this way deliberately: the first version of this note claimed a "3.5-minute silence," which was an artifact of a grep that filtered out the indexing lines and then read the remainder as absence. The log was never silent — it was merely never on topic.) **Second method note, and it governs how #40 is written: a time-bracketed check must live inside one script, never a sequence of separately-invoked steps.** An agent driving this by hand has a permission prompt between every command, which can stay open for minutes and leaves no trace in any output — so `start X; later observe X` is meaningless across that boundary, while anything `time` measures inside a single command is sound. #104 hit this the first time it tried to probe a running launch, and the resulting mis-reading survived until it was questioned. The automated form has the same shape as the hand form: bracket the whole measurement in one process.
- T278: R3328 retired by R3333 (2026-07-31 actor-resident pty fan-out (#101))
- T279: R62 retired by R3417 (2026-09-17 pid-file-in-ark-home: PID moved from os.TempDir() into the ark home dir; the temp path honored TMPDIR and broke `ark stop` across shells)
- T280: R3005 retired by R3420, R3422 (2026-09-17 indexing-latency #130: the per-file scan actor's registry — one entry per path plus changeNum supersession — subsumes the pendingRefresh coalescing set. A new event for a path with a scan in flight bumps the changeNum and the older scan's store is dropped, and the write actor now only ever runs stores, so there is no fused batch to accumulate behind. claimRefreshPaths/releaseRefreshPath and the refreshMu/pendingRefresh fields are removed.)
- [ ] O188: #101's allocation argument was never measured, and this entry exists so the arithmetic is not later re-read as evidence. The ~1600:1 waste-per-read figure in .scratch/PTY-FANOUT-ACTOR-20260730.md came from my calculation against an *assumed* spinner rate, not from a histogram. PENDING #104 was built to supply the real one and could not: the number it produced (40.4 MB) turned out to be bytes one attach client absorbed before being dropped — a back-pressure figure gated by the probe's own drain rate — because an attach probe against a flood-rate child is dropped when it falls behind (R3118) rather than timed out. A read-size histogram needs instrumentation at the reader itself. Bill's call 2026-07-31 was to build the redesign without it, on the ownership and simplicity wins (R3333-R3343) which depend on no measurement at all. So the design is justified; the *allocation* claim specifically remains unquantified. Closing this means instrumenting the reader and running it against a [luhmann] command stand-in (R3330), which costs nothing to spend.
- [ ] O189: ptyClientPendingMax (1 MiB, R3340) is a judgment rather than a measured threshold, and it moves where a client gets dropped. The bound it replaces was 256 undelivered chunks per transport, which is a memory bound only if chunks have a bounded size: a pty read ranges from a few bytes to ptyReadChunk (32 KiB), so the old policy dropped anywhere between ~kilobytes and ~8 MiB of backlog depending on what the child was emitting. 1 MiB is roughly ten full-screen colour repaints of a large terminal, chosen as generous-but-bounded. Nobody has measured what backlog a real browser tab or a slow ssh attach actually accumulates, so a value too low would drop clients that were only briefly behind, and too high would let a wedged tab hold a megabyte per connection. Deferred rather than tuned because the measurement needs the same live rig as O188 and the same instrumentation; tuning it blind would substitute one guess for another.
- [ ] O190: The redesigned output path (R3333-R3343) has not been driven against a real pty, a real socket, or a real browser — only against fakes and an os.Pipe. The unit tests cover what a fake-and-zero-value can reach and they cover it properly (order under buffer reuse, one-writer-per-connection, coalescing, the pending-cap drop with a second client unaffected, write-error deregistration, gone-connection continuations, steady-state zero allocation, the multi-read cycle, the stale-chain discard). What they cannot reach is the part that changed underneath both transports: socketPtyClient and wsPtyClient lost their bounded channel, drain goroutine and (for the socket) the 8ms flush ticker and bufio writer, so every byte a human sees now takes a different route to the terminal. This is the same shape as the pre-existing O149/O152 — those transports were always live-driven rather than unit-tested — but their premise is now stale: they describe machinery that no longer exists. The affordable check is a [luhmann] command stand-in (R3330) plus 'ark luhmann attach', which spends nothing; fold into PENDING #40 with them.
- [ ] O191: R3350's audit surface for the no-synchronous-call-from-inside-a-closure rule (R3349) reaches only part of the DB read paths. An operation object holding its DB handle as a private field cannot reach an actor call by accident, so the rule is answerable by inspection wherever operations exist — substrateOp (find-connections substrate) and recallOp today. Search, recall normalization, and fetch-payload assembly are still bare fts readers, so in those the rule is a whole-call-graph question, which is the condition that let O154 sit latent. This is pre-existing tech debt named in specs/db-concurrency.md, not something #108 introduced; it is filed here because R3349 now states a rule whose checkability depends on it. Repairing it edits R3350 (dropping the provisional clause and its back-link), so the requirement carries 'see gap O191'.
- [ ] O192: Posting to a stopped ChanSvc changes failure mode, from a panic to a silent drop or a hang, and nothing detects it. Stop is a sentinel post rather than close(ch) because every closure posts 'next' back on completion (R3346), so a close would let a work goroutine finishing after it panic on a send to a closed channel — a window that barely existed before and is wide now. The cost is that a post arriving after stop is never served: with a one-slot channel (R3347) the first such post takes the slot and vanishes, and every post after it blocks on the send forever. So fire-and-forget silently does nothing and svcSync hangs, where previously both panicked, loudly. Nothing in the codebase is known to post after Close, so this is a shutdown-ordering assumption rather than an observed defect; it is recorded because a hang is a worse diagnostic than a panic and the change was made deliberately. Closing it means a stopped flag that makes post fail loudly, which needs synchronization the rest of the type deliberately avoids — hence not done here.
- [x] O193: The three actor channel capacities (dbActorQueue 8, watcherActorQueue 16, ptyActorQueue 16) are carried over unmeasured, and what the number means has changed underneath them. They were sized when the channel WAS the buffer — the loop ran closures inline, so a slow closure held it and everything piled into those slots and then into parked sender goroutines. The channel is now a doorway: the loop only runs accept/next, returns to the receive almost at once, and the backlog lives in the unbounded queue behind it (R3347). Cutting the other way, traffic through the doorway roughly doubled, since each closure now costs a post plus the 'next' its work goroutine posts on completion. So 8 may be too small, too large, or immaterial, and nobody has measured which. Deliberately not retuned in the same pass as the correctness fix, so that a behavior change and a performance change are not confounded. Also open: whether the unbounded queue wants a depth warning. See carves/actor-delivery.md item 3.
- [x] O194: R3367 and seq-link-resolve.md#2 specify opposite mechanisms for extByAnchor keying: R3367 says the key is symlink-resolved and re-keyed when the chain beneath it changes, while seq-link-resolve.md:47-49 and test-ExtAssumptions.md ('an anchor key written through a symlink still matches') say the key stays the absolutized-but-unresolved text and the LOOKUP expands the indexed file's canonical path to its aliases. Both landed in 2e66ad2, on either side of the mid-session change of direction. They differ only for spellings through links ark cannot track -- an ancestor above every source root is never tracked, so the alias arm has a permanent blind spot there, while the resolved key is a stored resolution whose staleness needs a repair. Repairing this gap EDITS R3367 (and specs/at-ext-storage.md:79-96, which carries the same prose); R3367 carries the back-link. Blocks the ExtMap implementation.
- [x] O195: LinkTable.Expand needs a depth bound and no requirement states one. A visited set alone cannot terminate reverse expansion under a link cycle, because the address set is genuinely infinite rather than repeating: with a/link -> b and b/link -> a, every further /link component names another real, legal address of the same file and is a string never seen before. links.go caps it at maxAliasDepth = 8 (deepest real case on this corpus is two, R3374), so beyond that, addresses exist that Expand does not return. Found by writing test-LinkTable's cycle case, which did not terminate against the first implementation. Wants either a requirement stating the bound or an approved gap accepting incompleteness under cycles -- Bill's call.
- [ ] O196: R3390's watch-loop filter cannot consult the link table, so two transitions escape it — one repair, two symptoms, which is why they are one entry. The filter runs on the watch-loop goroutine while the table is DB-actor state (R3349), so linkCandidate is made of nothing but lstat, and lstat cannot distinguish (a) a tracked link replaced IN PLACE by a non-indexable regular file — nothing about the new file marks the path as having been an alias prefix, and only the table knows — nor (b) a path already written into ignoredPaths as a plain non-indexable file that LATER becomes a symlink, since the cache is consulted before anything is classified and the intervening delete+create both hit it. In both the table keeps answering for an alias that no longer exists, until a restart rebuilds it from the scan (R3383); neither is an error or a crash, and neither has a symptom. The single repair for both is to give the watch loop a snapshot of the tracked-link paths, pushed by the actor when the table changes and owned exclusively by the watch goroutine, so the test becomes exact instead of filesystem-only — deliberately not built here, because a snapshot protocol is more machinery than the two exotic transitions justify while the common ones (created, repointed, deleted) are covered exactly. Repairing this edits R3390's bound sentence, so R3390 carries 'see gap O196'.
- [x] O197: A symlink-reason U record outlives the link that proposed it. VERIFIED LIVE 2026-08-01 against a real server: create s2/p1 -> outside1 (outside every source), confirm 'ark unresolved' lists outside1, delete s2/p1, then force a full 'ark scan' — the proposal is still there. CleanUnresolved (store.go) drops a record when os.Stat(rec.Path) says the path is gone, and for a symlink-reason record rec.Path is the TARGET, which is exactly the thing that has NOT gone; the vanished thing is the proposer, which the record has no persisted pointer to. So the user is offered a directory nothing is asking for any more, indistinguishable from a live proposal, and adding it as a source is a change made for a reason that no longer exists. Reaches the scan path as well as the refresh (R3390) since both write through the same store call, and it does not self-heal: a restart rebuilds the link table from the scan but does not re-derive U records. The repair is blocked on the pending U-record-storage item (R3356-R3358, R3366, R3370) rather than independent of it: withdrawing the proposal requires knowing which link proposed it, i.e. the reason and symlink fields being persisted, which they are not yet — the struct carries them (store.go) but AddUnresolved(path, dir) drops them on the floor. Cites R3355 and R3357 as context; the repair is expected to ADD withdrawal behavior rather than contradict either, so neither carries a back-link.
- [ ] O198: R3391's timeout BEHAVIOUR is verified by hand, not by an automated test. test-LocalOpenBound.md guards the invariant that actually regressed — no CLI path calls the unbounded ark.Open — with a source scan, and that alarm was pulled with the literal pre-2026-08-01 line and rang. What is NOT automated is what openLocalBounded does once the lock is contended: bounded wait, liveness recheck, fail-fast with the stop-the-server message when a server is already answering, and the distinct after-the-window message when something else holds it. Asserting any of that needs a genuinely held bbolt lock AND a subprocess harness, because the failure path calls fatal (os.Exit) — the disproportionate-to-write exception, not a cheap fake-and-zero-value case. It was instead verified live against the running server: 'ark status --chunks' hung indefinitely before (timeout 20 -> exit 124, status block printed then nothing) and after the fix failed in 4.46s with 'error: a server is running and holds the index; stop it with ark stop to run this command'. Closing this means a TestMain-with-env-var subprocess harness that holds the lock in the parent; cheapest fold-in is alongside PENDING #40, which already needs a live-process rig.
- [ ] O199: Status() reads its warnings through Store.Warnings(), and the CONVERSION is tested (test-ProxyThenLocal.md -> TestStoreWarnings, fire alarm pulled and rang) but the WIRING is not: nothing asserts that Status() actually calls it. No test in the repo builds a full *DB, so doing this means standing up a first harness (microfts2 open, config write, strategy registration) for three lines of fill. Recorded rather than left unsaid because this failure is silent by nature — a status carrying no warnings looks exactly like a healthy index, which is why the previous arrangement (warnings read inside whatever local open the CLI happened to make, so a proxied 'ark status' printed none) went unnoticed. Cheapest fold-in is alongside O198/PENDING #40, which already need a live-process rig. R3395.
- [ ] O200: ark tag verify hand-rolls the exclusive-access check that withExclusiveDB (R3002) exists to provide: it dials the socket itself, prints its own two-line message and exits 2, where withExclusiveDB is stubborn through a server bounce and fails with the shared message. The command-specific message is worth keeping, so this is not a straight replacement. Two consequences: it is not stubborn through a bounce, and a server starting in the window between its dial and its withDB open surfaces the generic 'a server is running and holds the index' rather than the tag-verify wording. Found during the PENDING #115 audit; its stale 'uses LMDB write txn' text was corrected in the same pass. R2092, R2093, R3002.
- [x] O201: The server answers a malformed regex with HTTP 500 rather than 400. Found 2026-08-02 while live-verifying #117: 'ark search --regex "["' against a running server now surfaces 'server error (500): fts regex search: compile regex: error parsing regexp: missing closing ]'. The text is right and the CLI reports it faithfully — R3398's whole point — but the status class says the server malfunctioned when the request was bad. Only visible at all because the CLI stopped swallowing it; before #117 this path reported a lock. Worth correcting where handleSearch classifies a compile failure from user input, along with any sibling handler that returns 500 for a rejected argument. R3398.
- [x] O202: R3381's PROMOTION direction is not built: a proposed link cannot become tracked at config load. DB.ReloadConfig now rebinds the LinkTable's config and calls Rebuild, which correctly DEMOTES a tracked link whose source was removed. But Rebuild re-Observes only the paths handed to it, and the only paths available are the tracked ones — LinkTable.Observe records nothing in the proposed branch, and a proposal's identity lives in a symlink-reason U record whose 'symlink' field AddUnresolved still drops (O197). So 'add the link first, add the source later, and the reload promotes it with no other trigger' — the half R3381 exists to make true, and the half that makes link-then-source and source-then-link reach the same state — does not happen yet. Blocked on the U-record storage item (R3356-R3358, R3366, R3370), which is the next entry on #111's checklist, so the ordering is already right; this exists so the gap is not mistaken for working behaviour in the meantime. R3381, R3355.
- [ ] O203: R3358's unindexable determination and the ReloadConfig promotion/withdrawal pass are both unasserted, for the same reason: each needs a whole *DB (config reload + the scanner's link table + the store together, or a real index plus a file no chunker will touch), and no test in the repo builds one — the harness gap O199 already names. The decisions each turns on ARE covered: unresolvedIsLive in test-Unresolved.md and the config re-derivation in test-LinkTable.md, both fire-alarmed. Recorded because both failure modes are silent: an unindexable candidate that is not recorded looks exactly like a clean scan, and a proposal that is not promoted looks exactly like one nobody acted on. Closing this is the same TestMain-with-subprocess/full-DB harness O199 and PENDING #40 want. R3358, R3381.
- [x] O204: The doors resolve opts.FilterFiles/ExcludeFiles but NOT the -files globs that arrive as ChunkFilterRow{Mode:"files"}. The CLI splits a -files stack: the first row can become the primary and later rows travel as chunk-filter rows, whose Query is consumed raw in two places — rowChunkFilter's case "files" (matchFilesGlob) and the fileRows loop in the post-filter pass (ExpandTilde only). Measured live 2026-08-02 with a populated table: 'ark fetch <alias>/deep/note.md' returns content (the Fetch door works) while 'ark search -files "<alias>/**" fox' returns nothing where the canonical spelling returns the file. That is precisely the silent disagreement R3359 names, so this is the door item's remaining half rather than a follow-on. Found by running the real command; the unit tests exercise ResolvePattern directly and cannot see it — same lesson as the R3399 regex test. R3359, R3362. **CLOSED 2026-08-03 by R3400** — and the cause named above is wrong, which is worth keeping: the row-vs-primary split was not it (a single -files row already travels as a chunk-filter row), and neither raw consumer was the door. The CLI and BOTH server sites build the filter closure themselves via the exported BuildChunkFilters *before* any Searcher method runs, so normalizeOpts resolved a copy of a row whose closure was already built from the raw glob. BuildChunkFilters now takes the LinkTable as a mandatory parameter and resolves files rows where they become closures. Verified live on both doors (.scratch/o204-rig.sh, .scratch/o204-server-rig.sh); regression test + fire alarm in links_test.go, pulled and rang. Full diagnosis: .scratch/O204-DIAGNOSIS-20260803.md.
- [x] O205: **RESOLVED 2026-08-04, and it was NOT closed by the L-record work alone — the checkbox outlasting a prose claim of closure was correct.** A session note declared this closed when the `L` record class, `recordScannedLinks` and `rebuildLinkTable`-at-`Open` landed, but this gap's own wording is "`ScanResults.TrackedLinks` is collected and never consumed", and that stayed literally true for the **server**: only `db.Scan()` consumed it, while `db.ScanAsync()` — the path `doReconcile` and `runRebuildScan` take — dropped it, so every startup and reconcile persisted nothing (that is O208, diagnosed from this same sentence). Closed once `ScanAsync` records too. Both halves verified live: an explicit scan took `L` from 0 to 84 on the real corpus, and `.scratch/scanasync-links-rig.sh` showed a link created while ark was **down** being persisted by the next startup scan (6 → 7), which no watcher could have seen. Guarded by `TestBothScanPathsRecordLinks`, fire-alarmed. Original text follows. Nothing persists 'this path is a directory symlink', so the LinkTable is empty in any process that has not itself scanned — and the doors then resolve against nothing. links.go's own header states the intended design (R3383: the index persists only THAT a path is a directory symlink, and Rebuild reconstructs the rest from the filesystem), but ScanResults.TrackedLinks is collected and never consumed, specs/record-formats.md has no link record class, and DB.Open never calls Rebuild — only ReloadConfig does. Measured live 2026-08-02: 'ark fetch <alias>/...' answers 'not indexed' from a cold CLI and returns the content from a server that had scanned in-process. All doors agree with each other in a given process, so this is not the partial adoption R3359 forbids; it is the missing persistence half of R3383. Closing it means a record class (+ specs/record-formats.md, + the status -db arkLabels allowlist, R3078) written where TrackedLinks lands, and a Rebuild at Open. R3383, R3359.
- [x] O206: O204 is NOT closed by normalizeOpts, and the remaining cause is unidentified. Measured 2026-08-02 on a cold CLI with the L records in place: plain 'ark search fox' finds the file, 'ark search -files "<real>/**" fox' finds it, and 'ark search -files "<alias>/**" fox' still finds nothing — so the corpus is matching and the comparison is not vacuous (checked explicitly after an earlier run where BOTH spellings returned nothing and proved nothing). Searcher.normalizeOpts now resolves FilterFiles, ExcludeFiles and every ChunkFilterRow of mode files at all seven public entry points, and the Fetch door through the same table works cold, so the table IS populated and tracked. Candidates not yet eliminated: the CLI may not route this query through a patched entry point; matchFilesGlob may match on something other than the resolved query; or Rebuild may classify the source-root-adjacent link differently from Observe. Next step is to instrument which of the three, not to add more resolution calls. R3359, R3362. **CLOSED 2026-08-03 — the instrument was right and all three candidates were wrong.** One debug.Stack() in matchFilesGlob answered it: the raw glob reaches the matcher from cmd/ark/main.go:1554 → BuildChunkFilters → rowChunkFilter, and prints BEFORE normalizeOpts runs. The discriminating observation was that both spellings reached normalizeOpts with byte-identical resolved options (a full %+v diff was empty) while returning different results — identical opts, identical corpus, deterministic code, so the divergence had to be outside SearchOpts entirely. Candidate 1 was closest but understated: it is not that the CLI misses a patched entry point, it is that three of the four BuildChunkFilters call sites are outside any Searcher, the server included. Fixed by R3400.
- [ ] O207: A query term carried by more than half the chunks returns ZERO results, silently, and no spec says so. `defaultSearchOpts` applies `microfts2.WithTrigramFilter(FilterByRatio(0.50))` (R572/R574/R575), which discards any trigram appearing in more than half of all chunks as non-discriminating; if that removes every trigram of the query, the search finds nothing. R572, R574, R575.

  **Status** — rewritten in place; this is what is true now.

  - **OPEN** — nothing tells a user their term was discarded. The failure is
    zero-results rather than too-many, the same silent-empty class as O160 and
    R3195. Whether ark should warn on an all-trigrams-discarded query is Bill's
    call, unfiled since 2026-08-03. **Possibly aimed at the wrong target:** a
    warning is the remedy for a rule that discards too much, and the re-opened
    item below proposes fixing the rule. If that lands, what remains is the
    genuine large-corpus stopword case, where a warning is still right but much
    smaller. Decide after microfts2 answers.
  - **HAZARD, permanent** — any hermetic rig whose corpus is small enough that a
    term is common answers zero for a bare search, which is indistinguishable
    from a broken index. This nearly made the O204 measurement vacuous, and is
    why [test-LinkTable.md](test-LinkTable.md)'s case indexes three files rather than one. Not a
    defect; a standing trap for whoever writes the next rig.
  - **BUILT 2026-08-05 (R3402), was DECLINED 2026-08-03, re-opened by Bill's
    reframing** — a term carried by more than half a *small* corpus is no longer
    skipped when it is cheap. The 2026-08-03 decline was against one specific
    repair, the unfiltered re-run, which scans precisely the fattest postings
    the filter exists to avoid; it stays declined. Bill's reframing supplied a
    different one — skip only if non-discriminating **and** absolutely expensive
    — which can only ever *keep* thin postings, so that objection does not reach
    it. microfts2 built it as `FilterByRatio(maxRatio, minCount)` (their R675)
    and deliberately left the number to ark: `trigramMinCount = 1000`, chosen
    rather than profiled because the parameter bounds its own blast radius
    (inert above `minCount/ratio` = 2,000 chunks, and on a corpus that small
    both the extra scan and the extra verification it admits are bounded by the
    same number).
  - **CLOSED 2026-08-05** — the one-chunk case, **by microfts2 v0.4.3 (their
    R674), not by ark**: `FilterByRatio` abstains below two chunks. The spec
    sentence is written ([specs/search.md](../specs/search.md)). Ark's own repair was wrong and is
    retired; see the log.
  - **NOT a live defect at real scale — and microfts2 corrected how this entry
    framed that.** The fat-keep half is **calibration, not a defect**: `" th"`
    at 49.3% is under a 50% bar because that is where the bar was set, and
    `FilterByRatio(0.30, …)` drops it with or without the cost clause. It is
    also **throughput, not correctness** — query trigrams are intersected, so
    keeping a fat trigram only ever *narrows* the candidate set and cannot admit
    a false positive; dropping it widens the set and hands more chunks to
    verification. Which cost is larger on ark's corpus is unmeasured and is
    ark's to measure. The request led with this half as though it were the
    defect, and it was not. The measurement itself stands: At 196,841 chunks the
    threshold is 98,420, and the fattest trigrams probed through `ark grams`
    all sit *under* it and are kept — `" th"` at 97,116 (49.3%), `"the"` at
    94,258 (47.9%), `"ing"` at 77,672. So the posting lists the rule exists to
    avoid scanning are the ones it passes. The margin is 1.3%, meaning ~1,300
    chunks of unrelated growth flips `" th"` from kept to skipped while its
    scan cost is unchanged — which is the cleanest available statement that the
    rule measures a quantity that moves when the one it cares about does not.
    **Probed, not enumerated:** no trigram above the threshold was found; that
    is not the same as none existing. The earlier "only 'the' misses" reading
    was taken at 194,997 chunks and no longer holds — `"the"` is now below the
    bar, which is itself the bistability.

  **Log** — append-only. A superseded claim is struck rather than removed,
  because the reasoning that produced it is the part worth keeping.

  - *2026-08-03 — found and measured.* `.scratch/contains-threshold-rig.sh`: on
    a one-chunk corpus EVERY term is at 100%, so bare and `-contains` find
    nothing while `-regex` finds the file (regex never goes through trigram
    selection); the boundary is exactly N=2, since 1/2 is not GREATER than 50%.
    Not a small-corpus quirk — in a 10-file corpus 'maritime' (9 of 10) missed
    while 'fox' (1 of 10) hit. [specs/bigram-search.md](../specs/bigram-search.md) mentioned FilterByRatio
    only to say the discarded fat-head bigrams are harmless, which is true of
    scoring and false of retrieval.
  - *2026-08-03 — R3401, ark's own floor.* **SUPERSEDED 2026-08-05, and it was
    wrong on both counts.** ~~The one-chunk half is fixed: the threshold is
    floored at 1, since int(total × 0.50) = 0 there is a rounding artifact rather
    than a judgment about discrimination. Provably scoped — int(total × 0.50) >=
    1 for total >= 2 — and that claim is *tested*, not just asserted, by an
    equivalence check against microfts2.FilterByRatio across totalChunks
    2..200.~~ Verified live at the time: a one-chunk corpus holding "Neil
    Armstrong walked on the moon" answered `search Armstrong`.
  - *2026-08-05 — microfts2 resolved it upstream, and refuted ark's reasoning.*
    Found by `TestTrigramFilterKeepsSingleChunkCorpusSearchable` going red with
    **no ark change** — its *premise* assertion existed to say the unfloored rule
    still discards everything, and it no longer did. That is `sleeping-sentry`
    working as designed: a dependency ark neither owns nor pins changed
    behaviour, and the test that kept stomping past the post is how ark learned.
    Two corrections from their response
    (`microfts2/requests/RESP-microfts2-filterbyratio-single-chunk.md`), both
    re-verified here rather than accepted. **(a)** The zero threshold was **not a
    rounding artifact** — at one chunk a `Count == 1` trigram genuinely is in
    100% of chunks, and 100% does exceed a 50% ceiling, so the code did exactly
    what the contract said. The defect was in the *contract*, which is why the
    repair began with a spec amendment and took the shape it did: a rule that
    cannot discriminate should abstain, not be nudged into discriminating.
    **(b)** The floor was **not** provably scoped. `int(total × 0.50) >= 1` for
    `total >= 2` holds only at ratio **0.50**, while `filterByRatioFloored` took
    the ratio as a *parameter* — so the floor fired whenever
    `ratio < 1/totalChunks`, and at 50 chunks with ratio 0.0 or 0.01 it kept
    trigrams the contract says to skip. Re-confirmed by reintroducing the retired
    floor under the new test and watching it ring on both ratios.
  - *2026-08-05 — why ark's own guard could not have caught it.*
    `TestTrigramFilterFloorIsNoOpAboveOneChunk` swept `totalChunks` 2..200 with
    the ratio pinned at `trigramRatio`: it varied the axis where the claim was
    safe and held fixed the one where it broke. The claim *was* tested rather
    than asserted, which was the right instinct — and tested along an axis that
    could only agree, which is `leading-the-witness` inside a test rather than a
    grep. Ark now calls `microfts2.FilterByRatio` directly; R3401 keeps the
    *behaviour* as a requirement and hands the mechanism to the dependency,
    guarded by a sentry pair (one-chunk searchable, and still discriminating at
    low ratios — the second being the case ark got wrong).
  - *2026-08-05 — released, and ark's pin was stale.* microfts2 shipped the guard
    in **v0.4.3** (present in v0.4.4) while ark's `go.mod` still pinned
    **v0.4.2**, which predates it. `go.work` hid that completely: the workspace
    copy wins over the pinned version, so ark's suite was green while a fresh
    clone would have resolved v0.4.2 and got the unguarded filter back. Bumped to
    v0.4.4 and re-verified with **`GOWORK=off`** — build and full suite both
    pass. **Worth generalizing:** a shared `go.work` means the local suite cannot
    see a stale pin *at all*; the workspace is a permanently-passing witness for
    every dependency claim, which is the same `leading-the-witness` shape at the
    build level. Any ark requirement resting on dependency behaviour wants one
    `GOWORK=off` run before it is believed.
  - *2026-08-05 — the cost clause, and the correction that came with it.* Bill's
    reframing: the ratio is a proxy for two absolute quantities (postings
    scanned, candidates surviving), and it tracks them only while the corpus is
    large enough that a fraction of it is itself large. Measured through
    `ark grams` at 196,841 chunks: `" th"` at 97,116 (49.3%) kept, `"the"` at
    94,258 kept, while a 10-chunk corpus discards a count of 6 — the same rule
    calling a 6-posting scan too expensive and a 97,116-posting scan acceptable.
    Requested the *contract* change rather than reimplementing it in ark
    (`requests/microfts2-trigram-filter-absolute-cost.md`), which is the R3401
    lesson applied. microfts2 accepted and built it, and **corrected the half
    the request led with**: the fat-keep is calibration and throughput, not
    correctness, since intersected trigrams can only narrow. They also verified
    ark's scoping bound rather than taking it — `total < minCount/maxRatio` —
    and noted that carrying the ratio through is what made it checkable. Their
    own caveat, pointed back at themselves: an absolute floor reaches as
    `1/maxRatio`, the same shape of reach they objected to in R3401, differing
    in that it is stated in the contract deliberately rather than by accident.
    Ark uses exactly one ratio and one call site, so that reach is 2,000 chunks
    here; the `trigramRatio` comment now warns that a second, lower-ratio call
    site would widen it.
  - *2026-08-05 — the release gate, inverted.* microfts2's two-parameter
    signature is **not committed or released**. Ark now builds only against the
    workspace copy: `GOWORK=off go build` fails with "too many arguments in call
    to microfts2.FilterByRatio", because the published v0.4.4 still has the
    one-parameter form. **Ark must not be committed until microfts2 commits,
    releases, and ark's `go.mod` is bumped to that tag.** Worth noting that the
    same `GOWORK=off` check caught a *silent* stale pin an hour earlier and a
    *loud* build break now — the first is the one it exists for, since the
    second would have surfaced eventually anyway.

- [x] O208: L records are EMPTY on the real corpus even though alias resolution works there, so a cold CLI would still 404 through an alias. Measured 2026-08-03 23:0x on the live index right after Bill remade and restarted (server pid 360971, non-deleted binary, so the R3383 code IS loaded — the L row appears in status -db at all, which the pre-restart server did not show). Evidence the zero is real and not a broken counter (CURRENT.md's disbelieve-a-zero rule): prefixLink = 'L' at store.go:230 matches the arkLabels 'L' entry at db.go:3632, linkKey is prefixLink+path, and ListLinks scans that same single-byte prefix; the server log has no 'record link' errors. Meanwhile 'ark fetch ~/.ark/skills/ark/hermes-messaging.md' now RETURNS CONTENT where it 404'd before the restart, so the in-memory LinkTable does hold that tracked link. So Observe ran but recordScannedLinks persisted nothing. Competing hypotheses, none eliminated: (a) results.TrackedLinks is empty on a startup reconcile because the walk short-circuits for unchanged trees, so only a link met for the FIRST time is ever persisted — which would mean every link predating the feature stays unpersisted forever, since nothing re-meets it; (b) the NewUnresolved half has the same shape and is confirmed to be inert here, since status shows symlink=2 unresolved records that already existed from an earlier scan, so this run reported no NEW ones and called AddLink zero times; (c) recordScannedLinks is not reached on the startup path at all (two call sites, db.go:1292 and db.go:1380). Matters because persistence is the entire point of R3383/O205: rebuildLinkTable at Open is what lets a cold CLI resolve without scanning, and with zero records it rebuilds nothing. O205's 'verified live: a cold CLI that never scanned now fetches through an alias, and status -db shows the record' was presumably measured in a rig HOME, where the link IS met for the first time — which is exactly the case hypothesis (a) says works. Next step is to instrument which of the three, not to add another write call. R3383, R3381 **RESOLVED 2026-08-04: hypothesis (c), and the instrument was reading the two call sites rather than adding a probe.** `db.Scan()` (the CLI's path, and `handleScan`'s) calls `recordScannedLinks`; `db.ScanAsync()` — which is what the *server* takes, via `doReconcile` and `runRebuildScan` — never did, so it walked past every symlink and dropped `results.TrackedLinks` on the floor. Hypothesis (a) was wrong: `TrackedLinks` is appended for **every** link the walk classifies as tracked, not only newly-met ones, so a re-scan does re-persist. That is also why the rig worked and the real corpus did not — the rig ran `ark scan` (sync path) while the corpus only ever got server startups. Bill's explicit scan took `L` from 0 to **84** on the live corpus, which both confirms the sync path and makes the cold-CLI Hermes bootstrap unconditionally healthy for the first time. Fixed by one call in `ScanAsync`, placed ahead of the unresolved loop so an unrelated write error cannot take the link records with it. Now guarded by `TestBothScanPathsRecordLinks`, which asserts the two paths **agree** rather than testing either alone — a test pinned to one path is exactly what let this live for as long as both existed; fire alarm pulled by re-deleting the call, and it rang. Third instance in this repo of one behaviour reachable by two paths with only one tested (see the `withFTS`/extmap note and R3388's own prose predicting the shape).
- [x] O209: Retrieval-side tier verification is built but not reached. verifyLinkAssumptions implements all three schedules and is wired to the single-hop event path (DB.SyncLinkPath, on-actor), which is correct and complete for that tier. The other two tiers are verified only 'at the start of a bulk operation that retrieves ext tags' — and nothing calls it there yet, because the retrieval entry points (ExtMap.ExtRoutingsForTargetChunk, reached from server.go /content and search.go) run OFF the DB actor, while acting on a moved premise needs enqueueWrite, which appends to db.writeQueue unsynchronized and is therefore actor-only. That is exactly the gap R3387's sewing exists to close: post update-and-retrieve to db.svc, act on changes via enqueueWrite, and post the retrieved tags forward as a continuation (R3388 reuses applyReresolve for the write). Deliberately NOT faked with a synchronous call from the handler, which is the deadlock shape Sewing exists to avoid. CONSEQUENCE while open: an internal-multi-hop premise dirtied by a file change, and an external-multi-hop premise that should recompute every retrieval, are both currently never recomputed — the routing keeps its last-known-good answer silently. Single-hop, which the spec measured at 71 of 76 associations, is unaffected. R3387, R3388.
- [ ] O210: reresolveMovedPremises is unproven end-to-end: no test exercises a real link repoint moving a routing's X records from one file to another. The composition argument is a reading, not a measurement — applyReresolve is file-scoped, so a moved premise needs it run once per file (Was and Now); each call re-reads oldAll from targetToChunk, so scoped-to-Was sees old={Was chunks}/new={} and removes, scoped-to-Now sees old={}/new={Now chunks} and adds, and the two are order-independent (which matters, since 'scopes' is a Go map with randomized iteration). Both calls share one txn so the routing is never half-moved. NOT tested because the fixture is substantial rather than cheap: it needs two indexed files in separate sources, a tracked link, an @ext authored inside an ext-mirror tree (R3264 gates authoring), real X records, and a repoint through SyncLinkPath — this is the full-*DB harness that gaps O199/O203 already name as missing, not a fake-and-zero-value case. The unit halves ARE covered: premise movement detection is tested and fire-alarmed (TestUnresolvableTargetIsUnresolvedNotLastKnownGood, TestTierIsRederivedNotCarriedForward), and the plan builder is shared with the file-change path that existing tests exercise. What is unproven is specifically the two-scope applyReresolve composition. R3387, R3388.
- [ ] O211: Search-result ext-tag rendering still bypasses premise verification. R3387's hook landed in newContentRender (server.go), which covers /content — verified live by .scratch/content-sewn-rig.sh. The other retrieval site, search.go's per-chunk ExtRoutingsForTargetChunk inside the PDF/region aggregation loop, has no equivalent hook: that loop spans MANY files rather than one, so 'verify once for this fileid at the start of the bulk operation' does not map onto it directly — it needs either a per-file grouping pass or a verify keyed on the result set's distinct fileids. Consequence: an internal-multi-hop or external-multi-hop premise that moved is corrected when the file is viewed but not when its ext-tag block is rendered into search results, so the two surfaces can disagree — which is the exact class R3359 names (a surface that resolves disagreeing with one that does not, silently). Single-hop is unaffected, being recomputed at its own event. R3387.
- [x] O212: `ark --links files` is refused against a running server rather than answered, so the flag works only in the configuration nobody runs in. R3378 is match-then-expand, and `/files?view=expand` returns only the expanded *space* — so a pattern naming one address matches that one and never expands it, which is byte-identical to the default view's answer. The post-match half is `LinkTable.ExpandMatches`, and the CLI holds no link table while a server owns the index: bbolt's exclusive lock means `withDB` cannot open it, which is why this door proxies at all. Refusing is deliberately the loud failure rather than the O204 one — a listing that silently differs by whether a server happens to be up is the disagreement R3359 exists to prevent, and answering the default set under a `--links` banner would be exactly that. But loud-and-absent is still absent, and R3379's premise is that both doors answer in the same address space. Closing it means performing the expansion where the table lives: a small server endpoint taking the matched set and returning `ExpandMatches` of it (which preserves the existing split, since matching is already client-side through `matchBaseSet`/`filterPaths`), or pushing the whole match server-side, which moves two CLI helpers across the wire for no gain. R3378, R3379. **CLOSED 2026-08-05, same session it was filed** — the endpoint, because it keeps the existing split rather than moving it: `POST /files/expand` takes the matched set and returns `ExpandMatches` of it, matching stays client-side through `matchBaseSet`/`filterPaths`, and the two doors now run the *same* table method over the same input. Guarded by `TestFilesExpandDoorsAgree`, which asserts the doors **agree** rather than testing either alone — a test pinned to one door is what let O208 live for as long as both paths existed, and this is the same one-behaviour-two-paths shape a third time. Fire alarm pulled by making the handler echo `req.Paths` back unchanged, which is precisely the shape this door had while the gap was open, and it rang with both address sets printed. Worth keeping: the refusal was *correct* as an interim — answering the default set under a `--links` banner would have been the O204 silence — but a loud absence is still an absence, and the flag had been written to fail in the only configuration the corpus actually runs in.
- [ ] O213: the two `ark files --status` doors match patterns with **different semantics**, so the same command answers differently depending on whether a server is up. The cold door globs — `filterPaths` anchors each pattern to the cwd and runs it through `Matcher.Match` — while the proxied door substring-matches, `matchAny` being a bare `strings.Contains` over unanchored patterns. Consequences run both ways: `--status 'target'` matches every path containing that text through the server and nothing at all cold (the cwd anchor makes it `$PWD/target`), while `--status '**/*.md'` globs cold and is a literal substring server-side. Found 2026-08-05 while implementing R3376, which had to be written twice — once per matcher — precisely because the two doors do not share one. **Read from the two call sites, not measured**: a live comparison needs a cold CLI, which cannot run while a server holds the bbolt lock, so it wants the same rig O199/O203/O210 want. This is the R3359 disagreement class, and it is older and wider than the link work — the link views merely made it visible by putting a resolution step on both sides of it. Closing it means deciding which semantics `--status` has (glob, matching the rest of the filter stack, is the obvious answer) and giving both doors the one matcher. R3359, R3376.
- [ ] O214: full-Scan integration test (parallel walk end-to-end over a real `fts`) deferred to #121. `walkSources`' parallel enumeration is unit-tested in `scanner_test.go` with a temp tree + `Matcher` (no `fts`); the serial-merge branch calling `fts.CheckFile` has no cheap fake until #121's `*DB` harness lands. Write the end-to-end `Scan` test (temp tree + real `fts`; parallel == sequential results) when #121 lands. Disproportionate now: needs the harness, not a fake-and-zero-value. R3437.
- [x] O215: Successive ark-responses in a message thread record no creation date — a request accumulates responses over time and each carries only `@status-date`, which is rewritten on every status change, so there is no immutable record of when each response was written. Stamp a `@created:` date on **every** ark-response when it is authored, never updated, so a thread's responses can be ordered and aged by creation rather than by last status flip (cover the originating request the same way). Queued as #134.
- [ ] O216: A UI (tmp://) write's store closure serializes on the single write actor (R1067) behind a reconcile burst's per-file store closures, so on a heavy reconcile a UI write can queue behind them. Measured 2026-09-18 on a cold restart: 51 of 52 tmp:// writes stayed ~50–80ms through the reconcile, but one blocked 11.7s behind the ~214 stale-file stores paging in cold. The compute and walk holds are gone (indexing-latency #129–#133); this store-queue backlog is the remaining latency residual, worst on cold start. Stores cannot parallelize (single-writer), so the only levers are ordering (let a UI write interleave ahead of reconcile stores) and batching (fewer, larger store closures). Queued as #135.
- T281: R172 retired by R3442 (2026-09-22 windows-support Item 2: stop no longer sends SIGTERM; it POSTs /shutdown over the socket)
- T282: R173 retired by R3443 (2026-09-22 windows-support Item 2: release is a socket dial poll, not a process-exit poll)
- T283: R174 retired by R3445 (2026-09-22 windows-support Item 2: stop -f force-kills on every platform (TerminateProcess on Windows), not SIGKILL-only)
- [ ] O217: The Windows pty backend has no automated test; it is verified live on the VM instead. `pty_backend_windows.go` is `//go:build windows`, so the conpty-based `windowsMaster`/`windowsChild`, `composeCmdline`, and the self-exit watcher cannot run on the Linux CI box; and the root package's test binary will not cross-compile to Windows, because unrelated yzma/llama `_test.go` files reference a Unix-only llama API, so `GOOS=windows go test -c ./` fails to build. So the Windows path is proven by a live dockur-VM run (2026-09-23, build 26200: ConPTY spawn, hosted `status`, `luhmann stop` then TerminateProcess, and a self-exiting stand-in then watcher then finalize then asleep) rather than by an automated test. Disproportionate to automate now: it needs a Windows VM, not a fake-and-zero-value. Close it if/when the root test binary is made to cross-compile (tag or move the llama tests) and a windows-tagged ptyhost integration test lands. R3447, R3449, R3450.
- [ ] O218: `forceRepaint`'s full-screen repaint is unverified on Windows. On attach and detach-cancel the host toggles the pty size by one row to raise a resize the child redraws on (R3136); the Part 1 VM verification (2026-09-23) used a line-based stand-in that does not repaint, so the *toggle* propagated (the child observed the size change) but a real Ink TUI redrawing the whole screen on the Windows `ResizePseudoConsole` toggle was not exercised. Two sub-questions: whether a same-size `ResizePseudoConsole` is a no-op the way an unchanged `TIOCSWINSZ` is (the reason the shrink-then-hold `ptyRepaintNudge` matters on Unix), and whether the child actually repaints on the toggle. Disproportionate to automate: needs a real hosted `claude` (spend) and an interactive Windows console. Verify with a live attach to a real session on Windows when one is run. R3136.
- T284: R323 retired by R3461 (2026-09-24 setup-links: setup links skills by directory link, no copy)
- T285: R324 retired by R3461 (2026-09-24 setup-links: ui skill linked via glob, not copied)
- T286: R325 retired by R3462 (2026-09-24 setup-links: agents install by one directory link ~/.claude/agents/ark, no copy)
- [ ] O219: No automated test that LlamaLibs.Provision runs the MSVC runtime step on the libs-already-present path (R3486): ensureMSVCRuntime returns before doing anything off windows/amd64, and the root test binary does not cross-compile to Windows (see O217), so the placement is proven only by construction (Provision has no early return) and by the live dockur-VM run. Close with a windows-tagged Provision test once O217's cross-compile blocker is gone.
- T287: R2967 retired by R3487 (2026-10-04 windows-cuda: Windows auto prefers Vulkan and never picks CUDA)
- [ ] O220: downloadAndExtract caps each archive at a 10-minute http.Client timeout. The Windows CUDA archives are large (b9592: llama 12.4 zip 248 MB, cudart 12.4 zip 373 MB), so explicit backend = "cuda" on Windows fails on links slower than about 0.6 MB/s with a timeout rather than a size-aware message. Not changed in the windows-cuda pass (R3489) because no live measurement says the cap bites; revisit if a Windows CUDA install times out. Vulkan (~38 MB) is unaffected.
- [x] O221: The WSL bridge's Windows-only wiring has no automated test: parentExeName (toolhelp snapshot, R3495), wslPrepare's environment scrub and child marker (R3497), and the re-exec of the real ark.exe under WSL interop (R3505) need a Windows process launched from WSL2. The pure decision (wslModeOn), the translators, the filter, runWSLFiltered (driven with /bin/sh as the child) and the wsl-init script (run under sh in a temp HOME) are tested on Linux; the rest is proven by a live run on the windows-gpu VM with WSL2. Also unmeasured there: how Ctrl-C reaches an interop-launched ark.exe and its child, and whether passing os.Stdin through keeps luhmann attach's console usable. Disproportionate to automate: needs Windows plus WSL2. The working-directory refusal's call site in wslPrepare (R4004) is the same kind of wiring: disabling it leaves the suite green (past-the-list probe, 2026-11-23), and the live run that day proved it fires. Also measured live 2026-11-23 (#268, #269): parent detection, the re-exec and filter, no recursion through the shim with ARK_WSL and ARK_WSL_MOUNTS delivered, and Ctrl-C under an ssh ConPTY (a filtered `listen` exited 58, no orphaned child). Desktop sitting 2026-11-23 (Bill at windows-gpu's :8006, zot, Windows Terminal Ubuntu tab, HEAD 6be2788 installed in zot's ~/.ark, shim re-made by `wsl-init`): the shim carries `/w`; Ctrl-C on a filtered `listen` returned at once and left only the server; `luhmann launch` and `luhmann attach` through the shim worked for typing, resize and Ctrl-C while attached, and `luhmann stop` ended it. Detach (Ctrl-] then d) failed: the `d` reached Claude. Not a WSL loss (Linux `od -c` saw 035, and a raw-mode Windows probe from bash saw `1d 64`); see O287. Re-checked 2026-11-23 with #270's build installed (SHA256 9b60d0b0…): Ctrl-] then d detached through the shim and from a native PowerShell attach in Windows Terminal, a cancelling key cleared the prompt, and the shell's keyboard was normal afterwards. With every live question answered, what stays is the gap's first point, no automated test for the Windows-only wiring, which this gap already judges disproportionate; resolved on the live record. R3495, R3497, R3505, R4004.
- [x] O222: WSL mode does not check the working directory. When Claude's cwd is on the Linux filesystem (not under a drive mount), WSL hands ark.exe a \\wsl.localhost\<distro>\... UNC cwd, and relative path arguments then name files the server indexes under that UNC path, if at all. specs/wsl.md says projects belong under /mnt/c and refuses absolute WSL-native paths (R3500) but says nothing about the cwd. Enhancement: refuse or warn in WSL mode when the cwd is a \\wsl.localhost or \\wsl$ path. Needs the live VM to confirm the cwd shape first.
- [x] O246: The WSL bridge has never run with a non-default automount root. The design covers it (R3498: the shim reads `/proc/mounts` and passes `ARK_WSL_MOUNTS`; specs/wsl.md gives the hand-supplied map for the first `wsl-init`, which runs before any shim exists), and `parseWSLMounts` and the mount-map translation are unit-tested, but the 2026-10-05 live run on windows-gpu used the `/mnt/<letter>` default only. Needs a WSL install whose `/etc/wsl.conf` moves the root (e.g. `root = /`), then `wsl-init` with the hand-given map, then `status`, `files` and `fetch` through the shim. R3498. Simulated 2026-11-23 (#269) without wsl.conf: in the running distro, `/mnt/c` bind-mounted at `/c` and then unmounted, so `/proc/mounts` listed only `/c`; the hand-map `wsl-init`, then `add`, `files` and `fetch` through the shim, all worked with `/c` paths. What remains is the real wsl.conf restart. Run for real 2026-11-23 (Bill approved; HEAD 26002a9): `/etc/wsl.conf` on windows-gpu's Ubuntu gained `[automount]` `root = /`, then `wsl --terminate Ubuntu`; `/proc/mounts` listed only `C:\134 /c`. With a throwaway `USERPROFILE` and Linux `HOME`: the hand-map first `wsl-init` wrote a shim exec'ing `/c/...` with `/c/...` links; the shim delivered `ARK_WSL=1` and `ARK_WSL_MOUNTS=C:=/c` (its own `/proc/mounts` read); `add`, `files` (`/c/arkruns/o246/proj/a.md`) and `fetch` (relative and absolute) worked; the WSL-native and working-directory refusals both said `(under /c)`; a second `wsl-init` through the shim matched the hand-map script except for one entry created in between. A direct `ark.exe` call (no shim, so no map) mistranslates under a moved root (`not indexed: /mnt/c/c/...`), now a stated limit in specs/wsl.md. wsl.conf restored byte-for-byte (sha256 91c811a0…d693e), `/mnt/c` back, interop healthy.
- T288: R279 retired by R3516 (2026-10-07 app activation Items 3/4: setup activates each bundled app with one directory link; no per-file lua/ or viewdefs/ links)
- [x] I7: R3520 (the Makefile strips the cache's symlinks) is implemented in the Makefile, which minispec cannot read (no extension; see the filename-language request to mini-spec). ark bundle's refusal (R3518) enforces the outcome.
- [ ] O223: R3516 (setup activates every bundled app) has no unit test: extractBundleAssets needs a bundled binary. Verified by a live ark setup run (the Windows standard-user run for #138).
- [ ] O224: Something outside a test sandbox wrote ~/.claude/skills links into a temp ark db (14 links into /tmp/.../db/skills, stamped 2026-10-08 13:47, target deleted), so Claude Code silently lost the ark and ui-* skills. Writer not yet identified; likely a temp --db with a real HOME (arkHomeDir ignores --db).
- A79: R3544-R3546 (make release empties release/<version>/, names binaries via ark _release-asset, writes SHA256SUMS) — Makefile release infrastructure, not Go code (mirrors A69); the naming half is enforced in Go by R3547
- [x] O225: `checkpointBaseline` (cmd/ark/checkpoint.go, R3240) destroys before it verifies. It removes the old repository and checkout, re-inits, commits the baseline, and only then imports the side-branch bundles; a failed import is reported, but the old repository is already gone and the deferred `os.RemoveAll(bundleDir)` deletes the bundles too, so the error cannot be recovered from. R3240's "any step's failure aborts before the next destructive step" cannot cover the import, which runs after every destructive step. Measured 2026-10-21 (carves/done/windows-support.md 7.6): a `local` branch holding phantom artifacts exports to a bundle that fails import with `artifact hash error`, and the ark app's `local` history was lost this way on 2026-10-19. Repair: build the new repository beside the old one, import every bundle into it, and swap it into place only when all succeed; on any failure leave the old repository and checkout untouched and report it. The repair rewrites R3240's order (back-linked there). Frictionless's `install/mcp` `checkpoint_baseline` has the same order and also discards the import's exit status; that half is Frictionless's.
- [ ] O226: `ark luhmann inspect-exit` (R2796) labels a crash when "the most recent record is an error tail", but no Claude Code transcript record carries a top-level `isError`/`error` field (measured 2026-10-22 over 22,609 records), so error-tail detection has never fired; a crash is now only "no clean close". `last_error` is always empty. Repair needs a measured signal for a subagent that died (an error tool_result, an API error record, a truncated final line) and a test against a real transcript of one; R2796's crash clause changes with it.
- T289: R243 retired by R3567 (2026-10-22 chat chunker moved onto the transcript reader; harness records no longer indexed (Bill))
- T290: R2271 retired by R3567 (2026-10-22 chat chunker moved onto the transcript reader; harness records no longer indexed (Bill))
- T291: R2272 retired by R3567 (2026-10-22 chat chunker moved onto the transcript reader; harness records no longer indexed (Bill))
- [ ] D16: R3566 (a scheduled check that raises an alert when the share of narration among thinking blocks drops to nothing) has no code: it is built under carves/notify.md Item 6, which needs the alert store and `ark notify` (Items 1-2) and is the first listener for a scheduled fire. The reader already supplies what it needs (narration and thinking counts per read).
- [ ] O227: Removing a file strands the records that point at its chunks as a target. Found by reading the code 2026-10-23, not reproduced. `Indexer.RemoveFile` cleans a dying chunk's own tags and its @ext routings as a source, but nothing on the removal path handles it as a target: X routing records keyed by the target chunk id survive, routed V entries (written to V only, never to the target's F, so the F-driven cleanup cannot find them) keep the dead chunk id, RC/RJ recall records and RM surface cooldowns keyed by it survive, and ExtMap's in-memory maps reload the dead X records at restart. [specs/at-ext-storage.md](../specs/at-ext-storage.md) says a removed target becomes unresolved. Because chunk ids are sequential, re-adding the file never re-attaches them. Repair: on removal, resolve the dying chunk's incoming routings to unresolved and delete RC/RJ/RM keyed by it; test by removing a routed target and asserting no record names its chunk id.
- [x] O228: microfts2 `SearchFuzzy` applies `WithOnly`/`WithExcept` after its Phase-1 top-k tally cut (its R421), so R3570's trigram leg, which restricts by `WithOnly`, still loses in-scope chunks when more than k out-of-scope chunks outscore them. Measured 2026-10-24: one in-scope file is found against 40 competitors and lost against 60, at k = 50. Reported to microfts2 the same day. `TestRecall_TrigramLegScopedBeforeItsCut` stays red until it lands; closing needs no ark change beyond the dependency bump. Resolved 2026-10-24: microfts2 70dbbcd applies the restriction in Phase 1, before the cut; the test passes and its fire alarm rang. R3570.
- [ ] O229: A hunt's two scope-enforcement points disagree on several positive globs. The seed admits a path matching any of them (R3185's union), but `scopeDirective` renders each as its own `-with -files` row, and rows intersect, so a two-glob hunt's secretary searches the intersection. R3192 requires one meaning at both points. Found 2026-10-24 reading the code, not observed in a hunt. The repair may need a union form on the CLI, and may then edit R3189's filter-string wording.
- [ ] O230: Recall's tag axis stops after 50 values (the `taken` counter in `Librarian.Recall`, recall.go), and no test guards it. Found 2026-10-24 while pulling #159's alarms: deleting `taken++`, so every scoring value is taken, left the whole suite green. A regression would surface only as noisier, slower recall, with each weakly matching value spreading its tiny score over its chunks. #159 turned the cap from a cut of the sorted list into a counter beside a `continue` (only values that reach the scope count, R3570), which is easier to break. Test: 51 values that all score against the clue, the weakest the only path to one chunk; assert that chunk is never credited by the tag axis. Fire alarm: delete `taken++`. R2905, R3570.
- [ ] O231: specs/features.md, a public summary spec, cites four fossil-only working notes under `.scratch/`: the Recall, Luhmann orchestrator and Managed PTY inventory rows and the Recall section's prose. A cloner holds none of them, so each is a pointer that cannot resolve. Found 2026-10-24.
- [x] O232: The hook that feeds the edited-files embed set is untested end to end: finishFileScan calling DB.onFileStored after a successful store, and the server noting the path, is wiring no unit test reaches, because it needs a whole *DB with a running write actor (the harness #121 would provide). The debounce timing and the pass-guard bookkeeping are unit-tested (test-EmbedDebounce.md). Verify live after a restart: edit an indexed file and look for "embed: N file(s) stored since the last pass" in ark.log 15 seconds later. R3579.
- [ ] O233: ark search accepts retired flags silently: `--filter ark x` parses as `-contains "ark x"` and `--filter-files GLOB` turns its argument into search terms (checked 2026-10-25 with `-parse`). The filter stack replaced `--filter`, `--except`, `--filter-files`, `--exclude-files`, `--filter-file-tags` and `--exclude-file-tags` (specs/search-filtering.md), so a user following an old doc gets wrong results with no error. A retired flag should be rejected with a message naming its filter-stack form.
- [x] O234: The server side of #165's subscription rules has no unit test: handleSubscribe setting TagSub.InheritNoise for a sub with no file filters, and the watcher's config reload calling PubSub.SetExcludes. Both need a running Server, which no unit harness builds; the PubSub half (admits, SetExcludes, routed delivery) is unit-tested in test-PubSub.md. Verify live: subscribe with no filters, change search_exclude in ark.toml, and check delivery follows the reload. R941, R3595.
- [ ] O235: The recall test harnesses (setupRecall, setupFileBackedRecall, via newTestDB) never call Store.SetChunkResolver, which DB.Open wires (db.go). With it nil, Store.FilesForChunks answers an empty set for every chunk, so any test of a chunk-to-file lookup in those harnesses passes or fails without the lookup running. Found 2026-10-25 when TestTagValuePaths* returned nothing for an indexed chunk; tagvalue_paths_test.go wires it locally (wireChunkFiles). The fix is to wire it in newTestDB, after checking which existing tests silently relied on it being nil. #121 (a harness that builds a whole *DB) would close it too.
- [ ] O236: No automated alarm guards finishFileScan passing storeResultAction's force through to reEmitFileChange (R3599): injecting reEmitFileChange(path, false) left the whole suite green on 2026-10-25. Reaching it needs a test harness running the DB actor and the write actor together, which ark's tests lack (newTestDB builds neither). Verified live instead, on the restart that bumped chat-jsonl to version 1.
- [ ] O237: Three memory-release wires have no automated alarm (R3602-R3604): finishFileScan adding chunkedBytes to scanBytesSinceRelease, RefreshStale summing chunked bytes, and the Librarian's release after a big embed tier. Deleting the first left the suite green on 2026-10-25. The first needs the DB-actor harness O236 names; the tier release needs a loaded embedding model. Verified live instead (memory-release.md).
- T292: R3596 retired by R3609 (2026-10-25 voice tags: chat chunker version 2)
- [ ] O238: The scan slot's hand-off (R3612) has no automated alarm on its wiring: prepareFileScan's handedOff release and finishFileScan's deferred release in the store closure need the DB-actor harness O236 names. runScanBounded's hold and once-guard are tested (test-FileScanActor.md). Verified live through the scans: status line (memory-release.md).
- [ ] O239: ark files --status holds the DB actor for seconds: a CPU profile on 2026-10-25 showed handleFilesStatus → ChunkSizes → microfts2 ChunkContentLens at 4.0 s of a 10 s sample, run as one Sync closure, so every other actor client waits behind it. A second profile that evening, with no `files --status` run by hand, showed the same path at 5.2 s of a 30 s sample, so a client (likely the UI) calls it on its own. It should read off the actor through an operation object (specs/architecture.md).
- A80: R3621 (Makefile theme-patch prepend step) — Makefile build infrastructure, not Go code (mirrors A11); verified 2026-10-26 by a bogus nosuch-patch.css failing the build and a rebuild leaving exactly one base-patch import at the head of base.css
- T293: R1365 retired by R3622 (2026-10-26 ark-search rows are /content iframes (#168 doc check))
- T294: R1373 retired by R3622 (2026-10-26 no renderTagSearchResults; rows are /content iframes (#168 doc check))
- T295: R20 retired by R3632 (Windows: a backslash is a separator, so the escape is off-Windows only; bracket form escapes everywhere)
- T296: R3638 retired by R3654 (the route accepted a drive glued onto the prefix, a URL no route delivers; replaced by the slash-before-drive form)
- [x] O240: R351's removal half holds only for globs: doReconcile unwatches SourcesCheck's Orphaned list (glob-expanded directories), so a concrete source removed by remove-source or an ark.toml edit stays watched. Harmless today, since events under it fail the indexability filter, but the watches leak until restart. A plain unwatch would be wrong when the removed source sits inside a source that remains, because unwatchDir walks and removes every subdirectory; the fix has to keep watches still covered by another source. Found 2026-10-28 while fixing R3670 (#181). **Resolved 2026-10-28 (#181), R3671:** every reconcile removes each watched directory IsWatchableDir rejects, one entry at a time and never the ark.toml watch; the orphan unwatch and the recursive unwatchDir are gone.
- T297: R3456 retired by R3683 (an install is the marker plus the executable; marker without exe reinstalls (R3684))
- [ ] O241: Recurring scopes `of the week` and `of the year` are documented in specs/pubsub.md (PERIOD: Scope) but ComputeNext implements neither; decide a meaning or drop them from the grammar (the spec line carries a back-link to this gap)
- [x] O242: (Folded into O118, 2026-10-30; carves/scheduling.md Item 8 is the design.) An unparseable recurring spec (bad at-TIME, unknown month, unrecognized PERIOD) makes ComputeNext return zero, so the event silently never fires; nothing reports it at ark schedule add/change or at source scan
- [ ] O243: Schedule parse-error records live only in memory (R3719): if the server stops between indexing a failing value and the error pass, the error is recorded only when its file is next indexed or the index is rebuilt. Accepted (Bill, 2026-10-30) rather than a startup scan; entries already written are unaffected
- [ ] O244: Error files have one writer today, the schedule error pass, and passes never overlap (R3722). A second subsystem writing error entries needs edits to the shared errors-N.md files serialized through one owner first
- [ ] O245: An existing ark.toml that lists its own ~/.ark source include patterns lacks `errors/**/*.md` (R3714), so its error files are not indexed until the pattern is added by hand; ark status still lists them, reading the directory
- T298: R2945 retired by R3733 (2026-10-31 #193: a close that wrote a finding keeps its task doc for the caller)
- T299: R3039 retired by R3736 (2026-10-31 #193: a watermark-origin raw return keeps its request doc for the caller)
- T300: R2797 retired by R3743 (2026-10-31: context_limit default lowered from 150000 to 80000, under Haiku 5.5's 100K price step)
- T301: R2090 retired by R3748 (2026-11-02 compaction savings check: the decision moved before the copy (R3744, R3745); a copy already made is kept whenever smaller)
- T302: R2153 retired by R3757 (2026-11-02 ec-int8: EC moved to int8, ED stays float32)
- T303: R258 retired by R3764 (2026-11-02: status totals from FileSummaries (header-only, one transaction) instead of FileInfoByID per file)
- [ ] O247: R3765 reconcile phase-timing log lines have no automated test: they need a live reconcile over a real source tree; verified by reading the server log after a restart (2026-11-02)
- [ ] O248: R3769 the sync of the dirty state before the index opens has no automated test: a missed fsync is invisible without a power cut; verified by reading markIndexDirty (2026-11-02)
- T304: R3440 retired by R3777 (2026-11-02: teardown closes the DB before the UI runtime, so a stop timeout cannot cut off the index sync (index-durability))
- [ ] O249: R3776 the teardown order (DB closed before the UI runtime) has no automated test: gracefulShutdown ends in os.Exit and needs a whole server killed under ark stop's timeout; verified live by ark stop leaving index-state clean, with the shutdown log lines (2026-11-02)
- T305: R3446 retired by R3778 (2026-11-02: returning nil on shutdown still ended the process through main mid-teardown; the serve loop now waits for the teardown's exit)
- [ ] O250: R3779 the rebuild path's wait during a teardown has no automated test: it needs a whole rebuild sent SIGTERM; verified live 2026-11-02 (exit 107 ms after SIGTERM mid-rebuild, index-state clean, index sound)
- [ ] O251: In-flight file scans log 'database not open' when a shutdown closes the database under them; harmless (the file is reindexed at the next start) but noisy; drain or cancel them, or recognise the shutdown and stay quiet
- T306: R410 retired by R3781 (2026-11-03 graphic-user Item 1: one platform opener with a Windows branch)
- T307: R1773 retired by R3787 (2026-11-03 #206: bare terms join a contains entry as separate terms, not one joined argument)
- T308: R1782 retired by R3790 (2026-11-03 #206: -parse lists a contains entry's terms separately)
- T309: R3686 retired by R3793 (2026-11-03 #208: the fresh-install dialog is a prompt, so never prompts narrows to the console)
- A81: R3797 is honored in code by the `--silent` flag; the switch line itself lives in the winget manifest, which is hand-made per release and not shipped code until the public submission (go-public carve)
- [ ] O252: `connections.go` FetchChunks reads a chunk's text through `crec.FileIDs[0]` only (R3799's defect, outside the filters): a chunk shared with a missing file listed first answers "chunk content unavailable" though another of its files reads. The other first-file sites (`librarian.go`, `db.go`, `connections_substrate.go`) pick a representative file to label a result rather than read it; whether a missing representative misleads them is unmeasured. Found 2026-11-04 with #209.
- T310: R45 retired by R3803 (2026-11-04 symlinks Item 10: vanished files are removed at reconcile; the missing list, ark missing, ark dismiss and GET /missing are gone)
- T311: R83 retired (2026-11-04 symlinks Item 10: vanished files are removed at reconcile; the missing list, ark missing, ark dismiss and GET /missing are gone)
- T312: R84 retired (2026-11-04 symlinks Item 10: vanished files are removed at reconcile; the missing list, ark missing, ark dismiss and GET /missing are gone)
- T313: R98 retired (2026-11-04 symlinks Item 10: vanished files are removed at reconcile; the missing list, ark missing, ark dismiss and GET /missing are gone)
- T314: R843 retired (2026-11-04 symlinks Item 10: vanished files are removed at reconcile; the missing list, ark missing, ark dismiss and GET /missing are gone)
- T315: R844 retired (2026-11-04 symlinks Item 10: vanished files are removed at reconcile; the missing list, ark missing, ark dismiss and GET /missing are gone)
- T316: R104 retired (2026-11-04 symlinks Item 10: the M record class is retired; nothing writes or reads it)
- T317: R99 retired (2026-11-04 symlinks Item 10: the missing list and its dismiss endpoint are gone)
- [x] O253: The ark app still carries the retired missing-file UI (symlinks Item 10, 2026-11-04): `apps/ark/app.lua` defaults `isMissing = false` on source-tree nodes and the `Ark.Node.list-item.html` viewdef binds `ui-class-missing`, though the server no longer sends the field; and the Searching header's status text parses a `missing:` line `ark status` no longer prints, so its 👻 count reads 0 forever. Remove both in a `/ui-fast` pass (Frictionless, kept apart from the mini-spec stream).
- [x] O254: Saving the config writes the in-memory built-in sources into ark.toml: `EnsureArkSource` and `EnsureLuhmannSource` add them to the live config, and every save of it (server `configMutate` behind `ark config ...`, and since #212 the emptied-source answer) writes them out, though `EnsureArkSource` says its source "does not appear in ark.toml". Seen 2026-11-04: Bill's `~/.ark/ark.toml` holds `dir = "/home/deck/.ark"` (line 117), and the dialog rig's saved ark.toml held both built-ins with the full ark-home allowlist. A written copy freezes the user on that day's allowlist. The fix is likely `allSources()` leaving out the ensured sources when it writes. **RESOLVED 2026-11-04 (#217):** `SaveConfig` leaves out the sources the Ensure methods added (an unexported built-in mark) and keeps a built-in dir the file itself names (R3831). Bill's own `~/.ark/ark.toml` still holds the copy written before the fix (`dir = "/home/deck/.ark"`); it is his entry now, and stays until he deletes it.
- T318: R3745 retired by R3818 (2026-11-04 pack-and-truncate (storage Item 2) replaces the full copy, kept as the fallback; threshold 5%)
- T319: R3746 retired by R3823 (2026-11-04 pack-and-truncate (storage Item 2) replaces the full copy, kept as the fallback; threshold 5%)
- T320: R2087 retired by R3819 (2026-11-04 pack-and-truncate (storage Item 2) replaces the full copy, kept as the fallback; threshold 5%)
- T321: R3747 retired by R3819 (2026-11-04 pack-and-truncate (storage Item 2) replaces the full copy, kept as the fallback; threshold 5%)
- T322: R3748 retired by R3819 (2026-11-04 pack-and-truncate (storage Item 2) replaces the full copy, kept as the fallback; threshold 5%)
- T323: R3819 retired by R3837 (2026-11-05 the copy fills pages to 90% and also runs when a bucket is under 60% full (storage Item 18))
- T324: R1877 retired by R3841 (2026-11-05 ordered-id-keys: tagname + NUL + ordered id)
- T325: R1886 retired by R3841 (2026-11-05 ordered-id-keys: tagname + NUL + ordered id)
- T326: R2151 retired by R3841 (2026-11-05 ordered-id-keys: tagname + NUL + ordered id)
- T327: R2226 retired by R3841 (2026-11-05 ordered-id-keys: tagname + NUL + ordered id)
- T328: R2181 retired by R3843 (2026-11-05 ordered-id-keys: tagname + NUL + ordered id)
- [x] O255: A tmp:// write after microfts2's Close dereferences a nil overlay: `Close` sets `db.overlay = nil` and `ensureOverlay` runs once (`overlayOnce`), so every later `UpdateTmpFile`/`AddTmpFile` panics at `overlay.updateFile`'s `o.mu.Lock()` instead of returning an error. Seen under `go test -v` (3 recovered `write actor: panic` lines, HEAD and #221 alike, 2026-11-05): a `writeConnectionsDoc` write (`connections.go:520`) left on the write actor by an earlier test runs after its DB closed. Not known: which test leaks it, and whether `ark serve`'s `DB.Close` can reach it at shutdown (does it stop the librarian before draining the write actor?)
- [x] O256: (Resolved 2026-11-08, folded into graphic-user Item 16: NewLibrarian asks locateClaude, R1248/R1250 reworded; `ark embed text`/`bench` no longer check for claude at all, R3849.) librarian.go NewLibrarian decided whether claude is available with exec.LookPath("claude") only, so on a Windows machine whose only CLI is the desktop app's copy (or a native ~/.local/bin one off the PATH) it reports claude unavailable while Luhmann launches fine through ClaudeLocator (R3845-R3848). Found 2026-11-07 while landing graphic-user Item 16; left out of that item's scope. Repair: have the librarian ask locateClaude.
- [ ] O257: ClaudeLocator searches the desktop app's copy on Windows only: the macOS desktop app's layout is not yet known, so macOS searches the PATH and ~/.local/bin/claude (R3846). Repair needs a measurement on a Mac with the desktop app installed.
- [x] O258: A Go runtime fatal error (heap corruption, concurrent map writes, a crash in a goroutine with no recover) is written by the runtime straight to file descriptor 2 and never reaches ~/.ark/logs/ark.log, so a server started without a stderr redirect leaves no trace of why it died (found 2026-11-09). Repair: debug.SetCrashOutput (Go 1.23+) on the log file at server start, so crash output is copied there too.
- [x] O259: The server died 2026-11-09 with the Go runtime's 'found pointer to free object' (heap corruption) about 4 s after startup, while the embedding model loaded through yzma and two file scans ran, one a PDF. Not seen before (Bill). Cause unknown. Ruled out by measurement: llama.cpp build 9592's model and context param structs are exactly yzma v1.16.1's sizes (72 and 160 bytes); purego keeps ffi.Call's arguments alive; a -race build (checkptr on) ran three start/stop cycles, loading the model and embedding, with no checkptr report and no crash, and its three races are all single-pointer (O260, O261, and one in ui-engine's Lua tracker). Next: run the production binary with GODEBUG=clobberfree=1, which makes a later use of freed memory fail at the user instead of in the sweeper.
- [x] O260: Config swap races the watcher: installConfig replaces db.config on the reconcile path while the watcher's IsIndexable reads db.config.Sources off the actor (race detector, every startup, 2026-11-09). A single pointer, so no tearing, but the read is unsynchronised. Repair through the actor discipline (specs/architecture.md), not a mutex.
- [x] O261: DB.Close closes bbolt while background work still reads it: on shutdown the embedding pass reached microfts2 CheckFile (through the chunk cache and the PDF chunker) after the close had begun (race detector, 2026-11-09). Close should wait for or cancel the embedding pass and file scans before closing the store.
- [x] O262: Display-time tag extraction ignores tagless chunkers (found 2026-11-09, #223): ExtractResultTags (search result tag summaries, every --tags output and the /search tag JSON) and Lua mcp.extractTagValues (the curation workshop) run ExtractTagValues over chunk text without asking the chunk's chunker, so a chat chunk in a result still shows its mentions as tags although the index holds no record of them (R3850). A result's Strategy field names the scoring strategy, not the chunker, so the repair needs the path's chunker (FRecord.Strategy) and DB.strategyTagless. Same function as O110, which asks for the chunk's real strategy instead of markdown.
- [x] O263: tmp:// documents extract tags with an empty strategy: AddTmpFile, UpdateTmpFile and AppendTmpFile in db.go build their chunkAccumulator with no strategy, so a tmp:// doc's tags are read without the markdown-only mention heuristics 3 and 4 (fences, indentation) even when the doc is chunked as markdown (found 2026-11-09 while wiring #223's tagless flag into those three sites, which do set it). Predates #223; repair is to pass the strategy they already receive.
- [ ] O264: The curation workshop still reads a pinned chunk's inline tags as markdown: `apps/ark/curation.lua` (PinnedChunk:currentTagsView) calls `mcp.extractTagValues(srcText, "markdown")` for the fallback when the iframe scrape has not run, so a chat chunk there still shows its mentions as tags. The Go side is ready (R3863, R3864): pass the chunk's `strategy` from the `mcp.chunkInfo` table the card already loads lazily. A Frictionless change, kept apart from Item 10's mini-spec pass (CLAUDE.md). Found 2026-11-10.
- T329: R394 retired by R3868 (2026-11-11 cleanup Item 8: cleared on every install, not only an ark.toml reload)
- T330: R395 retired by R3868 (2026-11-11 cleanup Item 8: ark.toml reload is not the only event that changes pattern rules)
- [ ] O265: Other goroutines still read the DB's Config field directly. Found 2026-11-11 while fixing O260 (#228): `srv.db.Config()` in HTTP handlers and the pty server (server.go session TTL, the schedule-suppress handler's declared-tag check, two more in server.go, pty_server.go Luhmann argv). A grep counts 40 `db.Config()` sites outside tests; how many run off the actor is not yet sorted. Each reads a pointer to an immutable Config, so nothing tears, but an install running at the same moment is a data race the detector would report. The repair is the one #228 used: read the Config on the actor (one Sync), or hand the reader a copy of its own.
- T331: R3776 retired by R3873 (2026-11-11 cleanup Item 9: the listener closes after the database, and the close drains)
- T332: R3777 retired by R3875 (2026-11-11 cleanup Item 9: teardown order changed, listener after the DB)
- [ ] O266: The embedding loops' stop checks (R3872) are tested only through stopForClose itself (test-CloseDrain.md): no test runs BatchEmbed or the chunk pipeline with the database closing, because reaching those loops needs the embedding model loaded, which the test suite does not do. Deleting one of the five stopForClose calls in librarian.go would leave every test green. Found 2026-11-11 with #229.
- [ ] O267: The embedding pass reads the live index's Go-side caches off the actor. runEmbedPass's goroutine calls the Librarian, whose l.db is the live DB, and the chunk pipeline calls `l.db.fts.FileInfoByID`, `ChunkContentLens` and `NewChunkCache` on the shared fts, whose pathCache/pathToID/frecordCache the write actor's completion nils through InvalidateCaches (R995 puts them under the actor). That is a race independent of closing, and very likely the read the race detector caught on 2026-11-09 (O261), which #229 bounded at close but did not remove. Found by reading the code, not measured. The repair follows the operation-object discipline: run the pass on a `withFTS(fts.Copy())` view.
- [ ] O268: Eleven test designs still put several fire alarms in one test entry (a `**Fire alarm:**`/`**Inject:**`/`**Pulled:**` group repeated), which `minispec update number-alarms` and `update pulled` refuse as a field repeated in an entry, so none of their alarms can be re-recorded with a fingerprint: test-ChatTranscript, test-ConfigClone, test-ConfigErrors, test-ConfigFeedback, test-FilenameCase, test-Refresh, test-Secretary, test-StagedUpdate, test-TranscriptReader, test-Updater, test-WatchCoverage. Found 2026-11-11 re-pulling #228/#229's alarms; test-ConfigAnnounce, test-FileScanActor and test-FileEncoding were split then, one entry per alarm with the extra ones titled "..., injection N" and every record kept verbatim. The same split repairs the rest; counts of Pulled, Fire alarm and Inject lines before and after are the check.
- [x] O269: ark is on yzma v1.16.1 (June) with llama.cpp `b9592`, which yzma's own README table places in v1.17.0's range (v1.16.1 lists `b9549` to `b9561`), so [specs/llama-libs.md](../specs/llama-libs.md)'s "kept within yzma's tested range" does not hold. yzma v1.29.0 (2026-10-06) and later require jupiterrider/ffi v0.8.0, which ark now pins itself above yzma's v0.6.0 (R3881); once yzma requires it, that floor's go.mod comment and the "Version pin" ffi bullet describe a past state and must be rewritten at the source. Found 2026-11-12.
- T333: R1246 retired by R3889 (2026-11-12 spectral retired (#26))
- T334: R1270 retired by R3889 (2026-11-12 spectral retired (#26))
- T335: R1271 retired by R3889 (2026-11-12 spectral retired (#26))
- T336: R1272 retired (2026-11-12 spectral retired (#26))
- T337: R1273 retired by R3894 (2026-11-12 spectral retired (#26))
- T338: R1378 retired (2026-11-12 spectral retired (#26))
- T339: R1379 retired (2026-11-12 spectral retired (#26))
- T340: R1380 retired (2026-11-12 spectral retired (#26))
- T341: R1381 retired (2026-11-12 spectral retired (#26))
- T342: R1382 retired (2026-11-12 spectral retired (#26))
- T343: R1383 retired by R3893 (2026-11-12 spectral retired (#26))
- T344: R1248 retired by R3899 (2026-11-12 spectral retired (#26))
- T345: R1249 retired (2026-11-12 spectral retired (#26))
- T346: R1250 retired by R3899 (2026-11-12 spectral retired (#26))
- T347: R1251 retired (2026-11-12 spectral retired (#26))
- T348: R1252 retired (2026-11-12 spectral retired (#26))
- T349: R1255 retired by R1386 (2026-11-12 spectral retired (#26))
- T350: R1256 retired by R3903 (2026-11-12 spectral retired (#26))
- T351: R1257 retired by R3906 (2026-11-12 spectral retired (#26))
- T352: R1258 retired by R1393 (2026-11-12 spectral retired (#26))
- T353: R1259 retired (2026-11-12 spectral retired (#26))
- T354: R1260 retired (2026-11-12 spectral retired (#26))
- T355: R1261 retired by R3904 (2026-11-12 spectral retired (#26))
- T356: R1262 retired (2026-11-12 spectral retired (#26))
- T357: R1263 retired (2026-11-12 spectral retired (#26))
- T358: R1264 retired (2026-11-12 spectral retired (#26))
- T359: R1265 retired (2026-11-12 spectral retired (#26))
- T360: R1266 retired by R3919 (2026-11-12 spectral retired (#26))
- T361: R1267 retired by R3919 (2026-11-12 spectral retired (#26))
- T362: R1384 retired by R3900 (2026-11-12 spectral retired (#26))
- T363: R1385 retired by R3902 (2026-11-12 spectral retired (#26))
- T364: R1387 retired by R3903 (2026-11-12 spectral retired (#26))
- T365: R1388 retired (2026-11-12 spectral retired (#26))
- T366: R1389 retired by R3903 (2026-11-12 spectral retired (#26))
- T367: R1394 retired (2026-11-12 spectral retired (#26))
- T368: R1433 retired by R3914 (2026-11-12 spectral retired (#26))
- T369: R1434 retired by R3914 (2026-11-12 spectral retired (#26))
- T370: R1456 retired by R3916 (2026-11-12 spectral retired (#26))
- T371: R1276 retired by R3897 (2026-11-12 spectral retired (#26))
- T372: R1297 retired by R3889 (2026-11-12 spectral retired (#26))
- T373: R1315 retired (2026-11-12 spectral retired (#26))
- T374: R1316 retired (2026-11-12 spectral retired (#26))
- T375: R1298 retired by R3891 (2026-11-12 spectral retired (#26))
- T376: R1299 retired by R3889 (2026-11-12 spectral retired (#26))
- T377: R1300 retired by R3895 (2026-11-12 spectral retired (#26))
- T378: R1301 retired (2026-11-12 spectral retired (#26))
- T379: R2642 retired by R3899 (2026-11-12 spectral retired (#26))
- T380: R2107 retired by R3921 (2026-11-12 spectral retired (#26): search expand removed)
- [x] O270: `<ark-search>`'s related-tags row, candidates, `bloodhound` mode and related-tag click have no automated tests: `ark-search` has no TypeScript test runner, and adding one is its own item. Verified live 2026-11-12 on a throwaway rig (a fresh home with a tagged note): the row showed theology and judaeo-christian for "religion" with candidates beneath; a click switched to a tag search for `@topic:` with the term; bloodhound mode fired nothing while typing, hid the filter rows, showed the no-Luhmann message on Enter, rendered a stubbed hunt's findings as one group per file with each note captioned, and dropped a pending hunt's result after an edit. Not verified: a real hunt through Luhmann from the browser (the rig had no Luhmann). R3903-R3913.
- [x] O271: `ark-search/dist/ark-search-element.css` is hand-written and ships in the bundle (the Makefile's cache step copies `ark-search/dist/*`), but `/ark-search/dist/` is gitignored and fossil does not track it either, so the only copy of the component's stylesheet is an untracked build-output directory that `make -C ark-search clean` deletes. Found 2026-11-12 adding the related-row and hunt styles. The repair is to move it to a tracked source path the build copies into `dist/`.
- [x] O272: The Makefile's `all` runs `cache` before `markdown-editor`, `ark-search`, `pdf-chunk`, `tag-overview` and `luhmann-terminal`, so `cache/html` (and the bundled binary, and every `~/.ark/html` it seeds) carries the web components from the previous build. Observed 2026-11-12: after one `make` the bundled `ark-search-element.js` lacked the new code that `ark-search/dist/` had; after a second `make` it still lacked it, with `cache/.cached` stamped later than `dist/`, which the ordering alone does not explain. A separate `make cache` copied it. Unexplained part measured, not diagnosed.
- [x] O273: (graphic-user Item 27, #233.) The Frictionless search view (`apps/ark/viewdefs/Ark.Searching.DEFAULT.html`) builds its own SearchAPI object for `<ark-search>` and does not yet supply `relatedTags`, `tagFiles`, `hunt` or `showInFolder` (5 of the element's 9 methods), so the main search screen has neither the related-tags row nor the bloodhound mode; the content pages do. The Go endpoints are mirrored on the UI port already (`/search/related`, `/search/related/files`, `/bloodhound/search`, `/bloodhound/result`), so the wiring is a `/ui-fast` pass over that viewdef alone. R3900.
- [ ] O274: Path globs should match case-insensitively on Windows (DECIDED, Bill, 2026-11-12). Filenames already fold there (`foldFilenames`, microfts2 CaseInsensitiveFilenames, R3630), but source include/exclude globs still match case-sensitively, so a pattern cased differently from the disk spelling misses. Related drift: [specs/config.md](../specs/config.md) documents `case_insensitive` as "Treat path globs as case-insensitive", but the key sets microfts2's trigram CaseInsensitive (search-text folding, `db.go` InitOpts), not glob matching. Raised 2026-10-26 in windows-support. A `/mini-spec` item.
- [ ] O275: Startup memory spike (DECIDED to work it, Bill, 2026-11-12): `ark serve` peaks ~4.4 GB in its first ~30s and settles ~1.9 GB, mostly heap. On 2026-10-21 earlyoom TERMed it three times at startup while Brave held ~6 GB, which was the "shuts down with no log" symptom (`journalctl | grep earlyoom`). First step: a heap profile of a startup to see what holds the peak. A `/mini-spec` item; [carves/chat-embeddings.md](../carves/chat-embeddings.md) cites the same peak.
- [ ] O276: The related-tags row (`/search/related`, R3900) offers long prose tag values as related "tags": `@trigger:` and `@connection:` values run to a sentence or a paragraph, and `@pushname: .` is noise, so on the live corpus the row for "religion" (2026-11-12) is stretched by them. `@tag:` definitions are already excluded (R3922); the test corpus also showed `@config-changed: 2`. A Go-side filter (value length, a tag deny-list, or both) is a `/mini-spec` decision, not a UI pass.
- [x] O277: ink-mde editors render light-on-light in ark's dark themes: `createInkArkEditor` (`markdown-editor/src/ink-spike.ts`) passes `appearance: "auto"`, so ink follows `prefers-color-scheme`, which inside the chunk iframes reports light (the iframe inherits the embedding page's color scheme, and none is declared) even when the browser prefers dark. Ink then uses its light palette (`--ink-internal-block-background-color: #f5f5f5` on blockquotes and code blocks) while the text inherits ark's light theme color (`rgb(224,224,232)`), readable only when selected. Measured live 2026-11-12. Proposed: derive appearance from the host element's computed text color (light text → "dark"), covering the content pages and the Curation pin editor in every theme. No requirement covers appearance yet.
- T381: R3907 retired by R3929 (2026-11-12 graphic-user 9.1: bloodhound listed only while hunting is available, first)
- T382: R1425 retired by R3935 (2026-11-12 graphic-user 23: an unresolved range is an error, not a silent whole-file fallback (Bill))
- T383: R419 retired by R3952 (2026-11-16 #253: the reload fallback is now the [ui] port_fallback rule)
- [x] O278: UI port wiring has no test (R3950-R3953): startUIEngine honoring a refusal, ReloadUIEngine's refusal error, and GET /status carrying uiPortTaken run only against a live flib runtime, so only the pure pieces (chooseUIPort, UIConfig, uiStatusLine) are tested. Live check 2026-11-16 (Linux, a short-HOME `ark serve` from a bundled build): with 4214 free the UI bound it and `ark ui reload` kept it; with 4214 held and defaults, the log named the taken port, the UI ran on a random port, `ark status` and `ark ui status` both printed `ui: running (port N; port 4214 was taken)`, and a reload kept port N; with `port_fallback = false` the log named the port, no UI listener was open, the server answered, and both printed the refusal line. Not reached: ReloadUIEngine's refusal, which needs another program to take the port between the reload's shutdown and its re-bind.
- [ ] O279: Luhmann setup live check 2026-11-16 (Linux, short-HOME ark serve, Claude config isolated by CLAUDE_CONFIG_DIR, no display): ark luhmann launch printed the setup error and URL and exited 1; tmp://luhmann/launch.md carried @luhmann-setup; the page showed Signed out, then Signing in with the CLI's fallback link and code box, and the CLI's reply to a bad code; No CLI listed the places looked; Ready read against a signed-in config; ark stop killed a running sign-in. Not reached: a sign-in completing to Ready (needs a real account signed in through the page, in an isolated config), and Start Luhmann from the page (starts a paid session). Item 15.3 runs both on Windows.
- [x] O280: Windows: the setup check runs claude auth status (and the page claude auth login) as console programs from ark serve, with no flag hiding their console. On a desktop-started server that may flash a console window at every launch; unmeasured. Check during graphic-user 15.3, and compare with Item 25's console flicker. Answered 2026-11-16 (#256): a desktop-started server ran `claude auth status` five times with no flash, since ark's detached start gives the server a hidden console its children share; the library now also creates every subprocess with `CREATE_NO_WINDOW` (R3979).
- T384: R274 retired by R3983 (ark ui reads the port from the server's status, not the ui-port file (#257))
- T385: R275 retired by R3982 (ark ui starts the server instead of reporting it absent (#257))
- T386: R3796 retired by R3988 (the landing's start-later hint names the Start Menu and ark ui (#257))
- [x] O281: #257 Windows desktop check: Register's shortcut (ensureShortcut via PowerShell, read back), uninstall removing it, and ark ui from the Start Menu hiding its console (hideOwnConsole: SW_HIDE plus FreeConsole) with at most a taskbar flicker, including when Windows Terminal is the default terminal; failures land in a message box. Only the pure parts (shortcutScript, UIOpener.Run) are unit-tested.
- [ ] O282: R3990 has no ark-level test: `Server.uiRuntime` is a concrete `*flib.Runtime` with no seam, so a test of `runListenLoop` pushing needs a running UI server and a connected websocket client. The push itself is proved in frictionless (flib `TestWithLuaUpdatePushesToBrowser`, R200; its alarm swapping in the passive path rang 2026-11-16) and live in ark (graphic-user 15.5). A seam on `uiRuntime` would make an ark test cheap; not added.
- [x] O283: `ark ui checkpoint` finds fossil only at `~/.claude/bin/fossil`: `fossilBin()` (`cmd/ark/checkpoint.go`) never looks on PATH and, on Windows, would need `fossil.exe`. Measured 2026-11-17 in a fresh ark home (short `HOME`, server started as ark starts it): `ark ui checkpoint baseline probe` answered "Fossil is not installed", exit 1, on a machine with fossil on PATH. So a new user has no checkpoints, and app-console's GitHub install, which runs a checkpoint baseline after download, fails at that step. Repair (DECIDED, Bill, 2026-11-20): adopt `frictionless/checkpoint`, whose `Find` tries `~/.claude/bin` first, then PATH, with the platform executable name; `~/.claude/bin` first lets us control which fossil Claude uses.
- T387: R3234 retired by R3997 (2026-11-23 #265: checkpoint machinery moved to frictionless/checkpoint, whose specs/checkpoint.md owns it)
- T388: R3235 retired by R3997 (2026-11-23 #265: checkpoint machinery moved to frictionless/checkpoint, whose specs/checkpoint.md owns it)
- T389: R3236 retired by R3997 (2026-11-23 #265: checkpoint machinery moved to frictionless/checkpoint, whose specs/checkpoint.md owns it)
- T390: R3237 retired by R3997 (2026-11-23 #265: checkpoint machinery moved to frictionless/checkpoint, whose specs/checkpoint.md owns it)
- T391: R3238 retired by R3997 (2026-11-23 #265: checkpoint machinery moved to frictionless/checkpoint, whose specs/checkpoint.md owns it)
- T392: R3239 retired by R3997 (2026-11-23 #265: checkpoint machinery moved to frictionless/checkpoint, whose specs/checkpoint.md owns it)
- T393: R3240 retired by R3997 (2026-11-23 #265: checkpoint machinery moved to frictionless/checkpoint, whose specs/checkpoint.md owns it)
- T394: R3241 retired by R3997 (2026-11-23 #265: checkpoint machinery moved to frictionless/checkpoint, whose specs/checkpoint.md owns it)
- T395: R3516 retired by R4003 (2026-11-23 #266 applink: bundled apps are activated through Frictionless applink, not ark's directory-link helper)
- T396: R3521 retired by R4000 (2026-11-23 #266 applink: ark ui linkapp is applink.Command against ~/.ark (adds list))
- T397: R3522 retired by R4001 (2026-11-23 #266 applink: serve-start repair is applink.Repair)
- [ ] O284: R4001: no ark test notices the serve-start applink.Repair call going missing (no test runs startUIEngine; Repair itself is tested in Frictionless). The old ark RepairActivationLinks test covered the function, never the call site, so this is not a coverage loss from #266; a test would need startUIEngine split or a hook, disproportionate for a one-line call
- [ ] O285: `ark message check` reads fenced code as message text: `tagblock.go` (body scan near line 252) applies `strayTagRegex` and `strayHeadingTagRegex` to every body line, inside fences too. Measured 2026-11-23 on `requests/fossil-hint-os.md`, whose body quotes Frictionless's fossil install hint in a ``` block: the quoted line `# Windows: download fossil.exe ...` was reported as "a markdown heading, not a tag" and the check exited 1, while `# macOS ARM:` and `# Linux x86_64:` passed (the heading regex wants one word before the colon). A quoted `@word:` line in a fence would trip the stray-tag check the same way. Repair: skip fenced code blocks (`` ``` `` and `~~~`) when scanning the body.
- [x] O286: The WSL shim passes ARK_WSL and ARK_WSL_MOUNTS with the WSLENV `/u` flag (`cmd/ark/wsl.go` `wslEnvFlagU`, R3510, [specs/wsl.md](../specs/wsl.md) lines 51 and 177), but `/u` passes a variable only from Windows into WSL, so neither reaches ark.exe. Measured 2026-11-23 on windows-gpu (#268 assessment): `/u` entries absent in cmd.exe, unmarked and `/w` entries present. WSL mode survives only on parent detection (R3495), so "a shim call never depends on the parent check" is false, and the drive map (R3498) is never delivered: a non-default automount root is broken. With `/w`, a bind-mounted `/c` root worked end to end (add, files, fetch, wsl-init). Fix: `/w`, the shim test, R3510, the spec; then re-check the env scrub (R3497) live. The "under /mnt/c" refusal wording also hardcodes the default root.
- [x] O287: luhmann attach cannot detach when the terminal is in the kitty keyboard protocol. Claude Code turns the protocol on itself (its 2.1.326 binary holds `rl(">1u")`, `rl(">5u")`, `rl("<u")` and `rl(">4;2m")`), and in that mode the terminal sends Ctrl-] as a CSI-u sequence instead of 0x1D, so `pipeInput` (`cmd/ark/luhmann_attach.go`, `ptyDetachPrefix`, R3123) never sees the detach prefix and the `d` goes to Claude. Measured 2026-11-23 on windows-gpu, Windows Terminal Ubuntu tab, with a raw-mode byte probe: after `printf "\e[>1u"` Ctrl-] arrived as `1b 5b 39 31 3b 35 75` (CSI 91;5u) then `d` as `64`; under modifyOtherKeys (`\e[>4;2m`) Ctrl-] stayed `1d`; with no mode set it was `1d` through interop too. Windows Terminal reports code 91 (`[`) where the kitty spec gives 93 (`]`), unexplained. Likely also on native Windows attach in Windows Terminal and on Linux kitty-protocol terminals (Ghostty, kitty, foot, WezTerm), not yet measured. Repair: recognise the CSI-u forms of Ctrl-] (93;5u per spec, 91;5u as Windows Terminal sends) as the detach prefix, a doubled one sending a literal Ctrl-], and check what a Linux kitty-protocol terminal sends.
- [ ] O288: What a Linux kitty-protocol terminal (kitty, foot) sends for Ctrl-] while Claude has the kitty keyboard protocol on is unmeasured. The attach client accepts code 93 (the kitty protocol's `]`) and 91 (what Windows Terminal sent through WSL, 2026-11-23); a terminal sending anything else would make detach fail as O287 did. Also unmeasured: whether `CSI < 99 u` empties the stack in each of those terminals (R4008). Measured 2026-11-23 in Windows Terminal (Bill): detach works from a native PowerShell attach as well as through WSL, and the shell's keyboard was normal after detaching, so the pop works there. Measured 2026-11-23 in Ghostty on the Steam Deck (Bill, `.scratch/kitty-probe.sh`): with flags pushed as Claude pushes them (`>1u`, `>5u`, query answered `CSI ? 5 u`), Ctrl-] arrived as `CSI 93;5u` and the following `d` as plain 0x64, both accepted as built; after `CSI < 99 u` the query answered `CSI ? 0 u`, so the stack empties. WezTerm, same day and probe: by default it ignores the protocol (no query answer), so Ctrl-] arrives as plain 0x1D; with `enable_kitty_keyboard = true` it answered exactly as Ghostty did (`CSI 93;5u`, flags 5 then 0 after the pop). Check the rest with that probe, then a detach. R4005, R4008.
- [ ] O289: ggml loads backend libraries silently: when a backend DLL in lib_dir fails to open (a missing dependency such as the CUDA runtime or a Vulkan loader), llama.cpp drops that backend and runs on what is left, usually the CPU, with no error. yzma v1.33.0 added GGMLBackendLoadErrors(path), which opens each ggml backend library in lib_dir and returns the failures ggml does not report. ark could log or surface those after loading so a silent CPU fallback is visible. Not done in #232 (pin move and build stamp); found 2026-11-23 reading yzma's v1.17 to v1.33 changes.
- [x] O290: Bundle freshness (R4014, R4015) has no automated test: proving it takes a full build from a fresh checkout (node for five components, a built frictionless, the Go build), which is out of proportion for go test. Verified 2026-11-23 by a fresh-worktree rig that edits ark-search's source and checks dist, cache and the bundled binary after each of two make runs: with the old Makefile all three runs shipped none of the five components' scripts; with the fix the change reached the bundle on the first run. A no-change make now re-layers the cache every time (esbuild rewrites dist/ on every run), about 6 s for the whole make; making each component's dist/ a file target of its sources would stop that.
- T398: R1371 retired by R4016 (2026-11-23 ark-search has its own bundle (#272))
- [x] O291: The bundle cache only adds: the Makefile's cache recipe copies each source over what cache/ already holds and never removes anything, so a file deleted or renamed in apps/, install/, a skill, or a component's dist/ keeps shipping in every later bundle until `make cache-refresh` (or `clean`). Found 2026-11-23 pulling #272's alarm: with the stylesheet's copy step removed, an old copy left in cache/html still shipped until cache/ was deleted. A fresh checkout and the release sweep are unaffected, since they start with no cache.
- [ ] O292: The bundle build's properties (R4014, R4015, R4018, R4019) have no automated test: each needs a full build from a fresh checkout (node for five components, a built frictionless, the Go build), out of proportion for go test. A fresh-worktree rig checks them instead (all five components shipped; a no-change make leaves dist/ and the cache alone; an ark-search source change rebuilds ark-search and the editor bundle; a deleted install/html file leaves the bundle), and on 2026-11-23 four injections each turned exactly their own check red: the old phony component build, the editor's dependency file dropped, the cache's directory prerequisites removed, and the cache not emptied. Replaces the test half of O290.
- [ ] O293: The scan counts say "new" but mean "seen this walk": `ark scan` and the reconcile report `newFiles` and `newUnresolved` from a walk that keeps no memory between runs, so every uncovered leaf, every symlink proposal and every included file not in the index (files with no chunks, files that fail) is reported again each time. Measured 2026-11-24: two live scans back to back on the Deck each printed `new files: 47, new unresolved: 12730`; a hermetic probe showed the pre-#277 `DB.Scan` repeating the same way (Item 9 had seen ~12,200 on every reconcile). Either the labels change to what they count, or the scanner learns what it has already reported. Pre-existing, not caused by #277. **Proposed fix (Bill, 2026-11-24: the scanner remembers what it reported, for this run of the server only, not persisted):** checked safe for the store, since `SyncUnresolved` only adds or updates and `CleanUnresolved` deletes by testing each record against the disk (`unresolvedIsLive`), never against the walk's list. Shape: key an unresolved entry on the whole record (path, reason, dir, symlink), so a changed record (a repointed symlink) is reported and `SyncUnresolved` still updates it; key a new file on path plus mtime and size, so an edited file that failed is retried, and clear the file memory when chunkers can change (config reload), so R3358's revival of `unindexable` files is not blocked until a restart. The memory is owned by the DB actor, cloned into each off-actor walk and merged back on apply, which is the same machinery O294 needs, so one per-run reported-set fixes both. The first walk after start (the reconcile) still reports everything, and the labels then mean "new since this server started". Unchecked: three other readers of the walk's unresolved list (`db.go` near lines 1833, 2023 and 5839) must not depend on seeing the full list.
- [ ] O294: A known empty file is re-reported on every off-actor walk: `walkOffActor` (shared by `ark add` of a directory since #276 and `ark scan` since #277) walks on a cloned empty-file set and, unlike the reconcile, never swaps it back, so an empty file the index already knows is reported again by every later scan or directory add and costs one redundant `evictEmpty` write (idempotent, so harmless). The pre-#276 on-actor `Scan` recorded it once. Not swapping back is deliberate (#276: a concurrent reconcile walk must not be overwritten), so a fix merges the new entries in rather than replacing the set. Found 2026-11-24 by #277 hermetic comparison. Fix together with O293: its per-run reported-set uses the same clone-and-merge-back, so one change carries both.
- T399: R1088 retired by R4032 (2026-11-24 #279: a save re-indexes through the per-file scan path off the DB actor and waits)
- T400: R1089 retired by R4033 (2026-11-24 #279: the watcher's event coalesces with the save's scan instead of a separate refresh racing it)
- [x] O295: The live editor page was not refreshed by `ark update --no-exe` (2026-11-24, after #279), which kept `html/content-markdown.html` as "user-modified". **Misdiagnosed, closed with no code change (Bill, 2026-11-24).** First blamed on the server's startup theme injection making the page never match its hash; that was wrong: R3669 (`manifestContent`) already hashes an html file with the `#frictionless` region restored to its shipped form. Measured by #280: injecting the theme block into copies of all 7 bundled pages changes no manifest hash, and `index.html`, `luhmann-setup.html` and `luhmann-terminal.html` match too. The real cause: the live page was a stale hand install (the manifest names the 10-28 page; an 11-13 page reached disk by hand, with no updater write in fossil), which matches no shipped hash and so is correctly kept as an edit. Only a developer machine copies pages in by hand, so nothing is changed; the 2026-11-24 hand copy equals the current bundle and should be recorded at the next update (R3479). Teaching the update to recognise every previously shipped version was offered and declined.
- [ ] O296: indexedFiles (R4037) must list through a private fts.Copy(), because Files() runs off the actor (SessionJSONLs from the /connections/clean handler and recentConversation; the librarian's embed pass). Listing through the shared db.fts.FileIDPaths() would read pathCache unguarded against InvalidateCaches, a data race that changes no output, so no test here can see it; only go test -race could, and it cannot run on the dev box (no C compiler). Untested by necessity, not by choice (#285).
- T401: R3673 retired by R4039 (2026-11-24 #188: installing publishes to the config vendor, the only home; holders no longer re-pointed)
- [ ] O297: The matcher's Dotfiles flag is still a second home for one Config field: installConfig writes db.matcher.Dotfiles on the DB actor, while walkOffActor hands the same Matcher pointer to an off-actor walk (addWalkSnap) and Matcher.Match reads Dotfiles there, so a reload that flips dotfiles races that walk. Found by #188, which made the vendor the Config's only home (R4039) and left this holder, as specs/db-concurrency.md says. Repair: the walk takes a Matcher built from its Config snapshot (config.go already builds one per walk for its own walks), or Match reads dotfiles from a Config it is handed.
- [ ] O298: microfts2 re-hashes a touched-but-unchanged file on every staleness pass: `classifyFile` answers "fresh" when the mtime moved but the content hash matches, and never stores the new mtime, so the file is read and hashed again on every `StaleFiles()` call, indefinitely. Found by #286 (2026-11-24): live reconciles spend 3-4.5 s (sweep) plus 1.7 s (refresh) of read-and-hash against a 38 ms walk-and-stat, about 1.7 GB hashed per pass on a 3.2 GB corpus (548 files over 1 MB hold 2.5 GB) (measured 2026-11-24, hermetically and from the live log). Mechanism from code reading; how many live files are in that state is not measured. Fix direction: record the new mtime when the hash matches, which turns a read path into a write, so where that write runs is part of the item.
- T402: R3765 retired by R4047 (2026-11-24 #286: the sweep's and refresh's on-actor classification are one off-actor classification; the reconcile logs it and the one apply turn)
- T403: R4029 retired by R4048 (2026-11-24 #286: ark refresh classifies off the actor; the actor turn only filters, hands vanished files to the write actor, and dispatches)
- T404: R3803 retired by R4049 (2026-11-24 #286: the server's ark refresh removes through the write actor too, and every batch re-stats before removing)
- [ ] O299: ark ignores `CLAUDE_CONFIG_DIR`: it builds the Claude Code transcript root as `~/.claude/projects` in five places (`db.go` twice, `ptyhost.go` `ClaudeProjectDir`, `luhmann_send.go` `locateSessionJSONL`, `recall_agent_builder.go`), so a user who sets `CLAUDE_CONFIG_DIR` moves their session JSONL where ark never looks (recall, the Luhmann source R3135, session lookup). Verified 2026-11-24 that both Claude Code and the Claude desktop app (its Code tab and bundled CLI, Linux and Windows) write sessions to the same `~/.claude/projects` when the variable is unset, so one root suffices; the variable is the only way it moves. Fix direction: one helper resolving the root (`CLAUDE_CONFIG_DIR` when set, else `~/.claude`) used by all five. macOS not checked. Matters for the beta audience (Claude power users).
- [x] O300: ark bloodhound search has no way to stop after the watcher's enhance step: a script or hand-rolled orchestrator cannot get the prepared hunt doc (clue, scope directive, ## Recall seed) without a running Luhmann and a pool secretary. Wanted: a prep-only mode that runs the seed and prints the doc, routing nothing (Bill, 2026-12-01).
