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

func TestInstallProvidedByTransaction(t *testing.T) {
	jq := pkg.NewPackageWithCatThin("utils", "jq", ">=0")
	jqBin := pkg.NewPackageWithCatThin("app-misc", "jq-bin", ">=0")
	devkit := pkg.NewPackageWithCatThin("dev-util", "mark-devkit", ">=0")

	for _, test := range []struct {
		name      string
		jqVersion string
		requested []*pkg.DefaultPackage
		noDeps    bool
		expected  []string
	}{
		{
			name:      "provider with greater version as dependency",
			jqVersion: "1.7.1",
			requested: []*pkg.DefaultPackage{jq, devkit},
			expected:  []string{"app-misc/jq-bin-1.8.2", "dev-util/mark-devkit-1.0"},
		},
		{
			name:      "provider with lower version as dependency",
			jqVersion: "1.9",
			requested: []*pkg.DefaultPackage{jq, devkit},
			// The provider is required: the file conflicts check
			// will stop the installation.
			expected: []string{"utils/jq-1.9", "app-misc/jq-bin-1.8.2", "dev-util/mark-devkit-1.0"},
		},
		{
			name:      "only the provided package with provider greater",
			jqVersion: "1.7.1",
			requested: []*pkg.DefaultPackage{jq},
			expected:  []string{"app-misc/jq-bin-1.8.2"},
		},
		{
			name:      "only the provided package with provider lower",
			jqVersion: "1.9",
			requested: []*pkg.DefaultPackage{jq},
			expected:  []string{"utils/jq-1.9"},
		},
		{
			name:      "only the provided package with same version",
			jqVersion: "1.8.2",
			requested: []*pkg.DefaultPackage{jq},
			expected:  []string{"utils/jq-1.8.2"},
		},
		{
			name:      "provided by a requested package",
			jqVersion: "1.7.1",
			requested: []*pkg.DefaultPackage{jq, jqBin},
			expected:  []string{"app-misc/jq-bin-1.8.2"},
		},
		{
			name:      "provided by a requested package with nodeps",
			jqVersion: "1.7.1",
			requested: []*pkg.DefaultPackage{jq, jqBin},
			noDeps:    true,
			expected:  []string{"app-misc/jq-bin-1.8.2"},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			// app-misc/jq-bin provides utils/jq 1.8.2 and it's required
			// by dev-util/mark-devkit.
			repo := newTestRepo(t)
			repo.AddArtifact(pkg.NewPackageWithCatThin("utils", "jq", test.jqVersion))
			provider := pkg.NewPackageWithCatThin("app-misc", "jq-bin", "1.8.2")
			provider.Provides = []*pkg.DefaultPackage{
				pkg.NewPackageWithCatThin("utils", "jq", "1.8.2"),
			}
			repo.AddArtifact(provider)
			repo.AddArtifact(newPkgWithRequires("dev-util", "mark-devkit", "1.0",
				pkg.NewPackageWithCatThin("app-misc", "jq-bin", ">=0")))

			s := NewSolver(repo.Config, &SolverOpts{NoDeps: test.noDeps, IgnoreMasks: true})
			s.SetDatabase(pkg.NewInMemoryDatabase(false))

			requested := test.requested
			install, _, err := s.Install(&requested)
			if err != nil {
				t.Fatal(err)
			}

			got := selectedNames(install)
			if len(got) != len(test.expected) || len(install.Artifacts) != len(test.expected) {
				t.Errorf("expected %v, got %v", test.expected, got)
			}
			for _, e := range test.expected {
				if !got[e] {
					t.Errorf("expected %s, got %v", e, got)
				}
			}
		})
	}
}

// The provided package is a dependency of a requested package:
// the package with the greater version must be selected between
// the provided package and the provider.
func TestInstallProvidedByDependencies(t *testing.T) {
	for _, test := range []struct {
		name       string
		jqVersion  string
		withDevkit bool
		expected   []string
	}{
		{
			name:       "provider greater and required by another package",
			jqVersion:  "1.7.1",
			withDevkit: true,
			expected: []string{
				"app-misc/jq-bin-1.8.2", "app-admin/entities-catalog-1.0", "dev-util/mark-devkit-1.0",
			},
		},
		{
			name:      "provider greater",
			jqVersion: "1.7.1",
			expected:  []string{"app-misc/jq-bin-1.8.2", "app-admin/entities-catalog-1.0"},
		},
		{
			name:      "provider lower",
			jqVersion: "1.9",
			expected:  []string{"utils/jq-1.9", "app-admin/entities-catalog-1.0"},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			repo := newTestRepo(t)
			repo.AddArtifact(pkg.NewPackageWithCatThin("utils", "jq", test.jqVersion))
			provider := pkg.NewPackageWithCatThin("app-misc", "jq-bin", "1.8.2")
			provider.Provides = []*pkg.DefaultPackage{
				pkg.NewPackageWithCatThin("utils", "jq", "1.8.2"),
			}
			repo.AddArtifact(provider)
			repo.AddArtifact(newPkgWithRequires("dev-util", "mark-devkit", "1.0",
				pkg.NewPackageWithCatThin("app-misc", "jq-bin", ">=0")))
			repo.AddArtifact(newPkgWithRequires("app-admin", "entities-catalog", "1.0",
				pkg.NewPackageWithCatThin("utils", "jq", ">=0")))

			s := NewSolver(repo.Config, &SolverOpts{IgnoreMasks: true})
			s.SetDatabase(pkg.NewInMemoryDatabase(false))

			requested := []*pkg.DefaultPackage{
				pkg.NewPackageWithCatThin("app-admin", "entities-catalog", ">=0"),
			}
			if test.withDevkit {
				requested = append(requested,
					pkg.NewPackageWithCatThin("dev-util", "mark-devkit", ">=0"))
			}
			install, _, err := s.Install(&requested)
			if err != nil {
				t.Fatal(err)
			}

			got := selectedNames(install)
			if len(got) != len(test.expected) {
				t.Errorf("expected %v, got %v", test.expected, got)
			}
			for _, e := range test.expected {
				if !got[e] {
					t.Errorf("expected %s, got %v", e, got)
				}
			}
		})
	}
}
