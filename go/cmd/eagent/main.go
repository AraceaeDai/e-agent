package main

import (
	"eagent/internal/cli"
	"os"
)

func main() { os.Exit(cli.RunArgs(os.Args[1:], os.Stdin, os.Stdout)) }
