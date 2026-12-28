#!/bin/bash

testsourcedir=$(dirname "${BASH_SOURCE[0]}")
source ${testsourcedir}/_common.sh

export FIXTURE="$ROOT_DIR/tests/fixtures/box_native"

oneTimeSetUp() {
  export tmpdir="$(mktemp -d)"
  if [ "$(id -u)" != "0" ] ; then
    echo "Root is needed: tests skipped."
    export SKIP_TESTS=true
  fi
}

setUp() {
  # The skipping is disabled by shunit2 before every test.
  [ -n "$SKIP_TESTS" ] && startSkipping
  return 0
}

oneTimeTearDown() {
  rm -rf "$tmpdir"
}

buildProbe() {
  CGO_ENABLED=0 GOARCH=$1 go build -o $2 "$FIXTURE/_probe/main.go"
}

# Read a field from the report created by the probe.
report() {
  sed -n "s/^$2=//p" $tmpdir/testrootfs/report-$1
}

boxExec() {
  $ANISE box exec --config $tmpdir/anise.yaml --backend native \
    --entrypoint /bin/probe "$@" > ${OUTPUT}
}

testBuild() {
  isSkipping && return
  mkdir -p $tmpdir/testbuild $tmpdir/base/bin $tmpdir/base/srv

  buildProbe "$(go env GOARCH)" $tmpdir/base/bin/probe
  buildst=$?
  assertEquals 'builds probe successfully' "$buildst" "0"

  echo "data" > $tmpdir/base/srv/file
  chown 250:250 $tmpdir/base/srv/file
  chmod 640 $tmpdir/base/srv/file

  $ANISE_BUILD pack test/base@1.0 --source $tmpdir/base \
    --destination $tmpdir/testbuild > ${OUTPUT}
  packst=$?
  assertEquals 'packs successfully' "$packst" "0"
  assertTrue 'create package' "[ -e '$tmpdir/testbuild/base-test-1.0.package.tar.gz' ]"
}

testRepo() {
  isSkipping && return
  cp -r "$FIXTURE/tree" $tmpdir/tree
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
  assertTrue 'create repository' "[ -e '$tmpdir/testbuild/repository.yaml' ]"
}

testConfig() {
  isSkipping && return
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
box:
  backend: native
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
  assertEquals 'owner and mode' "250:250 640" "$(stat -c '%u:%g %a' $tmpdir/testrootfs/srv/file)"

  assertTrue 'finalizer runs' "[ -e '$tmpdir/testrootfs/report-finalizer' ]"
  assertContains 'finalizer in the chroot' "$(report finalizer env)" 'ANISE_CHROOT=1'
  assertEquals 'finalizer cwd' "/" "$(report finalizer cwd)"
  assertEquals 'finalizer is root' "0" "$(report finalizer uid)"
  assertEquals 'finalizer changes the owner' "true" "$(report finalizer chown)"
}

testExec() {
  isSkipping && return
  mkdir -p $tmpdir/testrootfs/etc
  # The rootfs is retrieved by the configuration.
  boxExec -e "FOO=a b" -- exec "c d" --foo
  execst=$?
  assertEquals 'box exec successfully' "$execst" "0"
  assertEquals 'arguments' "exec|c d|--foo" "$(report exec args)"
  assertEquals 'environment' "FOO=a b|ANISE_CHROOT=1" "$(report exec env)"
  assertEquals '/proc available' "true" "$(report exec proc)"
  assertEquals '/sys available' "true" "$(report exec sys)"
  assertEquals '/dev available' "true" "$(report exec dev)"
  assertTrue 'resolv.conf updated' "cmp -s /etc/resolv.conf $tmpdir/testrootfs/etc/resolv.conf"

  echo "hello" | boxExec --stdin -- stdin
  assertEquals 'stdin attached' "hello" "$(report stdin stdin)"

  boxExec -- fail 2> /dev/null
  execst=$?
  assertNotEquals 'command failure reported' "$execst" "0"
}

