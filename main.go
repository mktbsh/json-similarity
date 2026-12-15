// Command json-similarity detects structural drift in observed API responses.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"regexp"
	"slices"
	"strings"

	"github.com/mktbsh/json-similarity/internal/jsim"
	"github.com/mktbsh/json-similarity/internal/shape"
)

const usage = `json-similarity — compare API response shapes, not values

  json-similarity diff BEFORE AFTER [--format text|json] [--fail-on breaking|any|never]
  json-similarity types FILE... [--name ApiResponse] > api.ts
  json-similarity analyze FILE... [-i SAMPLES] [-t 0.85] [-f markdown|json] [--show-values]

diff/types: one response per file, including root arrays. Use --samples for
an array of responses, or --ndjson for one response per line (all paths).
--discriminator KEY opts into literal string tags and per-variant shapes.
--graphql compares {data} using __typename; rejects errors and missing/null data.
types combines all files; pass BEFORE AFTER to accept both versions.
analyze is optional for legacy clustering. --show-values exposes raw data.
Use - once for stdin. Flags may follow paths. --beautify indents JSON.
No network requests. Field names are visible. Samples are not contracts.
Exit: 0 success, 1 I/O or JSON error, 2 usage, 3 diff policy hit (default: breaking).
`

func main() { os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr)) }

func run(args []string, in io.Reader, out, stderr io.Writer) int {
	fail := func(code int, err any) int { fmt.Fprintln(stderr, "json-similarity:", err); return code }
	if len(args) == 0 {
		fmt.Fprint(out, usage)
		return 0
	}
	for _, a := range args {
		if a == "--" {
			break
		}
		if a == "-h" || a == "--help" || a == "-help" {
			fmt.Fprint(out, usage)
			return 0
		}
		if a == "-V" || a == "--version" || a == "-version" {
			fmt.Fprintln(out, "json-similarity 0.2.0")
			return 0
		}
	}
	cmd := "analyze"
	if slices.Contains([]string{"diff", "types", "analyze"}, args[0]) {
		cmd, args = args[0], args[1:]
	}
	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var format, input, tag, name, policy string
	var samples, ndjson, pretty, compact, show, graphql bool
	var threshold float64
	if cmd != "types" {
		def := map[string]string{"analyze": "markdown", "diff": "text"}[cmd]
		fs.StringVar(&format, "format", def, "")
		fs.StringVar(&format, "f", def, "")
		fs.BoolVar(&pretty, "beautify", false, "")
		fs.BoolVar(&pretty, "b", false, "")
		fs.BoolVar(&compact, "minify", false, "")
		fs.BoolVar(&compact, "m", false, "")
	}
	if cmd == "analyze" {
		fs.StringVar(&input, "input", "", "")
		fs.StringVar(&input, "i", "", "")
		fs.Float64Var(&threshold, "threshold", 0.85, "")
		fs.Float64Var(&threshold, "t", 0.85, "")
		fs.BoolVar(&show, "show-values", false, "")
	} else {
		fs.BoolVar(&graphql, "graphql", false, "")
		fs.BoolVar(&samples, "samples", false, "")
		fs.BoolVar(&ndjson, "ndjson", false, "")
		fs.StringVar(&tag, "discriminator", "", "")
		if cmd == "diff" {
			fs.StringVar(&policy, "fail-on", "breaking", "")
		} else {
			fs.StringVar(&name, "name", "ApiResponse", "")
		}
	}
	if err := fs.Parse(reorderArgs(fs, args)); err != nil {
		return fail(2, err)
	}
	paths := fs.Args()
	if pretty && compact || ndjson && samples || graphql && tag != "" {
		return fail(2, "conflicting flags")
	}
	if graphql {
		tag = "__typename"
	}
	switch cmd {
	case "diff":
		if len(paths) != 2 || (format != "text" && format != "json") || !slices.Contains([]string{"breaking", "any", "never"}, policy) {
			return fail(2, "expected diff BEFORE AFTER [--format text|json] [--fail-on breaking|any|never]")
		}
	case "types":
		if len(paths) < 1 || !validName(name) {
			return fail(2, "expected types FILE... [--name PascalCaseName]")
		}
	case "analyze":
		if len(paths) == 0 && input == "" || (format != "markdown" && format != "json") || math.IsNaN(threshold) || threshold < 0 || threshold > 1 {
			return fail(2, "expected analyze FILE... [-i SAMPLES] [-t 0..1] [-f markdown|json]")
		}
	}
	if input != "" {
		paths = append([]string{input}, paths...)
	}
	stdinUsed := false
	for _, p := range paths {
		if p == "-" {
			if stdinUsed {
				return fail(2, "stdin can only be used once")
			}
			stdinUsed = true
		}
	}
	if !compact && !pretty {
		pretty = isTerminal(out)
	}
	var before, after shape.Node
	var legacy []any
	for i, path := range paths {
		mode := shape.Single
		if samples || input != "" && i == 0 {
			mode = shape.Samples
		}
		if ndjson {
			mode = shape.NDJSON
		}
		target := &before
		if cmd == "diff" && i == 1 {
			target = &after
		}
		consume := func(r io.Reader) error {
			if cmd == "analyze" {
				return shape.Read(r, mode, func(v any) { legacy = append(legacy, v) })
			}
			if graphql {
				return target.ReadGraphQL(r, mode)
			}
			return target.Read(r, mode, tag)
		}
		if err := read(path, in, consume); err != nil {
			return fail(1, fmt.Errorf("%s: %w", path, err))
		}
	}
	status := 0
	var err error
	switch cmd {
	case "diff":
		r := shape.Diff(&before, &after, tag)
		if format == "json" {
			e := json.NewEncoder(out)
			if pretty {
				e.SetIndent("", "  ")
			}
			err = e.Encode(r)
		} else {
			err = r.WriteText(out)
		}
		if policy == "breaking" && r.Breaking > 0 || policy == "any" && len(r.Changes) > 0 {
			status = 3
		}
	case "types":
		_, err = io.WriteString(out, before.TypeScript(name, tag))
	case "analyze":
		a := jsim.Analyze(legacy, threshold)
		if !show {
			a.Redact()
			legacy = nil
		}
		if format == "json" {
			err = jsim.WriteJSON(out, a, pretty)
		} else {
			err = jsim.WriteMarkdown(out, a, legacy, pretty)
		}
	}
	if err != nil {
		return fail(1, err)
	}
	return status
}

