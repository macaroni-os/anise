#!/bin/bash

testsourcedir=$(dirname "${BASH_SOURCE[0]}")
source ${testsourcedir}/_common.sh

export FIXTURE="$ROOT_DIR/tests/fixtures/box_native"

# The user of the tests: the current user or the user that calls sudo.
if [ "$(id -u)" == "0" ] ; then
  RUSER="${SUDO_USER:-root}"
else
  RUSER="$(id -un)"
fi
RUID="$(id -u $RUSER)"
RGID="$(id -g $RUSER)"

# Print why the rootless mode isn't usable.
missingRequirements() {
  if [ "$RUID" == "0" ] ; then
    echo "a normal user is needed (SUDO_USER)"
  elif ! grep -qsE "^($RUSER|$RUID):" /etc/subuid ||
    ! grep -qsE "^($RUSER|$RUID):" /etc/subgid ; then
    echo "no subordinate ids for the user $RUSER"
  elif ! command -v newuidmap newgidmap > /dev/null ; then
    echo "newuidmap/newgidmap not available"
  elif [ "$(cat /proc/sys/kernel/apparmor_restrict_unprivileged_userns 2>/dev/null)" == "1" ] ; then
    echo "user namespaces restricted by AppArmor"
  fi
}

oneTimeSetUp() {
  export tmpdir="$(mktemp -d)"
  local reason="$(missingRequirements)"
  if [ -n "$reason" ] ; then
    echo "Rootless mode not usable, $reason: tests skipped."
    export SKIP_TESTS=true
    return 0
  fi
  mkdir $tmpdir/tmp
  chown $RUID:$RGID $tmpdir $tmpdir/tmp
}

setUp() {
  # The skipping is disabled by shunit2 before every test.
  [ -n "$SKIP_TESTS" ] && startSkipping
  return 0
}

oneTimeTearDown() {
  [ -d "$tmpdir" ] || return 0
  # The files of the rootfs are owned by the subordinate ids.
  if [ -d "$tmpdir/testrootfs" ] ; then
    asUser $ANISE unshare rm -rf $tmpdir/testrootfs
  fi
  rm -rf "$tmpdir"
}

asUser() {
  if [ "$(id -u)" == "0" ] ; then
    setpriv --reuid $RUID --regid $RGID --clear-groups \
      env HOME=$tmpdir TMPDIR=$tmpdir/tmp "$@"
  else
    env TMPDIR=$tmpdir/tmp "$@"
  fi
}

report() {
  asUser $ANISE unshare sed -n "s/^$2=//p" $tmpdir/testrootfs/report-$1
}

# Owner of the file inside the namespace.
owner() {
  asUser $ANISE unshare stat -c '%u:%g %a' $tmpdir/testrootfs/$1
}

testBuild() {
  isSkipping && return
  mkdir -p $tmpdir/testbuild $tmpdir/base/bin $tmpdir/base/srv $tmpdir/dev/dev

  CGO_ENABLED=0 go build -o $tmpdir/base/bin/probe "$FIXTURE/_probe/main.go"
  buildst=$?
  assertEquals 'builds probe successfully' "$buildst" "0"

  echo "data" > $tmpdir/base/srv/file
  chmod 640 $tmpdir/base/srv/file
  touch $tmpdir/dev/dev/foo $tmpdir/dev/bar
  chown -R $RUID:$RGID $tmpdir/base $tmpdir/dev $tmpdir/testbuild

  # Use the namespace also to create a package with different owners.
  asUser $ANISE unshare chown 250:250 $tmpdir/base/srv/file
  for p in base dev ; do
    asUser $ANISE unshare $(command -v $ANISE_BUILD) pack test/$p@1.0 \
      --source $tmpdir/$p --destination $tmpdir/testbuild > ${OUTPUT}
    packst=$?
    assertEquals "packs $p successfully" "$packst" "0"
  done
  asUser $ANISE unshare rm -rf $tmpdir/base $tmpdir/dev

  cp -r "$FIXTURE/tree" $tmpdir/tree
  chown -R $RUID:$RGID $tmpdir/tree
  asUser $ANISE_BUILD tree genidx --only-upper-level -t $tmpdir/tree > ${OUTPUT}
  genidx=$?
  assertEquals 'genidx successfully' "$genidx" "0"

  asUser $ANISE_BUILD create-repo --tree $tmpdir/tree \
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
  isSkipping && return
  asUser mkdir $tmpdir/testrootfs
  # Without the backend option the rootless mode uses the native backend.
  cat <<EOF > $tmpdir/anise.yaml
system:
  rootfs: $tmpdir/testrootfs
  database_path: "/var/db/anise"
  database_engine: "boltdb"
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
  asUser $ANISE config --rootless --config $tmpdir/anise.yaml > ${OUTPUT}
  res=$?
  assertEquals 'config test successfully' "$res" "0"
}

