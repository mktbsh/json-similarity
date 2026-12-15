// Package jsim implements JSON shape similarity analysis.
//
// 入力サンプルの集合に対して以下を実施する:
//   - 各サンプルを (path, kind) 集合に展開
//   - Jaccard 係数で類似度を計算
//   - Union-Find でクラスタリング
//   - 各クラスタの required / optional フィールドを集計
//   - クラスタを判別する discriminator 候補を検出
package jsim

import (
	"cmp"
	"encoding/json"
	"maps"
	"slices"
	"strconv"

	"github.com/mktbsh/json-similarity/internal/shape"
)

// ValueKind は JSON 値の種別。null / 空配列 / 空オブジェクトを別 kind として扱い、
// 誤マージを避ける。
type ValueKind string

const (
	KindString      ValueKind = "string"
	KindNumber      ValueKind = "number"
	KindBoolean     ValueKind = "boolean"
	KindNull        ValueKind = "null"
	KindObject      ValueKind = "object"
	KindArray       ValueKind = "array"
	KindEmptyArray  ValueKind = "empty_array"
	KindEmptyObject ValueKind = "empty_object"
)

// Set は要素重複なしのコレクション。map[T]struct{} の薄いラッパ。
type Set[T comparable] map[T]struct{}

func (s Set[T]) Add(x T)      { s[x] = struct{}{} }
func (s Set[T]) Has(x T) bool { _, ok := s[x]; return ok }
func (s Set[T]) Len() int     { return len(s) }

// PathInfo は単一サンプル内の特定パスの集計情報。
type PathInfo struct {
	Kinds  Set[ValueKind]
	Values Set[string] // primitive 値の文字列化集合
}

// Profile は単一サンプルから抽出した特徴。
type Profile struct {
	Paths       map[string]*PathInfo
	Fingerprint Set[string] // "path::kind" 形式のトークン集合
}

// kindOf は encoding/json がデシリアライズした値から ValueKind を判定する。
func kindOf(v any) ValueKind {
	switch x := v.(type) {
	case nil:
		return KindNull
	case bool:
		return KindBoolean
	case json.Number, float64:
		return KindNumber
	case string:
		return KindString
	case []any:
		if len(x) == 0 {
			return KindEmptyArray
		}
		return KindArray
	case map[string]any:
		if len(x) == 0 {
			return KindEmptyObject
		}
		return KindObject
	default:
		// Unreachable for JSON input.
		return KindNull
	}
}

// walk は JSON 値を再帰的に走査し、(path, kind) 情報を acc に蓄積する。
// 配列要素は [*] で同一パスに畳み込む(要素同型を仮定)。
func walk(v any, path string, acc map[string]*PathInfo) {
	kind := kindOf(v)
	info, ok := acc[path]
	if !ok {
		info = &PathInfo{
			Kinds:  Set[ValueKind]{},
			Values: Set[string]{},
		}
		acc[path] = info
	}
	info.Kinds.Add(kind)

	switch x := v.(type) {
	case string:
		info.Values.Add(x)
	case json.Number:
		info.Values.Add(x.String())
	case float64:
		info.Values.Add(strconv.FormatFloat(x, 'f', -1, 64))
	case bool:
		info.Values.Add(strconv.FormatBool(x))
	case map[string]any:
		for k, child := range x {
			walk(child, shape.PropertyPath(path, k), acc)
		}
	case []any:
		for _, item := range x {
			walk(item, path+"[*]", acc)
		}
	}
}

// ProfileOf は JSON 値の Profile を構築する。
func ProfileOf(v any) *Profile {
	paths := map[string]*PathInfo{}
	walk(v, "$", paths)

	fp := Set[string]{}
	for path, info := range paths {
		for k := range info.Kinds {
			fp.Add(path + "::" + string(k))
		}
	}
	return &Profile{Paths: paths, Fingerprint: fp}
}

// Jaccard は 2 つの集合の Jaccard 係数 |A∩B|/|A∪B| を返す。
func Jaccard(a, b Set[string]) float64 {
	if len(a) == 0 && len(b) == 0 {
		return 1
	}
	inter := 0
	for x := range a {
		if b.Has(x) {
			inter++
		}
	}
	union := len(a) + len(b) - inter
	if union == 0 {
		return 0
	}
	return float64(inter) / float64(union)
}

