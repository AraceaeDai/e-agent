package main

import (
	"eagent/internal/cli"
	"os"
)

func main() { cli.Run(os.Stdin, os.Stdout) }