testInstall() {
  isSkipping && return
  out=$(asUser $ANISE install --rootless --sync-repos -y \
    --config $tmpdir/anise.yaml test/dev 2>&1)
  installst=$?
  assertEquals 'install test successfully' "$installst" "0"

  assertEquals 'owner in the namespace' "250:250 640" "$(owner srv/file)"
  assertEquals 'files of root owned by the user' "$RUID" "$(stat -c '%u' $tmpdir/testrootfs/bin/probe)"
  assertNotEquals 'subordinate id on the host' "250" "$(stat -c '%u' $tmpdir/testrootfs/srv/file)"

  assertContains 'warning about /dev' "$out" 'the files under /dev are ignored'
  assertFalse 'files under /dev ignored' "[ -e '$tmpdir/testrootfs/dev/foo' ]"
  assertTrue 'other files installed' "[ -e '$tmpdir/testrootfs/bar' ]"

  assertContains 'finalizer in the chroot' "$(report finalizer env)" 'ANISE_CHROOT=1'
  assertEquals 'finalizer is root' "0" "$(report finalizer uid)"
  assertEquals 'finalizer changes the owner' "true" "$(report finalizer chown)"

  installed=$(asUser $ANISE --rootless --config $tmpdir/anise.yaml search --installed .)
  assertContains 'contains test/dev-1.0' "$installed" 'test/dev-1.0'
}

testExec() {
  isSkipping && return
  # Test also the environment variable
  asUser env ANISE_ROOTLESS=true $ANISE box exec --config $tmpdir/anise.yaml \
    --entrypoint /bin/probe -- exec "a b" > ${OUTPUT}
  execst=$?
  assertEquals 'box exec successfully' "$execst" "0"
  assertEquals 'arguments' "exec|a b" "$(report exec args)"
  assertEquals '/proc available' "true" "$(report exec proc)"

  asUser $ANISE box exec --backend native --config $tmpdir/anise.yaml \
    --entrypoint /bin/probe -- normal > /dev/null 2>&1
  execst=$?
  assertNotEquals 'native box refused without rootless' "$execst" "0"
}

testUnshare() {
  isSkipping && return
  assertEquals 'root in the namespace' "0" "$(asUser $ANISE unshare id -u)"
  asUser $ANISE unshare sh -c 'exit 7'
  assertEquals 'exit code' "7" "$?"
}

testRefuseHostRootfs() {
  isSkipping && return
  out=$(asUser $ANISE install --rootless -y --config $tmpdir/anise.yaml \
    --system-target / test/base 2>&1)
  installst=$?
  assertNotEquals 'rootfs / refused' "$installst" "0"
  assertContains 'error message' "$out" 'requires a rootfs different from /'
}

testUninstall() {
  isSkipping && return
  asUser $ANISE uninstall --rootless -y --config $tmpdir/anise.yaml test/dev > ${OUTPUT}
  uninstallst=$?
  assertEquals 'uninstall test successfully' "$uninstallst" "0"
  assertFalse 'package removed' "[ -e '$tmpdir/testrootfs/bar' ]"
}

# Load shUnit2.
. "$ROOT_DIR/tests/integration/shunit2"/shunit2
