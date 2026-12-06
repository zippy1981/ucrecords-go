package cli

import (
	"context"
	"fmt"
	"io"

	"github.com/zippy1981/ucrecords-go/internal/dbfetch"
)

func runUpdate(args []string, stdout, stderr io.Writer) int {
	flags := newFlagSet("update", stderr)
	dbPath := flags.String("db", envOr("UCR_DB", defaultDBPath()), dbFlagHelp)
	url := flags.String("url", databaseURL, "where to download the database from")
	if _, err := parseArgs(flags, args); err != nil {
		return flagFailed(err)
	}
	res, err := dbfetch.Install(context.Background(), *url, *dbPath, userAgent(), stderr)
	if err != nil {
		return fail(stderr, err)
	}
	if res.Verified {
		fmt.Fprintf(stdout, "checksum verified against %s\n", res.Path+dbfetch.ChecksumSuffix)
	}
	fmt.Fprintf(stdout, "updated %s (%d MB, sha256 %s)\n", res.Path, res.Size>>20, res.SHA256)
	return 0
}
