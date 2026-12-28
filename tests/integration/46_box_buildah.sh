#!/bin/bash

testsourcedir=$(dirname "${BASH_SOURCE[0]}")
source ${testsourcedir}/_common.sh

export FIXTURE="$ROOT_DIR/tests/fixtures/box_native"

oneTimeSetUp() {
  export tmpdir="$(mktemp -d)"
  if [ "$(id -u)" != "0" ] || ! command -v buildah > /dev/null ; then
    echo "Root and buildah are needed: tests skipped."
    export SKIP_TESTS=true
  fi

  # Use a dedicated storage to avoid changes to the containers of the host.
  cat <<EOF > $tmpdir/storage.conf
[storage]
driver = "vfs"
graphroot = "$tmpdir/storage"
runroot = "$tmpdir/run"
EOF
  export CONTAINERS_STORAGE_CONF="$tmpdir/storage.conf"
}

setUp() {
  # The skipping is disabled by shunit2 before every test.
  [ -n "$SKIP_TESTS" ] && startSkipping
  return 0
}

oneTimeTearDown() {
  rm -rf "$tmpdir"
}

# Read a field from the report created by the probe.
report() {
  sed -n "s/^$2=//p" $tmpdir/testrootfs/report-$1
}

boxExec() {
  $ANISE box exec --config $tmpdir/anise.yaml \
    --entrypoint /bin/probe "$@" > ${OUTPUT}
}

testBuild() {
  isSkipping && return
  mkdir -p $tmpdir/testbuild $tmpdir/testrootfs $tmpdir/base/bin $tmpdir/base/srv
  echo "data" > $tmpdir/base/srv/file
  CGO_ENABLED=0 go build -o $tmpdir/base/bin/probe "$FIXTURE/_probe/main.go"
  buildst=$?
  assertEquals 'builds probe successfully' "$buildst" "0"

  $ANISE_BUILD pack test/base@1.0 --source $tmpdir/base \
    --destination $tmpdir/testbuild > ${OUTPUT}
  packst=$?
  assertEquals 'packs successfully' "$packst" "0"

  cp -r "$FIXTURE/tree" $tmpdir/tree
  $ANISE_BUILD tree genidx --only-upper-level -t $tmpdir/tree > ${OUTPUT}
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
  isSkipping && return
  cat <<EOF > $tmpdir/anise.yaml
system:
  rootfs: $tmpdir/testrootfs
  database_path: "/var/db/anise"
  database_engine: "boltdb"
  tmpdir_base: "$tmpdir/tmp"
config_from_host: true
repos_confdir:
  - "$tmpdir/repos.conf.d"
box:
  backend: buildah
  buildah_opts:
    isolation: chroot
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

testInstall() {
  isSkipping && return
  $ANISE install --sync-repos -y --config $tmpdir/anise.yaml test/base > ${OUTPUT}
  installst=$?
  assertEquals 'install test successfully' "$installst" "0"
  assertContains 'finalizer in the box' "$(report finalizer env)" 'ANISE_CHROOT=1'
  assertEquals 'finalizer cwd' "/" "$(report finalizer cwd)"
  assertEquals 'finalizer changes the owner' "true" "$(report finalizer chown)"
}

testExec() {
  isSkipping && return
  mkdir $tmpdir/source
  echo "mounted" > $tmpdir/source/file

  echo "hello" | boxExec --stdin -e "FOO=a b" -m $tmpdir/source:/mnt/box -- exec "c d" --foo
  execst=$?
  assertEquals 'box exec successfully' "$execst" "0"
  assertEquals 'arguments' "exec|c d|--foo" "$(report exec args)"
  assertContains 'environment' "$(report exec env)" "FOO=a b"
  assertEquals 'stdin attached' "hello" "$(report exec stdin)"
  assertEquals 'directory mounted' "mounted" "$(report exec mount)"
  assertEquals '/proc available' "true" "$(report exec proc)"

  boxExec -- fail 2> /dev/null
  execst=$?
  assertNotEquals 'command failure reported' "$execst" "0"
}

# The remove of the container must not touch the rootfs.
testPreserveRootfs() {
  isSkipping && return
  assertEquals 'files of the rootfs preserved' "data" "$(cat $tmpdir/testrootfs/srv/file)"
  assertTrue 'probe preserved' "[ -x '$tmpdir/testrootfs/bin/probe' ]"
  assertEquals 'mounted directory preserved' "mounted" "$(cat $tmpdir/source/file)"
  assertEquals 'containers removed' "" "$(buildah containers -q)"
  assertFalse 'no mounts on the host' "grep -q '$tmpdir' /proc/self/mountinfo"
}

# Load shUnit2.
. "$ROOT_DIR/tests/integration/shunit2"/shunit2
