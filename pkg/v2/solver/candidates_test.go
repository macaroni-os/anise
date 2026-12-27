/*
Copyright © 2019-2026 Macaroni OS Linux
See AUTHORS and LICENSE for the license details and contributors.
*/
package solver

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"reflect"
	"sort"
	"strings"
	"testing"

	pkg "github.com/macaroni-os/anise/pkg/package"
	artifact "github.com/macaroni-os/anise/pkg/v2/compiler/types/artifact"
)

// testPkg creates a package from "name@version" strings. The relations use
// the prefix "!" for the conflicts, "+" for the provides and nothing
// for the requires.
func testPkg(atom string, relations ...string) *pkg.DefaultPackage {
	parse := func(s string) *pkg.DefaultPackage {
		name, version, _ := strings.Cut(s, "@")
		return pkg.NewPackageWithCatThin("test", name, version)
	}

	p := parse(atom)
	for _, r := range relations {
		switch r[0] {
		case '!':
			p.PackageConflicts = append(p.PackageConflicts, parse(r[1:]))
		case '+':
			p.Provides = append(p.Provides, parse(r[1:]))
		default:
			p.PackageRequires = append(p.PackageRequires, parse(r))
		}
	}
	return p
}

func newTestSolver(t *testing.T, opts SolverOpts, available,
	installed []*pkg.DefaultPackage) *Solver {
	t.Helper()

	repo := newTestRepo(t)
	for _, p := range available {
		repo.AddArtifact(p)
	}
	db := pkg.NewInMemoryDatabase(false)
	for _, p := range installed {
		if _, err := db.CreatePackage(p); err != nil {
			t.Fatal(err)
		}
	}

	opts.IgnoreMasks = true
	s := NewSolver(repo.Config, &opts)
	s.SetDatabase(db)
	return s
}

func sortedNames(pack *artifact.ArtifactsPack) []string {
	ans := []string{}
	for name := range selectedNames(pack) {
		ans = append(ans, strings.TrimPrefix(name, "test/"))
	}
	sort.Strings(ans)
	return ans
}

