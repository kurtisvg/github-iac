package main

import (
	"os"

	"github.com/kurtisvg/github-iac/cmd"
)

func main() {
	os.Exit(cmd.Execute())
}
