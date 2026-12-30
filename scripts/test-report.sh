#!/usr/bin/env bash
set -euo pipefail

exec >> "$GITHUB_STEP_SUMMARY"
echo '### 🧪 Test results'
echo
echo '| Package | Test | Result | Time |'
echo '|---|---|---|---:|'
module="$(go list -m)/"
jq -r --arg module "$module" '
  select(.Package and (.Test or .Action == "fail"))
  | ({"pass": "✅ Passed", "fail": "❌ Failed", "skip": "⚪ Skipped"}[.Action]) as $status
  | select($status)
  | (.Test // "Package" | gsub("`"; "′") | gsub("[|]"; "\\|")) as $name
  | "| `\(.Package | ltrimstr($module))` | `\($name)` | \($status) | \(.Elapsed // 0)s |"
' "$RUNNER_TEMP/tests.json"
echo
echo '### 📊 Statement coverage'
echo
if [[ $1 != success ]]; then
  echo 'Combined coverage unavailable because the checks did not complete successfully.'
  exit 0
fi

profile="$RUNNER_TEMP/coverage.out"
grep -v '/internal/imaptest/' "$RUNNER_TEMP/tests.cover" > "$profile"
go tool cover -html="$profile" -o "$RUNNER_TEMP/coverage.html"

echo '| Package | Covered statements | Coverage |'
echo '|---|---:|---:|'
# -coverpkg repeats shared blocks for each package's test binary.
awk -v module="$module" '
  NR > 1 {
    size[$1] = $2
    if ($3) hit[$1] = $2
  }
  END {
    for (block in size) {
      pkg = substr(block, length(module) + 1)
      sub(/\/[^/]+$/, "", pkg)
      count[pkg] += size[block]
      covered[pkg] += hit[block]
      total += size[block]
      hits += hit[block]
    }
    for (pkg in count)
      printf "| `%s` | %d / %d | %.1f%% |\n", pkg, covered[pkg], count[pkg], 100 * covered[pkg] / count[pkg]
    printf "| **Total** | **%d / %d** | **%.1f%%** |\n", hits, total, 100 * hits / total
  }
' "$profile"
