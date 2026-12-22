#!/usr/bin/env bash
# Checks that every Python backend test has a Go counterpart: for each `def test_foo_bar` in backend/test_*.py, at the
# top or in a class, a Go `func TestFooBar` somewhere in backend-go (letter case aside, for Go's initialisms), or a line
# in backend-go/parity-exceptions.txt, which is one of
#   backend/<file>.py::[<Class>::]<test> = <TestName>   the Go test has this other name (it must exist)
#   backend/<file>.py::[<Class>::]<test>  <reason>      there is none, and why
# A name that two Python tests have needs such a line for each, so one Go test can't stand for both unnoticed.
# Parametrised tests count once (one def), so pytest collects more. A line that is no longer needed fails too.
#   scripts/test-parity.sh
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
exceptions="$root/backend-go/parity-exceptions.txt"

# test_foo_bar -> TestFooBar
go_name() {
    local name="${1#test_}" out="Test" part parts
    IFS=_ read -ra parts <<<"$name"
    for part in "${parts[@]}"; do
        out+="${part^}"
    done
    printf '%s\n' "$out"
}

# A test that is skipped or not built proves nothing. The one allowed skip is of a Go-only test that needs a folder it
# can't write to, which root can; scripts/go-dev.sh runs the tests as the host user
if grep -rnE '\.Skip(f|Now)?\(|^//go:build|^// \+build' "$root/backend-go" --include='*_test.go' \
    | grep -vE 'store_test\.go:[0-9]+:\s*t\.Skip\("root writes everywhere"\)$'; then
    echo "a Go test is skipped, or built only sometimes (see above)" >&2
    exit 1
fi
if find "$root/backend-go" -name '*_test.go' | sed 's/_test\.go$//' \
    | grep -E '/[._][^/]*$|/testdata/|_(linux|windows|darwin|freebsd|amd64|arm64|arm|386)$'; then
    echo "a Go test file is never built, or only on some systems (see above)" >&2
    exit 1
fi
go_tests="$(grep -rhoE '^func Test[A-Za-z0-9_]+\(t \*testing\.T\)' "$root/backend-go" --include='*_test.go' \
    | sed -E 's/^func (Test[A-Za-z0-9_]+).*/\1/' | sort -u)"

problems=0
problem() {
    echo "$1"
    problems=$((problems + 1))
}

declare -A other_name=() without=() needed=() times=() stands_for=()
while read -r id rest; do
    case "$id" in '' | '#'*) continue ;; esac
    if [ -n "${other_name[$id]:-}${without[$id]:-}" ]; then
        problem "listed twice: $id"
    elif [[ $rest =~ ^=[[:space:]]+(Test[A-Za-z0-9_]+)$ ]]; then
        other_name[$id]="${BASH_REMATCH[1]}"
    elif [ -n "$rest" ] && [[ $rest != =* ]]; then
        without[$id]="$rest"
    else
        problem "no reason: $id"
    fi
done <"$exceptions"

# The ids of the Python tests: a method's class is the last "class" line at the left edge before it
ids="$(cd "$root" && for file in backend/test_*.py; do
    awk -v file="$file" '
        /^class [A-Za-z0-9_]+/ { match($2, /^[A-Za-z0-9_]+/); class = substr($2, 1, RLENGTH) "::"; next }
        /^(async )?def / { class = "" }
        /^(    )?(async )?def test_[A-Za-z0-9_]+/ {
            line = $0; sub(/^ *(async )?def /, "", line); sub(/[^A-Za-z0-9_].*/, "", line)
            print file "::" ($0 ~ /^ / ? class : "") line
        }' "$file"
done)"
# Nothing may be missed: as many ids as there are lines that define a test, however deep
defined="$(cat "$root"/backend/test_*.py | grep -cE '^[[:space:]]*(async )?def test_')"
if [ -z "$ids" ] || [ "$(wc -l <<<"$ids")" != "$defined" ]; then
    echo "$defined Python tests are defined, but not all were read" >&2
    exit 1
fi

while read -r id; do
    times[${id##*::}]=$((${times[${id##*::}]:-0} + 1))
done <<<"$ids"

checked=0
while read -r id; do
    checked=$((checked + 1))
    test="${id##*::}"
    name="$(go_name "$test")"
    if [ -n "${other_name[$id]:-}" ]; then
        other="${other_name[$id]}"
        grep -qxF "$other" <<<"$go_tests" || problem "missing: $id (no Go $other)"
        [ -z "${stands_for[$other]:-}" ] || problem "one Go test for two: $other (${stands_for[$other]} and $id)"
        stands_for[$other]="$id"
        if [ "${times[$test]}" = 1 ] && grep -qixF "$name" <<<"$go_tests"; then
            problem "needless line: $id (there is a Go $name)"
        fi
    elif [ -n "${without[$id]:-}" ]; then
        if grep -qixF "$name" <<<"$go_tests"; then problem "needless line: $id (there is a Go $name)"; fi
    elif [ "${times[$test]}" -gt 1 ]; then
        problem "missing: $id (${times[$test]} Python tests are called $test: name the Go test in parity-exceptions.txt)"
    elif ! grep -qixF "$name" <<<"$go_tests"; then
        problem "missing: $id (no Go $name, and no line in parity-exceptions.txt)"
    fi
    needed[$id]=1
done <<<"$ids"

for id in "${!other_name[@]}" "${!without[@]}"; do
    [ -n "${needed[$id]:-}" ] || problem "no such Python test: $id"
done

if [ "$problems" -gt 0 ]; then
    echo "$problems problem(s); $checked Python tests checked" >&2
    exit 1
fi
echo "parity ok: $checked Python tests (${#other_name[@]} under another name, ${#without[@]} without a Go test)"
