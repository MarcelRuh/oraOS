#!/usr/bin/env bash
# Für einen einzelnen Vordergrundprozess unter Linux. Vor einem eigenen
# EXIT-Trap einbinden und darin zuerst stop_test_process aufrufen.
test_pid=
test_process_running() {
	local parent=$BASHPID
	[[ -n $test_pid ]] && grep -q "^PPid:[[:space:]]*$parent$" "/proc/$test_pid/status" 2>/dev/null
}

start_test_process() {
	local limit=$1
	shift
	[[ -z $test_pid ]] || return 1
	# Bei hartem Abbruch endet auch die Kette Skript → timeout → Test.
	# Keine Prozessgruppen oder PID-Dateien anderer Läufe verwenden.
	setpriv --pdeathsig KILL timeout --foreground --kill-after=2s "$limit" \
		setpriv --pdeathsig KILL "$@" </dev/null &
	test_pid=$!
}

wait_test_process() {
	local rc=0
	wait "$test_pid" || rc=$?
	test_pid=
	return "$rc"
}

stop_test_process() {
	[[ -n $test_pid ]] || return 0
	if test_process_running; then kill -TERM "$test_pid" 2>/dev/null || true; fi
	wait_test_process || true
}

trap stop_test_process EXIT
trap 'exit 129' HUP
trap 'exit 130' INT
trap 'exit 143' TERM
