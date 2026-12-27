#!/bin/bash

testsourcedir=$(dirname "${BASH_SOURCE[0]}")
source ${testsourcedir}/_common.sh

oneTimeSetUp() {
  export tmpdir="$(mktemp -d)"
}

oneTimeTearDown() {
  rm -rf "$tmpdir"
}

testBuild() {
  mkdir $tmpdir/testbuild
  cp -r "$ROOT_DIR/tests/fixtures/unpack" $tmpdir/tree

  for v in 1.9 1.10 ; do
    mkdir -p $tmpdir/foo-$v/etc
    echo "$v" > $tmpdir/foo-$v/etc/foo
    ln -s foo $tmpdir/foo-$v/etc/link
    $ANISE_BUILD pack test/foo@$v --source $tmpdir/foo-$v \
      --destination $tmpdir/testbuild > ${OUTPUT}
    packst=$?
    assertEquals "packs $v successfully" "$packst" "0"
  done
}

testRepo() {
  $ANISE_BUILD tree genidx --only-upper-level -t $tmpdir/tree > ${OUTPUT}
  genidx=$?
  assertEquals 'genidx successfully' "$genidx" "0"

  $ANISE_BUILD create-repo --tree $tmpdir/tree \
  --output $tmpdir/testbuild \
  --packages $tmpdir/testbuild \
  --name "test" \
  --descr "Test Repo" \
  --urls $tmpdir/testrootfs \
  --type disk > ${OUTPUT}
  createst=$?
  assertEquals 'create repo successfully' "$createst" "0"
}

testConfig() {
  mkdir $tmpdir/testrootfs
  cat <<EOF > $tmpdir/anise.yaml
system:
  rootfs: $tmpdir/testrootfs
  database_path: "/var/db/anise"
  database_engine: "boltdb"
  tmpdir_base: "$tmpdir/tmp"
config_from_host: true
repos_confdir:
  - "$tmpdir/repos.conf.d"
repositories:
   - name: "main"
     type: "disk"
     enable: true
     cached: true
     urls:
       - "$tmpdir/testbuild"
EOF
  $ANISE config --config $tmpdir/anise.yaml > ${OUTPUT}
  res=$?
  assertEquals 'config test successfully' "$res" "0"
}

testUnpack() {
  # The last version is used and the directory is created.
  $ANISE unpack --sync-repos --config $tmpdir/anise.yaml test/foo $tmpdir/out/last > ${OUTPUT}
  unpackst=$?
  assertEquals 'unpack successfully' "$unpackst" "0"
  assertEquals 'last version extracted' "1.10" "$(cat $tmpdir/out/last/etc/foo)"
  assertEquals 'link extracted' "foo" "$(readlink $tmpdir/out/last/etc/link)"
  assertFalse 'finalizer not executed' "[ -e '$tmpdir/out/last/finalizer' ]"

  assertEquals 'rootfs without the files of the package' "" \
    "$(ls -A $tmpdir/testrootfs | grep -v '^var$')"
  installed=$($ANISE --config $tmpdir/anise.yaml search --installed .)
  assertNotContains 'package not installed' "$installed" 'test/foo'
}

testUnpackVersion() {
  # Test also relative path and overwrite of the existing files.
  mkdir -p $tmpdir/out/old/etc
  echo "existing" > $tmpdir/out/old/etc/foo
  pushd $tmpdir/out > /dev/null
  $ANISE unpack --config $tmpdir/anise.yaml test/foo@1.9 old > ${OUTPUT}
  unpackst=$?
  popd > /dev/null
  assertEquals 'unpack successfully' "$unpackst" "0"
  assertEquals 'selected version extracted' "1.9" "$(cat $tmpdir/out/old/etc/foo)"
  assertEquals 'no protected files' "foo link" "$(ls -A $tmpdir/out/old/etc | xargs)"
}

testUnpackErrors() {
  $ANISE unpack --config $tmpdir/anise.yaml test/notexist $tmpdir/out/none > /dev/null 2>&1
  unpackst=$?
  assertNotEquals 'missing package reported' "$unpackst" "0"
  assertFalse 'directory not created' "[ -e '$tmpdir/out/none' ]"

  $ANISE unpack --config $tmpdir/anise.yaml test/foo / > /dev/null 2>&1
  unpackst=$?
  assertNotEquals 'directory / refused' "$unpackst" "0"
}

# Load shUnit2.
. "$ROOT_DIR/tests/integration/shunit2"/shunit2
