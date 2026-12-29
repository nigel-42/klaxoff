package main

import (
	"fmt"
	"io"

	"github.com/nigel-42/klaxoff/internal/version"
)

func runVersion(stdout io.Writer) int {
	fmt.Fprint(stdout, version.String())
	return 0
}
