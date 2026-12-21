package mysqldb

import (
	"errors"
	"net/url"
	"runtime"
	"strings"
	"testing"

	"github.com/jonbaldie/myrest/internal/readquery"
	"github.com/jonbaldie/myrest/internal/schemacache"
)

func TestBuildSelectAppliesFilterOrderAndPage(t *testing.T) {
	t.Parallel()

	table := schemacache.Table{
		ID:      schemacache.TableID{Database: "shop", Name: "items"},
		Columns: []schemacache.Column{{Name: "id"}, {Name: "name"}},
	}
	limit := uint64(1)
	parts, err := buildSelect(table, readquery.Query{
		Columns: []readquery.Column{{Name: "id"}, {Name: "name"}},
		Filters: []readquery.Filter{{Column: "name", Op: readquery.OpEq, Value: "alpha"}},
		Order:   []readquery.Order{{Column: "id", Desc: true}},
		Limit:   &limit,
		Offset:  0,
	})
	if err != nil {
		t.Fatalf("buildSelect: %v", err)
	}
	want := "SELECT `id`, `name` FROM `shop`.`items` WHERE `name` = ? ORDER BY `id` DESC LIMIT 1"
	if parts.statement != want {
		t.Fatalf("statement = %q, want %q", parts.statement, want)
	}
	if len(parts.args) != 1 || parts.args[0] != "alpha" {
		t.Fatalf("args = %#v", parts.args)
	}
}

// Issue #160: a double-quoted "null" isdistinct value is the literal string,
// not SQL NULL; only an unquoted null keyword binds as NULL.
func TestBuildSelectIsDistinctQuotedNullStaysLiteral(t *testing.T) {
	t.Parallel()

	table := schemacache.Table{
		ID:      schemacache.TableID{Database: "shop", Name: "items"},
		Columns: []schemacache.Column{{Name: "id"}, {Name: "name"}},
	}

	cases := []struct {
		raw string
		sql string
		arg any
	}{
		{raw: `not.isdistinct."null"`, sql: "SELECT `id`, `name` FROM `shop`.`items` WHERE `name` <=> ?", arg: "null"},
		{raw: `isdistinct."null"`, sql: "SELECT `id`, `name` FROM `shop`.`items` WHERE NOT (`name` <=> ?)", arg: "null"},
		{raw: `not.isdistinct.null`, sql: "SELECT `id`, `name` FROM `shop`.`items` WHERE `name` <=> ?", arg: nil},
		{raw: `isdistinct.null`, sql: "SELECT `id`, `name` FROM `shop`.`items` WHERE NOT (`name` <=> ?)", arg: nil},
	}
	for _, c := range cases {
		query, err := readquery.Parse(url.Values{"name": []string{c.raw}}, readquery.CountNone)
		if err != nil {
			t.Fatalf("Parse %s: %v", c.raw, err)
		}
		parts, err := buildSelect(table, query)
		if err != nil {
			t.Fatalf("buildSelect %s: %v", c.raw, err)
		}
		if parts.statement != c.sql {
			t.Fatalf("%s: statement = %q, want %q", c.raw, parts.statement, c.sql)
		}
		if len(parts.args) != 1 || parts.args[0] != c.arg {
			t.Fatalf("%s: args = %#v, want one arg %#v", c.raw, parts.args, c.arg)
		}
	}
}

