#!/usr/bin/env bash
# Reads Go import paths without tests from stdin and reports them.
# In GitHub Actions the report is also written to the job summary, so missing
# test coverage stays visible instead of hiding behind a green check.
# Portable to bash 3.2 (macOS default).
set -euo pipefail

untested=""
count=0
while IFS= read -r pkg; do
  [ -z "$pkg" ] && continue
  untested="${untested}- \`${pkg}\`"$'\n'
  count=$((count + 1))
done

{
  echo "### Go packages without tests"
  echo
  if [ "$count" -eq 0 ]; then
    echo "All Go packages have tests."
  else
    echo "${count} package(s) have **no tests yet** (see docs/DEVELOPMENT_PLAN.md for the phase that adds them):"
    echo
    printf '%s' "$untested"
  fi
} | tee -a "${GITHUB_STEP_SUMMARY:-/dev/null}"
