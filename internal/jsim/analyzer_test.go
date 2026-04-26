package jsim

import (
	"strings"
	"testing"
)

func TestKindOf(t *testing.T) {
	cases := []struct {
		name string
		in   any
		want ValueKind
	}{
		{"null", nil, KindNull},
		{"bool", true, KindBoolean},
		{"number", 1.0, KindNumber},
		{"string", "hi", KindString},
		{"empty array", []any{}, KindEmptyArray},
		{"array", []any{1.0}, KindArray},
		{"empty object", map[string]any{}, KindEmptyObject},
		{"object", map[string]any{"k": "v"}, KindObject},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := kindOf(c.in); got != c.want {
				t.Errorf("kindOf(%v) = %s, want %s", c.in, got, c.want)
			}
		})
	}
}

func TestJaccard(t *testing.T) {
	a := Set[string]{"x": {}, "y": {}, "z": {}}
	b := Set[string]{"y": {}, "z": {}, "w": {}}
	// intersection: {y, z} = 2, union: {x,y,z,w} = 4 → 0.5
	if got := Jaccard(a, b); got != 0.5 {
		t.Errorf("Jaccard = %v, want 0.5", got)
	}

	empty := Set[string]{}
	if got := Jaccard(empty, empty); got != 1 {
		t.Errorf("Jaccard(empty, empty) = %v, want 1", got)
	}

	if got := Jaccard(a, a); got != 1 {
		t.Errorf("Jaccard(a, a) = %v, want 1", got)
	}
}

func TestProfileOf(t *testing.T) {
	v := map[string]any{
		"id":   "1",
		"tags": []any{"a", "b"},
	}
	p := ProfileOf(v)

	wantPaths := []string{"$", "$.id", "$.tags", "$.tags[*]"}
	for _, path := range wantPaths {
		if _, ok := p.Paths[path]; !ok {
			t.Errorf("expected path %q in profile, missing", path)
		}
	}

	// fingerprint には path::kind トークンが入る
	if !p.Fingerprint.Has("$::object") {
		t.Errorf("fingerprint should contain '$::object'")
	}
	if !p.Fingerprint.Has("$.tags::array") {
		t.Errorf("fingerprint should contain '$.tags::array'")
	}
	if !p.Fingerprint.Has("$.tags[*]::string") {
		t.Errorf("fingerprint should contain '$.tags[*]::string'")
	}
}

func TestAnalyzeDiscriminatedUnion(t *testing.T) {
	// 2 つの異なる shape を threshold 0.7 で分離できるか
	samples := []any{
		map[string]any{"__typename": "Tweet", "id": "1", "text": "hello"},
		map[string]any{"__typename": "Tweet", "id": "2", "text": "world"},
		map[string]any{"__typename": "TweetTombstone", "id": "3", "reason": "deleted"},
	}
	a := Analyze(samples, 0.7)

	if len(a.Clusters) != 2 {
		t.Fatalf("expected 2 clusters at threshold 0.7, got %d", len(a.Clusters))
	}

	// より大きいクラスタは Tweet の 2 件
	if a.Clusters[0].Size != 2 {
		t.Errorf("largest cluster size = %d, want 2", a.Clusters[0].Size)
	}

	// __typename が discriminator として検出されるはず
	found := false
	for _, d := range a.Discriminators {
		if d.Path == "$.__typename" {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("expected $.__typename to be detected as discriminator, got %+v", a.Discriminators)
	}
}

func TestAnalyzeOptionalField(t *testing.T) {
	// 同 shape だが optional フィールドが片方にだけ
	samples := []any{
		map[string]any{"id": "1", "name": "a"},
		map[string]any{"id": "2", "name": "b"},
		map[string]any{"id": "3", "name": "c", "extra": "x"},
	}
	a := Analyze(samples, 0.5)

	if len(a.Clusters) != 1 {
		t.Fatalf("expected 1 cluster at threshold 0.5, got %d", len(a.Clusters))
	}

	c := a.Clusters[0]

	// extra は optional に含まれるはず
	foundExtra := false
	for _, f := range c.Optional {
		if f.Path == "$.extra" {
			foundExtra = true
			rate := f.PresenceRate
			want := 1.0 / 3.0
			if rate < want-0.001 || rate > want+0.001 {
				t.Errorf("$.extra presence rate = %v, want ~%v", rate, want)
			}
			break
		}
	}
	if !foundExtra {
		t.Errorf("$.extra should be in optional, got %+v", c.Optional)
	}

	// id, name は required
	requiredPaths := map[string]bool{}
	for _, f := range c.Required {
		requiredPaths[f.Path] = true
	}
	for _, p := range []string{"$.id", "$.name"} {
		if !requiredPaths[p] {
			t.Errorf("%s should be in required, got %+v", p, c.Required)
		}
	}
}

func TestAnalyzeSingleSample(t *testing.T) {
	// 1 サンプルでも落ちないこと
	a := Analyze([]any{map[string]any{"x": "y"}}, 0.85)
	if len(a.Clusters) != 1 {
		t.Errorf("expected 1 cluster for single sample, got %d", len(a.Clusters))
	}
	if len(a.Discriminators) != 0 {
		t.Errorf("expected no discriminators for single cluster, got %d", len(a.Discriminators))
	}
}

func TestArrayHeterogeneity(t *testing.T) {
	// 配列内に異なる型が混在すると、[*] パスに複数 kind が記録される
	samples := []any{
		map[string]any{"items": []any{"a", 1.0, true}},
	}
	p := ProfileOf(samples[0])
	info, ok := p.Paths["$.items[*]"]
	if !ok {
		t.Fatal("expected $.items[*] path")
	}
	if info.Kinds.Len() < 3 {
		t.Errorf("expected at least 3 kinds for heterogeneous array, got %d: %v", info.Kinds.Len(), info.Kinds)
	}
}

func TestWriteMarkdown(t *testing.T) {
	samples := []any{
		map[string]any{"__typename": "Tweet", "id": "1"},
		map[string]any{"__typename": "Tweet", "id": "2"},
	}
	a := Analyze(samples, 0.5)
	var b strings.Builder
	if err := WriteMarkdown(&b, a, samples, true); err != nil {
		t.Fatalf("WriteMarkdown: %v", err)
	}
	out := b.String()
	for _, want := range []string{"Variants:", "Variant 1", "Required", "Representative Sample"} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q\n%s", want, out)
		}
	}
}

