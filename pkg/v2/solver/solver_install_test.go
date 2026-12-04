/*
Copyright © 2019-2026 Macaroni OS Linux
See AUTHORS and LICENSE for the license details and contributors.
*/
package solver

import (
	"reflect"
	"testing"

	pkg "github.com/macaroni-os/anise/pkg/package"
	"github.com/macaroni-os/anise/pkg/v2/repository/mask"
)

func newPkgWithRequires(cat, name, version string,
	requires ...*pkg.DefaultPackage) *pkg.DefaultPackage {
	p := pkg.NewPackageWithCatThin(cat, name, version)
	p.PackageRequires = requires
	return p
}

func TestInstallNoDeps(t *testing.T) {
	for _, test := range []struct {
		name     string
		noDeps   bool
		withDep  bool
		expected []string
		fail     bool
	}{
		{
			name: "missing dependency without nodeps",
			fail: true,
		},
		{
			name:     "missing dependency with nodeps",
			noDeps:   true,
			expected: []string{"test/a-1"},
		},
		{
			name:     "available dependency without nodeps",
			withDep:  true,
			expected: []string{"test/a-1", "test/b-1"},
		},
		{
			name:     "available dependency with nodeps",
			noDeps:   true,
			withDep:  true,
			expected: []string{"test/a-1"},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			repo := newTestRepo(t)
			repo.AddArtifact(newPkgWithRequires("test", "a", "1",
				pkg.NewPackageWithCatThin("test", "b", ">=1")))
			if test.withDep {
				repo.AddArtifact(pkg.NewPackageWithCatThin("test", "b", "1"))
			}

			s := NewSolver(repo.Config, &SolverOpts{NoDeps: test.noDeps, IgnoreMasks: true})
			s.SetDatabase(pkg.NewInMemoryDatabase(false))

			pkgs := []*pkg.DefaultPackage{
				pkg.NewPackageWithCatThin("test", "a", ">=0"),
			}
			install, _, err := s.Install(&pkgs)
			if test.fail {
				if err == nil {
					t.Fatalf("expected error, got %v", selectedNames(install))
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}

			expected := make(map[string]bool, 0)
			for _, e := range test.expected {
				expected[e] = true
			}
			if got := selectedNames(install); !reflect.DeepEqual(got, expected) {
				t.Errorf("expected %v, got %v", expected, got)
			}
		})
	}
}

func TestInstallSelectsVersion(t *testing.T) {
	for _, test := range []struct {
		name      string
		selector  string
		maskRules []string
		expected  string
		fail      bool
	}{
		{name: "latest version", selector: ">=0", expected: "test/a-2"},
		{name: "version selector", selector: "<2", expected: "test/a-1"},
		{name: "exact version", selector: "1", expected: "test/a-1"},
		{
			name:      "latest version masked",
			selector:  ">=0",
			maskRules: []string{"=test/a-2"},
			expected:  "test/a-1",
		},
		{
			name:      "all versions masked",
			selector:  ">=0",
			maskRules: []string{"test/a"},
			fail:      true,
		},
		{name: "no version matched", selector: ">=3", fail: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			repo := newTestRepo(t)
			repo.AddArtifact(pkg.NewPackageWithCatThin("test", "a", "1"))
			repo.AddArtifact(pkg.NewPackageWithCatThin("test", "a", "2"))

			s := NewSolver(repo.Config, &SolverOpts{NoDeps: true})
			s.SetDatabase(pkg.NewInMemoryDatabase(false))
			s.prepareSearcher()
			if len(test.maskRules) > 0 {
				rules := mask.NewPackageMaskFile("test")
				rules.Rules = test.maskRules
				if err := rules.BuildMap(); err != nil {
					t.Fatal(err)
				}
				maskManager := mask.NewPackagesMaskManager(repo.Config)
				maskManager.Files = append(maskManager.Files, rules)
				s.Searcher.SetMaskManager(maskManager)
			}

			pkgs := []*pkg.DefaultPackage{
				pkg.NewPackageWithCatThin("test", "a", test.selector),
			}
			install, _, err := s.Install(&pkgs)
			if err != nil {
				t.Fatal(err)
			}

			got := selectedNames(install)
			if test.fail {
				if len(got) != 0 {
					t.Errorf("expected no packages, got %v", got)
				}
				return
			}
			if len(got) != 1 || !got[test.expected] {
				t.Errorf("expected %s, got %v", test.expected, got)
			}
		})
	}
}

func TestInstallWithProvides(t *testing.T) {
	for _, test := range []struct {
		name     string
		selector string
		noDeps   bool
		expected string
	}{
		{name: "provides without version", selector: ">=0", expected: "app/new-1"},
		{name: "provides with matched version", selector: ">=2", expected: "app/new-1"},
		{name: "provides with matched version and nodeps",
			selector: ">=2", noDeps: true, expected: "app/new-1"},
		{name: "provides with not matched version", selector: ">=4"},
		{name: "provides with not matched version and nodeps",
			selector: ">=4", noDeps: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			// The package app/new provides the version 3 of old/legacy
			// that is not available in the repository.
			repo := newTestRepo(t)
			provider := pkg.NewPackageWithCatThin("app", "new", "1")
			provider.Provides = []*pkg.DefaultPackage{
				pkg.NewPackageWithCatThin("old", "legacy", "3"),
			}
			repo.AddArtifact(provider)

			s := NewSolver(repo.Config, &SolverOpts{NoDeps: test.noDeps, IgnoreMasks: true})
			s.SetDatabase(pkg.NewInMemoryDatabase(false))

			pkgs := []*pkg.DefaultPackage{
				pkg.NewPackageWithCatThin("old", "legacy", test.selector),
			}
			install, _, err := s.Install(&pkgs)
			if err != nil {
				t.Fatal(err)
			}

			got := selectedNames(install)
			if test.expected == "" {
				if len(got) != 0 {
					t.Errorf("expected no packages, got %v", got)
				}
				return
			}
			if len(got) != 1 || !got[test.expected] {
				t.Errorf("expected %s, got %v", test.expected, got)
			}
		})
	}
}
