#!/usr/bin/env bash
# Proves the confinement gates bite. On a scratch copy of the tree it adds
# one violation per depguard and forbidigo rule to a new strict package and
# expects one report each, puts the os/exec, os.WriteFile, go-keyring and
# go-toml uses in their allowed packages and expects none, then has the
# strict package import a package outside its layer list and expects
# go-arch-lint to reject it.
#
# Every confined vendor package, gojq and go-keyring included, is in go.mod,
# so each depguard rule is exercised against a real import.
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT

fail() {
	printf 'confinement self-test: %s\n' "$*" >&2
	exit 1
}

# Copy tracked and untracked files, skipping tracked files deleted locally.
(cd "$root" && git ls-files -co --exclude-standard | while IFS= read -r f; do
	[[ -e "$f" ]] && printf '%s\n' "$f"
done | tar -cf - -T -) | tar -xf - -C "$tmp"
cd "$tmp"

pkg=internal/zzgate
mkdir -p "$pkg"

# write <path> <imports> <body>
write() {
	printf 'package %s\n\nimport (\n%s\n)\n\n%s\n' "$(basename "$(dirname "$1")")" "$2" "$3" >"$1"
}

# rule | file | import | body | expected report text. Exported names keep
# other linters quiet: golangci-lint reports one issue per line.
rules=(
	"process|exec|\"os/exec\"|var _ = exec.Command|not allowed from list 'process'"
	"cobra|cobra|\"github.com/spf13/cobra\"|var _ = cobra.Command{}|not allowed from list 'cobra'"
	"yaml|yaml|\"gopkg.in/yaml.v3\"|var _ = yaml.Marshal|not allowed from list 'yaml'"
	"toml|toml|\"github.com/BurntSushi/toml\"|var _ = toml.Marshal|not allowed from list 'toml'"
	"toml2|toml2|\"github.com/pelletier/go-toml/v2\"|var _ = toml.Marshal|not allowed from list 'toml'"
	"http|http|\"net/http\"|var _ = http.MethodGet|not allowed from list 'http'"
	"keyring|keyring|\"github.com/zalando/go-keyring\"|var _ = keyring.Get|not allowed from list 'keyring'"
	"jq|jq|\"github.com/itchyny/gojq\"|var _ = gojq.Parse|not allowed from list 'jq'"
	"terminal|term|\"golang.org/x/term\"|var _ = term.IsTerminal|not allowed from list 'terminal'"
	'print|print|"fmt"|func Print() { fmt.Println() }|because "write through iostreams"'
	'streams|stdout|"os"|var _ = os.Stdout|because "standard streams belong to iostreams"'
	'exit|exit|"os"|func Exit() { os.Exit(0) }|because "only main and iostreams exit"'
	'write|write|"os"|var _ = os.WriteFile|because "file writes go through'
	'start|start|"os"|var _ = os.StartProcess|because "start processes through internal/run"'
)
for rule in "${rules[@]}"; do
	IFS='|' read -r _ file imp body _ <<<"$rule"
	write "$pkg/$file.go" "	$imp" "$body"
done
printf '// Package zzgate holds confinement self-test violations.\npackage zzgate\n' >"$pkg/doc.go"

# The same uses inside the packages that own them must pass.
write internal/run/zzgate.go '	"os/exec"' 'var _ = exec.Command'
write internal/fsutil/zzgate.go '	"fmt"
	"os"
	"path/filepath"' '// Touch writes an empty file.
func Touch(dir string) error {
	if err := os.WriteFile(filepath.Join(dir, "zz"), nil, 0o600); err != nil {
		return fmt.Errorf("touch: %w", err)
	}
	return nil
}'
write internal/creds/zzgate.go '	"github.com/zalando/go-keyring"' '// ZZGet reads the keyring.
var ZZGet = keyring.Get'
write internal/files/wegtoml/zzgate.go '	"github.com/pelletier/go-toml/v2"' '// ZZMarshal encodes TOML.
var ZZMarshal = toml.Marshal'

status=0
report="$(golangci-lint run --output.text.colors=false \
	./internal/zzgate/... ./internal/run/... ./internal/fsutil/... ./internal/creds/... ./internal/files/... 2>&1)" ||
	status=$?
[[ "$status" -le 1 ]] || fail "golangci-lint failed to run:"$'\n'"$report"

bites=0
for rule in "${rules[@]}"; do
	IFS='|' read -r name file _ _ want <<<"$rule"
	line="^$pkg/$file\\.go:[0-9]+:[0-9]+: .*$want.*\\((depguard|forbidigo)\\)$"
	got="$(grep -cE "$line" <<<"$report" || true)"
	[[ "$got" -eq 1 ]] || fail "rule $name: want 1 report in $pkg/$file.go, got $got"$'\n'"$report"
	printf 'bites   %-9s %s\n' "$name" "$(grep -m1 -E "$line" <<<"$report")"
	bites=$((bites + 1))
done
for allowed in internal/run/zzgate.go internal/fsutil/zzgate.go internal/creds/zzgate.go \
	internal/files/wegtoml/zzgate.go; do
	if grep -q "^$allowed:" <<<"$report"; then
		fail "$allowed is in its owning package but was reported:"$'\n'"$report"
	fi
	printf 'allowed %s\n' "$allowed"
done

# Map the new package, check it attaches, then cross a layer: zzgate has no
# deps entry, so importing internal/env must be rejected.
awk '{ print } /^components:$/ {
	print "  zzgate:\n    in: internal/zzgate"
}' .go-arch-lint.yml >.go-arch-lint.yml.new
mv .go-arch-lint.yml.new .go-arch-lint.yml
arch="$(go-arch-lint check --output-color=false 2>&1)" || fail "go-arch-lint rejects the mapped copy:"$'\n'"$arch"

write "$pkg/layer.go" '	"github.com/gavindsouza/weg/internal/env"' 'var _ = env.Open'
if arch="$(go-arch-lint check --output-color=false 2>&1)"; then
	fail "go-arch-lint accepted a strict package importing a package outside its layer list"
fi
want="Component zzgate shouldn't depend on github.com/gavindsouza/weg/internal/env"
grep -q "$want" <<<"$arch" || fail "go-arch-lint failed without naming zzgate:"$'\n'"$arch"
printf 'bites   %-9s %s\n' layers "$(grep -m1 "$want" <<<"$arch")"

printf 'confinement self-test: %d rules bite, allowlists hold\n' "$((bites + 1))"
