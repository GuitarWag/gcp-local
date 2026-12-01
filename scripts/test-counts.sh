#!/usr/bin/env bash
# Refresh the test-count anchor lines in README.md from the real suite counts.
#
# Measurements (as specced on #453):
#   Go:         cd tests/go && go test -list '.*' ./... | grep -cE '^Test[A-Z]'
#   Python:     cd tests/python && .venv/bin/python -m pytest --collect-only -q
#   TypeScript: cd tests/typescript && pnpm exec vitest list
# Acceptance-fixture files (zz_holdout_* / test_zz_holdout_*) are never counted.
#
# On success prints per-suite counts and the total, rewrites README.md
# atomically. On failure prints a stderr message and leaves README.md
# byte-identical.

set -euo pipefail

SCRIPT_DIR="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
ROOT="$(cd -- "${SCRIPT_DIR}/.." && pwd)"
README="${ROOT}/README.md"

fail() {
  printf 'test-counts: error: %s\n' "$*" >&2
  exit 1
}

# --- Tool checks -----------------------------------------------------------
command -v go >/dev/null 2>&1 || fail "missing 'go': install Go (https://go.dev/dl/)"
command -v pnpm >/dev/null 2>&1 || fail "missing 'pnpm': install via 'npm install -g pnpm'"
PYVENV="${ROOT}/tests/python/.venv/bin/python"
[ -x "${PYVENV}" ] || fail "missing Python venv: cd tests/python && python3 -m venv .venv && .venv/bin/pip install -r requirements.txt"
[ -d "${ROOT}/tests/typescript/node_modules" ] || fail "missing node_modules: cd tests/typescript && pnpm install"
[ -x "${ROOT}/tests/typescript/node_modules/.bin/vitest" ] || fail "missing vitest: cd tests/typescript && pnpm install"

# --- Measurement helpers ----------------------------------------------------
measure_go() {
  local out
  if ! out="$(cd "${ROOT}/tests/go" && go test -list '.*' ./...)"; then
    printf 'Go suite failed: go test -list failed\n' >&2
    return 1
  fi
  local lines
  lines="$(printf '%s\n' "${out}" | grep -E '^Test[A-Z]' || true)"
  # Exclude acceptance-fixture files: collect their Test* names and drop
  # any list line whose name is in that set.
  local fixture_names=""
  local fixture_files
  fixture_files="$(find "${ROOT}/tests/go" -name 'zz_holdout_*' -name '*.go' -print)"
  if [ -n "${fixture_files}" ]; then
    fixture_names="$(printf '%s\n' "${fixture_files}" | xargs grep -hE '^func (Test[A-Z][A-Za-z0-9_]*)[(]' 2>/dev/null \
      | sed -E 's/^func (Test[A-Z][A-Za-z0-9_]*)[(].*$/\1/' | sort -u || true)"
  fi
  if [ -n "${fixture_names}" ]; then
    local names_file
    names_file="$(mktemp "${ROOT}/.test-counts.XXXXXX")"
    printf '%s\n' "${fixture_names}" > "${names_file}"
    lines="$(printf '%s\n' "${lines}" | awk '
      FNR==NR { excl[$0]=1; next }
      !($0 in excl) { print }
    ' "${names_file}" -)"
    rm -f "${names_file}"
  fi
  local count
  count="$(printf '%s\n' "${lines}" | grep -cE '^Test[A-Z]' || true)"
  [ "${count}" -gt 0 ] || { printf 'Go suite failed: no test lines parsed from go test -list\n' >&2; return 1; }
  printf '%s\n' "${count}"
}

measure_python() {
  local out
  if ! out="$(cd "${ROOT}/tests/python" && .venv/bin/python -m pytest --collect-only -q)"; then
    printf 'Python suite failed: pytest --collect-only failed\n' >&2
    return 1
  fi
  local lines count
  lines="$(printf '%s\n' "${out}" | grep -E '::' | grep -vE '^(test_zz_holdout_|zz_holdout_)' || true)"
  count="$(printf '%s\n' "${lines}" | grep -cE '::' || true)"
  [ "${count}" -gt 0 ] || { printf 'Python suite failed: no test lines parsed from pytest --collect-only\n' >&2; return 1; }
  printf '%s\n' "${count}"
}

measure_typescript() {
  local out
  if ! out="$(cd "${ROOT}/tests/typescript" && pnpm exec vitest list)"; then
    printf 'TypeScript suite failed: vitest list failed\n' >&2
    return 1
  fi
  local lines count
  lines="$(printf '%s\n' "${out}" | grep -E ' > ' | grep -vE '^(test_zz_holdout_|zz_holdout_)' || true)"
  count="$(printf '%s\n' "${lines}" | grep -cE ' > ' || true)"
  [ "${count}" -gt 0 ] || { printf 'TypeScript suite failed: no test lines parsed from vitest list\n' >&2; return 1; }
  printf '%s\n' "${count}"
}

# --- Anchors ---------------------------------------------------------------
# Exact current anchor lines (HEAD ff465c4):
#   1. `- Has 373 integration tests using the real SDK clients, including`
#   2. `# Go (233 tests, race-detector clean)`
#   3. `# Python (76 tests)`
#   4. `# TypeScript (64 tests)`
#   5. `373 integration tests total.` (line keeps its remaining text)
anchor_patterns=(
  '^- Has [0-9]+ integration tests using the real SDK clients, including'
  '^# Go \([0-9]+ tests, race-detector clean\)'
  '^# Python \([0-9]+ tests\)'
  '^# TypeScript \([0-9]+ tests\)'
  '^[0-9]+ integration tests total\.'
)
anchor_names=(
  'bullet: "- Has N integration tests using the real SDK clients, including"'
  'Go header: "# Go (N tests, race-detector clean)"'
  'Python header: "# Python (N tests)"'
  'TypeScript header: "# TypeScript (N tests)"'
  'total line: "N integration tests total."'
)

for i in 0 1 2 3 4; do
  if ! grep -qE "${anchor_patterns[$i]}" "${README}"; then
    fail "README anchor missing: ${anchor_names[$i]}"
  fi
done

# --- Measure ----------------------------------------------------------------
if ! go_count="$(measure_go)"; then exit 1; fi
if ! python_count="$(measure_python)"; then exit 1; fi
if ! typescript_count="$(measure_typescript)"; then exit 1; fi
total=$((go_count + python_count + typescript_count))

# --- Rewrite (atomically) ----------------------------------------------------
tmp="$(mktemp "${ROOT}/.README.md.XXXXXXXX")"
trap 'rm -f "${tmp}"' EXIT

sed -E \
  -e "s/^- Has [0-9]+ integration tests/- Has ${total} integration tests/" \
  -e "s/^# Go \([0-9]+ tests/# Go (${go_count} tests/" \
  -e "s/^# Python \([0-9]+ tests/# Python (${python_count} tests/" \
  -e "s/^# TypeScript \([0-9]+ tests/# TypeScript (${typescript_count} tests/" \
  -e "s/^[0-9]+ integration tests total\./${total} integration tests total./" \
  "${README}" > "${tmp}"

for i in 0 1 2 3 4; do
  grep -qE "${anchor_patterns[$i]}" "${tmp}" || fail "rewrite produced an invalid anchor line: ${anchor_names[$i]}"
done

mv "${tmp}" "${README}"
trap - EXIT

printf 'Go: %d tests\n' "${go_count}"
printf 'Python: %d tests\n' "${python_count}"
printf 'TypeScript: %d tests\n' "${typescript_count}"
printf 'Total: %d tests\n' "${total}"
