package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func invoke(t *testing.T, code int, input string, args ...string) string {
	t.Helper()
	var out, err bytes.Buffer
	status := run(args, strings.NewReader(input), &out, &err)
	if code != status || ((code == 0 || code == 3) && err.Len() != 0) || ((code == 1 || code == 2) && (out.Len() > 0 || err.Len() == 0)) {
		t.Fatalf("%q: status %d, stdout=%q stderr=%q", args, status, out.String(), err.String())
	}
	return out.String()
}

func TestCLI(t *testing.T) {
	before := filepath.Join(t.TempDir(), "before.json")
	if err := os.WriteFile(before, []byte(`{"id":1}`), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		input, policy string
		code          int
	}{
		{`{"id":2}`, "any", 0}, {`{"id":true}`, "never", 0},
		{`{"id":1,"new":1}`, "any", 3}, {`{"id":1,"new":1}`, "breaking", 0},
		{`{}`, "breaking", 3},
	} {
		out := invoke(t, tc.code, tc.input, "diff", before, "-", "--format=json", "--fail-on", tc.policy)
		if !json.Valid([]byte(out)) {
			t.Fatal(out)
		}
	}
	if got := invoke(t, 3, `{"id":"abc"}`, "diff", before, "-"); !strings.Contains(got, "$.id") {
		t.Fatal(got)
	}
	updated := invoke(t, 0, `{"id":"abc","url":true}`, "types", before, "-", "--name=Page")
	if !strings.Contains(updated, "type Page") || !strings.Contains(updated, `"id": number | string`) || !strings.Contains(updated, `"url"?: boolean`) {
		t.Fatal(updated)
	}
	if got := invoke(t, 0, "[1,2]", "types", "--samples", "-"); !strings.Contains(got, "= number;") {
		t.Fatal(got)
	}
	if got := invoke(t, 0, "[1,2]", "types", "-"); !strings.Contains(got, "ReadonlyArray<number>") {
		t.Fatal(got)
	}
	if got := invoke(t, 0, "1\nnull\n", "types", "-", "--ndjson"); !strings.Contains(got, "null | number") {
		t.Fatal(got)
	}
	if got := invoke(t, 0, `[{"tag":"Event"}]`, "types", "-", "--discriminator", "tag"); !strings.Contains(got, `"tag": "Event"`) {
		t.Fatal(got)
	}
}

func TestErrors(t *testing.T) {
	for _, tc := range [][]string{
		{"diff", "-", "-"}, {"diff", "-"}, {"diff", "a", "b", "--fail-on=new"},
		{"diff", "a", "b", "--samples", "--ndjson"}, {"diff", "--format", "markdown", "a", "b"},
		{"types", "-", "--name", "A;bad"}, {"types", "-", "--name", "Record"}, {"types", "-", "--name", "string"},
		{"types", "-", "--foo"}, {"types"}, {"-t", "NaN", "-"}, {"-m", "-b", "-"},
	} {
		invoke(t, 2, "{}", tc...)
	}
	for _, input := range []string{"{} {}", "", `{"a":1,"a":2}`} {
		invoke(t, 1, input, "types", "-")
	}
	invoke(t, 1, "", "diff", "missing-file", "-")
	invoke(t, 0, "", "--help")
	invoke(t, 0, "", "--version")
	invoke(t, 0, "")
}
func TestNoSampleExposure(t *testing.T) {
	data := `[{"type":"private","value":1},{"type":"sensitive","other":"secret"}]`
	for _, args := range [][]string{{"-i", "-"}, {"analyze", "--input=-", "--format=json"}, {"types", "-"}} {
		s := invoke(t, 0, data, args...)
		for _, secret := range []string{"private", "sensitive", "secret"} {
			if strings.Contains(s, secret) {
				t.Fatal(s)
			}
		}
	}
	s := invoke(t, 0, data, "analyze", "--show-values", "-i", "-")
	if !strings.Contains(s, "private") {
		t.Fatal(s)
	}
}

func TestGraphQL(t *testing.T) {
	old, new := "examples/timeline-before.json", "examples/timeline-after.json"
	out := invoke(t, 3, "", "diff", old, new, "--graphql", "--format=json")
	for _, s := range []string{"became_nullable", "became_optional", "variant_added", "TweetUnavailable", "full_text"} {
		if !strings.Contains(out, s) {
			t.Fatal(s, out)
		}
	}
	merged := invoke(t, 0, "", "types", old, new, "--graphql")
	for _, s := range []string{"extensions", "synthetic", "request_id", "errors"} {
		if strings.Contains(out+merged, s) {
			t.Fatal(s)
		}
	}
	for _, bad := range []string{`{"data":null}`, `{"errors":["secret"],"data":{"user":null}}`, `[]`, `{"data":{},"errors":{}}`, `{}`} {
		var stdout, stderr bytes.Buffer
		rc := run([]string{"diff", "--graphql", old, "-"}, strings.NewReader(bad), &stdout, &stderr)
		if rc != 1 || stdout.Len() != 0 || strings.Contains(stderr.String(), "secret") {
			t.Fatal(rc, stdout.String(), stderr.String())
		}
	}
	invoke(t, 1, "", "types", "--graphql", "examples/timeline-partial.json")
	invoke(t, 2, "", "types", "--graphql", "--discriminator", "tag", old)
	invoke(t, 0, `{"data":{},"errors":[]}`, "types", "--graphql", "-")
	invoke(t, 1, `{"data":{}`, "types", "--graphql", "-")
}
