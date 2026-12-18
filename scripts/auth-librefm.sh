#!/bin/sh

# Run from the directory containing cliamp, or pass its path as the first argument.
set -eu

if [ "$#" -gt 1 ]; then
    printf 'Usage: %s [path-to-cliamp]\n' "$0" >&2
    exit 2
fi
cliamp=${1:-./cliamp}
if ! command -v "$cliamp" >/dev/null 2>&1; then
    printf 'Cannot find cliamp: %s\nRun from the cliamp directory or pass its path as the first argument.\n' "$cliamp" >&2
    exit 1
fi

daemon_pid=
cleanup() {
    if [ -n "$daemon_pid" ]; then
        kill "$daemon_pid" 2>/dev/null || :
        wait "$daemon_pid" 2>/dev/null || :
    fi
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
trap 'exit 129' HUP

if "$cliamp" status >/dev/null 2>&1; then
    printf '%s\n' 'Close the running cliamp player first, then run this setup command again.' >&2
    exit 1
fi

printf '%s\n' 'Set Libre.fm enabled to true in Scrobbler. Save with Ctrl+S, then exit the setup screen.'
if ! "$cliamp" setup scrobbler; then
    printf '%s\n' 'cliamp setup did not complete successfully.' >&2
    exit 1
fi

if "$cliamp" status >/dev/null 2>&1; then
    printf '%s\n' 'A cliamp player started during setup. Close it and run this command again.' >&2
    exit 1
fi

printf '%s\n' 'Starting a temporary cliamp session for Libre.fm authorization...'
"$cliamp" --daemon </dev/null >/dev/null 2>&1 &
daemon_pid=$!
ready=false
attempt=0
while [ "$attempt" -lt 40 ]; do
    sleep 0.25
    if ! kill -0 "$daemon_pid" 2>/dev/null; then
        printf '%s\n' 'The temporary cliamp session exited before it was ready.' >&2
        exit 1
    fi
    if "$cliamp" plugins call scrobbler ping >/dev/null 2>&1; then
        ready=true
        break
    fi
    attempt=$((attempt + 1))
done
if [ "$ready" != true ]; then
    printf '%s\n' 'Scrobbler did not start. Check that it is installed, approved and enabled.' >&2
    exit 1
fi

printf '%s\n' 'Requesting Libre.fm authorization...'
if ! auth_output=$("$cliamp" plugins call scrobbler librefm-auth-start 2>&1); then
    printf 'Could not start Libre.fm authorization: %s\n' "$auth_output" >&2
    exit 1
fi
authorization_url=$(printf '%s\n' "$auth_output" | sed -n 's/.*\(https:\/\/libre\.fm\/api\/auth\/?[^[:space:]]*\).*/\1/p')
case "$authorization_url" in
    https://libre.fm/api/auth/\?*) ;;
    *) printf '%s\n' 'Libre.fm authorization did not return the expected browser URL.' >&2; exit 1 ;;
esac
printf '%s\n' 'Open the following URL, sign in, and approve the application:'
printf '%s\n' "$authorization_url"
if command -v xdg-open >/dev/null 2>&1; then
    xdg-open "$authorization_url" >/dev/null 2>&1 || :
fi

while :; do
    printf '%s' 'After approving, press Enter to finish (or type q to cancel): '
    if ! IFS= read -r response; then
        printf '\n%s\n' 'Authorization cancelled: input closed.' >&2
        exit 1
    fi
    case "$response" in q|Q|quit|QUIT) printf '%s\n' 'Authorization cancelled.'; exit 0 ;; esac
    if finish_output=$("$cliamp" plugins call scrobbler librefm-auth-finish 2>&1); then
        printf '%s\n' "$finish_output" 'Libre.fm is connected. You can now start cliamp normally.'
        break
    fi
    printf '%s\n' "$finish_output" 'If you have not approved the request yet, complete it in your browser and try again.' >&2
done
