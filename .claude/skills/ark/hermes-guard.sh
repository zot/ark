#!/bin/bash
# PreToolUse hook for the Hermes agents (ark-messenger, ark-searcher): only
# ~/.ark/ark commands and Read under requests/ are allowed, every agent must
# run its guide fetch before anything else, and each denial says why and what
# to do instead (carves/messaging-fixes.md Item 1).

INPUT=$(cat)
TOOL=$(echo "$INPUT" | jq -r '.tool_name')

AGENT=$(echo "$INPUT" | jq -r '.agent_type // "messenger"')
case "$AGENT" in
  ark-searcher) SKILL="hermes-search.md" ;;
  *)            SKILL="hermes-messaging.md" ;;
esac
GUIDE="~/.ark/ark fetch --wrap knowledge ~/.ark/skills/ark/$SKILL"

allow() {
    echo >> /tmp/allowed
    echo "$INPUT" >> /tmp/allowed
    exit 0
}

deny() {
    echo >> /tmp/denied
    echo "$INPUT" >> /tmp/denied
    echo "BLOCKED: $1" >&2
    exit 2
}

CMD=""
if [ "$TOOL" = Bash ]; then
    CMD=$(echo "$INPUT" | jq -r '.tool_input.command')
fi

# The guide gate. Keyed on agent_id: a subagent's hook input carries its
# parent's session_id (measured 2026-10-31), so keying on the session would let
# one agent's fetch unlock every later agent in that session. A subagent's own
# lifecycle hooks do not fire, so this is the only place the guide is enforced.
STATE="${ARK_HERMES_GUARD_STATE:-/tmp/ark-hermes-guard}"
KEY=$(echo "$INPUT" | jq -r '.agent_id // .session_id // "unknown"')
if [ ! -e "$STATE/$KEY" ]; then
    if [ "$(echo "$CMD" | xargs 2>/dev/null)" = "$GUIDE" ]; then
        mkdir -p "$STATE" && touch "$STATE/$KEY"
        allow
    fi
    deny "first run exactly: \`$GUIDE\` It is the guide for everything you do here, and nothing else is allowed until it has run."
fi

if [ "$TOOL" = Bash ]; then
    # Reject *shell* pipes and heredocs — but allow a '|' inside a quoted
    # --content/--issue value (legitimate in markdown tables, code, prose).
    # A crude grep can't tell a shell pipe from a pipe character inside a
    # quoted argument; shlex tokenizes the command so a quoted '|' stays
    # inside its token while a real pipe operator becomes a standalone '|'.
    # Unparseable (unbalanced quotes) → reject, the safe default.
    # One tokenization decides three guards: shell pipes/heredocs, unbalanced
    # quotes, and server-lifecycle subcommands. shlex keeps a quoted '|' (or a
    # quoted "serve") inside its own token, so a message *about* the server
    # never false-trips the lifecycle guard.
    SHELLOP=$(printf '%s' "$CMD" | python3 -c '
import shlex, sys
try:
    toks = shlex.split(sys.stdin.read())
except ValueError:
    print("parse"); sys.exit(0)
if "|" in toks or any(t.startswith("<<") for t in toks):
    print("op"); sys.exit(0)
# The messenger never manages the server lifecycle — server-down is a clean
# stop, not a restart trigger. Deny serve/stop/restart as the ark subcommand.
for i, t in enumerate(toks):
    if t == "ark" or t.endswith("/ark"):
        if i + 1 < len(toks) and toks[i + 1] in ("serve", "stop", "restart"):
            print("lifecycle")
        break
')
    if [ "$SHELLOP" = op ]; then
        deny "shell pipes/heredocs are not allowed. Put body text in a quoted --content value (a '|' inside the quotes is fine). To filter inbox, use ark's own flags (--from/--to/--unmatched), not '| grep'."
    fi
    if [ "$SHELLOP" = parse ]; then
        deny "could not parse the command (unbalanced quotes?). Re-issue with balanced quotes around --content/--issue values."
    fi
    if [ "$SHELLOP" = lifecycle ]; then
        deny "the messenger never starts, stops, or restarts the server — that is not your job. If a command reports the server is down, stop and report that cleanly. Creating and checking message files writes/reads files directly and works without the server (the file in requests/ is the whole message)."
    fi
    if echo "$CMD" | grep -q '^\s*~/.ark/ark\b\|^\s*\$HOME/.ark/ark\b\|^\s*/home/[^/]*/.ark/ark\b'; then
        allow
    fi
fi

# Allow Read on requests/ paths (Write removed — use --content flag instead)
if [ "$TOOL" = Read ]; then
    FPATH=$(echo "$INPUT" | jq -r '.tool_input.file_path')
    if echo "$FPATH" | grep -qE '/requests/|^requests/'; then
        allow
    fi
fi

# Every denial below names its reason and the alternative. The same lines are
# in the guides (hermes-messaging.md, hermes-search.md), "When the guard says
# no", so the denial and the guide agree.
READING='^(cat|head|tail|less|more|wc|file|stat|ls)$'
SEARCHING='^(grep|rg|find|awk|sed|fd|ag)$'
case "$TOOL" in
Bash)
    FIRST=$(echo "$CMD" | awk '{print $1}')
    if echo "$CMD" | grep -q '\.ark/ark'; then
        deny "start the command with ~/.ark/ark itself: no cd, no && chain, no variable prefix. Pass absolute paths instead of changing directory."
    elif [ "$FIRST" = ark ]; then
        deny "a bare \`ark\` is not ark (on Linux it is KDE's archiver). Use ~/.ark/ark."
    elif echo "$FIRST" | grep -qE "$READING" && echo "$CMD" | grep -qE '(^|[ /])requests/'; then
        deny "to read a message file use \`~/.ark/ark fetch --wrap knowledge <path>\` (Read on requests/ is allowed too). To list messages use \`~/.ark/ark message inbox\`."
    elif echo "$FIRST" | grep -qE "$READING"; then
        deny "you never need to read a file you were handed for a message body: pass its path to --content-file (or --issue-file) and the CLI reads it byte for byte. Anything else is not yours to read; report back to the caller."
    elif echo "$FIRST" | grep -qE "$SEARCHING"; then
        deny "searching code or files is not your job here. Report back to the caller what you could not check; to find message files use \`~/.ark/ark message inbox\` or \`~/.ark/ark files <pattern>\`."
    fi
    ;;
Read)
    deny "Read is allowed only under requests/. If this is a file you were handed for a message body, pass its path to --content-file instead; if it is code, checking it is not your job, so report back to the caller."
    ;;
Grep|Glob|Search)
    deny "searching code or files is not your job here. Report back to the caller what you could not check; to find message files use \`~/.ark/ark message inbox\` or \`~/.ark/ark files <pattern>\`."
    ;;
Write)
    deny "you never write files. Create messages with \`~/.ark/ark message new-request\` / \`new-response\`, and pass a body file with --content-file."
    ;;
esac

deny "only ~/.ark/ark commands, and Read under requests/, are allowed. The guide you fetched (\`$GUIDE\`) lists the commands for each job."