testMount() {
  isSkipping && return
  mkdir $tmpdir/source $tmpdir/outside
  echo "mounted" > $tmpdir/source/file

  boxExec -m $tmpdir/source:/mnt/box -- mount
  assertEquals 'directory mounted' "mounted" "$(report mount mount)"
  assertEquals 'mount not visible on the host' "" "$(ls -A $tmpdir/testrootfs/mnt/box)"
  assertEquals '/proc not visible on the host' "" "$(ls -A $tmpdir/testrootfs/proc)"
  assertFalse 'no mounts on the host' "grep -q '$tmpdir' /proc/self/mountinfo"

  # The links of the rootfs must not be followed on the host.
  rm -r $tmpdir/testrootfs/mnt
  ln -s $tmpdir/outside $tmpdir/testrootfs/mnt
  boxExec -m $tmpdir/source:/mnt/box -- link
  assertEquals 'mounted through the link' "mounted" "$(report link mount)"
  assertEquals 'host directory untouched' "" "$(ls -A $tmpdir/outside)"
  rm $tmpdir/testrootfs/mnt

  boxExec -m /not/existing:/mnt/box -- missing 2> /dev/null
  execst=$?
  assertNotEquals 'missing source reported' "$execst" "0"
  assertFalse 'command not executed' "[ -e '$tmpdir/testrootfs/report-missing' ]"
}

testConfigMounts() {
  isSkipping && return
  mkdir $tmpdir/source2 $tmpdir/shared
  echo "config" > $tmpdir/source2/file
  sed "s#^  backend: native#&\n  native_opts:\n    mounts:\n      - $tmpdir/source2:/mnt/box\n      - $tmpdir/shared:/report-shared#" \
    $tmpdir/anise.yaml > $tmpdir/mounts.yaml

  boxExec --config $tmpdir/mounts.yaml -- config-mount
  assertEquals 'mount of the config' "config" "$(report config-mount mount)"

  # The option -m is added to the mounts of the config and it has priority.
  boxExec --config $tmpdir/mounts.yaml -m $tmpdir/source:/mnt/box -- shared/both
  assertTrue 'other mounts of the config available' "[ -e '$tmpdir/shared/both' ]"
  assertEquals 'mount of the option' "mounted" "$(sed -n 's/^mount=//p' $tmpdir/shared/both)"
}

testNobind() {
  isSkipping && return
  sed 's/^  backend: native/&\n  native_opts:\n    nobind: true/' \
    $tmpdir/anise.yaml > $tmpdir/nobind.yaml

  boxExec --config $tmpdir/nobind.yaml -- nobind
  assertEquals '/proc not available' "false" "$(report nobind proc)"

  boxExec --config $tmpdir/nobind.yaml -m $tmpdir/source:/mnt/box -- nobind-mount 2> /dev/null
  execst=$?
  assertNotEquals 'nobind with mounts refused' "$execst" "0"
}

testInvalidOptions() {
  isSkipping && return
  boxExec --backend foo -- invalid 2> /dev/null
  execst=$?
  assertNotEquals 'invalid backend refused' "$execst" "0"

  boxExec --rootfs / -- invalid 2> /dev/null
  execst=$?
  assertNotEquals 'rootfs / refused' "$execst" "0"
}

testForeignArch() {
  isSkipping && return
  local arch=arm64 qemu=qemu-aarch64
  if [ "$(go env GOARCH)" == "arm64" ] ; then
    arch=riscv64 qemu=qemu-riscv64
  fi
  # The handler of the user namespaces is available from the kernel 6.7.
  if ! command -v $qemu $qemu-static > /dev/null ||
    [ "$(printf '6.7\n%s\n' $(uname -r) | sort -V | head -n 1)" != "6.7" ] ; then
    echo "$qemu or kernel >= 6.7 not available: test skipped."
    return
  fi

  local handlers="$(ls -A /proc/sys/fs/binfmt_misc)"
  mv $tmpdir/testrootfs/bin/probe $tmpdir/probe.native
  buildProbe $arch $tmpdir/testrootfs/bin/probe
  boxExec -- foreign
  assertEquals 'foreign architecture' "$arch" "$(report foreign arch)"
  assertEquals 'foreign changes the owner' "true" "$(report foreign chown)"
  assertEquals 'host handlers untouched' "$handlers" "$(ls -A /proc/sys/fs/binfmt_misc)"
  mv $tmpdir/probe.native $tmpdir/testrootfs/bin/probe
}

testCleanup() {
  isSkipping && return
  $ANISE cleanup --config $tmpdir/anise.yaml > ${OUTPUT}
  cleanst=$?
  assertEquals 'cleanup test successfully' "$cleanst" "0"
}

# Load shUnit2.
. "$ROOT_DIR/tests/integration/shunit2"/shunit2
