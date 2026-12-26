#!/usr/bin/env bash
# Preview and apply only to owned packages. Imported third-party code can
# still supply type information without becoming a rewrite target.
set -euo pipefail

case "${1:-}" in
    check | apply) mode=$1 ;;
    *)
        echo "usage: $0 check|apply" >&2
        exit 2
        ;;
esac

scratch=$(mktemp)
trap 'rm "$scratch"' EXIT
go list ./... > "$scratch"

set --
while IFS= read -r pkg; do
    case "/$pkg/" in
        */third_party/*) continue ;;
    esac
    set -- "$@" "$pkg"
done < "$scratch"
if (($# == 0)); then
    echo "no owned Go packages to modernize" >&2
    exit 1
fi

if [[ $mode == apply ]]; then
    go fix "$@"
else
    # Early Go 1.26 versions exit zero even when they print a patch.
    # pipefail propagates errors from both go fix and tee.
    go fix -diff "$@" | tee "$scratch"
    test ! -s "$scratch"
fi
