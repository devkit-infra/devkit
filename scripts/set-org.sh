#!/bin/sh
# For forks: replace the GitHub owner "devkit-infra" across the repository
# (module path, install.sh, release config, default registry, docs).
# Every selected repository is checked and all changes are staged before any
# file is written.
#
#   scripts/set-org.sh <github-org-or-user>
#   scripts/set-org.sh --all [--dry-run] <github-org-or-user>
#   scripts/set-org.sh acme-inc
set -eu
LC_ALL=C
export LC_ALL

source_org='devkit-infra'

usage() {
  echo "usage: $0 [--all] [--dry-run] <github-org-or-user>" >&2
  echo "  --all      update devkit, devkit-common and devkit-registry (sibling checkouts)" >&2
  echo "  --dry-run  list the files that would change without writing them" >&2
}

fail() {
  echo "set-org: $*" >&2
  exit 1
}

all=0
dry=0
org=
have_org=0
for arg in "$@"; do
  case $arg in
    --all) all=1 ;;
    --dry-run) dry=1 ;;
    -h|--help) usage; exit 0 ;;
    -*) usage; exit 1 ;;
    *)
      [ "$have_org" -eq 0 ] || { usage; exit 1; }
      org=$arg
      have_org=1
      ;;
  esac
done
[ "$have_org" -eq 1 ] || { usage; exit 1; }

# GitHub owners contain letters, digits and hyphens; underscores occur in
# enterprise-managed accounts. Reject anything that could alter the sed script.
case $org in
  ''|*[!ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789_-]*|-*|_*)
    fail "invalid GitHub owner: $org"
    ;;
esac

script_dir=$(dirname "$0")
root=$(CDPATH= cd -- "$script_dir/.." && pwd -P)
parent=$(dirname "$root")

tmp=$(mktemp -d "${TMPDIR:-/tmp}/devkit-set-org.XXXXXX")
applying=0
rf_tmp=

read_path() {
  # Preserve trailing newlines in file names.
  path=$(cat "$tmp/path.$1"; printf x)
  path=${path%x}
}

