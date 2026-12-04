#!/bin/bash

testsourcedir=$(dirname "${BASH_SOURCE[0]}")
source ${testsourcedir}/_common.sh

oneTimeSetUp() {
  export tmpdir="$(mktemp -d)"
  # Copy the trees to avoid writing the indexes in the fixtures.
  cp -a "$ROOT_DIR/tests/fixtures/build_all" "$tmpdir/trees"
  export tree1="$tmpdir/trees/tree1"
  export tree2="$tmpdir/trees/tree2"
}

oneTimeTearDown() {
  rm -rf "$tmpdir"
}

testGenIdx() {
  $ANISE_BUILD tree genidx --only-upper-level -t "$tree1" -t "$tree2"
  genidx=$?
  assertEquals 'genidx successfully' "$genidx" "0"
}

testBuildAllPretend() {
  $ANISE_BUILD build -t "$tree1" -t "$tree2" --all --pretend -o json > $tmpdir/pretend.json
  buildst=$?
  assertEquals 'pretend successfully' "$buildst" "0"
  assertTrue 'pretend with package A 1.0' "grep -q '\"name\":\"a\",\"version\":\"1.0\"' $tmpdir/pretend.json"
  assertTrue 'pretend with package C 1.0' "grep -q '\"name\":\"c\",\"version\":\"1.0\"' $tmpdir/pretend.json"
  assertTrue 'pretend with package D 1.0' "grep -q '\"name\":\"d\",\"version\":\"1.0\"' $tmpdir/pretend.json"
  assertTrue 'pretend without package C 2.0' "! grep -q '\"name\":\"c\",\"version\":\"2.0\"' $tmpdir/pretend.json"
  assertTrue 'pretend without package E' "! grep -q '\"name\":\"e\"' $tmpdir/pretend.json"
}

testBuildAll() {
  mkdir $tmpdir/testbuild
  $ANISE_BUILD build -t "$tree1" -t "$tree2" --all --destination $tmpdir/testbuild
  buildst=$?
  assertEquals 'builds successfully' "$buildst" "0"
  assertTrue 'create package A 1.0' "[ -e '$tmpdir/testbuild/a-test-1.0.package.tar' ]"
  assertTrue 'create package C 1.0' "[ -e '$tmpdir/testbuild/c-test-1.0.package.tar' ]"
  assertTrue 'create package D 1.0' "[ -e '$tmpdir/testbuild/d-test-1.0.package.tar' ]"
  assertTrue 'no package C 2.0' "[ ! -e '$tmpdir/testbuild/c-test-2.0.package.tar' ]"
  assertTrue 'no package E 1.0' "[ ! -e '$tmpdir/testbuild/e-test-1.0.package.tar' ]"
}

testBuildAllWithSelectors() {
  $ANISE_BUILD build -t "$tree1" -t "$tree2" --all --destination $tmpdir/testbuild2 test/d
  buildst=$?
  assertNotEquals 'all with selectors fails' "$buildst" "0"
}

# Load shUnit2.
. "$ROOT_DIR/tests/integration/shunit2"/shunit2
