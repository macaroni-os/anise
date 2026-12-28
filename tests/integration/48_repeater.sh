#!/bin/bash

testsourcedir=$(dirname "${BASH_SOURCE[0]}")
source ${testsourcedir}/_common.sh

REPEATER=${REPEATER:-anise-repeater}
LOADER=${LOADER:-anise-repeaters-loader}

freePort() {
  python3 -c 'import socket; s = socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1])'
}

waitPort() {
  for i in $(seq 50) ; do
    (exec 3<>/dev/tcp/127.0.0.1/$1) 2>/dev/null && return 0
    sleep 0.1
  done
  return 1
}

oneTimeSetUp() {
  export tmpdir="$(mktemp -d)"
  origin_port=$(freePort)
  repeater_port=$(freePort)
}

stopRepeater() {
  [ -n "$repeater_pid" ] && kill $repeater_pid && wait $repeater_pid 2>/dev/null
  repeater_pid=""
}

startRepeater() {
  $REPEATER serve --config $tmpdir/repeater.yaml > $tmpdir/repeater.log 2>&1 &
  repeater_pid=$!
  waitPort $repeater_port
}

oneTimeTearDown() {
  [ -n "$tmpdir" ] || return 0
  stopRepeater
  [ -n "$origin_pid" ] && kill $origin_pid && wait $origin_pid 2>/dev/null
  rm -rf "$tmpdir"
  tmpdir=""
}

# Requests of the packages received by the repository.
originRequests() {
  grep -c 'GET /.*package.tar' $tmpdir/origin.log
}

testRepo() {
  mkdir $tmpdir/testbuild
  mkdir -p $tmpdir/tree/foo $tmpdir/foo/etc
  echo "1.10" > $tmpdir/foo/etc/foo
  echo "image: scratch" > $tmpdir/tree/foo/build.yaml
  cat <<EOF > $tmpdir/tree/foo/definition.yaml
category: "test"
name: "foo"
version: "1.10"
EOF
  $ANISE_BUILD pack test/foo@1.10 --source $tmpdir/foo \
    --destination $tmpdir/testbuild > ${OUTPUT}
  assertEquals "packs successfully" "$?" "0"
  $ANISE_BUILD tree genidx --only-upper-level -t $tmpdir/tree > ${OUTPUT}
  $ANISE_BUILD create-repo --tree $tmpdir/tree --output $tmpdir/testbuild \
    --packages $tmpdir/testbuild --name "test" --descr "Test Repo" \
    --urls http://127.0.0.1:$origin_port --type http > ${OUTPUT}
  assertEquals 'create repo successfully' "$?" "0"

  python3 -u -m http.server --bind 127.0.0.1 --directory $tmpdir/testbuild \
    $origin_port > $tmpdir/origin.log 2>&1 &
  origin_pid=$!
  waitPort $origin_port
  assertEquals 'repository available' "$?" "0"
}

writeRepeaterConfig() {
  cat <<EOF > $tmpdir/repeater.yaml
listen: "127.0.0.1:$repeater_port"
cache_dir: "$tmpdir/cache-$1"
mode: "$1"
tls:
  cert: "$tmpdir/repeater.crt"
  key: "$tmpdir/repeater.key"
repositories:
  - name: "main"
    upstreams:
      - "http://127.0.0.1:$origin_port"
    ttl: "1h"
EOF
}

# $1: name of the rootfs, $2: fingerprint
writeConfig() {
  mkdir $tmpdir/$1
  cat <<EOF > $tmpdir/$1.yaml
system:
  rootfs: $tmpdir/$1
  database_path: "/var/db/anise"
  database_engine: "boltdb"
  tmpdir_base: "$tmpdir/tmp"
config_from_host: true
repos_confdir:
  - "$tmpdir/repos.conf.d"
repeaters:
  - name: "local"
    enable: true
    url: "https://127.0.0.1:$repeater_port"
    repositories:
      - "main"
    tls:
      fingerprint: "$2"
repositories:
   - name: "main"
     type: "http"
     enable: true
     cached: true
     urls:
       - "http://127.0.0.1:$origin_port"
EOF
}

