// Command json-similarity is a JSON shape similarity analyzer for AI-assisted type generation.
//
// 設計方針 (clig 準拠):
//   - 引数なし → help を表示して exit 0 (ハングしない)
//   - data は stdout、メッセージ/エラー/警告は stderr
//   - exit code: 0=成功 / 1=ランタイムエラー / 2=引数の誤用
//   - "-" を渡せば stdin から JSON を読む
//   - 全てのフラグに -short と --long の両形式を提供
//   - 位置引数とフラグの順序は問わない (内部で並び替え)
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/mktbsh/json-similarity/internal/jsim"
)

const (
	binaryName = "json-similarity"
	version    = "0.1.0"
)

// 終了コード。clig: 失敗の種類ごとに分ける。
const (
	exitOK    = 0
	exitErr   = 1 // ランタイムエラー (ファイル不在、JSON parse 失敗等)
	exitUsage = 2 // 引数の誤用
)

// 値を取るフラグ名 (位置引数との並び替えに必要)
var flagsTakingValue = map[string]bool{
	"t": true, "threshold": true,
	"f": true, "format": true,
	"i": true, "input": true,
}

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	// --- early help / version short-circuit ---
	// clig: -h を任意の位置に付ければ help が出るように。
	// fs.Parse 前にスキャンすることで、他フラグが不正でも help が見える。
	for _, a := range args {
		if a == "--" {
			break
		}
		switch a {
		case "-h", "--help", "-help":
			printHelp(os.Stdout)
			return exitOK
		case "-V", "--version", "-version":
			fmt.Fprintf(os.Stdout, "%s %s\n", binaryName, version)
			return exitOK
		}
	}

	// 引数なし → help (clig: ハングや error は出さない)
	if len(args) == 0 {
		printHelp(os.Stdout)
		return exitOK
	}

	// clig: 位置引数とフラグの順序を問わないように並び替える
	args = reorderArgs(args)

	// --- flag parsing ---
	fs := flag.NewFlagSet(binaryName, flag.ContinueOnError)
	fs.SetOutput(io.Discard) // flag パッケージの自前メッセージ出力を抑制

	var (
		showHelp    bool
		showVersion bool
		threshold   float64
		format      string
		inputFile   string
		beautify    bool
		minify      bool
	)
	fs.BoolVar(&showHelp, "h", false, "")
	fs.BoolVar(&showHelp, "help", false, "")
	fs.BoolVar(&showVersion, "V", false, "")
	fs.BoolVar(&showVersion, "version", false, "")
	fs.Float64Var(&threshold, "t", 0.85, "")
	fs.Float64Var(&threshold, "threshold", 0.85, "")
	fs.StringVar(&format, "f", "markdown", "")
	fs.StringVar(&format, "format", "markdown", "")
	fs.StringVar(&inputFile, "i", "", "")
	fs.StringVar(&inputFile, "input", "", "")
	fs.BoolVar(&beautify, "b", false, "")
	fs.BoolVar(&beautify, "beautify", false, "")
	fs.BoolVar(&minify, "m", false, "")
	fs.BoolVar(&minify, "minify", false, "")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			printHelp(os.Stdout)
			return exitOK
		}
		// 例: "flag provided but not defined: -bogus" のような技術的なメッセージを
		// ユーザ向けに整形する。
		fmt.Fprintf(os.Stderr, "%s: %s\n", binaryName, humanizeFlagError(err))
		fmt.Fprintf(os.Stderr, "run '%s --help' for usage\n", binaryName)
		return exitUsage
	}

	if showHelp {
		printHelp(os.Stdout)
		return exitOK
	}
	if showVersion {
		fmt.Fprintf(os.Stdout, "%s %s\n", binaryName, version)
		return exitOK
	}

	// --- validation ---
	if threshold < 0 || threshold > 1 {
		fmt.Fprintf(os.Stderr, "%s: --threshold must be between 0 and 1 (got %v)\n", binaryName, threshold)
		return exitUsage
	}
	if format != "markdown" && format != "json" {
		fmt.Fprintf(os.Stderr, "%s: --format must be 'markdown' or 'json' (got %q)\n", binaryName, format)
		return exitUsage
	}
	if beautify && minify {
		fmt.Fprintf(os.Stderr, "%s: --beautify and --minify cannot be used together\n", binaryName)
		return exitUsage
	}

	// 出力整形モードの決定。明示フラグ > TTY 自動判定 の優先順。
	// パイプ/リダイレクト時は minify、対話的ターミナルでは整形 (jq の挙動に合わせる)。
	var shouldBeautify bool
	switch {
	case beautify:
		shouldBeautify = true
	case minify:
		shouldBeautify = false
	default:
		shouldBeautify = isTerminal(os.Stdout)
	}

	// --- collect samples ---
	var samples []any

	if inputFile != "" {
		data, err := readJSON(inputFile)
		if err != nil {
			fmt.Fprintf(os.Stderr, "%s: %v\n", binaryName, err)
			return exitErr
		}
		arr, ok := data.([]any)
		if !ok {
			fmt.Fprintf(os.Stderr, "%s: --input file must contain a JSON array of samples\n", binaryName)
			fmt.Fprintf(os.Stderr, "       (each array element is treated as one sample)\n")
			return exitErr
		}
		samples = append(samples, arr...)
	}

	for _, file := range fs.Args() {
		data, err := readJSON(file)
		if err != nil {
			fmt.Fprintf(os.Stderr, "%s: %v\n", binaryName, err)
			return exitErr
		}
		samples = append(samples, data)
	}

	if len(samples) == 0 {
		fmt.Fprintf(os.Stderr, "%s: no input samples provided\n", binaryName)
		fmt.Fprintf(os.Stderr, "run '%s --help' for usage\n", binaryName)
		return exitUsage
	}

	if len(samples) < 2 {
		fmt.Fprintf(os.Stderr, "%s: only %d sample provided; clustering needs at least 2 to be useful\n",
			binaryName, len(samples))
	}

	// --- analyze & emit ---
	analysis := jsim.Analyze(samples, threshold)

	var werr error
	if format == "json" {
		werr = jsim.WriteJSON(os.Stdout, analysis, shouldBeautify)
	} else {
		werr = jsim.WriteMarkdown(os.Stdout, analysis, samples, shouldBeautify)
	}
	if werr != nil {
		fmt.Fprintf(os.Stderr, "%s: write error: %v\n", binaryName, werr)
		return exitErr
	}

	return exitOK
}

