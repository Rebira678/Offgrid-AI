// Command docsite builds the documentation site from the repo's Markdown and checks its links.
//
//	go run ./cmd/docsite build [-config docs/site/site.json] [-out site]
//	go run ./cmd/docsite check                                  (links in every .md file; exit 1 on a broken one)
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"offgrid/internal/docsite"
)

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

const usageText = "usage: docsite build [-root DIR] [-config FILE] [-out DIR] | docsite check [-root DIR]"

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 && (args[0] == "help" || args[0] == "-h" || args[0] == "--help") {
		fmt.Fprintln(stdout, usageText)
		return 0
	}
	if len(args) == 0 || (args[0] != "build" && args[0] != "check") {
		fmt.Fprintln(stderr, usageText)
		return 2
	}
	fs := flag.NewFlagSet(args[0], flag.ContinueOnError)
	fs.SetOutput(stderr)
	root := fs.String("root", ".", "the repo's top folder")
	var cfgPath, out *string
	if args[0] == "build" {
		cfgPath = fs.String("config", "", "site description (default ROOT/docs/site/site.json)")
		out = fs.String("out", "site", "where to write the site")
	}
	if err := fs.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "unexpected argument %q\n%s\n", fs.Arg(0), usageText)
		return 2
	}
	if args[0] == "check" {
		files, err := docsite.MarkdownFiles(*root)
		if err != nil {
			fmt.Fprintln(stderr, "error:", err)
			return 1
		}
		probs := docsite.CheckLinks(*root, files)
		for _, p := range probs {
			fmt.Fprintln(stderr, p)
		}
		if len(probs) > 0 {
			fmt.Fprintf(stderr, "%d broken link(s) in %d files\n", len(probs), len(files))
			return 1
		}
		fmt.Fprintf(stdout, "ok: links in %d Markdown files resolve (links to other sites are not checked)\n", len(files))
		return 0
	}
	cp := *cfgPath
	if cp == "" {
		cp = filepath.Join(*root, "docs", "site", "site.json")
	}
	cfg, err := docsite.LoadConfig(cp)
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	pages, err := docsite.Build(*root, cfg, *out)
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	fmt.Fprintf(stdout, "wrote %d pages to %s\n", len(pages), *out)
	return 0
}
