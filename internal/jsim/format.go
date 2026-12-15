package jsim

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
)

// WriteJSON writes the Analysis as JSON to w. If beautify is true the output is
// indented; otherwise it is compact (single line, suitable for piping or AI consumption).
func WriteJSON(w io.Writer, a Analysis, beautify bool) error {
	enc := json.NewEncoder(w)
	if beautify {
		enc.SetIndent("", "  ")
	}
	return enc.Encode(a)
}

// WriteMarkdown writes a Markdown summary intended to be fed to an AI agent
// for type-definition generation. When beautify is true, embedded JSON samples
// are indented; otherwise they are minified to save tokens.
func WriteMarkdown(w io.Writer, a Analysis, samples []any, beautify bool) error {
	var b strings.Builder

	b.WriteString("# JSON Shape Analysis\n\n")
	fmt.Fprintf(&b, "Variants: %d\n\n", len(a.Clusters))

	if len(a.Discriminators) > 0 {
		b.WriteString("## Discriminator Candidates\n")
		for _, d := range a.Discriminators {
			if d.ValuesPerCluster == nil {
				fmt.Fprintf(&b, "- `%s`\n", d.Path)
				continue
			}
			parts := make([]string, len(d.ValuesPerCluster))
			for i, vs := range d.ValuesPerCluster {
				parts[i] = fmt.Sprintf("cluster%d=[%s]", i+1, strings.Join(vs, ", "))
			}
			fmt.Fprintf(&b, "- `%s`: %s\n", d.Path, strings.Join(parts, " / "))
		}
		b.WriteString("\n")
	}

	for i, c := range a.Clusters {
		fmt.Fprintf(&b, "## Variant %d (%d samples)\n\n", i+1, c.Size)

		b.WriteString("### Required\n")
		if len(c.Required) == 0 {
			b.WriteString("- (none)\n")
		} else {
			for _, f := range c.Required {
				writeField(&b, f.Path, f.Kinds, f.Samples, "")
			}
		}
		b.WriteString("\n")

		b.WriteString("### Optional\n")
		if len(c.Optional) == 0 {
			b.WriteString("- (none)\n")
		} else {
			for _, f := range c.Optional {
				rate := fmt.Sprintf(" [present in %.0f%% of samples]", f.PresenceRate*100)
				writeField(&b, f.Path, f.Kinds, f.Samples, rate)
			}
		}
		b.WriteString("\n")

		if samples == nil {
			continue
		}
		b.WriteString("### Representative Sample\n")
		b.WriteString("```json\n")
		var (
			repr []byte
			err  error
		)
		if beautify {
			repr, err = json.MarshalIndent(samples[c.RepresentativeIndex], "", "  ")
		} else {
			repr, err = json.Marshal(samples[c.RepresentativeIndex])
		}
		if err != nil {
			return fmt.Errorf("marshal representative sample: %w", err)
		}
		b.Write(repr)
		b.WriteString("\n```\n\n")
	}

	_, err := io.WriteString(w, b.String())
	return err
}

func writeField(b *strings.Builder, path string, kinds []ValueKind, samples []string, suffix string) {
	kindParts := make([]string, len(kinds))
	for i, k := range kinds {
		kindParts[i] = string(k)
	}
	kindStr := strings.Join(kindParts, "|")

	ex := ""
	if len(samples) > 0 {
		n := 3
		if len(samples) < n {
			n = len(samples)
		}
		ex = " (e.g. " + strings.Join(samples[:n], ", ") + ")"
	}

	fmt.Fprintf(b, "- `%s`: %s%s%s\n", path, kindStr, suffix, ex)
}