testActive() {
  fingerprint=$($REPEATER gencert --host 127.0.0.1 \
    --cert $tmpdir/repeater.crt --key $tmpdir/repeater.key)
  assertEquals 'certificate created' "$?" "0"
  assertEquals 'same fingerprint' "$fingerprint" "$($REPEATER fingerprint $tmpdir/repeater.crt)"

  writeRepeaterConfig active
  startRepeater
  assertEquals 'repeater available' "$?" "0"

  for i in 1 2 ; do
    writeConfig root$i $fingerprint
    $ANISE install --sync-repos -y --config $tmpdir/root$i.yaml test/foo@1.10 > ${OUTPUT}
    assertEquals "install $i" "$?" "0"
    assertEquals "package $i" "1.10" "$(cat $tmpdir/root$i/etc/foo)"
  done
  assertEquals 'package requested one time' "1" "$(originRequests)"
  assertContains 'cache used' "$(cat $tmpdir/repeater.log)" "package.tar.gz\": 200 HIT"
}

# Another server on the same address.
testManInTheMiddle() {
  stopRepeater
  mkdir $tmpdir/evil
  $REPEATER gencert --host 127.0.0.1 --cert $tmpdir/evil/r.crt \
    --key $tmpdir/evil/r.key > /dev/null
  sed -i "s#$tmpdir/repeater\.#$tmpdir/evil/r.#" $tmpdir/repeater.yaml
  startRepeater

  writeConfig root3 $fingerprint
  local out="$($ANISE install --sync-repos -y --config $tmpdir/root3.yaml test/foo@1.10 2>&1)"
  assertTrue 'installed from the repository' "[ -e '$tmpdir/root3/etc/foo' ]"
  assertContains 'repeater refused' "$out" "unexpected fingerprint"
  assertEquals 'package requested to the repository' "2" "$(originRequests)"
  stopRepeater
}

testPassive() {
  writeRepeaterConfig passive
  startRepeater

  # Command of the issue #12
  $ANISE search --config $tmpdir/root1.yaml --installed . | \
    $LOADER --config $tmpdir/root1.yaml --to local > $tmpdir/loader.log
  assertEquals 'loader' "$?" "0"
  assertContains 'package loaded' "$(cat $tmpdir/loader.log)" "package.tar.gz MISS"
  assertEquals 'package retrieved by the repeater' "3" "$(originRequests)"

  writeConfig root4 $fingerprint
  $ANISE install --sync-repos -y --config $tmpdir/root4.yaml test/foo@1.10 > ${OUTPUT}
  assertEquals 'install from the repeater' "$?" "0"
  assertEquals 'package loaded' "3" "$(originRequests)"

  # With the url instead of the name
  $LOADER --config $tmpdir/root4.yaml --to 127.0.0.1:$repeater_port \
    test/foo-1.10 > $tmpdir/loader.log
  assertEquals 'loader with url' "$?" "0"
  assertContains 'package available' "$(cat $tmpdir/loader.log)" "package.tar.gz HIT"

  # A file not loaded is retrieved from the repository. The repository isn't
  # configured in the repeater.
  stopRepeater
  rm -rf $tmpdir/cache-passive
  sed -i '/^repositories:/,$d' $tmpdir/repeater.yaml
  echo "use_client_upstream: true" >> $tmpdir/repeater.yaml
  startRepeater
  writeConfig root5 $fingerprint
  $ANISE install --sync-repos -y --config $tmpdir/root5.yaml test/foo@1.10 > ${OUTPUT}
  assertEquals 'install without the package loaded' "$?" "0"
  assertEquals 'package requested to the repository' "4" "$(originRequests)"
  assertContains 'package not in cache' "$(cat $tmpdir/repeater.log)" \
    "package.tar.gz\": 404 file not available in the cache"

  $LOADER --config $tmpdir/root4.yaml --to local test/foo-1.10 > $tmpdir/loader.log
  assertEquals 'loader of a repository not configured' "$?" "0"
  assertContains 'package loaded again' "$(cat $tmpdir/loader.log)" "package.tar.gz MISS"

  $LOADER --config $tmpdir/root4.yaml --to local test/missing-1.0 > ${OUTPUT}
  assertNotEquals 'missing package' "$?" "0"
}

