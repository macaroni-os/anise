/*
Copyright © 2019-2026 Macaroni OS Linux
See AUTHORS and LICENSE for the license details and contributors.
*/
package solver

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/macaroni-os/anise/pkg/config"
	pkg "github.com/macaroni-os/anise/pkg/package"
	"github.com/macaroni-os/anise/pkg/v2/render"
	"github.com/macaroni-os/anise/pkg/v2/tree"
)

func selectors(section string, values ...string) string {
	ans := section + ":\n"
	for _, v := range values {
		name, version, _ := strings.Cut(v, "@")
		ans += fmt.Sprintf("- name: %s\n  category: test\n  version: %q\n", name, version)
	}
	return ans
}

func TestResolveCandidates(t *testing.T) {
	requires := func(values ...string) string { return selectors("requires", values...) }
	conflicts := func(values ...string) string { return selectors("conflicts", values...) }

	for _, test := range []struct {
		name string
		// Map between name/version and the content of the specs file.
		pkgs map[string]string
		// Content to append on definition.yaml.
		definitions map[string]string
		expected    []string
		err         string
		// The conflicts and the requires of the copy section
		// are available only for the build solver.
		onlyBuild bool
	}{
		{
			name:     "newest version",
			pkgs:     map[string]string{"a/1": requires("b@>=0"), "b/1": "", "b/2": "", "b/10": ""},
			expected: []string{"b-10", "a-1"},
		},
		{
			name: "version admitted by all packages",
			pkgs: map[string]string{
				"a/1": requires("b@>=2", "c@>=0"), "c/1": requires("b@<3"),
				"b/1": "", "b/2": "", "b/3": "",
			},
			expected: []string{"b-2", "c-1", "a-1"},
		},
		{
			// b-2 is selected before the analysis of c.
			name: "older version of a package already selected",
			pkgs: map[string]string{
				"a/1": requires("b@>=0", "c@>=0"), "c/1": requires("d@>=0"),
				"d/1": requires("b@<2"), "b/1": "", "b/2": "",
			},
			expected: []string{"b-1", "d-1", "c-1", "a-1"},
		},
		{
			name: "dependency of a discarded version",
			pkgs: map[string]string{
				"a/1": requires("b@<2"), "b/1": "", "b/2": requires("z@>=0"), "z/1": "",
			},
			expected: []string{"b-1", "a-1"},
		},
		{
			name: "versions not compatible",
			pkgs: map[string]string{
				"a/1": requires("b@>=2", "c@>=0"), "c/1": requires("b@<2"),
				"b/1": "", "b/2": "",
			},
			err: "No valid candidates found",
		},
		{
			name: "conflict of the first dependency",
			pkgs: map[string]string{
				"a/1": requires("b@>=0", "c@>=0"), "b/1": conflicts("c@>=0"), "c/1": "",
			},
			err: "No valid candidates found",
		},
		{
			name: "conflict of the last dependency",
			pkgs: map[string]string{
				"a/1": requires("b@>=0", "c@>=0"), "b/1": "", "c/1": conflicts("b@>=0"),
			},
			err: "No valid candidates found",
		},
		{
			name: "conflict only with the newest version",
			pkgs: map[string]string{
				"a/1": requires("b@>=0", "c@>=0"), "b/1": "", "b/2": "", "c/1": conflicts("b@>=2"),
			},
			expected: []string{"b-1", "c-1", "a-1"},
		},
		{
			name: "missing dependency",
			pkgs: map[string]string{"a/1": requires("missing@>=0")},
			err:  "dependency test/missing->=0 required by test/a-1 not found",
		},
		{
			name: "missing dependency of a dependency",
			pkgs: map[string]string{"a/1": requires("b@>=0"), "b/1": requires("missing@>=0")},
			err:  "dependency test/missing->=0 required by test/b-1 not found",
		},
		{
			name: "missing dependency only for the newest version",
			pkgs: map[string]string{
				"a/1": requires("b@>=0"), "b/1": "", "b/2": requires("missing@>=0"),
			},
			expected: []string{"b-1", "a-1"},
		},
		{
			name:        "dependency only provided",
			pkgs:        map[string]string{"a/1": requires("virtual@>=0"), "p/1": ""},
			definitions: map[string]string{"p/1": selectors("provides", "virtual@1")},
			expected:    []string{"a-1"},
		},
		{
			name: "missing package of the copy section",
			pkgs: map[string]string{
				"a/1": "copy:\n- package:\n    name: missing\n    category: test\n" +
					"    version: \">=0\"\n  source: /a\n  destination: /\n",
			},
			err:       "dependency test/missing->=0 required by test/a-1 not found",
			onlyBuild: true,
		},
	} {
		run := func(t *testing.T, runtime bool) {
			root := t.TempDir()
			for nv, content := range test.pkgs {
				dir := filepath.Join(root, nv)
				if err := os.MkdirAll(dir, 0755); err != nil {
					t.Fatal(err)
				}
				name, version, _ := strings.Cut(nv, "/")
				definition := fmt.Sprintf("name: %s\ncategory: test\nversion: %q\n%s",
					name, version, test.definitions[nv])
				if runtime {
					definition += content
				}
				for file, data := range map[string]string{
					"definition.yaml": definition,
					"build.yaml":      "image: alpine\n" + content,
				} {
					if err := os.WriteFile(filepath.Join(dir, file), []byte(data), 0644); err != nil {
						t.Fatal(err)
					}
				}
			}

			cfg := config.NewAniseConfig(nil)
			forestGuard := tree.NewForestGuard(cfg)
			if err := forestGuard.LoadTrees([]string{root}, true); err != nil {
				t.Fatal(err)
			}

			resolve := func() ([]string, error) {
				selector := pkg.NewPackageWithCatThin("test", "a", ">=0")
				if runtime {
					s := NewRuntimeSolver(cfg, NewRuntimeSolverOpts())
					s.SetForestGuard(forestGuard)
					pack, err := s.ResolvePackage(selector)
					ans := []string{}
					for _, art := range pack.Artifacts {
						ans = append(ans, art.GetPackage().Name+"-"+art.GetPackage().Version)
					}
					return ans, err
				}
				s := NewBuildSolver(cfg, NewBuildSolverOpts())
				s.SetForestGuard(forestGuard)
				s.SetRenderEngine(render.NewRenderEngine(cfg))
				pack, err := s.ResolvePackage(selector)
				ans := []string{}
				for _, art := range pack.Artifacts {
					ans = append(ans, art.GetPackage().Name+"-"+art.GetPackage().Version)
				}
				return ans, err
			}

			for i := 0; i < 10; i++ {
				got, err := resolve()
				if test.err != "" {
					if err == nil || !strings.Contains(err.Error(), test.err) {
						t.Fatalf("expected error %q, got %v with %v", test.err, err, got)
					}
					continue
				}
				if err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(got, test.expected) {
					t.Fatalf("expected %v, got %v", test.expected, got)
				}
			}
		}

		t.Run("build/"+test.name, func(t *testing.T) { run(t, false) })
		if !test.onlyBuild {
			t.Run("runtime/"+test.name, func(t *testing.T) { run(t, true) })
		}
	}
}
