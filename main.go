/*
Copyright © 2025 Gavin <me@gavv.in>
*/

// Command weg manages Frappe development environments.
package main

import (
	"os"

	"github.com/gavindsouza/weg/internal/cli"
)

func main() {
	os.Exit(cli.Main())
}