func TestInstallCandidates(t *testing.T) {
	type pkgs = []*pkg.DefaultPackage

	for _, test := range []struct {
		name      string
		selectors pkgs
		available pkgs
		installed pkgs
		opts      SolverOpts
		expected  []string
		fail      bool
	}{
		{
			name:      "conflict of the first package",
			selectors: pkgs{testPkg("a@>=0"), testPkg("b@>=0")},
			available: pkgs{testPkg("a@1", "!b@>=0"), testPkg("b@1")},
			fail:      true,
		},
		{
			name:      "conflict of the last package",
			selectors: pkgs{testPkg("a@>=0"), testPkg("b@>=0")},
			available: pkgs{testPkg("a@1"), testPkg("b@1", "!a@>=0")},
			fail:      true,
		},
		{
			name:      "conflict ignored",
			selectors: pkgs{testPkg("a@>=0"), testPkg("b@>=0")},
			available: pkgs{testPkg("a@1", "!b@>=0"), testPkg("b@1", "!a@>=0")},
			opts:      SolverOpts{IgnoreConflicts: true},
			expected:  []string{"a-1", "b-1"},
		},
		{
			name:      "conflict between dependencies",
			selectors: pkgs{testPkg("x@>=0"), testPkg("y@>=0")},
			available: pkgs{testPkg("x@1", "a@>=0"), testPkg("y@1", "b@>=0"),
				testPkg("a@1", "!b@>=0"), testPkg("b@1")},
			fail: true,
		},
		{
			name:      "conflict only with the newest version",
			selectors: pkgs{testPkg("a@>=0"), testPkg("b@>=0")},
			available: pkgs{testPkg("a@1"), testPkg("a@2"), testPkg("b@1", "!a@>=2")},
			expected:  []string{"a-1", "b-1"},
		},
		{
			name:      "conflict with an installed package",
			selectors: pkgs{testPkg("a@>=0")},
			available: pkgs{testPkg("a@1", "!b@>=0"), testPkg("b@1")},
			installed: pkgs{testPkg("b@1")},
			fail:      true,
		},
		{
			name:      "conflict of an installed package",
			selectors: pkgs{testPkg("a@>=0")},
			available: pkgs{testPkg("a@1")},
			installed: pkgs{testPkg("b@1", "!a@>=0")},
			fail:      true,
		},
		{
			name:      "requested package with a version not admitted",
			selectors: pkgs{testPkg("a@>=0"), testPkg("b@>=0")},
			available: pkgs{testPkg("a@1", "b@<2"), testPkg("b@1"), testPkg("b@2")},
			expected:  []string{"a-1", "b-1"},
		},
		{
			name:      "version not admitted selected by the user",
			selectors: pkgs{testPkg("a@>=0"), testPkg("b@>=2")},
			available: pkgs{testPkg("a@1", "b@<2"), testPkg("b@1"), testPkg("b@2")},
			fail:      true,
		},
		{
			name:      "requires ignored with nodeps",
			selectors: pkgs{testPkg("a@>=0"), testPkg("b@>=0")},
			available: pkgs{testPkg("a@1", "b@<2"), testPkg("b@1"), testPkg("b@2")},
			opts:      SolverOpts{NoDeps: true},
			expected:  []string{"a-1", "b-2"},
		},
		{
			name:      "shared dependency restricted by the first package",
			selectors: pkgs{testPkg("a@>=0"), testPkg("x@>=0")},
			available: pkgs{testPkg("a@1", "b@<2"), testPkg("x@1", "b@>=0"),
				testPkg("b@1"), testPkg("b@2")},
			expected: []string{"a-1", "b-1", "x-1"},
		},
		{
			name:      "shared dependency restricted by the last package",
			selectors: pkgs{testPkg("a@>=0"), testPkg("x@>=0")},
			available: pkgs{testPkg("x@1", "b@<2"), testPkg("a@1", "b@>=0"),
				testPkg("b@1"), testPkg("b@2")},
			expected: []string{"a-1", "b-1", "x-1"},
		},
		{
			name:      "shared dependency with requires not compatible",
			selectors: pkgs{testPkg("a@>=0"), testPkg("x@>=0")},
			available: pkgs{testPkg("a@1", "b@<2"), testPkg("x@1", "b@>=2"),
				testPkg("b@1"), testPkg("b@2")},
			fail: true,
		},
		{
			// a-2 is searched with b>=2: the version b-1 isn't in the queue.
			name:      "older version of the package that requires the dependency",
			selectors: pkgs{testPkg("a@>=0"), testPkg("x@>=0")},
			available: pkgs{testPkg("a@1", "b@>=1"), testPkg("a@2", "b@>=2"),
				testPkg("x@1", "b@<2"), testPkg("b@1"), testPkg("b@2")},
			expected: []string{"a-1", "b-1", "x-1"},
		},
		{
			name:      "dependencies of a discarded version",
			selectors: pkgs{testPkg("a@>=0"), testPkg("c@>=0")},
			available: pkgs{testPkg("a@1"), testPkg("a@2", "b@>=0", "d@>=0"),
				testPkg("b@1"), testPkg("d@1", "c@>=2"), testPkg("c@1")},
			expected: []string{"a-1", "c-1"},
		},
		{
			name:      "missing dependency",
			selectors: pkgs{testPkg("a@>=0")},
			available: pkgs{testPkg("a@1", "missing@>=0")},
			fail:      true,
		},
		{
			name:      "missing dependency only for the newest version",
			selectors: pkgs{testPkg("a@>=0")},
			available: pkgs{testPkg("a@1"), testPkg("a@2", "missing@>=0")},
			expected:  []string{"a-1"},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			for i := 0; i < 20; i++ {
				s := newTestSolver(t, test.opts, test.available, test.installed)
				selectors := append(pkgs{}, test.selectors...)
				install, _, err := s.Install(&selectors)
				if test.fail {
					if err == nil {
						t.Fatalf("expected error, got %v", sortedNames(install))
					}
					continue
				}
				if err != nil {
					t.Fatal(err)
				}
				if got := sortedNames(install); !reflect.DeepEqual(got, test.expected) {
					t.Fatalf("expected %v, got %v", test.expected, got)
				}
			}
		})
	}
}

