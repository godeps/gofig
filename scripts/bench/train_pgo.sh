#!/usr/bin/env bash
# Generate a representative synthetic CLI profile. Does not read real design
# fixtures, change host tuning, or automatically install a compiler profile.
set -euo pipefail
cd "$(dirname "$0")/../.."
out=${1:?output .pgo path required}
out=$(realpath -m "$out")
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
export CGO_ENABLED=0
go build -pgo=off -trimpath -o "$work/generate" ./scripts/bench
for n in 10 1000 10000 100000; do
  "$work/generate" --layers "$n" --output "$work/layers-$n.fig"
done
GOFIG_PGO_FIXTURE_DIR="$work" go test -pgo=off -trimpath ./cmd/gofig -run '^$' -bench '^BenchmarkPGOCLI$' -benchtime=10s -cpuprofile "$out" -o "$work/gofig-profile.test"
printf 'Profile: %s\n' "$out"
go tool pprof -top -nodecount=12 "$out"
