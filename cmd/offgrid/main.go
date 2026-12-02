// Command offgrid is the Offgrid command-line tool.
//
// Commands:
//
//	offgrid models   list the models installed in Ollama
//	offgrid bench    measure tokens/sec on this machine
//	offgrid ask      ask a local model a question, streaming the answer
//	offgrid parse    turn a worker message into a validated command
//	offgrid eval     measure how reliably models produce valid commands
//	offgrid exec     run commands through the tool registry, no model involved
//	offgrid tools    list the tools a model can ask for
//	offgrid agent    run messages through the tiered loop: rules first, model second
//	offgrid store    inspect, verify and rebuild the SQLite task store
//	offgrid net      watch connectivity: ONLINE, DEGRADED or OFFLINE
//	offgrid queue    the durable job queue: enqueue, list, claim, done, fail, retry
//	offgrid ca       a small private certificate authority for HTTPS on the site network
//	offgrid identity this device's cryptographic key and ID (ECDSA P-256)
package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"offgrid/internal/bench"
	"offgrid/internal/ollama"
	"offgrid/internal/sysinfo"
)

// version is a var so a release build can stamp it: -ldflags "-X main.version=1.2.3".
var version = "1.0.0-beta.1"

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// run is main with its inputs and outputs passed in, so tests can call it
// directly. os.Exit lives only in main(): calling it deeper would skip
// deferred cleanup and make the code impossible to test.
func run(args []string, stdout, stderr io.Writer) int {
	return runIn(args, os.Stdin, stdout, stderr)
}

// runIn is run with standard input passed in as well, for the commands that
// can read a prompt from a pipe (offgrid ask). Tests give it a strings.Reader.
func runIn(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		usage(stderr)
		return 2
	}
	switch args[0] {
	case "models":
		return cmdModels(args[1:], stdout, stderr)
	case "bench":
		return cmdBench(args[1:], stdout, stderr)
	case "ask":
		return cmdAsk(args[1:], stdin, stdout, stderr)
	case "parse":
		return cmdParse(args[1:], stdin, stdout, stderr)
	case "eval":
		return cmdEval(args[1:], stdout, stderr)
	case "exec":
		return cmdExec(args[1:], stdin, stdout, stderr)
	case "tools":
		return cmdTools(args[1:], stdout, stderr)
	case "agent":
		return cmdAgent(args[1:], stdin, stdout, stderr)
	case "store":
		return cmdStore(args[1:], stdout, stderr)
	case "net":
		return cmdNet(args[1:], stdout, stderr)
	case "drain":
		return cmdDrain(args[1:], stdout, stderr)
	case "task":
		return cmdTask(args[1:], stdout, stderr)
	case "sync":
		return cmdSync(args[1:], stdout, stderr)
	case "orset":
		return cmdORSet(args[1:], stdout, stderr)
	case "lww":
		return cmdLWW(args[1:], stdout, stderr)
	case "clock":
		return cmdClock(args[1:], stdout, stderr)
	case "top":
		return cmdTop(args[1:], stdout, stderr)
	case "fault":
		return cmdFault(args[1:], stdout, stderr)
	case "queue":
		return cmdQueue(args[1:], stdout, stderr)
	case "answers":
		return cmdAnswers(args[1:], stdout, stderr)
	case "suggestions":
		return cmdSuggestions(args[1:], stdout, stderr)
	case "sim":
		return cmdSim(args[1:], stdout, stderr)
	case "perf":
		return cmdPerf(args[1:], stdout, stderr)
	case "web":
		return cmdWeb(args[1:], stdout, stderr)
	case "phone":
		return cmdPhone(args[1:], stdout, stderr)
	case "api":
		return cmdAPI(args[1:], stdout, stderr)
	case "backup":
		return cmdBackup(args[1:], stdout, stderr)
	case "init":
		return cmdInit(args[1:], stdin, stdout, stderr)
	case "diag":
		return cmdDiag(args[1:], stdout, stderr)
	case "metrics":
		return cmdMetrics(args[1:], stdout, stderr)
	case "health":
		return cmdHealth(args[1:], stdout, stderr)
	case "doctor":
		return cmdDoctor(args[1:], stdout, stderr)
	case "update":
		return cmdUpdate(args[1:], stdout, stderr)
	case "ca":
		return cmdCA(args[1:], stdout, stderr)
	case "identity":
		return cmdIdentity(args[1:], stdout, stderr)
	case "hub":
		return cmdHub(args[1:], stdout, stderr)
	case "version":
		fmt.Fprintln(stdout, "offgrid", version)
		return 0
	case "help", "-h", "--help":
		usage(stdout)
		return 0
	default:
		fmt.Fprintf(stderr, "unknown command %q\n\n", args[0])
		usage(stderr)
		return 2
	}
}