testClean() {
  # The repeater without admin_tokens refuses the operations.
  $LOADER purge --config $tmpdir/root4.yaml --to local --token admin --all > ${OUTPUT}
  assertNotEquals 'purge disabled' "$?" "0"

  stopRepeater
  printf 'auth:\n  admin_tokens: ["admin"]\n' >> $tmpdir/repeater.yaml
  startRepeater
  $LOADER --config $tmpdir/root4.yaml --to local --metadata \
    < /dev/null > ${OUTPUT}
  assertEquals 'metadata loaded' "$?" "0"

  local repo=$tmpdir/cache-passive/repositories/main
  assertEquals 'cache of the repository' "1" "$(find $repo -name 'foo*.gz' | wc -l)"
  assertEquals 'metadata in cache' "1" "$(find $repo -name repository.yaml | wc -l)"

  $LOADER purge --config $tmpdir/root4.yaml --to local --token admin > ${OUTPUT}
  assertNotEquals 'purge without --all' "$?" "0"

  $LOADER flush-version --config $tmpdir/root4.yaml --to local \
    --token wrong main > ${OUTPUT}
  assertNotEquals 'wrong token' "$?" "0"

  # Only with the url, without the repeater of the config.
  $LOADER flush-version --to https://127.0.0.1:$repeater_port \
    --fingerprint $fingerprint --token admin main > ${OUTPUT}
  assertEquals 'flush' "$?" "0"
  assertEquals 'metadata removed' "0" "$(find $repo -name repository.yaml -o -name 'tree*' | wc -l)"
  assertEquals 'package maintained' "1" "$(find $repo -name 'foo*.gz' | wc -l)"

  ANISE_REPEATER_TOKEN=admin $LOADER purge --config $tmpdir/root4.yaml \
    --to local --all > ${OUTPUT}
  assertEquals 'purge' "$?" "0"
  assertEquals 'cache empty' "0" "$(find $tmpdir/cache-passive/repositories -type f | wc -l)"

  # Load again the package for the next test.
  $LOADER --config $tmpdir/root4.yaml --to local test/foo-1.10 > ${OUTPUT}
  assertEquals 'package loaded again' "$?" "0"
}

testRepositories() {
  requests=$(grep -c "GET" $tmpdir/repeater.log)

  # Repository not defined for the repeater.
  writeConfig rootother $fingerprint
  sed -i 's/- "main"$/- "other-*"/' $tmpdir/rootother.yaml
  out=$($ANISE install --sync-repos -y --config $tmpdir/rootother.yaml test/foo@1.10 2>&1)
  assertEquals 'install without repeater' "$?" "0"
  assertNotContains 'no warning' "$out" "ignored"

  # Without repositories the repeater is ignored with a warning.
  writeConfig rootnone $fingerprint
  sed -i '/^    repositories:$/,/- "main"$/d' $tmpdir/rootnone.yaml
  out=$($ANISE install --sync-repos -y --config $tmpdir/rootnone.yaml test/foo@1.10 2>&1)
  assertEquals 'install without repositories' "$?" "0"
  assertContains 'warning' "$out" "Repeater local ignored: no repositories defined"

  assertEquals 'repeater not used' "$requests" "$(grep -c "GET" $tmpdir/repeater.log)"
}

# The files of the repository are retrieved from its urls.
testOnlyPackages() {
  requests=$(grep -c "GET" $tmpdir/repeater.log)

  writeConfig rootpkgs $fingerprint
  sed -i 's/^    enable: true$/    enable: true\n    only_packages: true/' $tmpdir/rootpkgs.yaml
  $ANISE install --sync-repos -y --config $tmpdir/rootpkgs.yaml test/foo@1.10 > ${OUTPUT}
  assertEquals 'install with only_packages' "$?" "0"
  assertEquals 'package installed' "1.10" "$(cat $tmpdir/rootpkgs/etc/foo)"

  assertEquals 'one request to the repeater' "$((requests+1))" "$(grep -c "GET" $tmpdir/repeater.log)"
  assertContains 'package from the repeater' "$(tail -n 1 $tmpdir/repeater.log)" "package.tar.gz\": 200 HIT"
}

# With the relaxed validation the repository isn't needed.
testRelaxed() {
  $LOADER --config $tmpdir/root4.yaml --to local --metadata \
    < /dev/null > $tmpdir/loader.log
  assertEquals 'metadata loaded' "$?" "0"
  assertContains 'repository.yaml loaded' "$(cat $tmpdir/loader.log)" "repository.yaml MISS"

  kill $origin_pid && wait $origin_pid 2>/dev/null
  origin_pid=""

  writeConfig root6 $fingerprint
  $ANISE install --sync-repos -y --config $tmpdir/root6.yaml test/foo@1.10 > ${OUTPUT} 2>&1
  assertFalse 'strict requires the repository' "[ -e '$tmpdir/root6/etc/foo' ]"

  writeConfig root7 $fingerprint
  sed -i 's/^    enable: true$/    enable: true\n    validation: relaxed/' $tmpdir/root7.yaml
  $ANISE install --sync-repos -y --config $tmpdir/root7.yaml test/foo@1.10 > ${OUTPUT}
  assertEquals 'install without repository' "$?" "0"
  assertEquals 'package installed' "1.10" "$(cat $tmpdir/root7/etc/foo)"
}

# Load shUnit2.
. "$ROOT_DIR/tests/integration/shunit2"/shunit2