// Compare the solver with a complete search on small random repositories.
func TestInstallCandidatesRandom(t *testing.T) {
	rnd := rand.New(rand.NewSource(1))
	names := []string{"a", "b", "c", "d", "e"}
	ok, fail := 0, 0

	admit := func(p, to *pkg.DefaultPackage) bool {
		ans, err := p.Admit(to)
		if err != nil {
			t.Fatal(err)
		}
		return ans
	}
	// All requires are available and all packages are compatible.
	valid := func(selected map[string]*pkg.DefaultPackage) bool {
		for _, p := range selected {
			for _, r := range p.PackageRequires {
				if selected[r.Name] == nil {
					return false
				}
			}
			for _, o := range selected {
				if p != o && !admit(p, o) {
					return false
				}
			}
		}
		return true
	}

	for i := 0; i < 40; i++ {
		available := []*pkg.DefaultPackage{}
		versions := map[string][]*pkg.DefaultPackage{}
		for _, name := range names {
			maxVersion := 1 + rnd.Intn(3)
			for v := 1; v <= maxVersion; v++ {
				relations := []string{}
				for _, other := range names {
					if other == name {
						continue
					}
					switch rnd.Intn(10) {
					case 0:
						relations = append(relations, other+"@>=1")
					case 1:
						relations = append(relations, other+"@>=2")
					case 2:
						relations = append(relations, other+"@<2")
					case 3:
						relations = append(relations, "!"+other+"@>=2")
					case 4:
						relations = append(relations, "!"+other+"@<2")
					}
				}
				p := testPkg(fmt.Sprintf("%s@%d", name, v), relations...)
				available = append(available, p)
				versions[name] = append(versions[name], p)
			}
		}

		var search func(idx int, selected map[string]*pkg.DefaultPackage) bool
		search = func(idx int, selected map[string]*pkg.DefaultPackage) bool {
			if idx == len(names) {
				return selected["a"] != nil && selected["b"] != nil && valid(selected)
			}
			delete(selected, names[idx])
			if search(idx+1, selected) {
				return true
			}
			for _, p := range versions[names[idx]] {
				selected[names[idx]] = p
				if search(idx+1, selected) {
					return true
				}
			}
			delete(selected, names[idx])
			return false
		}
		solvable := search(0, map[string]*pkg.DefaultPackage{})

		s := newTestSolver(t, SolverOpts{}, available, nil)
		selectors := []*pkg.DefaultPackage{testPkg("a@>=0"), testPkg("b@>=0")}
		install, _, err := s.Install(&selectors)
		if (err == nil) != solvable {
			t.Errorf("repository %d: solvable %v but got error %v", i, solvable, err)
			continue
		}
		if err != nil {
			fail++
			continue
		}
		ok++

		selected := map[string]*pkg.DefaultPackage{}
		for _, art := range install.Artifacts {
			selected[art.GetPackage().Name] = art.GetPackage()
		}
		if selected["a"] == nil || selected["b"] == nil || !valid(selected) {
			t.Errorf("repository %d: selected packages not valid %v", i, sortedNames(install))
		}
	}

	if ok == 0 || fail == 0 {
		t.Errorf("expected both results, got %d installs and %d errors", ok, fail)
	}
	t.Logf("%d installs and %d errors", ok, fail)
}