func usage(w io.Writer) {
	fmt.Fprint(w, `offgrid: an AI agent runtime that keeps working when the internet doesn't.

Usage:
  offgrid models [-host URL]
  offgrid bench  [-host URL] [-models a,b] [-runs N] [-quick] [-md FILE] [-json FILE]
  offgrid ask    [-model NAME] [-system TEXT] [-stats] PROMPT...
  offgrid parse  [-model NAME] [-v] MESSAGE...      turn a worker message into a validated JSON command
  offgrid eval   [-models a,b] [-ablation] [-limit N] [-md FILE] [-json FILE]
  offgrid exec   [-script FILE] [-seed] [-now TIME] [-json] [-strict] [COMMAND-JSON...]   run commands, no model
  offgrid tools                                     list the tools a model can ask for
  offgrid agent  [-no-model] [-seed] [-eval] [-log FILE] [MESSAGE...]   rules first, model second; shows tier and latency
  offgrid agent  -route [-queue FILE] [-net auto|online|offline] ...      hard messages wait in the durable queue
  offgrid doctor [-db FILE] [-deep] [-json]                          is this machine fit to run a node? clock, disk, ports, SQLite integrity (changes nothing)
  offgrid ca     init|issue|show|spike                              a small private certificate authority for HTTPS on the site network (see offgrid ca help)
  offgrid identity init|show [-key FILE] [-json]                    this device's cryptographic key and ID (see offgrid identity help)
  offgrid store  -db FILE info|verify [-anchor F]|head|rebuild|ops|fields   inspect the task store; verify checks the hash chain
  offgrid net    [-url A,B] [-dns HOST] [-interval D] [-once] [-for D]   watch ONLINE / DEGRADED / OFFLINE
  offgrid task   -db FILE list|delete REF|remove-note REF N          show and delete tasks (no model involved)
  offgrid sync   serve|once|summary -db FILE ...                       exchange tasks with another replica over HTTP (HMAC-signed)
  offgrid hub    serve|group add|group list                            a relay that routes ops between groups over mutual TLS
  offgrid clock  demo [-skew 10m]                                     why wall clocks cannot order edits, and the hybrid clock that can
  offgrid orset  demo                                                 what happens when I delete a task while you edit it
  offgrid lww    demo                                                 how two replicas merge edits to the same task, per field
  offgrid top    -queue FILE                                          one screen: connection, queue, tiers (live)
  offgrid web    -db FILE [-queue FILE] [-listen 127.0.0.1:8787]     the dashboard in your browser, from this one binary (this machine only)
  offgrid phone  pair|serve|reset-sessions -db FILE                   field client PWA and queued writes for phones on site
  offgrid api    serve|spec|export|import|webhook -db FILE            stable HTTP API (/v1), webhooks, and CSV import/export
  offgrid init   [-dir DIR] [-label NAME] [-profile light|full] [-yes] set up key, database, env file and systemd units
  offgrid backup create|verify|restore|list -db FILE                  consistent, verified copies you can restore from
  offgrid diag   [-db FILE] [-out FILE]                               support bundle safe to attach to a bug report
  offgrid metrics serve|print|slo|rules [-db FILE]                    metrics about this node in Prometheus format
  offgrid health [-db FILE] [-json]                                   0 if no alert is firing, 1 if one is (with runbook link)
  offgrid suggestions -db FILE [list|accept ID|dismiss ID]            what an AI proposed; only you apply it
  offgrid perf   [-quick] [-repeats N] [-md FILE] [-json FILE] [-svg FILE] [-readme FILE]   store, sync, queue and memory costs on this machine (no model)
  offgrid sim    [-seeds N] [-seed S] [-replay FILE] [-j W]         random partitions, clock skew and crashes; every seed replays exactly
  offgrid answers -db FILE [-json]                                   what the slow brain (deep_think) concluded; syncs like tasks
  offgrid drain  -db FILE [-once] [-concurrency N] [-deep-host URL]   empty the queue: runs saved jobs, waits for the network
  offgrid fault  serve|set|show   break the network on purpose: -fault-latency/-drop/-partition/-file/-schedule on net and agent -route
  offgrid queue  [-q FILE] enqueue|list|stats|claim|done|fail|retry|jitter   the durable job queue
  (exec and agent take -db FILE, or $OFFGRID_DB, to keep tasks between runs)
  offgrid update check [-url URL] [-json] [-timeout 10s]             ask whether a newer release exists (never downloads)
  offgrid version

Flags go before the prompt. With no PROMPT, ask reads it from standard input:
  echo "what is a CRDT?" | offgrid ask

Run "offgrid bench -h" or "offgrid ask -h" for all options.
`)
}

