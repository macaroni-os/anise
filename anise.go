package main

import (
	"github.com/macaroni-os/anise/cmd"
	"github.com/macaroni-os/anise/pkg/helpers/userns"
)

func main() {
	// Complete the setup of the rootless mode if needed.
	userns.Init()

	cmd.Execute()
}
