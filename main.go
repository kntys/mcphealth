// Command mcphealth lists the MCP servers configured in local MCP clients
// (Claude Desktop, Claude Code, Cursor, VS Code) together with:
//   - tool count and a rough token estimate of their tool definitions (--connect)
//   - whether write/delete-looking tools carry destructiveHint (--connect)
//   - config values that look like plaintext credentials
//
// It produces an inventory for a human to review. It does not certify that
// anything is safe.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/signal"
	"runtime/debug"
	"strconv"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"
)

// version is set by scripts/build-release.sh. Other builds, such as
// "go install ...@latest", report the version Go recorded.
var version = ""

func init() {
	if version != "" {
		return
	}
	version = "dev"
	if bi, ok := debug.ReadBuildInfo(); ok && strings.HasPrefix(bi.Main.Version, "v") {
		version = bi.Main.Version[1:]
	}
}

type Row struct {
	Server
	Secrets  []SecretFinding `json:"secrets"`
	Stats    *ToolStats      `json:"tool_stats,omitempty"`
	ProbeErr string          `json:"probe_error,omitempty"`
}

type multiFlag []string

func (m *multiFlag) String() string     { return strings.Join(*m, ",") }
func (m *multiFlag) Set(v string) error { *m = append(*m, v); return nil }

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("mcphealth", flag.ContinueOnError)
	flags.SetOutput(stderr)
	var configs multiFlag
	flags.Var(&configs, "config", "config file to read (repeatable; replaces the default locations)")
	connect := flags.Bool("connect", false, "start/contact each server and read tools/list (RUNS the configured commands)")
	timeout := flags.Duration("timeout", 20*time.Second, "per-server timeout for --connect")
	asJSON := flags.Bool("json", false, "output JSON")
	showVersion := flags.Bool("version", false, "print version")
	flags.Usage = func() {
		fmt.Fprintf(stderr, "Usage: mcphealth [flags]\n\nLists MCP servers from client config files. Output is an inventory, not a safety guarantee.\n\n")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if *showVersion {
		fmt.Fprintln(stdout, "mcphealth", version)
		return 0
	}

	home, _ := os.UserHomeDir()
	short := homeShortener(home)

	var cands []candidate
	if len(configs) > 0 {
		for _, c := range configs {
			cands = append(cands, candidate{Client: "custom", Path: c})
		}
	} else {
		cwd, _ := os.Getwd()
		cands = defaultCandidates(home, cwd)
	}

	var rows []Row
	var readFiles []string
	seen := map[string]bool{}
	for _, c := range cands {
		if seen[c.Path] {
			continue
		}
		seen[c.Path] = true
		servers, err := loadFile(c.Client, c.Path)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) && len(configs) == 0 {
				continue
			}
			fmt.Fprintf(stderr, "warning: %s\n", short(err.Error()))
			continue
		}
		readFiles = append(readFiles, short(c.Path))
		for _, s := range servers {
			rows = append(rows, Row{Server: s, Secrets: FindSecrets(s)})
		}
	}

	if *connect {
		// Servers run in their own process groups, so Ctrl-C does not reach them:
		// catch it here and let the cancelled context stop them.
		base, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		for i := range rows {
			ctx, cancel := context.WithTimeout(base, *timeout)
			target, missing := expandServer(rows[i].Server, os.LookupEnv)
			tools, err := ListTools(ctx, target)
			cancel()
			if base.Err() != nil {
				fmt.Fprintln(stderr, "interrupted")
				return 130
			}
			if err != nil {
				rows[i].ProbeErr = short(redactError(err, target))
				if len(missing) > 0 {
					rows[i].ProbeErr += " (unset variables: " + strings.Join(missing, ", ") + ")"
				}
				continue
			}
			st := Analyze(tools)
			rows[i].Stats = &st
		}
	}

	// From here on rows are only printed.
	for i := range rows {
		rows[i].Server = redactServer(rows[i].Server).mapStrings(short)
	}

	if *asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(map[string]any{
			"note":         "Inventory only. Token counts are estimates (JSON bytes / 4). Absence of findings does not mean a server is safe.",
			"config_files": readFiles,
			"servers":      rows,
		})
		return 0
	}
	printTable(stdout, rows, readFiles, *connect)
	return 0
}

func printTable(w io.Writer, rows []Row, files []string, connected bool) {
	if len(files) == 0 {
		fmt.Fprintln(w, "No MCP client config files found. Use --config <path> to point at one.")
		return
	}
	fmt.Fprintln(w, "Config files read:")
	for _, f := range files {
		fmt.Fprintln(w, "  "+f)
	}
	fmt.Fprintln(w)

	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "CLIENT\tSERVER\tTRANSPORT\tTOOLS\t~TOKENS\tHINTS ro/destr/non-destr/none\tWRITE-LIKE no-hint/non-destr\tPLAINTEXT SECRETS")
	totalTools, totalTokens := 0, 0
	for _, r := range rows {
		name := r.Name
		if r.Scope != "" {
			name += " (" + r.Scope + ")"
		}
		tools, tokens, hints, write := "-", "-", "-", "-"
		if r.Stats != nil {
			s := r.Stats
			tools, tokens = strconv.Itoa(s.Tools), strconv.Itoa(s.EstTokens)
			hints = fmt.Sprintf("%d/%d/%d/%d", s.ReadOnly, s.DestructiveTrue, s.DestructiveFalse, s.NoHint)
			write = fmt.Sprintf("%d/%d", len(s.DestructiveNameNoHint), len(s.DestructiveNameHintFalse))
			totalTools += s.Tools
			totalTokens += s.EstTokens
		} else if r.ProbeErr != "" {
			tools = "error"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%d\n",
			r.Client, name, r.Transport(), tools, tokens, hints, write, len(r.Secrets))
	}
	tw.Flush()

	if connected {
		fmt.Fprintf(w, "\nTotal: %d tools, ~%d tokens of tool definitions (estimate: JSON bytes / 4)\n", totalTools, totalTokens)
	} else {
		fmt.Fprintln(w, "\nTOOLS/TOKENS/HINTS need --connect, which starts each configured stdio command and contacts each URL.")
	}

	var details []string
	for _, r := range rows {
		var lines []string
		for _, f := range r.Secrets {
			lines = append(lines, fmt.Sprintf("    secret?  %-28s %s", f.Where, f.Reason))
		}
		if r.Stats != nil && len(r.Stats.DestructiveNameNoHint) > 0 {
			lines = append(lines, "    write-like tools without any hint: "+strings.Join(r.Stats.DestructiveNameNoHint, ", "))
		}
		if r.Stats != nil && len(r.Stats.DestructiveNameHintFalse) > 0 {
			lines = append(lines, "    write-like tools marked non-destructive by their author: "+strings.Join(r.Stats.DestructiveNameHintFalse, ", "))
		}
		if r.ProbeErr != "" {
			lines = append(lines, "    connect error: "+r.ProbeErr)
		}
		if len(lines) > 0 {
			details = append(details, fmt.Sprintf("  [%s] %s\n%s", r.Client, r.Name, strings.Join(lines, "\n")))
		}
	}
	if len(details) > 0 {
		fmt.Fprintln(w, "\nDetails:")
		fmt.Fprintln(w, strings.Join(details, "\n"))
	}
	fmt.Fprintln(w, "\nThis is an inventory for review. An empty column does not mean a server is safe.")
}