func TestUpgradeCandidates(t *testing.T) {
	type pkgs = []*pkg.DefaultPackage

	for _, test := range []struct {
		name      string
		available pkgs
		installed pkgs
		update    []string
		install   []string
	}{
		{
			name:      "all packages",
			available: pkgs{testPkg("a@2", "b@>=2"), testPkg("b@2")},
			installed: pkgs{testPkg("a@1", "b@<2"), testPkg("b@1")},
			update:    []string{"a-2", "b-2"},
			install:   []string{},
		},
		{
			name:      "version not admitted by an installed package",
			available: pkgs{testPkg("b@2"), testPkg("b@3")},
			installed: pkgs{testPkg("a@1", "b@<3"), testPkg("b@1")},
			update:    []string{"b-2"},
			install:   []string{},
		},
		{
			// a-2 admits b-2 but it isn't usable: b must not be updated.
			name:      "new version of the user not usable",
			available: pkgs{testPkg("a@2", "b@>=2", "!c@>=0"), testPkg("b@2")},
			installed: pkgs{testPkg("a@1", "b@<2"), testPkg("b@1"), testPkg("c@1")},
			update:    []string{},
			install:   []string{},
		},
		{
			name:      "new version of the dependency not admitted",
			available: pkgs{testPkg("a@2", "b@>=3"), testPkg("b@2")},
			installed: pkgs{testPkg("a@1", "b@>=1"), testPkg("b@1")},
			update:    []string{"b-2"},
			install:   []string{},
		},
		{
			name:      "new dependency in conflict with another update",
			available: pkgs{testPkg("a@2", "n@>=0"), testPkg("c@2", "!n@>=0"), testPkg("n@1")},
			installed: pkgs{testPkg("a@1"), testPkg("c@1", "z@>=0"), testPkg("z@1")},
			update:    []string{"c-2"},
			install:   []string{},
		},
		{
			name:      "new dependency",
			available: pkgs{testPkg("a@2", "n@<2"), testPkg("n@1"), testPkg("n@2")},
			installed: pkgs{testPkg("a@1")},
			update:    []string{"a-2"},
			install:   []string{"n-1"},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			for i := 0; i < 20; i++ {
				s := newTestSolver(t, SolverOpts{}, test.available, test.installed)
				_, update, install, err := s.Upgrade()
				if err != nil {
					t.Fatal(err)
				}
				if got := sortedNames(update); !reflect.DeepEqual(got, test.update) {
					t.Fatalf("expected update %v, got %v", test.update, got)
				}
				if got := sortedNames(install); !reflect.DeepEqual(got, test.install) {
					t.Fatalf("expected install %v, got %v", test.install, got)
				}
			}
		})
	}
}

func TestOrderOperations(t *testing.T) {
	type pkgs = []*pkg.DefaultPackage

	pack := func(list pkgs) *artifact.ArtifactsPack {
		ans := artifact.NewArtifactsPack()
		for _, p := range list {
			ans.Add(&artifact.PackageArtifact{Runtime: p})
		}
		return ans
	}

	for _, test := range []struct {
		name     string
		install  pkgs
		update   pkgs
		remove   pkgs
		expected []string
	}{
		{
			name:     "require provided by another package",
			install:  pkgs{testPkg("a@1", "virtual@>=0"), testPkg("z@1", "+virtual@1")},
			expected: []string{"N z-1", "N a-1"},
		},
		{
			name:     "removes",
			remove:   pkgs{testPkg("c@1"), testPkg("b@1", "c@>=0"), testPkg("a@1", "b@>=0")},
			expected: []string{"D a-1", "D b-1", "D c-1"},
		},
		{
			name:    "removes with install and update",
			install: pkgs{testPkg("n@1")},
			update:  pkgs{testPkg("u@2")},
			remove:  pkgs{testPkg("b@1"), testPkg("u@1"), testPkg("a@1", "b@>=0")},
			expected: []string{"D a-1", "D b-1", "N n-1",
				"D u-1", "U u-2"},
		},
		{
			// A file moved from a-1 to b-1 must not be removed after
			// the install of b-1.
			name:     "installed version in conflict with the first package",
			install:  pkgs{testPkg("b@1", "!a@<2")},
			update:   pkgs{testPkg("a@2", "b@>=0")},
			remove:   pkgs{testPkg("a@1")},
			expected: []string{"D a-1", "N b-1", "U a-2"},
		},
		{
			name:     "installed version in conflict with an update",
			install:  pkgs{testPkg("0z@1")},
			update:   pkgs{testPkg("b@2", "0z@>=0", "!a@<2"), testPkg("a@2", "b@>=0")},
			remove:   pkgs{testPkg("a@1"), testPkg("b@1")},
			expected: []string{"N 0z-1", "D b-1", "D a-1", "U b-2", "U a-2"},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			s := newTestSolver(t, SolverOpts{}, nil, nil)
			ops, err := s.OrderOperations(pack(test.install), pack(test.update), pack(test.remove))
			if err != nil {
				t.Fatal(err)
			}
			got := []string{}
			for _, op := range *ops {
				p := op.Artifact.GetPackage()
				got = append(got, fmt.Sprintf("%s %s-%s", op.Action, p.Name, p.Version))
			}
			if !reflect.DeepEqual(got, test.expected) {
				t.Errorf("expected %v, got %v", test.expected, got)
			}
		})
	}
}

