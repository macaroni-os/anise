#!/bin/bash

export LUET_NOLOCK=true

oneTimeSetUp() {
  export tmpdir="$(mktemp -d)"
  export image="anise-build/buildah-fixture"

  if [ "$(id -u)" != "0" ] || ! command -v buildah >/dev/null; then
    echo "Skipping tests: root and buildah are required."
    export SKIP_TESTS=true
  fi

  # Use a dedicated storage to avoid changes to the images of the host.
  cat <<EOF > $tmpdir/storage.conf
[storage]
driver = "vfs"
graphroot = "$tmpdir/storage"
runroot = "$tmpdir/run"
EOF
  export CONTAINERS_STORAGE_CONF="$tmpdir/storage.conf"
}

oneTimeTearDown() {
  rm -rf "$tmpdir"
}

setUp() {
  if [ "$SKIP_TESTS" == "true" ]; then
    startSkipping
  fi
}

build() {
  if isSkipping; then return 0; fi
  anise-build build --tree "$ROOT_DIR/tests/fixtures/build_buildah" \
    --backend buildah --image-repository $image \
    --destination $tmpdir/build --compression gzip "$@"
}

testBuild() {
  build test/app > $tmpdir/build.log 2>&1
  assertEquals 'builds successfully' "0" "$?"
  assertTrue 'package created' "[ -e '$tmpdir/build/app-test-1.0.package.tar.gz' ]"
  assertContains 'merges the requires' "$(cat $tmpdir/build.log)" "$image:requires-"
}

testFiles() {
  mkdir $tmpdir/rootfs
  isSkipping || tar -xpf $tmpdir/build/app-test-1.0.package.tar.gz -C $tmpdir/rootfs

  # The last require wins.
  assertEquals 'shared file' "two" "$(cat $tmpdir/rootfs/data/shared)"
  assertEquals 'hardlink to a replaced file' "one" "$(cat $tmpdir/rootfs/data/zlink)"
  assertEquals 'file of the first require' "one" "$(cat $tmpdir/rootfs/data/one)"
  assertEquals 'setuid and owner' "4755 250" \
    "$(stat -c '%a %g' $tmpdir/rootfs/data/su)"
  assertEquals 'time' "978307200" "$(stat -c '%Y' $tmpdir/rootfs/data/one)"
  assertEquals 'absolute link' "/data/shared" "$(readlink $tmpdir/rootfs/data/abs)"
  assertTrue 'excluded file' "[ ! -e '$tmpdir/rootfs/data/excluded' ]"
}

testCache() {
  local out="$(build test/app 2>&1)"
  assertContains 'uses the local images' "$out" "Using local image"
  assertNotContains 'no builds' "$out" "Prepare requires image"
  assertEquals 'containers removed' "" "$(isSkipping || buildah containers -q)"
}

# Load shUnit2.
. "$ROOT_DIR/tests/integration/shunit2"/shunit2
