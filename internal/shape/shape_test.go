package shape

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
)

func observed(t testing.TB, s, tag string, mode Mode) *Node {
	t.Helper()
	n := new(Node)
	if err := n.Read(strings.NewReader(s), mode, tag); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestDirection(t *testing.T) {
	for _, tc := range []struct{ before, after, path, kind, severity string }{
		{`{"n":"x"}`, `{}`, "$.n", "field_missing", "breaking"},
		{`{}`, `{"n":true}`, "$.n", "field_added", "compatible"},
		{`["x"]`, `["a",null]`, "$[*]", "became_nullable", "breaking"},
		{`[null,"z"]`, `["a"]`, "$[*]", "type_narrowed", "compatible"},
		{`[{"x":1},{}]`, `[{}]`, "$[*].x", "field_not_observed", "review"},
		{`[{"x":1},{}]`, `[{"x":0}]`, "$[*].x", "always_present", "compatible"},
		{`[{"x":1}]`, `[{"x":2},{}]`, "$[*].x", "became_optional", "breaking"},
		{`[]`, `[{"x":1}]`, "$[*]", "array_evidence", "review"},
		{`[{"x":1}]`, `[]`, "$[*]", "array_evidence", "review"},
		{`{"n":{"x":1}}`, `{"n":null}`, "$.n", "type_changed", "breaking"},
		{`{"a.b":{"x":true}}`, `{"a.b":{"x":null}}`, `$["a.b"].x`, "type_changed", "breaking"},
		{`false`, `[1,2]`, "$", "type_changed", "breaking"},
	} {
		t.Run(tc.kind+"/"+tc.path, func(t *testing.T) {
			r := Diff(observed(t, tc.before, "", Single), observed(t, tc.after, "", Single), "")
			if len(r.Changes) != 1 || r.Changes[0].Path != tc.path || r.Changes[0].Kind != tc.kind || r.Changes[0].Severity != tc.severity ||
				r.Changes[0].Hint == "" || r.Breaking+r.Review+r.Compatible != 1 {
				t.Fatalf("%+v", r)
			}
		})
	}
}

func TestParentRelativePresence(t *testing.T) {
	a := observed(t, `[{"person":{"id":1}}]`, "", Samples)
	b := observed(t, `[{"person":{"id":2}},{"person":null},{}]`, "", Samples)
	r := Diff(a, b, "")
	if len(r.Changes) != 2 || r.Breaking != 2 || r.AfterSamples != 3 {
		t.Fatal(r)
	}
	for _, c := range r.Changes {
		if c.Path != "$.person" || c.After.Parents != 3 || c.After.Present != 2 {
			t.Fatal(c)
		}
	}
	got := b.TypeScript("Row", "")
	if !strings.Contains(got, `"person"?: null | {`) || !strings.Contains(got, `"id": number`) {
		t.Fatal(got)
	}
}

func TestUnion(t *testing.T) {
	old := observed(t, `[{"kind":"Cat","meow":true},{"kind":"Dog","bark":1}]`, "kind", Single)
	next := observed(t, `[{"kind":"Bird","fly":"private"},{"kind":"Dog","bark":42},{"kind":"Cat"}]`, "kind", Single)
	r := Diff(old, next, "kind")
	if len(r.Changes) != 2 || r.Breaking != 2 || r.Changes[0].Path != `$[*]["kind"="Bird"]` || r.Changes[1].Path != `$[*]["kind"="Cat"].meow` {
		t.Fatalf("%+v", r)
	}
	if r := Diff(next, old, "kind"); r.Review != 1 || r.Breaking != 0 {
		t.Fatal(r)
	}
	out := next.TypeScript("Animal", "kind")
	if !strings.Contains(out, `"kind": "Cat"`) || strings.Contains(out, "private") || strings.Contains(out, "?") {
		t.Fatal(out)
	}
	mixed := observed(t, `[{"kind":"Cat","x":1},{"raw":true}]`, "kind", Single)
	if got := mixed.TypeScript("Animal", "kind"); !strings.Contains(got, `"kind"?: never`) {
		t.Fatal(got)
	}
}

func TestOrderAndValueIndependence(t *testing.T) {
	a := observed(t, `{"tags":[1,true,null,{"key":"secret"}],"big":9e999,"a.b":2,"a":{"b":"b"}}`, "", Single)
	b := observed(t, `{"a":{"b":"changed"},"a.b":4,"big":9007199254740993,"tags":[{"key":"z"},null,1,true,2,1]}`, "", Single)
	if changes := Diff(a, b, "").Changes; len(changes) > 0 {
		t.Fatal(changes)
	}
	if a.TypeScript("RecordType", "") != b.TypeScript("RecordType", "") {
		t.Fatal("unstable output")
	}
	for _, s := range []string{`"a.b": number`, `"b": string`, `"big": number`, `"key": string`} {
		if !strings.Contains(a.TypeScript("RecordType", ""), s) {
			t.Fatal(s)
		}
	}
}

func TestTypeScript(t *testing.T) {
	n := observed(t, `{"a":[],"b":{},"/":["sample",null,5],"tab\n\"":{"x":true}}`, "", Single)
	const want = `// Inferred from samples; review against the client contract.
export type Response = {
  readonly "/": ReadonlyArray<null | number | string>;
  readonly "a": ReadonlyArray<unknown>;
  readonly "b": Record<string, unknown>;
  readonly "tab\n\"": {
    readonly "x": boolean;
  };
};
`
	if got := n.TypeScript("Response", ""); got != want {
		t.Fatal(got)
	}
}

func TestRead(t *testing.T) {
	for _, bad := range []string{"", "[]{}", "[1,]", "[1", "[}", "{]", `{"x":null,"\u0078":1}`, `{"k":null,}`, "\xff", strings.Repeat("[", 258) + strings.Repeat("]", 258)} {
		if err := Read(strings.NewReader(bad), Single, func(any) {}); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	for _, bad := range []string{"null", "[]", "[1,]", "[1]{}", "["} {
		if err := Read(strings.NewReader(bad), Samples, func(any) {}); err == nil {
			t.Errorf("accepted samples %q", bad)
		}
	}
	for _, bad := range []string{"\n", "{}\n[\n]", "{} x", "1 2"} {
		if err := Read(strings.NewReader(bad), NDJSON, func(any) {}); err == nil {
			t.Errorf("accepted NDJSON %q", bad)
		}
	}
	lines := observed(t, "\ufeff\n {}\r\n\n{\"a\": 1}", "", NDJSON)
	if lines.n != 2 || !strings.Contains(lines.TypeScript("Row", ""), `"a"?: number`) {
		t.Fatal(lines)
	}
}

func TestReportsStable(t *testing.T) {
	a := observed(t, `{"b":1,"a":"private","c":null}`, "", Single)
	b := observed(t, `{"b":"private","z":null,"a":1}`, "", Single)
	var reports []string
	for range 20 {
		r := Diff(a, b, "")
		var buf bytes.Buffer
		if err := r.WriteText(&buf); err != nil {
			t.Fatal(err)
		}
		j, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		reports = append(reports, buf.String()+string(j))
	}
	if len(slices.Compact(reports)) != 1 || strings.Contains(reports[0], "private") {
		t.Fatal(reports[0])
	}
}

func FuzzSelfDiff(f *testing.F) {
	for _, s := range []string{`[{"x":1},null,{"x":"雪"}]`, `{"a.b":true}`, "[]", "null", "invalid"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		var n Node
		var materialized Node
		materializedErr := Read(strings.NewReader(s), Single, func(v any) { materialized.Observe(v, "") })
		err := n.Read(strings.NewReader(s), Single, "")
		if (err == nil) != (materializedErr == nil) {
			t.Fatal("decoder disagreement")
		}
		if err != nil {
			return
		}
		if !json.Valid([]byte(strings.TrimPrefix(s, "\ufeff"))) {
			t.Fatal("invalid JSON accepted")
		}
		if len(Diff(&n, &materialized, "").Changes) != 0 || n.TypeScript("Type", "") != materialized.TypeScript("Type", "") {
			t.Fatal("self diff was non-empty")
		}
	})
}

func BenchmarkDiff(b *testing.B) {
	for _, size := range []int{100, 10000} {
		s := "[" + strings.Repeat(`{"id":1,"tags":["one","two"],"extra":null},`, size-1) + `{"id":1}]`
		b.Run(fmt.Sprint(size), func(b *testing.B) {
			b.ReportAllocs()
			b.SetBytes(2 * int64(len(s)))
			for b.Loop() {
				a := observed(b, s, "", Single)
				z := observed(b, s, "", Single)
				if len(Diff(a, z, "").Changes) != 0 {
					b.Fatal("self diff")
				}
			}
		})
	}
}