func TestBuildSelectAppliesIsDistinctFilter(t *testing.T) {
	t.Parallel()

	table := schemacache.Table{
		ID:      schemacache.TableID{Database: "shop", Name: "items"},
		Columns: []schemacache.Column{{Name: "id"}, {Name: "name"}},
	}
	parts, err := buildSelect(table, readquery.Query{
		Columns: []readquery.Column{{Name: "id"}, {Name: "name"}},
		Filters: []readquery.Filter{{Column: "name", Op: readquery.OpIsDistinct, Value: "alpha"}},
	})
	if err != nil {
		t.Fatalf("buildSelect: %v", err)
	}
	want := "SELECT `id`, `name` FROM `shop`.`items` WHERE NOT (`name` <=> ?)"
	if parts.statement != want {
		t.Fatalf("statement = %q, want %q", parts.statement, want)
	}
	if len(parts.args) != 1 || parts.args[0] != "alpha" {
		t.Fatalf("args = %#v", parts.args)
	}

	negatedParts, err := buildSelect(table, readquery.Query{
		Columns: []readquery.Column{{Name: "id"}, {Name: "name"}},
		Filters: []readquery.Filter{{Column: "name", Op: readquery.OpIsDistinct, Value: "alpha", Negated: true}},
	})
	if err != nil {
		t.Fatalf("buildSelect negated: %v", err)
	}
	wantNegated := "SELECT `id`, `name` FROM `shop`.`items` WHERE `name` <=> ?"
	if negatedParts.statement != wantNegated {
		t.Fatalf("statement = %q, want %q", negatedParts.statement, wantNegated)
	}

	nullParts, err := buildSelect(table, readquery.Query{
		Columns: []readquery.Column{{Name: "id"}, {Name: "name"}},
		Filters: []readquery.Filter{{Column: "name", Op: readquery.OpIsDistinct, Value: "null"}},
	})
	if err != nil {
		t.Fatalf("buildSelect null: %v", err)
	}
	if nullParts.statement != want {
		t.Fatalf("statement = %q, want %q", nullParts.statement, want)
	}
	if len(nullParts.args) != 1 || nullParts.args[0] != nil {
		t.Fatalf("null arg = %#v, want nil", nullParts.args)
	}
}

func TestBuildSelectUsesLargeLimitWhenOnlyOffsetIsSet(t *testing.T) {
	t.Parallel()

	table := schemacache.Table{
		ID:      schemacache.TableID{Database: "shop", Name: "items"},
		Columns: []schemacache.Column{{Name: "id"}},
	}
	parts, err := buildSelect(table, readquery.Query{Offset: 1})
	if err != nil {
		t.Fatalf("buildSelect: %v", err)
	}
	want := "SELECT `id` FROM `shop`.`items` LIMIT 18446744073709551615 OFFSET 1"
	if parts.statement != want {
		t.Fatalf("statement = %q, want %q", parts.statement, want)
	}
}

func TestBuildSelectAppliesJSONPathProjectionAndFilter(t *testing.T) {
	t.Parallel()

	table := schemacache.Table{
		ID: schemacache.TableID{Database: "shop", Name: "items"},
		Columns: []schemacache.Column{
			{Name: "id"},
			{Name: "meta", DataType: "json"},
		},
	}
	parts, err := buildSelect(table, readquery.Query{
		Columns: []readquery.Column{
			{Name: "id"},
			{Name: "meta", Path: &readquery.JSONPath{
				Steps:  []readquery.PathStep{{Key: "blood_type"}},
				AsText: true,
			}},
		},
		Filters: []readquery.Filter{{
			Column: "meta",
			Path: &readquery.JSONPath{
				Steps:  []readquery.PathStep{{Key: "blood_type"}},
				AsText: true,
			},
			Op:    readquery.OpEq,
			Value: "A-",
		}},
	})
	if err != nil {
		t.Fatalf("buildSelect: %v", err)
	}
	want := "SELECT `id`, `meta`->>'$.blood_type' FROM `shop`.`items` WHERE `meta`->>'$.blood_type' = ?"
	if parts.statement != want {
		t.Fatalf("statement = %q, want %q", parts.statement, want)
	}
	if parts.columns[1] != "blood_type" {
		t.Fatalf("output columns = %#v", parts.columns)
	}
}

