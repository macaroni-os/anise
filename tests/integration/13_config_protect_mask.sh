#!/bin/bash

testsourcedir=$(dirname "${BASH_SOURCE[0]}")
source ${testsourcedir}/_common.sh

oneTimeSetUp() {
  export tmpdir="${TEST_TMPDIR:-$(mktemp -d)}"
}

oneTimeTearDown() {
  if [ -z "${SKIP_CLEAN}" ] ; then
    rm -rf "$tmpdir"
  fi
}

testBuild() {
  $ANISE_BUILD tree genidx --only-upper-level -t "$ROOT_DIR/tests/fixtures/config_protect_mask"
  genidx=$?
  assertEquals 'genidx successfully' "$genidx" "0"


  mkdir $tmpdir/testbuild
  $ANISE_BUILD build --tree "$ROOT_DIR/tests/fixtures/config_protect_mask" --destination $tmpdir/testbuild --compression gzip test/a
  buildst=$?
  assertEquals 'builds successfully' "$buildst" "0"
  assertTrue 'create package' "[ -e '$tmpdir/testbuild/a-test-1.0.package.tar.gz' ]"
}

testRepo() {
  assertTrue 'no repository' "[ ! -e '$tmpdir/testbuild/repository.yaml' ]"
  $ANISE_BUILD create-repo --tree "$ROOT_DIR/tests/fixtures/config_protect_mask" \
  --output $tmpdir/testbuild \
  --packages $tmpdir/testbuild \
  --name "test" \
  --descr "Test Repo" \
  --urls $tmpdir/testrootfs \
  --type disk > ${OUTPUT}

  createst=$?
  assertEquals 'create repo successfully' "$createst" "0"
  assertTrue 'create repository' "[ -e '$tmpdir/testbuild/repository.yaml' ]"
}

testConfig() {
    mkdir $tmpdir/testrootfs

    mkdir $tmpdir/config.protect.d

    cat <<EOF > $tmpdir/config.protect.d/conf1.yml
name: "protect1"
dirs:
- /etc/
EOF

    # File with only the excludes
    cat <<EOF > $tmpdir/config.protect.d/conf2.yml
name: "mask1"
excludes:
- /etc/a/excluded
EOF

    cat <<EOF > $tmpdir/anise.yaml
general:
  debug: true
system:
  rootfs: $tmpdir/testrootfs
  database_path: "/var/db/anise"
  database_engine: "boltdb"
config_protect_confdir:
    - $tmpdir/config.protect.d
config_from_host: true
repositories:
   - name: "main"
     type: "disk"
     enable: true
     cached: true
     urls:
       - "$tmpdir/testbuild"
EOF
    $ANISE config --config $tmpdir/anise.yaml
    res=$?
    assertEquals 'config test successfully' "$res" "0"
}

testInstall() {
    # Simulate previous installation
    for f in etc/a/conf etc/a/masked/conf etc/a/excluded/conf opt/etc/conf opt/etc/masked.conf ; do
      mkdir -p $(dirname $tmpdir/testrootfs/$f)
      echo "fakeconf" > $tmpdir/testrootfs/$f
    done

    $ANISE install --sync-repos -y --config $tmpdir/anise.yaml test/a
    installst=$?
    assertEquals 'install test successfully' "$installst" "0"
    assertTrue 'package A installed' "[ -e '$tmpdir/testrootfs/c' ]"

    # Protected files
    for f in etc/a opt/etc ; do
      assertEquals "$f/conf preserved" "fakeconf" "$(cat $tmpdir/testrootfs/$f/conf)"
      assertTrue "$f/conf config protect created" "[ -e '$tmpdir/testrootfs/$f/._cfg0001_conf' ]"
    done

    # Masked files
    for f in etc/a/masked/conf etc/a/excluded/conf opt/etc/masked.conf ; do
      assertEquals "$f overwritten" "config" "$(cat $tmpdir/testrootfs/$f)"
    done
    assertEquals 'only two config protect files' "2" \
      "$(find $tmpdir/testrootfs/etc $tmpdir/testrootfs/opt -name '._cfg*' | wc -l)"
}

testUnInstall() {
    $ANISE uninstall -y --keep-protected-files --config $tmpdir/anise.yaml test/a
    installst=$?
    assertEquals 'uninstall test successfully' "$installst" "0"
    assertTrue 'package uninstalled' "[ ! -e '$tmpdir/testrootfs/c' ]"

    for f in etc/a/conf opt/etc/conf ; do
      assertTrue "$f maintained" "[ -e '$tmpdir/testrootfs/$f' ]"
    done
    for f in etc/a/masked/conf etc/a/excluded/conf opt/etc/masked.conf ; do
      assertTrue "$f removed" "[ ! -e '$tmpdir/testrootfs/$f' ]"
    done
}

testCleanup() {
    $ANISE cleanup --config $tmpdir/anise.yaml
    installst=$?
    assertEquals 'install test successfully' "$installst" "0"
    assertTrue 'package installed' "[ ! -e '$tmpdir/testrootfs/var/db/anise/packages/a-test-1.0.package.tar.gz' ]"
}

# Load shUnit2.
. "$ROOT_DIR/tests/integration/shunit2"/shunit2