// ---- models -----------------------------------------------------------

func cmdModels(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("models", flag.ContinueOnError)
	fs.SetOutput(stderr)
	host := fs.String("host", defaultHost(), "Ollama server URL (default: $OLLAMA_HOST or http://127.0.0.1:11434)")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	client := ollama.NewClient(normalizeHost(*host))

	ver, err := client.Version(ctx)
	if err != nil {
		printError(stderr, err)
		return 1
	}
	models, err := client.ListModels(ctx)
	if err != nil {
		printError(stderr, err)
		return 1
	}

	fmt.Fprintf(stdout, "Ollama %s at %s\n\n", ver, client.BaseURL)
	if len(models) == 0 {
		fmt.Fprintln(stdout, "No models installed yet. Try: ollama pull llama3.2:3b")
		return 0
	}
	tw := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "MODEL\tPARAMS\tQUANT\tSIZE")
	for _, m := range models {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%.1f GB\n", m.Name, m.ParameterSize, m.Quantization, float64(m.SizeBytes)/1e9)
	}
	tw.Flush()
	return 0
}

// ---- bench ------------------------------------------------------------

func cmdBench(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("bench", flag.ContinueOnError)
	fs.SetOutput(stderr)
	host := fs.String("host", defaultHost(), "Ollama server URL (default: $OLLAMA_HOST or http://127.0.0.1:11434)")
	modelList := fs.String("models", "llama3.2:1b,llama3.2:3b", "comma-separated models to benchmark")
	runs := fs.Int("runs", 3, "timed runs per model and prompt (the median is reported)")
	timeout := fs.Duration("timeout", 5*time.Minute, "time limit for a single request")
	quick := fs.Bool("quick", false, "short prompt only (faster, skips the prompt-processing test)")
	mdPath := fs.String("md", "", "also write the Markdown table to this file")
	jsonPath := fs.String("json", "", "also write the results as JSON to this file")
	readme := fs.String("readme", "", "rewrite the block between "+benchStart+" and "+benchEnd+" in this file (only if every model succeeded)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	models := splitList(*modelList)
	if len(models) == 0 {
		fmt.Fprintln(stderr, "error: -models is empty")
		return 2
	}
	if *runs < 1 {
		fmt.Fprintln(stderr, "error: -runs must be at least 1")
		return 2
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	client := ollama.NewClient(normalizeHost(*host))

	ver, err := client.Version(ctx)
	if err != nil {
		printError(stderr, err)
		return 1
	}
	installed, err := client.ListModels(ctx)
	if err != nil {
		printError(stderr, err)
		return 1
	}
	if missing := missingModels(installed, models); len(missing) > 0 {
		fmt.Fprintln(stderr, "error: these models are not installed yet:")
		for _, m := range missing {
			fmt.Fprintf(stderr, "  ollama pull %s\n", m)
		}
		return 1
	}

	hw := sysinfo.Detect()
	fmt.Fprintf(stderr, "Machine: %s, %d threads, %.1f GiB RAM\n", hw.CPU, hw.Threads, hw.MemGiB)
	fmt.Fprintf(stderr, "Tip: close your browser and plug in the charger for honest numbers. Ctrl-C cancels.\n\n")

	rows, runErr := bench.Run(ctx, client, bench.Config{
		Models:     models,
		Prompts:    bench.DefaultPrompts(*quick),
		Runs:       *runs,
		RunTimeout: *timeout,
		Salt:       fmt.Sprint(time.Now().UnixNano()),
		Progress: func(format string, a ...any) {
			fmt.Fprintf(stderr, format+"\n", a...)
		},
	})

	meta := bench.Meta{
		Date:          time.Now().Format("2006-01-02"),
		OllamaVersion: ver,
		Hardware:      hw,
		Runs:          *runs,
	}
	if len(rows) > 0 {
		fmt.Fprintln(stderr)
		if err := bench.WriteMarkdown(stdout, meta, rows); err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
		if *mdPath != "" {
			if err := writeFile(*mdPath, func(w io.Writer) error { return bench.WriteMarkdown(w, meta, rows) }); err != nil {
				fmt.Fprintf(stderr, "error: %v\n", err)
				return 1
			}
		}
		if *jsonPath != "" {
			if err := writeFile(*jsonPath, func(w io.Writer) error { return bench.WriteJSON(w, meta, rows) }); err != nil {
				fmt.Fprintf(stderr, "error: %v\n", err)
				return 1
			}
		}
	}
	if runErr != nil {
		fmt.Fprintf(stderr, "\nstopped early: %v (partial results above)\n", runErr)
		return 1
	}
	for _, r := range rows {
		if r.Error != "" {
			return 1 // the table already lists which model failed and why
		}
	}
	if *readme != "" {
		var md bytes.Buffer
		if err := bench.WriteMarkdown(&md, meta, rows); err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
		if err := updateBlock(*readme, benchStart, benchEnd, md.String()); err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
		fmt.Fprintf(stderr, "updated %s\n", *readme)
	}
	return 0
}

// ---- helpers ----------------------------------------------------------

func defaultHost() string {
	if h := os.Getenv("OLLAMA_HOST"); h != "" {
		return h
	}
	return ollama.DefaultBaseURL
}

// normalizeHost accepts "127.0.0.1:11434" (the form OLLAMA_HOST usually uses)
// as well as a full URL.
func normalizeHost(h string) string {
	h = strings.TrimSpace(h)
	if h == "" {
		return ollama.DefaultBaseURL
	}
	if !strings.Contains(h, "://") {
		h = "http://" + h
	}
	return strings.TrimRight(h, "/")
}

func splitList(s string) []string {
	var out []string
	for _, part := range strings.Split(s, ",") {
		if p := strings.TrimSpace(part); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// canonicalModel makes "llama3.2" and "llama3.2:latest" compare equal.
func canonicalModel(name string) string {
	if !strings.Contains(name, ":") {
		return name + ":latest"
	}
	return name
}

func missingModels(installed []ollama.Model, wanted []string) []string {
	have := make(map[string]bool, len(installed))
	for _, m := range installed {
		have[canonicalModel(m.Name)] = true
	}
	var missing []string
	for _, w := range wanted {
		if !have[canonicalModel(w)] {
			missing = append(missing, w)
		}
	}
	return missing
}

func writeFile(path string, write func(io.Writer) error) (err error) {
	if d := filepath.Dir(path); d != "" && d != "." {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := f.Close(); err == nil {
			err = cerr
		}
	}()
	return write(f)
}

// printError turns the client's typed errors into advice a person can act on.
func printError(w io.Writer, err error) {
	var apiErr *ollama.APIError
	switch {
	case errors.Is(err, ollama.ErrUnreachable):
		fmt.Fprintf(w, "error: %v\n\nIs Ollama running? Start it with: ollama serve\n(or check: systemctl status ollama)\n", err)
	case errors.As(err, &apiErr) && apiErr.Status == 404:
		fmt.Fprintf(w, "error: %v\n\nThe model may not be installed. See what is: offgrid models\n", err)
	case errors.Is(err, context.Canceled):
		fmt.Fprintln(w, "cancelled")
	default:
		fmt.Fprintf(w, "error: %v\n", err)
	}
}