func TestBuildSelectAppliesChainedJSONPath(t *testing.T) {
	t.Parallel()

	table := schemacache.Table{
		ID: schemacache.TableID{Database: "shop", Name: "items"},
		Columns: []schemacache.Column{
			{Name: "id"},
			{Name: "meta", DataType: "json"},
		},
	}
	parts, err := buildSelect(table, readquery.Query{
		Columns: []readquery.Column{
			{Name: "id"},
			{Name: "meta", Path: &readquery.JSONPath{
				Steps: []readquery.PathStep{
					{Key: "phones"},
					{IsIndex: true, Index: 0},
					{Key: "number"},
				},
				AsText: true,
			}},
		},
		Filters: []readquery.Filter{{
			Column: "meta",
			Path: &readquery.JSONPath{
				Steps: []readquery.PathStep{
					{Key: "phones"},
					{IsIndex: true, Index: 0},
					{Key: "number"},
				},
				AsText: true,
			},
			Op:    readquery.OpEq,
			Value: "917-929-5745",
		}},
		Order: []readquery.Order{{
			Column: "meta",
			Path: &readquery.JSONPath{
				Steps: []readquery.PathStep{
					{Key: "phones"},
					{IsIndex: true, Index: 0},
					{Key: "number"},
				},
				AsText: true,
			},
		}},
	})
	if err != nil {
		t.Fatalf("buildSelect: %v", err)
	}
	want := "SELECT `id`, `meta`->>'$.phones[0].number' FROM `shop`.`items` WHERE `meta`->>'$.phones[0].number' = ? ORDER BY `meta`->>'$.phones[0].number' ASC"
	if parts.statement != want {
		t.Fatalf("statement = %q, want %q", parts.statement, want)
	}
	if parts.columns[1] != "number" {
		t.Fatalf("output columns = %#v", parts.columns)
	}

	partsAsJSON, err := buildSelect(table, readquery.Query{
		Columns: []readquery.Column{
			{Name: "meta", Path: &readquery.JSONPath{
				Steps: []readquery.PathStep{
					{Key: "phones"},
					{IsIndex: true, Index: 0},
				},
				AsText: false,
			}},
		},
	})
	if err != nil {
		t.Fatalf("buildSelect as JSON: %v", err)
	}
	wantAsJSON := "SELECT `meta`->'$.phones[0]' FROM `shop`.`items`"
	if partsAsJSON.statement != wantAsJSON {
		t.Fatalf("statement = %q, want %q", partsAsJSON.statement, wantAsJSON)
	}
}

func TestBuildSelectRefusesJSONPathOnNonJSONColumn(t *testing.T) {
	t.Parallel()

	table := schemacache.Table{
		ID:      schemacache.TableID{Database: "shop", Name: "items"},
		Columns: []schemacache.Column{{Name: "name", DataType: "varchar"}},
	}
	_, err := buildSelect(table, readquery.Query{
		Columns: []readquery.Column{{
			Name: "name",
			Path: &readquery.JSONPath{Steps: []readquery.PathStep{{Key: "x"}}, AsText: true},
		}},
	})
	var gap readquery.UnsupportedFeature
	if err == nil || !errors.As(err, &gap) {
		t.Fatalf("err = %v, want UnsupportedFeature", err)
	}
}

func TestILikeRefusesNonCaseInsensitiveCollation(t *testing.T) {
	t.Parallel()

	table := schemacache.Table{
		ID: schemacache.TableID{Database: "shop", Name: "items"},
		Columns: []schemacache.Column{
			{Name: "name", DataType: "varchar", Collation: "utf8mb4_bin"},
		},
	}
	_, err := buildSelect(table, readquery.Query{
		Filters: []readquery.Filter{{Column: "name", Op: readquery.OpILike, Value: "ALPHA"}},
	})
	var gap readquery.UnsupportedFeature
	if err == nil || !errors.As(err, &gap) {
		t.Fatalf("err = %v, want UnsupportedFeature for non-ci collation", err)
	}
}

func TestILikeAllowsCaseInsensitiveCollation(t *testing.T) {
	t.Parallel()

	table := schemacache.Table{
		ID: schemacache.TableID{Database: "shop", Name: "items"},
		Columns: []schemacache.Column{
			{Name: "name", DataType: "varchar", Collation: "utf8mb4_0900_ai_ci"},
		},
	}
	parts, err := buildSelect(table, readquery.Query{
		Filters: []readquery.Filter{{Column: "name", Op: readquery.OpILike, Value: "ALPHA"}},
	})
	if err != nil {
		t.Fatalf("buildSelect: %v", err)
	}
	want := "SELECT `name` FROM `shop`.`items` WHERE `name` LIKE ?"
	if parts.statement != want {
		t.Fatalf("statement = %q, want %q", parts.statement, want)
	}
}

func TestBuildCountUsesTheSameFilters(t *testing.T) {
	t.Parallel()

	table := schemacache.Table{
		ID:      schemacache.TableID{Database: "shop", Name: "items"},
		Columns: []schemacache.Column{{Name: "id"}, {Name: "name"}},
	}
	parts, err := buildCount(table, readquery.Query{
		Filters: []readquery.Filter{{Column: "name", Op: readquery.OpLike, Value: "a*"}},
	})
	if err != nil {
		t.Fatalf("buildCount: %v", err)
	}
	want := "SELECT COUNT(*) FROM `shop`.`items` WHERE `name` LIKE ?"
	if parts.statement != want {
		t.Fatalf("statement = %q, want %q", parts.statement, want)
	}
	if len(parts.args) != 1 || parts.args[0] != "a%" {
		t.Fatalf("args = %#v", parts.args)
	}
}

