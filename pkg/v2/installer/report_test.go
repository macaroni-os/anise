/*
Copyright © 2019-2026 Macaroni OS Linux
See AUTHORS and LICENSE for the license details and contributors.
*/
package installer

import (
	"encoding/json"
	"errors"
	"testing"

	cfg "github.com/macaroni-os/anise/pkg/config"
	pkg "github.com/macaroni-os/anise/pkg/package"
	artifact "github.com/macaroni-os/anise/pkg/v2/compiler/types/artifact"
	solver "github.com/macaroni-os/anise/pkg/v2/solver"
)

func TestReport(t *testing.T) {
	op := func(action, name, version string) *solver.Operation {
		return solver.NewOperation(action, &artifact.PackageArtifact{
			Runtime: pkg.NewPackageWithCatThin("test", name, version),
		})
	}
	ops := []*solver.Operation{
		op(solver.RemovePackage, "c", "1"),
		op(solver.RemovePackage, "a", "1"),
		op(solver.AddPackage, "b", "1"),
		op(solver.UpdatePackage, "a", "2"),
	}

	m := NewArtifactsManager(cfg.NewAniseConfig(nil))
	m.resetReport()

	check := func(err error, expected string) {
		t.Helper()
		m.lastError = err
		data, e := json.Marshal(m.GetReport())
		if e != nil {
			t.Fatal(e)
		}
		if string(data) != expected {
			t.Errorf("expected %s, got %s", expected, data)
		}
	}

	// The results must be usable also when the report is disabled.
	for _, r := range m.loadOperations(&ops, false) {
		r.setDone(solver.AddPackage)
		r.setFailed(errors.New("error"))
	}
	check(nil, `{"operations":[],"reasons":[]}`)

	m.SolverReasons = append(m.SolverReasons, &solver.SolverReason{
		Package: "test/a-3", Reason: solver.ReasonInstalled, By: "test/d-1",
	})
	results := m.loadOperations(&ops, true)
	if len(results) != len(ops) {
		t.Fatalf("expected %d results, got %d", len(ops), len(results))
	}
	results[0].setDone(ops[0].Action)
	// The remove of a-1 doesn't complete the update.
	results[1].setDone(ops[1].Action)
	results[2].setFailed(errors.New("broken"))
	check(errors.New("stop"), `{"operations":[`+
		`{"action":"D","category":"test","name":"c","version":"1","done":true},`+
		`{"action":"N","category":"test","name":"b","version":"1","done":false,"error":"broken"},`+
		`{"action":"U","category":"test","name":"a","version":"2","old_version":"1","done":false}],`+
		`"reasons":[{"package":"test/a-3","reason":"installed","by":"test/d-1"}],`+
		`"error":"stop"}`)

	results[3].setDone(ops[3].Action)
	if !m.Operations[2].Done {
		t.Error("expected update done")
	}
}