func TestWriteMarkdownMinify(t *testing.T) {
	// minify=false の Markdown 内には改行付きインデントされた JSON が入る。
	// minify=true ではブロック内 JSON が単一行になることを確認する。
	samples := []any{
		map[string]any{"a": "x", "b": "y"},
		map[string]any{"a": "x", "b": "y"},
	}
	a := Analyze(samples, 0.5)

	var pretty, compact strings.Builder
	if err := WriteMarkdown(&pretty, a, samples, true); err != nil {
		t.Fatalf("beautify: %v", err)
	}
	if err := WriteMarkdown(&compact, a, samples, false); err != nil {
		t.Fatalf("minify: %v", err)
	}

	// pretty 版では JSON ブロックに改行が含まれる
	prettyJSON := extractJSONBlock(t, pretty.String())
	if !strings.Contains(prettyJSON, "\n") {
		t.Errorf("beautified JSON should contain newlines, got %q", prettyJSON)
	}

	// compact 版は単一行
	compactJSON := extractJSONBlock(t, compact.String())
	if strings.Contains(compactJSON, "\n") {
		t.Errorf("minified JSON should not contain newlines, got %q", compactJSON)
	}
	if compactJSON != `{"a":"x","b":"y"}` {
		t.Errorf("minified JSON = %q, want compact form", compactJSON)
	}
}

func TestWriteJSONFormatting(t *testing.T) {
	samples := []any{map[string]any{"a": "x"}, map[string]any{"a": "y"}}
	a := Analyze(samples, 0.5)

	var pretty, compact strings.Builder
	if err := WriteJSON(&pretty, a, true); err != nil {
		t.Fatalf("beautify: %v", err)
	}
	if err := WriteJSON(&compact, a, false); err != nil {
		t.Fatalf("minify: %v", err)
	}

	// pretty は複数行
	if !strings.Contains(pretty.String(), "\n  ") {
		t.Errorf("beautified output should have indented newlines, got:\n%s", pretty.String())
	}
	// compact は 1 改行 (Encode が末尾に \n を 1 つ付ける) のみ
	if strings.Count(compact.String(), "\n") != 1 {
		t.Errorf("minified output should have exactly one trailing newline, got %d:\n%s",
			strings.Count(compact.String(), "\n"), compact.String())
	}
}

// extractJSONBlock は Markdown 出力から最初の ```json ... ``` ブロックの中身を抜き出す。
func extractJSONBlock(t *testing.T, md string) string {
	t.Helper()
	const open = "```json\n"
	const close = "\n```"
	i := strings.Index(md, open)
	if i < 0 {
		t.Fatalf("no ```json block in output:\n%s", md)
	}
	rest := md[i+len(open):]
	j := strings.Index(rest, close)
	if j < 0 {
		t.Fatalf("unterminated ```json block:\n%s", md)
	}
	return rest[:j]
}