func TestBuildSelectEmptyGroupDoesNotEmitAlwaysTrue(t *testing.T) {
	t.Parallel()

	table := schemacache.Table{
		ID:      schemacache.TableID{Database: "shop", Name: "items"},
		Columns: []schemacache.Column{{Name: "id"}, {Name: "name"}},
	}
	parts, err := buildSelect(table, readquery.Query{
		Columns: []readquery.Column{{Name: "id"}},
		Groups: []readquery.Group{
			{},
			{Groups: []readquery.Group{{}}},
		},
	})
	if err != nil {
		t.Fatalf("buildSelect: %v", err)
	}
	if strings.Contains(parts.statement, "1=1") {
		t.Fatalf("statement must not contain 1=1 for empty groups, got: %q", parts.statement)
	}
	want := "SELECT `id` FROM `shop`.`items`"
	if parts.statement != want {
		t.Fatalf("statement = %q, want %q", parts.statement, want)
	}
}

// Issue #246: a * part beside named columns expands in place to every table
// column that no named column already gives.
func TestBuildSelectExpandsStarBesideNamedColumns(t *testing.T) {
	t.Parallel()

	table := schemacache.Table{
		ID:      schemacache.TableID{Database: "shop", Name: "items"},
		Columns: []schemacache.Column{{Name: "id"}, {Name: "name"}, {Name: "name_len"}},
	}
	parts, err := buildSelect(table, readquery.Query{
		Columns: []readquery.Column{{Name: "name"}, {Star: true}, {Name: "id", Alias: "key"}, {Star: true}},
	})
	if err != nil {
		t.Fatalf("buildSelect: %v", err)
	}
	want := "SELECT `name`, `id`, `name_len`, `id` AS `key` FROM `shop`.`items`"
	if parts.statement != want {
		t.Fatalf("statement = %q, want %q", parts.statement, want)
	}
}

// A paged embed child read applies its page in SQL: the key filter and
// the embed filter and order come first, then LIMIT and OFFSET. The
// service reads only that page for one parent scope.
func TestBuildSelectAppliesPerParentEmbedPageInSQL(t *testing.T) {
	t.Parallel()

	table := schemacache.Table{
		ID:      schemacache.TableID{Database: "shop", Name: "orders"},
		Columns: []schemacache.Column{{Name: "id"}, {Name: "item_id"}},
	}
	limit := uint64(2)
	parts, err := buildSelect(table, readquery.Query{
		Columns: []readquery.Column{{Name: "id"}, {Name: "item_id"}},
		Filters: []readquery.Filter{
			{Column: "item_id", Op: readquery.OpIn, Values: []string{"1"}},
			{Column: "id", Op: readquery.OpGt, Value: "1"},
		},
		Order:  []readquery.Order{{Column: "id", Desc: true}},
		Limit:  &limit,
		Offset: 1,
	})
	if err != nil {
		t.Fatalf("buildSelect: %v", err)
	}
	want := "SELECT `id`, `item_id` FROM `shop`.`orders` WHERE `item_id` IN (?) AND `id` > ? ORDER BY `id` DESC LIMIT 2 OFFSET 1"
	if parts.statement != want {
		t.Fatalf("statement = %q, want %q", parts.statement, want)
	}
	if len(parts.args) != 2 || parts.args[0] != "1" || parts.args[1] != "1" {
		t.Fatalf("args = %#v", parts.args)
	}
}

func TestBuildSelectAppliesLimitZeroEmbedPageInSQL(t *testing.T) {
	t.Parallel()

	table := schemacache.Table{
		ID:      schemacache.TableID{Database: "shop", Name: "orders"},
		Columns: []schemacache.Column{{Name: "id"}, {Name: "item_id"}},
	}
	limit := uint64(0)
	parts, err := buildSelect(table, readquery.Query{
		Columns: []readquery.Column{{Name: "id"}, {Name: "item_id"}},
		Filters: []readquery.Filter{{Column: "item_id", Op: readquery.OpIn, Values: []string{"1"}}},
		Limit:   &limit,
	})
	if err != nil {
		t.Fatalf("buildSelect: %v", err)
	}
	want := "SELECT `id`, `item_id` FROM `shop`.`orders` WHERE `item_id` IN (?) LIMIT 0"
	if parts.statement != want {
		t.Fatalf("statement = %q, want %q", parts.statement, want)
	}
}

