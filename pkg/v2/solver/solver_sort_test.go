/*
Copyright © 2019-2026 Macaroni OS Linux
See AUTHORS and LICENSE for the license details and contributors.
*/
package solver

import (
	"fmt"
	"math/rand"
	"reflect"
	"testing"

	"github.com/macaroni-os/anise/pkg/config"
	pkg "github.com/macaroni-os/anise/pkg/package"
)

// The iteration order of a map is random. I repeat the sort more times to
// catch an order that depends on it.
const sortIterations = 50

func sortNames(t *testing.T, requires map[string][]string) []string {
	t.Helper()

	thin := func(name string) *pkg.PackageThin {
		return &pkg.PackageThin{Name: name, Category: "cat", Version: "1.0"}
	}

	// The sort changes the packages when it breaks a cycle: they are
	// created again on every call.
	pkgs := []*pkg.PackageThin{}
	for name, reqs := range requires {
		p := thin(name)
		for _, r := range reqs {
			p.Requires = append(p.Requires, thin(r))
		}
		pkgs = append(pkgs, p)
	}

	s := NewSolver(config.NewAniseConfig(nil), NewSolverOpts())
	if err := s.sortPkgsThinArr(&pkgs); err != nil {
		t.Fatal(err)
	}

	ans := []string{}
	for _, p := range pkgs {
		ans = append(ans, p.Name)
	}
	return ans
}

func TestSortPkgsThinArrIsReproducible(t *testing.T) {
	// The b-* packages wait z-hub and they are injected from the queue on
	// the first iteration. The a-* packages wait the b-* packages and they are
	// injected later, when only the queue is available.
	requires := map[string][]string{
		"root":  {},
		"z-hub": {"root"},
	}
	expected := []string{"root", "z-hub"}
	last := []string{}
	for i := 0; i < 8; i++ {
		a, b := fmt.Sprintf("a-%d", i), fmt.Sprintf("b-%d", i)
		requires[a] = []string{b}
		requires[b] = []string{"z-hub"}
		expected = append(expected, b)
		last = append(last, a)
	}
	expected = append(expected, last...)

	for i := 0; i < sortIterations; i++ {
		if got := sortNames(t, requires); !reflect.DeepEqual(got, expected) {
			t.Fatalf("iteration %d: expected %v, got %v", i, expected, got)
		}
	}
}

func TestSortPkgsThinArrWithCyclesIsReproducible(t *testing.T) {
	requires := map[string][]string{
		"root": {},
		"a":    {"b", "root"},
		"b":    {"a", "root"},
		"c":    {"d", "root"},
		"d":    {"c", "root"},
	}

	expected := sortNames(t, requires)
	if len(expected) != len(requires) {
		t.Fatalf("expected %d packages, got %v", len(requires), expected)
	}
	for i := 0; i < sortIterations; i++ {
		if got := sortNames(t, requires); !reflect.DeepEqual(got, expected) {
			t.Fatalf("iteration %d: expected %v, got %v", i, expected, got)
		}
	}
}

// The requires between packages that aren't in the same cycle
// must be always respected.
func TestSortPkgsThinArrWithRandomCycles(t *testing.T) {
	rnd := rand.New(rand.NewSource(1))

	for i := 0; i < 500; i++ {
		n := 2 + rnd.Intn(9)
		requires := map[string][]string{}
		for j := 0; j < n; j++ {
			reqs := []string{}
			for k := rnd.Intn(3); k > 0; k-- {
				reqs = append(reqs, fmt.Sprint(rnd.Intn(n)))
			}
			requires[fmt.Sprint(j)] = reqs
		}

		var reach func(from, to string, seen map[string]bool) bool
		reach = func(from, to string, seen map[string]bool) bool {
			if from == to {
				return true
			}
			seen[from] = true
			for _, r := range requires[from] {
				if !seen[r] && reach(r, to, seen) {
					return true
				}
			}
			return false
		}

		sorted := sortNames(t, requires)
		pos := map[string]int{}
		for idx, name := range sorted {
			pos[name] = idx
		}
		if len(pos) != n || len(sorted) != n {
			t.Fatalf("expected %d packages, got %v", n, sorted)
		}
		for name, reqs := range requires {
			for _, r := range reqs {
				if pos[r] > pos[name] && !reach(r, name, map[string]bool{}) {
					t.Fatalf("%s before %s with requires %v: %v", name, r, requires, sorted)
				}
			}
		}
	}
}
