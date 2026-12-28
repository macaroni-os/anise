/*
Copyright © 2019-2026 Macaroni OS Linux
See AUTHORS and LICENSE for the license details and contributors.
*/
package box_test

import (
	"fmt"
	"os/exec"

	. "github.com/macaroni-os/anise/pkg/box"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/pkg/errors"
)

var _ = Describe("ExitCode", func() {
	run := func(script string) error {
		return exec.Command("/bin/sh", "-c", script).Run()
	}

	It("returns 0 without errors", func() {
		Expect(ExitCode(nil)).To(Equal(0))
	})
	It("returns the exit code of wrapped errors", func() {
		Expect(ExitCode(fmt.Errorf("box: %w", run("exit 42")))).To(Equal(42))
		Expect(ExitCode(errors.Wrap(run("exit 7"), "box"))).To(Equal(7))
	})
	It("returns 128+N for the signals", func() {
		Expect(ExitCode(run("kill -TERM $$"))).To(Equal(143))
	})
	It("returns 1 for the other errors", func() {
		Expect(ExitCode(errors.New("generic"))).To(Equal(1))
	})
})
