#!/bin/bash

testsourcedir=$(dirname "${BASH_SOURCE[0]}")
source ${testsourcedir}/_common.sh

TEST_PORT="${TEST_PORT:-9090}"

oneTimeSetUp() {
  export tmpdir="${TEST_TMPDIR:-$(mktemp -d)}"
}

oneTimeTearDown() {
    rm -rf "$tmpdir"
    kill '%1' || true
}

testBuild() {
  $ANISE_BUILD tree genidx --only-upper-level -t "$ROOT_DIR/tests/fixtures/buildableseed"
  genidx=$?
  assertEquals 'genidx successfully' "$genidx" "0"

  mkdir $tmpdir/testbuild
  $ANISE_BUILD build --tree "$ROOT_DIR/tests/fixtures/buildableseed" --destination $tmpdir/testbuild --compression zstd =test/c-1.0 > ${OUTPUT}
  buildst=$?
  assertEquals 'builds successfully' "$buildst" "0"
  assertTrue 'create package dep B' "[ -e '$tmpdir/testbuild/b-test-1.0.package.tar.zst' ]"
  assertTrue 'create package' "[ -e '$tmpdir/testbuild/c-test-1.0.package.tar.zst' ]"
  sum=$(sha256sum $tmpdir/testbuild/c-test-1.0.extra-metadata.json.zstd | cut -d' ' -f1)
  assertContains 'checksum of the extra metadata' \
    "$(grep -A 3 '^extra_metadata_checksums:' $tmpdir/testbuild/c-test-1.0.metadata.yaml)" "$sum"
}

testRepo() {
    $ANISE_BUILD create-repo --tree "$ROOT_DIR/tests/fixtures/buildableseed" \
    --output $tmpdir/testbuild \
    --packages $tmpdir/testbuild \
    --name "test" \
    --descr "Test Repo" \
    --urls $tmpdir/testrootfs \
    --tree-compression zstd \
    --tree-filename foo.tar \
    --type disk > ${OUTPUT}

    createst=$?
    assertEquals 'create repo successfully' "$createst" "0"

    $ANISE_BUILD serve-repo --dir $tmpdir/testbuild --port $TEST_PORT -d &
}

testConfig() {
    mkdir $tmpdir/testrootfs
    cat <<EOF > $tmpdir/anise.yaml
general:
  debug: true
system:
  rootfs: $tmpdir/testrootfs
  database_path: "/var/db/anise"
  database_engine: "boltdb"
config_from_host: true
repos_confdir:
  - "$tmpdir/etc/anise/repos.conf.d"
config_protect_confdir:
  - "$tmpdir/etc/anise/config.protect.d"
subsets_defdir:
  - "$tmpdir/etc/anise/subsets.conf.d"
repositories:
   - name: "main"
     type: "http"
     enable: true
     cached: true
     urls:
       - "http://127.0.0.1:$TEST_PORT"
EOF
    $ANISE config --config $tmpdir/anise.yaml
    res=$?
    assertEquals 'config test successfully' "$res" "0"
}

testInstall() {
    $ANISE install --sync-repos -y --config $tmpdir/anise.yaml test/c@1.0
    installst=$?
    assertEquals 'install test successfully' "$installst" "0"
    assertTrue 'package installed' "[ -e '$tmpdir/testrootfs/c' ]"
}

testCheckPackage() {
    extras=$tmpdir/testrootfs/var/db/anise/repos/main/extras
    out=$($ANISE security check-package --config $tmpdir/anise.yaml test/c 2>&1)
    assertEquals 'check package successfully' "$?" "0"
    assertTrue 'extra metadata downloaded' "[ -e '$extras/c-test-1.0.extra-metadata.json.zstd' ]"

    assertNotContains 'extra metadata verified' "$out" "without checksum"

    # The local file altered is replaced.
    echo "altered" >> $extras/c-test-1.0.extra-metadata.json.zstd
    out=$($ANISE security check-package --config $tmpdir/anise.yaml test/c 2>&1)
    assertContains 'local file refused' "$out" "Downloading it again"
    assertContains 'package verified' "$out" "Package ok"
    assertTrue 'local file replaced' \
      "cmp $tmpdir/testbuild/c-test-1.0.extra-metadata.json.zstd $extras/c-test-1.0.extra-metadata.json.zstd"

    # The file altered on the server is refused.
    cp $tmpdir/testbuild/c-test-1.0.extra-metadata.json.zstd $tmpdir/extra.bak
    echo "altered" >> $tmpdir/testbuild/c-test-1.0.extra-metadata.json.zstd
    out=$($ANISE security check-package --force --config $tmpdir/anise.yaml test/c 2>&1)
    assertContains 'altered file refused' "$out" "file integrity check failure"
    assertTrue 'altered file not stored' "[ ! -e '$extras/c-test-1.0.extra-metadata.json.zstd' ]"
    mv $tmpdir/extra.bak $tmpdir/testbuild/c-test-1.0.extra-metadata.json.zstd

    # Package of a repository without the checksums of the extra metadata.
    metadata=$tmpdir/testrootfs/var/db/anise/repos/main/treefs/test/c/1.0/metadata.json
    sed -i.bak 's/"extra_metadata_checksums"/"unknown"/' $metadata
    out=$($ANISE security check-package --config $tmpdir/anise.yaml test/c 2>&1)
    assertContains 'warning without checksum' "$out" "extra metadata without checksum"
    assertContains 'package checked without checksum' "$out" "Package ok"
    mv $metadata.bak $metadata
}

testReInstall() {
    output=$($ANISE install --sync-repos -y --config $tmpdir/anise.yaml  test/c@1.0)
    installst=$?
    assertEquals 'install test successfully' "$installst" "0"
    assertContains 'contains warning' "$output" 'No packages to install'
}

testUnInstall() {
    $ANISE uninstall -y --config $tmpdir/anise.yaml test/c@1.0
    installst=$?
    assertEquals 'uninstall test successfully' "$installst" "0"
    assertTrue 'package uninstalled' "[ ! -e '$tmpdir/testrootfs/c' ]"
}

testInstallAgain() {
    assertTrue 'package uninstalled' "[ ! -e '$tmpdir/testrootfs/c' ]"
    output=$($ANISE install --sync-repos -y --config $tmpdir/anise.yaml test/c@1.0)
    installst=$?
    assertEquals 'install test successfully' "$installst" "0"
    assertNotContains 'contains warning' "$output" 'No packages to install'
    assertTrue 'package installed' "[ -e '$tmpdir/testrootfs/c' ]"
    assertTrue 'package in cache' "[ -e '$tmpdir/testrootfs/var/db/anise/packages/c-test-1.0.package.tar.zst' ]"
}

testCleanup() {
    $ANISE cleanup --config $tmpdir/anise.yaml
    installst=$?
    assertEquals 'cleanup test successfully' "$installst" "0"
}

# Load shUnit2.
. "$ROOT_DIR/tests/integration/shunit2"/shunit2