var pascal = regexp.MustCompile("^[A-Z][A-Za-z0-9_]*$")

func validName(name string) bool {
	// Generated types refer to these globals; do not allow shadowing.
	return pascal.MatchString(name) && name != "Record" && name != "ReadonlyArray"
}

func read(path string, in io.Reader, consume func(io.Reader) error) error {
	if path == "-" {
		if isTerminal(in) {
			return errors.New("pipe JSON to stdin instead of a terminal")
		}
		return consume(in)
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return consume(f)
}
func isTerminal(stream any) bool {
	f, ok := stream.(*os.File)
	if !ok {
		return false
	}
	info, err := f.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

// Derive value-taking flags from the command's own FlagSet; preserve -- literally.
func reorderArgs(fs *flag.FlagSet, args []string) []string {
	var flags, paths []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			paths = append(paths, args[i+1:]...)
			break
		}
		if a == "-" || !strings.HasPrefix(a, "-") {
			paths = append(paths, a)
			continue
		}
		flags = append(flags, a)
		f := fs.Lookup(strings.TrimLeft(a, "-"))
		if f != nil && i+1 < len(args) {
			if _, ok := f.Value.(interface{ IsBoolFlag() bool }); !ok {
				i++
				flags = append(flags, args[i])
			}
		}
	}
	return append(append(flags, "--"), paths...)
}
