package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"time"

	"offgrid/internal/update"
)

const updateHelp = `offgrid update check [-url URL] [-json] [-timeout 10s]

  Asks the release server whether a newer version exists, and prints the answer. That is all it does: it never
  downloads or installs anything, never runs unless you run it, and sends no version or machine information.
  Exit 0 whenever it got an answer (up to date or not), 1 if it could not ask (offline, say).

  To upgrade, download the new release yourself and verify it (docs/releasing.md); the upgrade makes a safety
  copy of your database first.`

func cmdUpdate(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		fmt.Fprintln(stdout, updateHelp)
		return 0
	}
	if args[0] != "check" {
		fmt.Fprintf(stderr, "update: unknown command %q\n\n%s\n", args[0], updateHelp)
		return 2
	}
	fs := flag.NewFlagSet("update check", flag.ContinueOnError)
	fs.SetOutput(stderr)
	u := fs.String("url", update.DefaultURL, "the release document to read (https)")
	asJSON := fs.Bool("json", false, "print one JSON object")
	to := fs.Duration("timeout", 10*time.Second, "give up after this long")
	if err := fs.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "update check: unexpected argument %q\n\n%s\n", fs.Arg(0), updateHelp)
		return 2
	}
	if *to <= 0 {
		fmt.Fprintln(stderr, "error: -timeout must be positive")
		return 2
	}
	ctx, cancel := context.WithTimeout(context.Background(), *to)
	defer cancel()
	res, err := update.Check(ctx, version, *u, &http.Client{Timeout: *to})
	if err != nil {
		fmt.Fprintf(stderr, "%v\n", err)
		return 1
	}
	if *asJSON {
		b, _ := json.Marshal(res)
		fmt.Fprintln(stdout, string(b))
		return 0
	}
	switch res.Status {
	case "newer":
		fmt.Fprintf(stdout, "A newer version is available: %s (you have %s).\n", res.Latest, res.Current)
		if res.URL != "" {
			fmt.Fprintf(stdout, "Release notes and files: %s\n", res.URL)
		}
		fmt.Fprintln(stdout, "Nothing was downloaded. Verify the files before you run them: docs/releasing.md")
	case "current":
		fmt.Fprintf(stdout, "You have the latest version (%s).\n", res.Current)
	default:
		fmt.Fprintf(stdout, "This build (%s) is newer than the latest release (%s).\n", res.Current, res.Latest)
	}
	return 0
}
