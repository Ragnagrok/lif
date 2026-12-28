// Package lif is Líf, a backend framework for Hago: its modules are the .hgo files beside this
// one. What is here is for the command in cmd/lif.
package lif

import "embed"

// Guide is what who writes a program with it reads, a person or an agent.
//
//go:embed AGENTS.md
var Guide string

// Template is the application to begin with.
//
//go:embed all:template
var Template embed.FS
