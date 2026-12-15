// Package shape compares observed response shapes, not sample values or declared contracts.
package shape

import (
	"encoding/json"
	"maps"
	"regexp"
	"slices"
	"strings"
)

// One node per structural path. Only object observations count toward child
// requiredness: a null ancestor is not evidence that its fields disappeared.
type Node struct {
	n          int
	lastParent int // ordinal for duplicate detection during direct aggregation
	counts     map[string]int
	objects    map[string]*object // "" = untagged; otherwise the JSON-quoted discriminator value
	items      *Node
}

type object struct {
	n      int
	fields map[string]*Node
}

func (n *Node) count(kind string) {
	n.n++
	if n.counts == nil {
		n.counts = make(map[string]int)
	}
	n.counts[kind]++
}

func (n *Node) object(group string) *object {
	n.count("object")
	if n.objects == nil {
		n.objects = make(map[string]*object)
	}
	obj := n.objects[group]
	if obj == nil {
		obj = &object{fields: make(map[string]*Node)}
		n.objects[group] = obj
	}
	obj.n++
	return obj
}

func (o *object) field(k string) *Node {
	n := o.fields[k]
	if n == nil {
		n = &Node{}
		o.fields[k] = n
	}
	return n
}

func (n *Node) element() *Node {
	if n.items == nil {
		n.items = &Node{}
	}
	return n.items
}

// Observe is used for materialized responses when a tag may follow the fields
// of the variant it identifies. Ordinary comparisons aggregate tokens directly.
func (n *Node) Observe(v any, tag string) {
	switch x := v.(type) {
	case nil:
		n.count("null")
	case bool:
		n.count("boolean")
	case string:
		n.count("string")
	case json.Number, float64:
		n.count("number")
	case []any:
		n.count("array")
		for _, el := range x {
			n.element().Observe(el, tag)
		}
	case map[string]any:
		group := ""
		if label, ok := x[tag].(string); tag != "" && ok {
			group = quote(label)
		}
		obj := n.object(group)
		for k, child := range x {
			if group != "" && k == tag {
				continue
			}
			obj.field(k).Observe(child, tag)
		}
	default:
		panic("non-JSON value")
	}
}

func quote(s string) string { b, _ := json.Marshal(s); return string(b) }

var identifier = regexp.MustCompile("^[a-zA-Z_$][a-zA-Z0-9_$]*$")

// PropertyPath is shared by the shape and clustering reports.
func PropertyPath(path, key string) string {
	if identifier.MatchString(key) {
		return path + "." + key
	}
	return path + "[" + quote(key) + "]"
}
func keys[V any](m map[string]V) []string { return slices.Sorted(maps.Keys(m)) }
func allKeys[V any](a, b map[string]V) []string {
	m := make(map[string]V, len(a)+len(b))
	maps.Copy(m, a)
	maps.Copy(m, b)
	return keys(m)
}

// TypeScript emits observed types, with a literal string for an explicitly selected tag.
// An unknown array element stays unknown rather than pretending to be never.
func (n *Node) TypeScript(name, tag string) string {
	var b strings.Builder
	b.WriteString("// Inferred from samples; review against the client contract.\nexport type " + name + " = ")
	n.writeType(&b, tag, 0)
	b.WriteString(";\n")
	return b.String()
}

func (n *Node) writeType(b *strings.Builder, tag string, depth int) {
	if n == nil {
		b.WriteString("unknown")
		return
	}
	indent := strings.Repeat("  ", depth)
	first := true
	next := func() {
		if !first {
			b.WriteString(" | ")
		}
		first = false
	}
	for _, kind := range keys(n.counts) {
		switch kind {
		case "array":
			next()
			b.WriteString("ReadonlyArray<")
			n.items.writeType(b, tag, depth)
			b.WriteString(">")
		case "object":
			for _, group := range keys(n.objects) {
				next()
				obj := n.objects[group]
				missingTag := group == "" && len(n.objects) > 1 && obj.fields[tag] == nil
				if len(obj.fields) == 0 && group == "" && !missingTag {
					b.WriteString("Record<string, unknown>")
					continue
				}
				b.WriteString("{\n")
				if group != "" {
					b.WriteString(indent + "  readonly " + quote(tag) + ": " + group + ";\n")
				}
				if missingTag {
					b.WriteString(indent + "  readonly " + quote(tag) + "?: never;\n")
				}
				for _, k := range keys(obj.fields) {
					f := obj.fields[k]
					b.WriteString(indent + "  readonly " + quote(k))
					if f.n < obj.n {
						b.WriteString("?")
					}
					b.WriteString(": ")
					f.writeType(b, tag, depth+1)
					b.WriteString(";\n")
				}
				b.WriteString(indent + "}")
			}
		default:
			next()
			b.WriteString(kind)
		}
	}
}
