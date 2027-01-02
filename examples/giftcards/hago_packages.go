// The Go packages that this module's .hgo files use, for go mod tidy, which
// does not see the Go that hago generates. Nothing compiles this file. hago
// adds what is missing from it; to stop using a package, delete its line.

//go:build hago_packages

package main

import (
	_ "github.com/Ragnagrok/lif"
	_ "github.com/Ragnagrok/lif/clock"
	_ "github.com/Ragnagrok/lif/oidc"
	_ "github.com/Ragnagrok/lif/oidc/pretend"
	_ "github.com/Ragnagrok/lif/pdf"
	_ "github.com/Ragnagrok/lif/pg"
	_ "github.com/Ragnagrok/lif/safe"
	_ "github.com/Ragnagrok/lif/sheet"
	_ "github.com/Ragnagrok/vef/dom"
)
