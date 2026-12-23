#!/bin/bash
# Replaces web/vendor/idp-ui/packages with idp-ui's packages/ at a commit (验收标准_阶段11_界面.md 十 2), and records the
# commit and a digest of the files in web/vendor/idp-ui/VENDOR.md. The copy is never edited: a change goes to
# https://github.com/idpxyz/idp-ui first, then this runs again. Usage: tools/web/sync-idp-ui.sh <commit> [<clone>]
# (default clone /home/tops/workspace/idp-ui, fetched first). --check compares the copy with its recorded digest;
# --check-upstream with idp-ui's recorded commit as GitHub serves it (CI).
set -euo pipefail
cd "$(dirname "$0")/../.."   # the repository, or a clean export of it (no .git)
dest=web/vendor/idp-ui
clone=${2:-/home/tops/workspace/idp-ui}
# The digest of the copy's files, not the node_modules pnpm installs in it.
digest() { (cd "$1" && find packages -type f -not -path '*/node_modules/*' -print0 | LC_ALL=C sort -z | xargs -0 sha256sum | sha256sum | cut -c1-64); }
if [ "${1:-}" = "--check-upstream" ]; then
  # the copy against idp-ui's own commit on GitHub (public), not only against the digest recorded beside it (十之三 L7)
  commit=$(sed -n 's/^- commit: `\([0-9a-f]*\)`.*/\1/p' "$dest/VENDOR.md")
  tmp=$(mktemp -d "${TMPDIR:-/tmp}/idp-ui.XXXXXX")
  trap 'rm -rf "$tmp"' EXIT
  curl -fsSL "https://codeload.github.com/idpxyz/idp-ui/tar.gz/$commit" | tar -xz -C "$tmp" || { echo "could not fetch idp-ui $commit"; exit 1; }
  up=$(digest "$tmp/idp-ui-$commit")
  got=$(digest "$dest")
  [ "$got" = "$up" ] || { echo "the copy differs from idp-ui $commit on GitHub: $got, upstream $up"; exit 1; }
  grep -q "digest: \`$up\`" "$dest/VENDOR.md" || { echo "VENDOR.md records another digest than idp-ui $commit's ($up)"; exit 1; }
  echo "idp-ui copy is idp-ui $commit as on GitHub"
  exit 0
fi
if [ "${1:-}" = "--check" ]; then
  commit=$(sed -n 's/^- commit: `\([0-9a-f]*\)`.*/\1/p' "$dest/VENDOR.md")
  want=$(sed -n 's/^- digest: `\([0-9a-f]*\)`.*/\1/p' "$dest/VENDOR.md")
  got=$(digest "$dest")
  [ "$got" = "$want" ] || { echo "idp-ui copy differs from its record (commit $commit): $got, recorded $want"; exit 1; }
  echo "idp-ui copy matches commit $commit"
  exit 0
fi
commit=${1:?the idp-ui commit}
git -C "$clone" -c http.proxy="${GIT_PROXY:-http://127.0.0.1:7897}" fetch -q origin </dev/null ||
  echo "warning: could not fetch $clone; using the commits it has" >&2
full=$(git -C "$clone" rev-parse --verify "$commit^{commit}")
tmp=$(mktemp -d "${TMPDIR:-/tmp}/idp-ui.XXXXXX")
trap 'rm -rf "$tmp"' EXIT
git -C "$clone" archive "$full" packages | tar -x -C "$tmp"
rm -rf "$dest/packages"
mkdir -p "$dest"
cp -R "$tmp/packages" "$dest/packages"
echo "run pnpm install in web/ next: the packages' node_modules went with the old copy"
cat > "$dest/VENDOR.md" <<MD
# idp-ui (vendored)

The \`packages/\` of https://github.com/idpxyz/idp-ui, copied as they are by \`tools/web/sync-idp-ui.sh\`. Never edit them
here: change idp-ui first (a PR to idpxyz/idp-ui), then sync again.

- commit: \`$full\`
- digest: \`$(digest "$dest")\` (sha256 of the files' sha256 lines, sorted by path)
- synced: $(date -u +%Y-%m-%d)
MD
echo "vendored idp-ui $full"