func TestBuildSelectNestedGroupsScaleLinearly(t *testing.T) {
	table := schemacache.Table{
		ID:      schemacache.TableID{Database: "shop", Name: "items"},
		Columns: []schemacache.Column{{Name: "id", DataType: "bigint"}},
	}
	buildNested := func(depth int) readquery.Query {
		g := readquery.Group{
			Or:      true,
			Filters: []readquery.Filter{{Column: "id", Op: readquery.OpEq, Value: "1"}},
		}
		for i := 0; i < depth; i++ {
			g = readquery.Group{
				Or:      true,
				Filters: []readquery.Filter{{Column: "id", Op: readquery.OpEq, Value: "1"}},
				Groups:  []readquery.Group{g},
			}
		}
		return readquery.Query{Columns: []readquery.Column{{Name: "id"}}, Groups: []readquery.Group{g}}
	}

	measureAlloc := func(q readquery.Query) uint64 {
		var m1, m2 runtime.MemStats
		runtime.ReadMemStats(&m1)
		parts, err := buildSelect(table, q)
		if err != nil {
			t.Fatalf("buildSelect: %v", err)
		}
		if len(parts.args) == 0 || !strings.HasPrefix(parts.statement, "SELECT `id` FROM `shop`.`items` WHERE (") {
			t.Fatalf("unexpected sqlParts: len(args)=%d stmt=%q", len(parts.args), parts.statement[:min(60, len(parts.statement))])
		}
		runtime.ReadMemStats(&m2)
		return m2.TotalAlloc - m1.TotalAlloc
	}
	small := measureAlloc(buildNested(500))
	large := measureAlloc(buildNested(2000))
	ratio := float64(large) / float64(small)
	if ratio > 6.0 {
		t.Fatalf("nested groupSQL allocs grew superlinearly for 4x depth: d=500 %d B, d=2000 %d B (ratio %.1fx, want <= 6.0x)",
			small, large, ratio)
	}
}

func TestBuildSelectGroupSQLParityAndEmptyRollback(t *testing.T) {
	t.Parallel()

	table := schemacache.Table{
		ID:      schemacache.TableID{Database: "shop", Name: "items"},
		Columns: []schemacache.Column{{Name: "id"}, {Name: "name"}},
	}

	parts, err := buildSelect(table, readquery.Query{
		Columns: []readquery.Column{{Name: "id"}},
		Filters: []readquery.Filter{{Column: "id", Op: readquery.OpGt, Value: "0"}},
		Groups: []readquery.Group{
			{},
			{
				Or:      true,
				Negated: true,
				Filters: []readquery.Filter{
					{Column: "id", Op: readquery.OpEq, Value: "1"},
					{Column: "name", Op: readquery.OpEq, Value: "a"},
				},
				Groups: []readquery.Group{
					{Groups: []readquery.Group{{}}},
					{
						Or: false,
						Filters: []readquery.Filter{
							{Column: "id", Op: readquery.OpEq, Value: "2"},
							{Column: "name", Op: readquery.OpEq, Value: "b"},
						},
					},
				},
			},
			{Groups: []readquery.Group{{}}},
		},
	})
	if err != nil {
		t.Fatalf("buildSelect: %v", err)
	}
	want := "SELECT `id` FROM `shop`.`items` WHERE `id` > ? AND NOT (`id` = ? OR `name` = ? OR (`id` = ? AND `name` = ?))"
	if parts.statement != want {
		t.Fatalf("statement = %q, want %q", parts.statement, want)
	}
	wantArgs := []any{"0", "1", "a", "2", "b"}
	if len(parts.args) != len(wantArgs) {
		t.Fatalf("args = %#v, want %#v", parts.args, wantArgs)
	}
	for i, w := range wantArgs {
		if parts.args[i] != w {
			t.Fatalf("args[%d] = %#v, want %#v", i, parts.args[i], w)
		}
	}

	// Unknown column inside nested group must propagate ColumnNotFound.
	_, err = buildSelect(table, readquery.Query{
		Columns: []readquery.Column{{Name: "id"}},
		Groups: []readquery.Group{{
			Or: true,
			Groups: []readquery.Group{{
				Filters: []readquery.Filter{{Column: "missing", Op: readquery.OpEq, Value: "1"}},
			}},
		}},
	})
	var missing readquery.ColumnNotFound
	if !errors.As(err, &missing) || missing.Name != "missing" {
		t.Fatalf("err = %v, want ColumnNotFound(missing)", err)
	}
}