// unionFind は標準的な Union-Find (path compression のみ)。
type unionFind struct {
	parent []int
}

func newUnionFind(n int) *unionFind {
	p := make([]int, n)
	for i := range p {
		p[i] = i
	}
	return &unionFind{parent: p}
}

func (uf *unionFind) find(x int) int {
	r := x
	for uf.parent[r] != r {
		r = uf.parent[r]
	}
	for uf.parent[x] != r {
		next := uf.parent[x]
		uf.parent[x] = r
		x = next
	}
	return r
}

func (uf *unionFind) unite(a, b int) {
	ra, rb := uf.find(a), uf.find(b)
	if ra != rb {
		uf.parent[ra] = rb
	}
}

// Cluster は Profile 列を Jaccard 係数 >= threshold で連結したクラスタに分割する。
// 戻り値はサイズ降順。各クラスタは元配列のインデックス列。
func Cluster(profiles []*Profile, threshold float64) [][]int {
	n := len(profiles)
	uf := newUnionFind(n)

	for i := 0; i < n; i++ {
		for j := i + 1; j < n; j++ {
			if Jaccard(profiles[i].Fingerprint, profiles[j].Fingerprint) >= threshold {
				uf.unite(i, j)
			}
		}
	}

	groups := map[int][]int{}
	for i := 0; i < n; i++ {
		r := uf.find(i)
		groups[r] = append(groups[r], i)
	}

	out := make([][]int, 0, len(groups))
	for _, g := range groups {
		out = append(out, g)
	}
	slices.SortFunc(out, func(a, b []int) int {
		// サイズ降順 → 同サイズなら最小インデックス昇順で安定化
		if len(a) != len(b) {
			return cmp.Compare(len(b), len(a))
		}
		return cmp.Compare(a[0], b[0])
	})
	return out
}

// RequiredField はクラスタ全サンプルに出現するフィールド。
type RequiredField struct {
	Path    string      `json:"path"`
	Kinds   []ValueKind `json:"kinds"`
	Samples []string    `json:"samples,omitempty"`
}

// OptionalField は一部サンプルにのみ出現するフィールド。
type OptionalField struct {
	RequiredField
	PresenceRate float64 `json:"presence_rate"`
}

// ClusterSummary はクラスタ単位の集計結果。
type ClusterSummary struct {
	Size                int             `json:"size"`
	RepresentativeIndex int             `json:"representative_index"`
	Required            []RequiredField `json:"required"`
	Optional            []OptionalField `json:"optional"`
}

// Discriminator はクラスタ判別に使えるフィールド候補。
type Discriminator struct {
	Path             string     `json:"path"`
	ValuesPerCluster [][]string `json:"values_per_cluster"`
}

// Analysis はトップレベルの解析結果。
type Analysis struct {
	Clusters       []ClusterSummary `json:"clusters"`
	Discriminators []Discriminator  `json:"discriminators"`
}

// Summarize は単一クラスタを要約する。
//
//   - required: クラスタ全サンプルに出現するパス
//   - optional: 一部サンプルにのみ出現するパス + 出現率
//   - representativeIndex: クラスタ内で他要素との Jaccard 平均が最大の要素
func Summarize(profiles []*Profile, group []int) ClusterSummary {
	size := len(group)
	pathCount := map[string]int{}
	pathKinds := map[string]Set[ValueKind]{}
	pathValues := map[string]Set[string]{}

	for _, idx := range group {
		for path, info := range profiles[idx].Paths {
			pathCount[path]++

			ks, ok := pathKinds[path]
			if !ok {
				ks = Set[ValueKind]{}
				pathKinds[path] = ks
			}
			for k := range info.Kinds {
				ks.Add(k)
			}

			vs, ok := pathValues[path]
			if !ok {
				vs = Set[string]{}
				pathValues[path] = vs
			}
			for v := range info.Values {
				vs.Add(v)
			}
		}
	}

	var required []RequiredField
	var optional []OptionalField

	// パス順を決定的にするため、キーをソートしてから走査する
	sortedPaths := slices.Sorted(maps.Keys(pathCount))
	for _, path := range sortedPaths {
		count := pathCount[path]
		kinds := slices.Sorted(maps.Keys(pathKinds[path]))
		allValues := slices.Sorted(maps.Keys(pathValues[path]))
		samples := allValues
		if len(samples) > 5 {
			samples = samples[:5]
		}

		base := RequiredField{
			Path:    path,
			Kinds:   kinds,
			Samples: samples,
		}

		if count == size {
			required = append(required, base)
		} else {
			optional = append(optional, OptionalField{
				RequiredField: base,
				PresenceRate:  float64(count) / float64(size),
			})
		}
	}

	// 代表サンプル: 他要素との Jaccard 平均が最大 = クラスタ中心に近い
	bestIdx := group[0]
	bestScore := -1.0
	for _, i := range group {
		s := 0.0
		for _, j := range group {
			if i == j {
				continue
			}
			s += Jaccard(profiles[i].Fingerprint, profiles[j].Fingerprint)
		}
		if s > bestScore {
			bestScore = s
			bestIdx = i
		}
	}

	return ClusterSummary{
		Size:                size,
		RepresentativeIndex: bestIdx,
		Required:            required,
		Optional:            optional,
	}
}