// readJSON は path から JSON 値を読む。"-" は stdin。
// stdin が TTY のときはハングする代わりに即座にエラーを返す (clig)。
func readJSON(path string) (any, error) {
	if path == "-" {
		if isTerminal(os.Stdin) {
			return nil, errors.New(
				"expected JSON on stdin, but stdin is a TTY\n" +
					"       try: cat samples.json | " + binaryName + " -i -")
		}
		var v any
		if err := json.NewDecoder(os.Stdin).Decode(&v); err != nil {
			return nil, fmt.Errorf("invalid JSON on stdin: %w", err)
		}
		return v, nil
	}

	f, err := os.Open(path)
	if err != nil {
		switch {
		case os.IsNotExist(err):
			return nil, fmt.Errorf("file not found: %s", path)
		case os.IsPermission(err):
			return nil, fmt.Errorf("permission denied: %s\n       try: chmod +r %s", path, path)
		default:
			return nil, fmt.Errorf("cannot open %s: %w", path, err)
		}
	}
	defer f.Close()

	var v any
	if err := json.NewDecoder(f).Decode(&v); err != nil {
		return nil, fmt.Errorf("invalid JSON in %s: %w", path, err)
	}
	return v, nil
}

// isTerminal は f が対話的ターミナルに繋がっているかを判定する。
// stdlib のみで実装するため os.File.Stat() の ModeCharDevice を見る。
// (golang.org/x/term.IsTerminal や mattn/go-isatty に頼らない)
func isTerminal(f *os.File) bool {
	info, err := f.Stat()
	if err != nil {
		return false
	}
	return (info.Mode() & os.ModeCharDevice) != 0
}

