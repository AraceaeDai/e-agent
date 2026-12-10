package main

import (
	"github.com/AraceaeDai/e-agent/go/internal/cli"
	"os"
)

func main() { os.Exit(cli.RunArgs(os.Args[1:], os.Stdin, os.Stdout)) }
