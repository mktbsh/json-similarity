package shape

import (
	"fmt"
	"io"
	"slices"
	"strings"
)

type State struct {
	Kinds   []string `json:"kinds"`
	Present int      `json:"present"`
	Parents int      `json:"parents"`
}
type Change struct {
	Path     string `json:"path"`
	Kind     string `json:"kind"`
	Severity string `json:"severity"`
	Before   State  `json:"before"`
	After    State  `json:"after"`
	Hint     string `json:"hint"`
}
type Report struct {
	Version       int      `json:"version"`
	Basis         string   `json:"basis"`
	BeforeSamples int      `json:"beforeSamples"`
	AfterSamples  int      `json:"afterSamples"`
	Breaking      int      `json:"breaking"`
	Review        int      `json:"review"`
	Compatible    int      `json:"compatible"`
	Changes       []Change `json:"changes"`
}

func state(n *Node, total int) State {
	if n == nil {
		return State{Kinds: []string{}, Parents: total}
	}
	return State{keys(n.counts), n.n, total}
}

func Diff(before, after *Node, tag string) Report {
	r := Report{Version: 1, Basis: "observed", BeforeSamples: before.n, AfterSamples: after.n, Changes: []Change{}}
	r.compare("$", before, after, before.n, after.n, tag)
	return r
}
func (r *Report) add(path, kind, severity string, a, b State, hint string) {
	r.Changes = append(r.Changes, Change{path, kind, severity, a, b, hint})
	switch severity {
	case "breaking":
		r.Breaking++
	case "review":
		r.Review++
	case "compatible":
		r.Compatible++
	}
}

func (r *Report) compare(path string, a, b *Node, na, nb int, tag string) {
	old, now := state(a, na), state(b, nb)
	add := func(kind, severity, hint string) { r.add(path, kind, severity, old, now, hint) }
	switch {
	case a == nil:
		add("field_added", "compatible", "Add the property if consumed; check strict decoders.")
		return
	case b == nil:
		if a.n < na {
			add("field_not_observed", "review", "Previously optional; keep optional until removal is confirmed.")
		} else {
			add("field_missing", "breaking", "Guard absent reads; make optional or migrate callers.")
		}
		return
	case a.n == na && b.n < nb:
		add("became_optional", "breaking", "Mark optional (?) and handle undefined.")
	case a.n < na && b.n == nb:
		add("always_present", "compatible", "Keep optional until the guarantee is confirmed.")
	}
	if !slices.Equal(old.Kinds, now.Kinds) {
		added := false
		for _, k := range now.Kinds {
			if a.counts[k] == 0 {
				added = true
			}
		}
		switch {
		case !added:
			add("type_narrowed", "compatible", "Keep older alternatives while both versions are served.")
		case b.counts["null"] > 0 && len(now.Kinds) == len(old.Kinds)+1 && a.counts["null"] == 0 && subset(a, b):
			add("became_nullable", "breaking", "Include null in the union and guard access.")
		default:
			add("type_changed", "breaking", "Update the type or accept both versions and narrow before use.")
		}
	}
	if a.counts["array"] > 0 && b.counts["array"] > 0 {
		x, y := a.items, b.items
		switch {
		case x != nil && y != nil:
			r.compare(path+"[*]", x, y, x.n, y.n, tag)
		case x != nil || y != nil:
			sizes := func(n *Node) State {
				if n == nil {
					return state(nil, 0)
				}
				return state(n, n.n)
			}
			r.add(path+"[*]", "array_evidence", "review", sizes(x), sizes(y), "One side has no elements. Do not infer element changes from an empty array.")
		}
	}
	if a.counts["object"] == 0 || b.counts["object"] == 0 {
		return
	}
	for _, group := range allKeys(a.objects, b.objects) {
		x, y := a.objects[group], b.objects[group]
		p := path
		if group != "" {
			p += "[" + quote(tag) + "=" + group + "]"
		}
		if x == nil || y == nil {
			// An untagged object can be missing the selected property or lack
			// a string tag; it gets its own branch, never a silently dropped row.
			if group == "" {
				p += "[untagged]"
			}
			branch := func(o *object, total int) State {
				if o == nil {
					return state(nil, total)
				}
				return State{[]string{"object"}, o.n, total}
			}
			from, to := branch(x, a.counts["object"]), branch(y, b.counts["object"])
			if x == nil {
				r.add(p, "variant_added", "breaking", from, to, "Extend the union and handle the new case in exhaustive switches.")
			} else {
				r.add(p, "variant_not_observed", "review", from, to, "Keep this variant until its removal is confirmed.")
			}
			continue
		}
		if group == "" && (len(a.objects) > 1 || len(b.objects) > 1) {
			p += "[untagged]"
		}
		for _, key := range allKeys(x.fields, y.fields) {
			r.compare(PropertyPath(p, key), x.fields[key], y.fields[key], x.n, y.n, tag)
		}
	}
}

func subset(a, b *Node) bool {
	for k := range a.counts {
		if b.counts[k] == 0 {
			return false
		}
	}
	return true
}

func (s State) String() string {
	if s.Parents == 0 {
		return "unknown"
	}
	kinds := strings.Join(s.Kinds, " | ")
	if s.Present == 0 {
		kinds = "absent"
	}
	return fmt.Sprintf("%s (%d/%d)", kinds, s.Present, s.Parents)
}
func (r Report) WriteText(w io.Writer) error {
	var b strings.Builder
	fmt.Fprintf(&b, "Observed responses: %d before, %d after (samples, not a schema)\n%d breaking, %d review, %d compatible\n", r.BeforeSamples, r.AfterSamples, r.Breaking, r.Review, r.Compatible)
	for _, severity := range []string{"breaking", "review", "compatible"} {
		for _, c := range r.Changes {
			if c.Severity == severity {
				fmt.Fprintf(&b, "\n[%s] %s  %s\n  %s -> %s\n  %s\n", severity, c.Path, c.Kind, c.Before, c.After, c.Hint)
			}
		}
	}
	_, err := io.WriteString(w, b.String())
	return err
}