# Replace atomically, preserving permissions. The running shell keeps reading
# the original inode when this script rewrites itself.
replace_file() {
  rf_src=$1
  rf_dst=$2
  rf_dir=${rf_dst%/*}
  rf_tmp=$(mktemp "$rf_dir/.set-org.XXXXXX") || return 1
  if cp -p "$rf_dst" "$rf_tmp" && cat "$rf_src" > "$rf_tmp" && mv -f "$rf_tmp" "$rf_dst"; then
    rf_tmp=
    return 0
  fi
  rm -f "$rf_tmp"
  rf_tmp=
  return 1
}

cleanup() {
  status=$?
  trap - EXIT HUP INT TERM
  if [ -n "$rf_tmp" ]; then
    rm -f "$rf_tmp"
    rf_tmp=
  fi
  if [ "$applying" -eq 1 ]; then
    echo "set-org: writing failed; restoring the original files" >&2
    i=1
    while [ "$i" -le "$written" ]; do
      read_path "$i"
      if ! replace_file "$tmp/old.$i" "$path"; then
        echo "set-org: could not restore $path; backup kept in $tmp" >&2
        if [ -n "$rf_tmp" ]; then
          rm -f "$rf_tmp"
        fi
        exit 1
      fi
      i=$((i + 1))
    done
  fi
  rm -rf "$tmp"
  exit "$status"
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM

module_is() {
  [ -f "$1/go.mod" ] && [ -r "$1/go.mod" ] || return 1
  grep -Eq "^module[[:space:]]+github\.com/[A-Za-z0-9_-]+/$2[[:space:]]*$" "$1/go.mod"
}

if [ "$all" -eq 1 ]; then
  common=$parent/devkit-common
  registry=$parent/devkit-registry
  [ -d "$common" ] || fail "missing sibling repository: $common"
  [ -d "$registry" ] || fail "missing sibling repository: $registry"
  [ -L "$common" ] && fail "sibling repository is a symbolic link: $common"
  [ -L "$registry" ] && fail "sibling repository is a symbolic link: $registry"
  module_is "$root" devkit || fail "$root is not a devkit checkout"
  module_is "$common" devkit-common || fail "$common is not a devkit-common checkout"
  if [ ! -f "$registry/registry.json" ] || [ ! -d "$registry/components" ]; then
    fail "$registry is not a devkit-registry checkout"
  fi
fi

module_owner() {
  if [ -f "$1/go.mod" ] && [ -r "$1/go.mod" ]; then
    awk -v name="$2" '
      $1 == "module" {
        m = $2
        prefix = "github.com/"
        suffix = "/" name
        if (index(m, prefix) == 1 && length(m) > length(prefix) + length(suffix) &&
            substr(m, length(m) - length(suffix) + 1) == suffix) {
          owner = substr(m, length(prefix) + 1, length(m) - length(prefix) - length(suffix))
          if (owner ~ /^[A-Za-z0-9_-]+$/) {
            print owner
            exit
          }
        }
      }' "$1/go.mod"
  fi
}

# The registry has no go.mod. Prefer the shared module declared by its
# components; historical references elsewhere do not identify its owner.
registry_owner() {
  owners=
  for component in "$registry"/components/*/component.json; do
    [ -f "$component" ] && [ -r "$component" ] || continue
    owner=$(awk '
      /"name"[[:space:]]*:[[:space:]]*"CommonModule"/ { found = 1; next }
      found && /"default"[[:space:]]*:/ {
        if (match($0, /github\.com\/[A-Za-z0-9_-]+\/devkit-common/)) {
          m = substr($0, RSTART + 11, RLENGTH - 11)
          sub(/\/devkit-common$/, "", m)
          print m
        }
        found = 0
      }' "$component")
    if [ -n "$owner" ]; then
      if [ -n "$owners" ] && [ "$owners" != "$owner" ]; then
        echo mixed
        return 0
      fi
      owners=$owner
    fi
  done
  if [ -n "$owners" ]; then
    printf '%s\n' "$owners"
    return 0
  fi

  owner=$(sed -n 's/.*"owner"[[:space:]]*:[[:space:]]*"\([A-Za-z0-9_-][A-Za-z0-9_-]*\)".*/\1/p' "$registry/registry.json" | sed -n '1p')
  if [ -n "$owner" ]; then
    printf '%s\n' "$owner"
    return 0
  fi

  # Minimal registries may only contain references in component files.
  (
    cd "$registry"
    find . \( -type d \( -name .git -o -name bin -o -name dist \) -prune \) -o \
      -type f -exec grep -IHo -e 'github\.com/[A-Za-z0-9_-]*/devkit' {} + 2>/dev/null || true
  ) | sed -n 's/.*github\.com\/\([A-Za-z0-9_-]*\)\/devkit$/\1/p' | sort -u | awk -v target="$org" '
    $0 != target { different = $0 }
    { count++ }
    END {
      if (different != "") print different
      else if (count > 0) print target
    }'
}

current_org=$(module_owner "$root" devkit)
[ -n "$current_org" ] || current_org=$source_org

if [ "$all" -eq 1 ] && [ "$(registry_owner)" = mixed ]; then
  fail "devkit-registry components use different GitHub owners; align CommonModule in its component.json files before running --all; no files were changed"
fi

if [ "$org" = "$current_org" ] && [ "$org" = "$source_org" ]; then
  unchanged=1
  if [ "$all" -eq 1 ]; then
    common_org=$(module_owner "$common" devkit-common)
    reg_org=$(registry_owner)
    [ "$common_org" = "$org" ] || unchanged=0
    if [ -n "$reg_org" ] && [ "$reg_org" != "$org" ]; then
      unchanged=0
    fi
  fi
  if [ "$unchanged" -eq 1 ]; then
    echo "already using $org; no changes"
    exit 0
  fi
fi

echo 0 > "$tmp/count"

# find -exec passes each file as a separate argument, including spaces,
# glob characters and newlines. Stage replacements outside the repositories.
cat > "$tmp/scan.sh" <<'SCAN'
set -eu
for f do
  [ "$f" != ./.git ] || continue
  [ -r "$f" ] || { echo "set-org: cannot read $PWD/$f" >&2; exit 1; }
  rc=0
  grep -IFq -e "$SETORG_SOURCE" "$f" || rc=$?
  case $rc in
    0) ;;
    1) continue ;;
    *) echo "set-org: cannot scan $PWD/$f" >&2; exit 1 ;;
  esac
  [ "$SETORG_SOURCE" != "$SETORG_ORG" ] || continue
  if [ "$SETORG_DRY" -eq 0 ]; then
    [ -w "$f" ] || { echo "set-org: cannot write $PWD/$f" >&2; exit 1; }
    dir=${f%/*}
    if [ ! -w "$dir" ] || [ ! -x "$dir" ]; then
      echo "set-org: cannot write directory $PWD/$dir" >&2
      exit 1
    fi
  fi
  n=$(cat "$SETORG_TMP/count")
  n=$((n + 1))
  rel=${f#./}
  printf '%s' "$PWD/$rel" > "$SETORG_TMP/path.$n"
  if [ "$SETORG_ALL" -eq 1 ]; then
    printf '%s\n' "$SETORG_LABEL/$rel" > "$SETORG_TMP/label.$n"
  else
    printf '%s\n' "./$rel" > "$SETORG_TMP/label.$n"
  fi
  cp "$f" "$SETORG_TMP/old.$n"
  # Anchored replacements only: avoid rewriting unrelated words (e.g. "go 1.26.0"
  # or "golang.org/...") when the current owner is short or common.
  sed \
    -e "s#github\.com/${SETORG_SOURCE}/#github.com/${SETORG_ORG}/#g" \
    -e "s#${SETORG_SOURCE}/devkit#${SETORG_ORG}/devkit#g" \
    -e "s#\"owner\"\\([[:space:]]*:[[:space:]]*\\)\"${SETORG_SOURCE}\"#\"owner\"\\1\"${SETORG_ORG}\"#g" \
    -e "s#source_org='${SETORG_SOURCE}'#source_org='${SETORG_ORG}'#g" \
    "$SETORG_TMP/old.$n" > "$SETORG_TMP/new.$n"
  if cmp -s "$SETORG_TMP/old.$n" "$SETORG_TMP/new.$n"; then
    rm -f "$SETORG_TMP/old.$n" "$SETORG_TMP/new.$n" "$SETORG_TMP/path.$n" "$SETORG_TMP/label.$n"
    continue
  fi
  echo "$n" > "$SETORG_TMP/count"
done
SCAN

scan() {
  repo=$1
  label=$2
  from=${3:-$source_org}
  [ -d "$repo" ] && [ -r "$repo" ] && [ -x "$repo" ] || fail "cannot read repository: $repo"
  (
    CDPATH= cd -- "$repo"
    SETORG_TMP=$tmp SETORG_ORG=$org SETORG_ALL=$all SETORG_LABEL=$label
    SETORG_SOURCE=$from SETORG_DRY=$dry
    export SETORG_TMP SETORG_ORG SETORG_ALL SETORG_LABEL SETORG_SOURCE SETORG_DRY
    find . \( -type d \( -name .git -o -name bin -o -name dist \) -prune \) -o \
      -type f -exec sh "$tmp/scan.sh" {} +
  ) || fail "preflight failed for $repo; no files were changed"
}

if [ "$all" -eq 1 ]; then
  # Always detect each repository's own current owner so a repository belonging
  # to a third owner is also aligned to the target owner.
  common_org=$(module_owner "$common" devkit-common)
  [ -n "$common_org" ] || common_org=$source_org
  reg_org=$(registry_owner)
  scan "$root" devkit "$current_org"
  scan "$common" devkit-common "$common_org"
  case $reg_org in
    ''|mixed) scan "$registry" devkit-registry "$source_org" ;;
    *) scan "$registry" devkit-registry "$reg_org" ;;
  esac
else
  scan "$root" devkit "$current_org"
fi

count=$(cat "$tmp/count")

if [ "$dry" -eq 1 ]; then
  echo "would update:"
else
  written=0
  applying=1
  i=1
  while [ "$i" -le "$count" ]; do
    read_path "$i"
    written=$i
    replace_file "$tmp/new.$i" "$path"
    i=$((i + 1))
  done
  applying=0
  echo "updated:"
fi

i=1
while [ "$i" -le "$count" ]; do
  printf '  '
  cat "$tmp/label.$i"
  i=$((i + 1))
done

if [ "$dry" -eq 0 ]; then
  if [ "$all" -eq 1 ]; then
    echo "now run: (cd devkit-common && go mod tidy), (cd devkit && go mod tidy && make build)"
  else
    echo "now run: go mod tidy && make build"
  fi
fi
