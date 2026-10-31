#!/bin/bash
# Exercises hermes-guard.sh as Claude Code calls it (hook JSON on stdin) and
# checks each case's exit code and the reason its denial gives. Run it after
# changing the guard: .claude/skills/ark/hermes-guard-test.sh
# Last run 2026-10-31 against the guard of carves/messaging-fixes.md Item 1.

GUARD="$(dirname "$0")/hermes-guard.sh"
export ARK_HERMES_GUARD_STATE=$(mktemp -d)
trap 'rm -rf "$ARK_HERMES_GUARD_STATE"' EXIT
FAILS=0

# call AGENT_ID AGENT_TYPE TOOL FIELD VALUE: run the guard, set OUT and CODE.
call() {
    local json
    json=$(jq -nc --arg id "$1" --arg type "$2" --arg tool "$3" --arg f "$4" --arg v "$5" \
        '{session_id: "parent-session", agent_id: $id, agent_type: $type, tool_name: $tool, tool_input: {($f): $v}}')
    OUT=$(echo "$json" | "$GUARD" 2>&1)
    CODE=$?
}

# expect NAME CODE PATTERN: the last call exited CODE and its output matches PATTERN.
expect() {
    if [ "$CODE" != "$2" ] || ! echo "$OUT" | grep -q -- "$3"; then
        echo "FAIL $1: exit $CODE, output: $OUT"
        FAILS=$((FAILS + 1))
    else
        echo "ok   $1"
    fi
}

M=ark-messenger
call a1 $M Bash command '~/.ark/ark message inbox --project ark'
expect "ark command before the guide is denied, naming the guide" 2 'first run exactly: `~/.ark/ark fetch --wrap knowledge ~/.ark/skills/ark/hermes-messaging.md`'
call a1 $M Read file_path 'requests/x.md'
expect "Read before the guide is denied too" 2 'first run exactly'
call a1 $M Bash command '~/.ark/ark fetch --wrap knowledge ~/.ark/skills/ark/hermes-messaging.md'
expect "the guide fetch is allowed" 0 ''
call a1 $M Bash command '~/.ark/ark message inbox --project ark'
expect "after the guide, ark commands are allowed" 0 ''
call a2 $M Bash command '~/.ark/ark message inbox --project ark'
expect "another agent in the same session is still gated" 2 'first run exactly'
call s1 ark-searcher Bash command '~/.ark/ark fetch --wrap knowledge ~/.ark/skills/ark/hermes-messaging.md'
expect "the searcher's gate names its own guide" 2 'hermes-search.md'

call a1 $M Bash command 'ark message inbox'
expect "bare ark" 2 "bare \`ark\` is not ark"
call a1 $M Bash command 'cd /home/deck/work/ark && ~/.ark/ark tag get requests/x.md'
expect "ark reached through cd" 2 'start the command with ~/.ark/ark itself'
call a1 $M Bash command 'cat requests/x.md'
expect "cat of a message file" 2 'to read a message file use'
call a1 $M Bash command 'cat /tmp/scratch/body.md'
expect "cat of a handed body file" 2 'pass its path to --content-file'
call a1 $M Bash command 'grep -rn foo src/'
expect "grep in code" 2 'searching code or files is not your job'
call a1 $M Read file_path '/tmp/scratch/body.md'
expect "Read outside requests/" 2 'Read is allowed only under requests/'
call a1 $M Grep pattern 'foo'
expect "Grep tool" 2 'searching code or files is not your job'
call a1 $M Write file_path 'requests/new.md'
expect "Write tool" 2 'you never write files'
call a1 $M Bash command 'python3 -c "print(1)"'
expect "anything else gets the general refusal" 2 'only ~/.ark/ark commands'
call a1 $M Bash command '~/.ark/ark message inbox | grep open'
expect "a shell pipe is still refused" 2 'shell pipes/heredocs are not allowed'
call a1 $M Bash command '~/.ark/ark serve'
expect "server lifecycle is still refused" 2 'never starts, stops, or restarts'
call a1 $M Read file_path '/home/deck/work/ark/requests/x.md'
expect "Read under requests/ is allowed" 0 ''

[ "$FAILS" = 0 ] && echo "all passed" || { echo "$FAILS failed"; exit 1; }