// reorderArgs は位置引数とフラグの順序非依存を実現するため、
// すべてのフラグ(と値)を位置引数より前に並び替える。
//
//	json-similarity file.json --threshold 0.7
//	  → json-similarity --threshold 0.7 file.json (内部表現)
//
// "--" 以降は触らない (clig の慣用)。
func reorderArgs(args []string) []string {
	flags := []string{}
	positional := []string{}

	i := 0
	for i < len(args) {
		a := args[i]

		if a == "--" {
			// 以降はすべて位置引数として扱う
			positional = append(positional, args[i:]...)
			break
		}

		// "-" 単独は stdin を表す位置引数
		if a == "-" {
			positional = append(positional, a)
			i++
			continue
		}

		if strings.HasPrefix(a, "-") {
			name := strings.TrimLeft(a, "-")
			if eq := strings.Index(name, "="); eq >= 0 {
				name = name[:eq]
			}
			// --foo=bar 形式は単体で完結
			if strings.Contains(a, "=") {
				flags = append(flags, a)
				i++
				continue
			}
			// 値を取るフラグの場合は次のトークンも一緒に取る
			if flagsTakingValue[name] && i+1 < len(args) {
				flags = append(flags, a, args[i+1])
				i += 2
				continue
			}
			// boolean / 不明フラグは単体
			flags = append(flags, a)
			i++
			continue
		}

		positional = append(positional, a)
		i++
	}

	out := make([]string, 0, len(flags)+len(positional))
	out = append(out, flags...)
	out = append(out, positional...)
	return out
}

// humanizeFlagError は flag パッケージのエラーをユーザ向けに整形する。
func humanizeFlagError(err error) string {
	msg := err.Error()
	// "flag provided but not defined: -bogus" → "unknown flag: -bogus"
	if strings.HasPrefix(msg, "flag provided but not defined: ") {
		return "unknown flag: " + strings.TrimPrefix(msg, "flag provided but not defined: ")
	}
	// "invalid value \"x\" for flag -threshold: ..." → そのまま見せる方が情報量が多い
	return msg
}

func printHelp(w io.Writer) {
	const tmpl = `%[1]s — analyze JSON shape similarity to assist AI-driven type generation

USAGE
  %[1]s [OPTIONS] [FILE...]
  %[1]s [OPTIONS] --input=FILE
  cat samples.json | %[1]s --input=-

EXAMPLES
  %[1]s user1.json user2.json user3.json
  %[1]s --threshold=0.7 --format=json --input=records.json
  cat events.ndjson | jq -s '.' | %[1]s -i -
  %[1]s --beautify -i samples.json | less

OPTIONS
  -h, --help                show this help and exit
  -V, --version             show version and exit
  -t, --threshold=NUM       Jaccard similarity threshold for clustering (0..1)
                            [default: 0.85]
  -f, --format=FMT          output format: markdown | json
                            [default: markdown]
  -i, --input=FILE          read a JSON array from FILE; each element is one sample.
                            use "-" to read from stdin
  -b, --beautify            indent JSON output (in --format=json and the JSON blocks
                            inside Markdown output) for human reading
  -m, --minify              compact JSON output (single line); saves tokens when
                            feeding the result to an AI agent

POSITIONAL
  FILE...                   each file is treated as one sample

EXIT CODES
  0  success
  1  runtime error (file not found, permission denied, invalid JSON)
  2  usage error (bad flag, value out of range)

NOTES
  --input and FILE... can be combined; samples from both sources are merged.
  Only analysis output goes to stdout; warnings and errors go to stderr,
  so "%[1]s ... | jq" is safe to use in pipelines.

  When neither --beautify nor --minify is given, the JSON formatting is
  auto-detected: indented when stdout is a terminal, compact when piped
  or redirected. Use --beautify or --minify to override.
`
	fmt.Fprintf(w, tmpl, binaryName)
}
