/*
Copyright © 2019-2026 Macaroni OS Linux
See AUTHORS and LICENSE for the license details and contributors.
*/
package userns

import (
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

func TestUserns(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "Userns Suite")
}