func TestSolverReasons(t *testing.T) {
	type pkgs = []*pkg.DefaultPackage

	for _, test := range []struct {
		name      string
		selectors pkgs
		available pkgs
		installed pkgs
		fail      bool
		expected  string
	}{
		{
			name:      "different packages",
			selectors: pkgs{testPkg("a@>=0"), testPkg("b@>=0")},
			available: pkgs{testPkg("a@1"), testPkg("a@2", "z@>=0"),
				testPkg("b@1", "!k@>=0"), testPkg("k@1")},
			installed: pkgs{testPkg("k@1")},
			fail:      true,
			expected: `[{"package":"test/z","reason":"not-found","by":"test/a"},` +
				`{"package":"test/b-1","reason":"installed","by":"test/k-1"}]`,
		},
		{
			// b-1 is discarded by the first attempt but it's installed.
			name:      "version selected after a retry",
			selectors: pkgs{testPkg("a@>=0"), testPkg("b@>=0")},
			available: pkgs{testPkg("a@1"), testPkg("a@2"), testPkg("b@1", "!a@>=2")},
			expected:  `[]`,
		},
		{
			name:      "upgrade not admitted by an installed package",
			available: pkgs{testPkg("a@2"), testPkg("e@2")},
			installed: pkgs{testPkg("a@1"), testPkg("b@1", "a@<2"), testPkg("e@1")},
			expected:  `[{"package":"test/a-2","reason":"installed","by":"test/b-1"}]`,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			var err error
			s := newTestSolver(t, SolverOpts{}, test.available, test.installed)
			if len(test.selectors) > 0 {
				_, _, err = s.Install(&test.selectors)
			} else {
				_, _, _, err = s.Upgrade()
			}
			if (err != nil) != test.fail {
				t.Fatalf("unexpected result: %v", err)
			}
			data, err := json.Marshal(s.GetReasons())
			if err != nil {
				t.Fatal(err)
			}
			if string(data) != test.expected {
				t.Errorf("expected %s, got %s", test.expected, data)
			}
		})
	}
}

func TestSolverIsReusable(t *testing.T) {
	s := newTestSolver(t, SolverOpts{}, []*pkg.DefaultPackage{
		testPkg("a@1", "b@>=0"), testPkg("b@1", "+virtual@1"),
	}, nil)
	for i := 0; i < 2; i++ {
		selectors := []*pkg.DefaultPackage{testPkg("a@>=0")}
		install, _, err := s.Install(&selectors)
		if err != nil {
			t.Fatal(err)
		}
		if got := sortedNames(install); !reflect.DeepEqual(got, []string{"a-1", "b-1"}) {
			t.Fatalf("iteration %d: got %v", i, got)
		}
	}
}

func TestInstallMaxAttempts(t *testing.T) {
	// Every version of a, except the first, is in conflict
	// with the only version of c required by b.
	available := []*pkg.DefaultPackage{
		testPkg("a@1"), testPkg("b@1", "c@>=0"), testPkg("c@1"),
	}
	for i := 2; i <= 60; i++ {
		available = append(available, testPkg(fmt.Sprintf("a@%d", i), "!c@>=0"))
	}

	for _, test := range []struct {
		maxAttempts int
		solved      bool
	}{
		{1, false},
		{0, false}, // default value
		{500, true},
	} {
		t.Run(fmt.Sprintf("max attempts %d", test.maxAttempts), func(t *testing.T) {
			s := newTestSolver(t, SolverOpts{}, available, nil)
			s.Config.Solver.MaxAttempts = test.maxAttempts
			selectors := []*pkg.DefaultPackage{testPkg("a@>=0"), testPkg("b@>=0")}
			install, _, err := s.Install(&selectors)
			if (err == nil) != test.solved {
				t.Fatalf("expected solved %v, got error %v", test.solved, err)
			}
			if err != nil {
				return
			}
			if got := sortedNames(install); !reflect.DeepEqual(got, []string{"a-1", "b-1", "c-1"}) {
				t.Errorf("got %v", got)
			}
		})
	}
}
