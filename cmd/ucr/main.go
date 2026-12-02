// Command ucr is a read-only command line over the published ucrecords database.
package main

import (
	"os"

	"github.com/zippy1981/ucrecords-go/internal/cli"
)

func main() {
	os.Exit(cli.Run(os.Args[1:], os.Stdout, os.Stderr))
}
