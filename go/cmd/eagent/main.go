package main

import (
	agent "eagent"
	"os"
)

func main() { agent.Run(os.Stdin, os.Stdout) }
