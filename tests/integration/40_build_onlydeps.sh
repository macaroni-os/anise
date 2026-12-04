#!/bin/bash

testsourcedir=$(dirname "${BASH_SOURCE[0]}")
source ${testsourcedir}/_common.sh

oneTimeSetUp() {
  export tmpdir="$(mktemp -d)"
}

oneTimeTearDown() {
  rm -rf "$tmpdir"
}

testBuildOnlyDeps() {
  $ANISE_BUILD tree genidx --only-upper-level -t "$ROOT_DIR/tests/fixtures/simple_dep"
  genidx=$?
  assertEquals 'genidx successfully' "$genidx" "0"

  mkdir $tmpdir/testbuild
  $ANISE_BUILD build --tree "$ROOT_DIR/tests/fixtures/simple_dep" --destination $tmpdir/testbuild --onlydeps test/c
  buildst=$?
  assertEquals 'builds successfully' "$buildst" "0"
  assertTrue 'create package A 1.2' "[ -e '$tmpdir/testbuild/a-test-1.2.package.tar' ]"
  assertTrue 'no package C 1.0' "[ ! -e '$tmpdir/testbuild/c-test-1.0.package.tar' ]"
}

testBuildOnlyDepsPretend() {
  $ANISE_BUILD build --tree "$ROOT_DIR/tests/fixtures/simple_dep" --pretend --onlydeps -o json test/c > $tmpdir/pretend.json
  buildst=$?
  assertEquals 'pretend successfully' "$buildst" "0"
  assertTrue 'pretend with package A' "grep -q '\"name\":\"a\"' $tmpdir/pretend.json"
  assertTrue 'pretend without package C' "! grep -q '\"name\":\"c\"' $tmpdir/pretend.json"
}

testBuildOnlyDepsOnlyTarget() {
  $ANISE_BUILD build --tree "$ROOT_DIR/tests/fixtures/simple_dep" --destination $tmpdir/testbuild2 --onlydeps --only-target-package test/c
  buildst=$?
  assertNotEquals 'onlydeps and only-target-package are exclusive' "$buildst" "0"
}

# Load shUnit2.
. "$ROOT_DIR/tests/integration/shunit2"/shunit2
