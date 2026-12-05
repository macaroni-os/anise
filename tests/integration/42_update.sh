#!/bin/bash

testsourcedir=$(dirname "${BASH_SOURCE[0]}")
source ${testsourcedir}/_common.sh

oneTimeSetUp() {
  export tmpdir="$(mktemp -d)"
  # Copy the tree to avoid writing the index in the fixtures.
  cp -a "$ROOT_DIR/tests/fixtures/update" "$tmpdir/tree"
  export tree="$tmpdir/tree"
}

oneTimeTearDown() {
  rm -rf "$tmpdir"
}

testBuild() {
  $ANISE_BUILD tree genidx --only-upper-level -t "$tree"
  genidx=$?
  assertEquals 'genidx successfully' "$genidx" "0"

  mkdir $tmpdir/testbuild
  $ANISE_BUILD build -t "$tree" --all --destination $tmpdir/testbuild --compression gzip
  buildst=$?
  assertEquals 'builds successfully' "$buildst" "0"
  assertTrue 'create package anise 1.1' "[ -e '$tmpdir/testbuild/anise-app-admin-1.1.package.tar.gz' ]"
  assertTrue 'create package other 1.1' "[ -e '$tmpdir/testbuild/other-test-1.1.package.tar.gz' ]"
}

testRepo() {
  $ANISE_BUILD create-repo -t "$tree" \
    --output $tmpdir/testbuild \
    --packages $tmpdir/testbuild \
    --name "test" \
    --descr "Test Repo" \
    --urls $tmpdir/testrootfs \
    --type disk
  createst=$?
  assertEquals 'create repo successfully' "$createst" "0"
}

testConfig() {
  mkdir $tmpdir/testrootfs
  cat <<EOC > $tmpdir/anise.yaml
general:
  debug: true
system:
  rootfs: $tmpdir/testrootfs
  database_path: "/var/db/anise"
  database_engine: "boltdb"
config_from_host: true
repositories:
   - name: "main"
     type: "disk"
     enable: true
     cached: true
     urls:
       - "$tmpdir/testbuild"
EOC
  $ANISE config --config $tmpdir/anise.yaml
  res=$?
  assertEquals 'config test successfully' "$res" "0"
}

testInstall() {
  $ANISE install --sync-repos -y --config $tmpdir/anise.yaml \
    app-admin/anise@1.0 test/other@1.0
  installst=$?
  assertEquals 'install test successfully' "$installst" "0"
  assertEquals 'anise 1.0 installed' "anise-1.0" "$(cat $tmpdir/testrootfs/usr/bin/anise)"
  assertEquals 'other 1.0 installed' "other-1.0" "$(cat $tmpdir/testrootfs/other)"
}

testUpdatePretend() {
  $ANISE update --pretend --color=false --config $tmpdir/anise.yaml > $tmpdir/pretend.log
  updatest=$?
  assertEquals 'update pretend successfully' "$updatest" "0"
  assertTrue 'pretend shows anise' "grep -q '\[U\] app-admin/anise' $tmpdir/pretend.log"
  assertTrue 'pretend without other' "! grep -q '\[U\] test/other' $tmpdir/pretend.log"
  assertEquals 'anise 1.0 still installed' "anise-1.0" "$(cat $tmpdir/testrootfs/usr/bin/anise)"
}

testUpdate() {
  $ANISE update -y --config $tmpdir/anise.yaml
  updatest=$?
  assertEquals 'update successfully' "$updatest" "0"
  assertEquals 'anise 1.1 installed' "anise-1.1" "$(cat $tmpdir/testrootfs/usr/bin/anise)"
  assertEquals 'other 1.0 not updated' "other-1.0" "$(cat $tmpdir/testrootfs/other)"
}

testUpdateNoNewRelease() {
  $ANISE update -y --color=false --config $tmpdir/anise.yaml > $tmpdir/update2.log
  updatest=$?
  assertEquals 'update without new release successfully' "$updatest" "0"
  assertTrue 'no new release' "grep -q 'No new release available for app-admin/anise' $tmpdir/update2.log"
  assertEquals 'other 1.0 not updated' "other-1.0" "$(cat $tmpdir/testrootfs/other)"
}

testUpgradeOther() {
  $ANISE upgrade -y --config $tmpdir/anise.yaml
  upgradest=$?
  assertEquals 'upgrade successfully' "$upgradest" "0"
  assertEquals 'other 1.1 installed' "other-1.1" "$(cat $tmpdir/testrootfs/other)"
}

# Load shUnit2.
. "$ROOT_DIR/tests/integration/shunit2"/shunit2