// FindDiscriminators はクラスタ判別に使えるフィールド候補を検出する。
// 条件:
//  1. 全クラスタに共通する string フィールド
//  2. 各クラスタ内のカーディナリティが maxCardinality 以下
//  3. クラスタ間で値集合が排他
func FindDiscriminators(profiles []*Profile, clusters [][]int, maxCardinality int) []Discriminator {
	if len(clusters) < 2 {
		return nil
	}

	// クラスタごとに、各 string フィールドが取り得る値集合を集計
	perCluster := make([]map[string]Set[string], len(clusters))
	for ci, group := range clusters {
		m := map[string]Set[string]{}
		for _, idx := range group {
			for path, info := range profiles[idx].Paths {
				if !info.Kinds.Has(KindString) {
					continue
				}
				s, ok := m[path]
				if !ok {
					s = Set[string]{}
					m[path] = s
				}
				for v := range info.Values {
					s.Add(v)
				}
			}
		}
		perCluster[ci] = m
	}

	// 全クラスタ共通のパスのみ候補
	commonPaths := Set[string]{}
	for path := range perCluster[0] {
		commonPaths.Add(path)
	}
	for i := 1; i < len(perCluster); i++ {
		for path := range commonPaths {
			if _, ok := perCluster[i][path]; !ok {
				delete(commonPaths, path)
			}
		}
	}

	var result []Discriminator
	sortedPaths := slices.Sorted(maps.Keys(commonPaths))
	for _, path := range sortedPaths {
		valuesPerCluster := make([][]string, len(perCluster))
		cardinalityOk := true
		for ci, m := range perCluster {
			vs := slices.Sorted(maps.Keys(m[path]))
			if len(vs) < 1 || len(vs) > maxCardinality {
				cardinalityOk = false
				break
			}
			valuesPerCluster[ci] = vs
		}
		if !cardinalityOk {
			continue
		}

		// クラスタ間で値集合が排他か確認
		seen := Set[string]{}
		exclusive := true
		for _, vs := range valuesPerCluster {
			for _, v := range vs {
				if seen.Has(v) {
					exclusive = false
					break
				}
				seen.Add(v)
			}
			if !exclusive {
				break
			}
		}

		if exclusive {
			result = append(result, Discriminator{
				Path:             path,
				ValuesPerCluster: valuesPerCluster,
			})
		}
	}

	return result
}

// Analyze は解析の入口。samples を取って Analysis を返す。
func Analyze(samples []any, threshold float64) Analysis {
	profiles := make([]*Profile, len(samples))
	for i, s := range samples {
		profiles[i] = ProfileOf(s)
	}
	groups := Cluster(profiles, threshold)
	clusters := make([]ClusterSummary, len(groups))
	for i, g := range groups {
		clusters[i] = Summarize(profiles, g)
	}
	discs := FindDiscriminators(profiles, groups, 5)
	return Analysis{
		Clusters:       clusters,
		Discriminators: discs,
	}
}

// Redact drops examples and discriminator values before emitting a structural report.
func (a *Analysis) Redact() {
	for _, c := range a.Clusters {
		for i := range c.Required {
			c.Required[i].Samples = nil
		}
		for i := range c.Optional {
			c.Optional[i].Samples = nil
		}
	}
	for i := range a.Discriminators {
		a.Discriminators[i].ValuesPerCluster = nil
	}
}
