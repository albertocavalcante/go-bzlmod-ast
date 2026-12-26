#!/usr/bin/env bash
# Exercise the actual recipes in a disposable module, without touching the checkout.
set -euo pipefail

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
cp Justfile "$tmp/"
mkdir "$tmp/tools"
ln -s "$PWD/tools/modernize.sh" "$tmp/tools/modernize.sh"
cd "$tmp"
export GOWORK=off GOPROXY=off GOFLAGS=-mod=readonly
printf 'module example.invalid/demo\n\ngo 1.26.0\n' > go.mod

expect_failure() {
    if just "$1" > stdout 2> stderr; then
        echo "expected $1 to fail for $2" >&2
        exit 1
    fi
}

# An imported package is still excluded, even when it has a pending edit.
mkdir third_party
printf 'package upstream\n\nfunc F(x interface{}) {}\n' > third_party/lib.go
cp third_party/lib.go upstream.original
printf 'package demo\n\nimport _ "example.invalid/demo/third_party"\n' > demo.go
just modernize-check

printf '\nfunc F(x interface{}) {}\n' >> demo.go
cp demo.go original
expect_failure modernize-check 'pending rewrite'
grep -Fq 'func F(x any)' stdout
cmp original demo.go
just modernize
grep -Fq 'func F(x any)' demo.go
cmp upstream.original third_party/lib.go
just modernize-check

printf 'package demo\n\nimport _ "example.invalid/missing"\n' > demo.go
expect_failure modernize-check 'package load error'
grep -Fq 'example.invalid/missing' stderr

rm demo.go
expect_failure modernize-check 'only third-party packages'
expect_failure modernize 'only third-party packages'
printf 'invalid module\n' > go.mod
expect_failure modernize-check 'go list failure'
expect_failure modernize 'go list failure'
cmp upstream.original third_party/lib.go
