/*
Copyright © 2019-2026 Macaroni OS Linux
See AUTHORS and LICENSE for the license details and contributors.
*/
package installer

import (
	pkg "github.com/macaroni-os/anise/pkg/package"
	artifact "github.com/macaroni-os/anise/pkg/v2/compiler/types/artifact"
	solver "github.com/macaroni-os/anise/pkg/v2/solver"
)

// OperationResult describes a package installed, updated or removed.
// It doesn't contain the artefact to reduce the memory used.
type OperationResult struct {
	// Action is one of the actions defined by the solver.
	Action     string `yaml:"action" json:"action"`
	Category   string `yaml:"category" json:"category"`
	Name       string `yaml:"name" json:"name"`
	Version    string `yaml:"version" json:"version"`
	Repository string `yaml:"repository,omitempty" json:"repository,omitempty"`
	// OldVersion is the version replaced by an update.
	OldVersion string `yaml:"old_version,omitempty" json:"old_version,omitempty"`
	// Done is false if the operation isn't been executed or it's failed.
	Done  bool   `yaml:"done" json:"done"`
	Error string `yaml:"error,omitempty" json:"error,omitempty"`
}

// Report contains the operations and the versions discarded by the solver
// on the last install, upgrade or uninstall.
type Report struct {
	Operations []*OperationResult     `yaml:"operations" json:"operations"`
	Reasons    []*solver.SolverReason `yaml:"reasons" json:"reasons"`
	Error      string                 `yaml:"error,omitempty" json:"error,omitempty"`
}

func newOperationResult(action string, p *pkg.DefaultPackage) *OperationResult {
	return &OperationResult{
		Action:     action,
		Category:   p.GetCategory(),
		Name:       p.GetName(),
		Version:    p.GetVersion(),
		Repository: p.GetRepository(),
	}
}

// NOTE: The results are nil when the report is disabled.

// setDone marks the operation as executed. The remove of the old version
// of a package to update doesn't complete the update.
func (r *OperationResult) setDone(action string) {
	if r != nil && r.Action == action {
		r.Done = true
	}
}

func (r *OperationResult) setFailed(err error) {
	if r != nil {
		r.Done = false
		r.addError(err)
	}
}

func (r *OperationResult) addError(err error) {
	if r == nil {
		return
	}
	if r.Error != "" {
		r.Error += "; "
	}
	r.Error += err.Error()
}

// GetReasons returns the versions discarded by the solver
// on the last install or upgrade.
func (m *ArtifactsManager) GetReasons() *[]*solver.SolverReason {
	return &m.SolverReasons
}

// GetReport returns the report of the last install, upgrade or uninstall.
// The operations are available only if the report is enabled on the options.
func (m *ArtifactsManager) GetReport() *Report {
	ans := &Report{
		Operations: m.Operations,
		Reasons:    m.SolverReasons,
	}
	if m.lastError != nil {
		ans.Error = m.lastError.Error()
	}
	return ans
}

func (m *ArtifactsManager) resetReport() {
	m.SolverReasons = []*solver.SolverReason{}
	m.Operations = []*OperationResult{}
	m.lastError = nil
}

// loadOperations prepares the operations of the report and returns the result
// to update for every operation in input. The remove of the old version of a
// package and the install of the new version are the same operation.
func (m *ArtifactsManager) loadOperations(ops *[]*solver.Operation, enabled bool) []*OperationResult {
	ans := make([]*OperationResult, len(*ops))
	if !enabled {
		return ans
	}

	m.Operations = []*OperationResult{}
	updates := make(map[string]*OperationResult, 0)
	for idx, op := range *ops {
		if op.Action != solver.RemovePackage {
			p := op.Artifact.GetPackage()
			ans[idx] = newOperationResult(op.Action, p)
			updates[p.PackageName()] = ans[idx]
		}
	}

	for idx, op := range *ops {
		if op.Action == solver.RemovePackage {
			p := op.Artifact.GetPackage()
			if r, ok := updates[p.PackageName()]; ok {
				r.OldVersion = p.GetVersion()
				ans[idx] = r
				continue
			}
			ans[idx] = newOperationResult(op.Action, p)
		}
		m.Operations = append(m.Operations, ans[idx])
	}

	return ans
}

// planOperations loads on the report the operations that aren't executed.
func (m *ArtifactsManager) planOperations(p2i, p2u, p2r *artifact.ArtifactsPack, enabled bool) error {
	if !enabled {
		return nil
	}
	ops, err := m.sortPackages2Install(p2i, p2u, p2r)
	if err != nil {
		return err
	}
	m.loadOperations(ops, true)
	return nil
}
