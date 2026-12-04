#!/bin/bash

source "$(dirname "${BASH_SOURCE[0]}")/_common.sh"
set -euo pipefail

tmpdir=$(mktemp -d)
suffix="${tmpdir##*.}"
image_repo="anise-build/atoms-fixture-${suffix,,}"
trap 'docker image ls --filter "reference=$image_repo*" --format "{{.Repository}}:{{.Tag}}" |
  xargs -r docker image rm > /dev/null 2>&1 || true
  rm -rf "$tmpdir"' EXIT

tree="$tmpdir/tree"
repo="$tmpdir/rootfs/repo"
config="$tmpdir/anise-build.yaml"
cp -a "$ROOT_DIR/tests/fixtures/build_atoms" "$tree"
mkdir -p "$repo" "$tmpdir/repo-tree"

cat > "$config" <<EOF
system:
  rootfs: "$tmpdir/rootfs"
  tmpdir_base: "$tmpdir/work"
config_from_host: false
repositories:
  - name: atoms-explicit
    type: disk
    enable: true
    urls: ["/unused"]
  - name: atoms-configured
    type: disk
    enable: true
    urls: ["/repo"]
EOF

pack_atom() {
  local name=$1 version=$2 folder=$3
  local dependency=${4:-}
  local definition="$tmpdir/repo-tree/$name-$version"
  local filename="$name-test-$version.package.tar.gz"
  local checksum
  mkdir -p "$definition"
  cat > "$definition/definition.yaml" <<EOF
category: test
name: $name
version: "$version"
EOF
  if [[ -n "$dependency" ]]; then
    cat >> "$definition/definition.yaml" <<EOF
requires:
  - category: test
    name: $dependency
    version: "1.0"
EOF
  fi
  tar -C "$folder" -czf "$repo/$filename" atom-fixture
  read -r checksum _ < <(sha256sum "$repo/$filename")
  cat > "$repo/$name-test-$version.metadata.yaml" <<EOF
path: "$filename"
compressiontype: gzip
checksums:
  sha256: "$checksum"
compilespec:
  package:
    category: test
    name: $name
    version: "$version"
runtime:
  category: test
  name: $name
  version: "$version"
EOF
}

for dir in first masked second; do
  mkdir -p "$tmpdir/$dir/atom-fixture"
  printf '%s\n' "$dir" > "$tmpdir/$dir/atom-fixture/shared"
  printf '%s\n' "$dir" > "$tmpdir/$dir/atom-fixture/fallback"
done
printf 'atom\n' > "$tmpdir/first/atom-fixture/base-only"
printf 'renamed\n' > "$tmpdir/first/atom-fixture/rename-source"
ln -s shared "$tmpdir/first/atom-fixture/first-link"
mkdir -p "$tmpdir/dependency/atom-fixture"
printf 'dependency\n' > "$tmpdir/dependency/atom-fixture/dependency"
pack_atom atom-dependency 1.0 "$tmpdir/dependency"
pack_atom atom-first 1.0 "$tmpdir/first" atom-dependency
pack_atom atom-first 2.0 "$tmpdir/masked" atom-dependency
pack_atom atom-second 1.0 "$tmpdir/second" missing-dependency

"$ANISE_BUILD" tree genidx --config "$config" --only-upper-level -t "$tmpdir/repo-tree" -t "$tree"
"$ANISE_BUILD" create-repo --config "$config" --tree "$tmpdir/repo-tree" \
  --output "$repo" --packages "$repo" --name atoms --type disk --urls /repo

docker build -t "$image_repo:source" - <<'EOF'
FROM alpine
ENV BASE_TEST=from-base
EOF

check_image() {
  local name=$1 values=$2
  local destination="$tmpdir/$name"
  mkdir -p "$destination"
  printf '%s\n' "$values" > "$tmpdir/values.yaml"
  "$ANISE_BUILD" build --config "$config" --tree "$tree" --destination "$destination" \
    --values "$tmpdir/values.yaml" --image-repository "$image_repo-$name" \
    --only-target-package --compression gzip test/build-atoms

  local archive="$destination/build-atoms-test-1.0.package.tar.gz"
  if [[ "$name" == empty ]]; then
    local final_hash
    final_hash=$(awk '/^hash_finalimage:/ { print $2 }' "$destination/build-atoms-test-1.0.metadata.yaml")
    test -n "$final_hash"
    "$ANISE_BUILD" tree images --config "$config" --tree "$tree" --output json \
      test/build-atoms > "$destination/images.json"
    grep -Fq ":$final_hash\"" "$destination/images.json"
  fi
  test "$(tar -xOf "$archive" atom-fixture/shared)" = first
  test "$(tar -xOf "$archive" atom-fixture/fallback)" = second
  test "$(tar -xOf "$archive" atom-fixture/renamed)" = renamed
  test "$(tar -tf "$archive" | grep -c '^atom-fixture/shared$')" = 1
  mkdir "$destination/rootfs"
  tar -xf "$archive" -C "$destination/rootfs"
  test "$(readlink "$destination/rootfs/atom-fixture/first-link")" = shared
  test ! -e "$destination/rootfs/atom-fixture/dependency"
  test ! -e "$destination/rootfs/atom-fixture/rename-source"

  local builddir="$destination/test/build-atoms-1.0"
  grep -Eq '^FROM .*:atoms-[0-9a-f]{64}$' "$builddir"/*-builder.dockerfile
  local pre_atoms
  pre_atoms=$(find "$builddir" -name '*-pre-atoms.dockerfile' -print -quit)
  if [[ "$name" == image || "$name" == requires ]]; then
    test "$(tar -xOf "$archive" atom-fixture/prelude)" = from-spec
    test "$(tar -xOf "$archive" atom-fixture/steps)" = done
  fi
  if [[ "$name" == requires ]]; then
    test "$(tar -xOf "$archive" atom-fixture/base-only)" = base
  else
    test ! -e "$destination/rootfs/atom-fixture/base-only"
  fi
  if [[ "$name" == copy || "$name" == requires ]]; then
    test -s "$destination/rootfs/atom-fixture/copied"
    test -n "$pre_atoms"
  else
    test -z "$pre_atoms"
  fi
}

check_image empty '{}'
check_image scratch '{image: scratch}'
check_image image "{image: '$image_repo:source', run_shell: true}"
check_image copy '{with_copy: true}'
check_image requires '{with_requires: true, with_copy: true, run_shell: true}'
