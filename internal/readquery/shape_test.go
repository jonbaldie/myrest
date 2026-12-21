package readquery_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jonbaldie/myrest/internal/readquery"
	"github.com/jonbaldie/myrest/internal/rows"
)

func sampleRows() []rows.Row {
	return []rows.Row{
		{Columns: []string{"id", "name"}, Values: []any{int64(1), "alpha"}},
		{Columns: []string{"id", "name"}, Values: []any{int64(2), "beta"}},
		{Columns: []string{"id", "name"}, Values: []any{int64(3), "gamma"}},
	}
}

func TestShapeFiltersOrdersAndPagesARowSet(t *testing.T) {
	t.Parallel()

	limit := uint64(1)
	result, err := readquery.Shape(sampleRows(), readquery.Query{
		Filters: []readquery.Filter{{Column: "id", Op: readquery.OpGt, Value: "1"}},
		Order:   []readquery.Order{{Column: "name", Desc: true}},
		Limit:   &limit,
	})
	if err != nil {
		t.Fatalf("Shape: %v", err)
	}
	if len(result.Rows) != 1 {
		t.Fatalf("rows = %#v, want one row", result.Rows)
	}
	if result.Rows[0].Values[1] != "gamma" {
		t.Fatalf("row = %#v, want gamma first after desc order and limit", result.Rows[0])
	}
}

func TestHasRowSetFeatures(t *testing.T) {
	t.Parallel()

	if readquery.HasRowSetFeatures(readquery.Query{SelectAll: true}) {
		t.Fatal("empty read query must not demand a row set")
	}
	limit := uint64(1)
	if !readquery.HasRowSetFeatures(readquery.Query{Limit: &limit}) {
		t.Fatal("limit must demand a row set")
	}
	if !readquery.HasRowSetFeatures(readquery.Query{
		Embeds: []readquery.Embed{{Resource: "orders"}},
	}) {
		t.Fatal("embed must demand a row set")
	}
}

// A parsed quoted value filters a row set by its literal, not by the quote
// characters. Issue #145.
func TestShapeFiltersARowSetWithAQuotedValue(t *testing.T) {
	t.Parallel()

	query, err := readquery.Parse(url.Values{"name": {`eq."alpha,beta"`}}, readquery.CountNone)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	set := []rows.Row{
		{Columns: []string{"id", "name"}, Values: []any{int64(1), "alpha,beta"}},
		{Columns: []string{"id", "name"}, Values: []any{int64(2), "alpha"}},
	}
	result, err := readquery.Shape(set, query)
	if err != nil {
		t.Fatalf("Shape: %v", err)
	}
	if len(result.Rows) != 1 || result.Rows[0].Values[1] != "alpha,beta" {
		t.Fatalf("rows = %#v, want the alpha,beta row", result.Rows)
	}
}

// A double-quoted "null" isdistinct value compares against the literal string,
// while an unquoted null keeps its SQL NULL meaning. Issue #160.
func TestShapeIsDistinctQuotedNullIsALiteral(t *testing.T) {
	t.Parallel()

	set := []rows.Row{
		{Columns: []string{"id", "name"}, Values: []any{int64(1), "null"}},
		{Columns: []string{"id", "name"}, Values: []any{int64(2), "red"}},
		{Columns: []string{"id", "name"}, Values: []any{int64(3), nil}},
	}

	cases := []struct {
		raw string
		ids []int64
	}{
		{raw: `isdistinct."null"`, ids: []int64{2, 3}},
		{raw: `not.isdistinct."null"`, ids: []int64{1}},
		{raw: `isdistinct.null`, ids: []int64{1, 2}},
		{raw: `not.isdistinct.null`, ids: []int64{3}},
		{raw: `isdistinct.NULL`, ids: []int64{1, 2}},
		{raw: `not.isdistinct.NULL`, ids: []int64{3}},
		{raw: `isdistinct.red`, ids: []int64{1, 3}},
		{raw: `not.isdistinct.red`, ids: []int64{2}},
		{raw: `isdistinct."red"`, ids: []int64{1, 3}},
		{raw: `not.isdistinct."red"`, ids: []int64{2}},
	}
	for _, c := range cases {
		query, err := readquery.Parse(url.Values{"name": {c.raw}}, readquery.CountNone)
		if err != nil {
			t.Fatalf("Parse %s: %v", c.raw, err)
		}
		result, err := readquery.Shape(set, query)
		if err != nil {
			t.Fatalf("Shape %s: %v", c.raw, err)
		}
		var ids []int64
		for _, row := range result.Rows {
			ids = append(ids, row.Values[0].(int64))
		}
		if len(ids) != len(c.ids) {
			t.Fatalf("%s: ids = %v, want %v", c.raw, ids, c.ids)
		}
		for i, id := range c.ids {
			if ids[i] != id {
				t.Fatalf("%s: ids = %v, want %v", c.raw, ids, c.ids)
			}
		}
	}
}

// A row set filter with col=eq.null, col=eq."null", or col=in.(null) matches
// rows containing the literal string "null" and excludes nil (SQL NULL) rows.
// col=is.null and col=is.not_null continue to match correctly. Issue #180.
func TestShapeNullFilterParity(t *testing.T) {
	t.Parallel()

	set := []rows.Row{
		{Columns: []string{"id", "name"}, Values: []any{int64(1), "null"}},
		{Columns: []string{"id", "name"}, Values: []any{int64(2), nil}},
		{Columns: []string{"id", "name"}, Values: []any{int64(3), "other"}},
	}

	cases := []struct {
		name string
		raw  string
		ids  []int64
	}{
		{
			name: "eq.null matches literal string null and excludes nil",
			raw:  "eq.null",
			ids:  []int64{1},
		},
		{
			name: "eq quoted null matches literal string null and excludes nil",
			raw:  `eq."null"`,
			ids:  []int64{1},
		},
		{
			name: "in null matches literal string null and excludes nil",
			raw:  "in.(null)",
			ids:  []int64{1},
		},
		{
			name: "in quoted null matches literal string null and excludes nil",
			raw:  `in.("null")`,
			ids:  []int64{1},
		},
		{
			name: "in with multiple values including null matches literal string null",
			raw:  "in.(null,other)",
			ids:  []int64{1, 3},
		},
		{
			name: "is.null matches nil and excludes literal string null",
			raw:  "is.null",
			ids:  []int64{2},
		},
		{
			name: "is.not_null matches non-nil values and excludes nil",
			raw:  "is.not_null",
			ids:  []int64{1, 3},
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			query, err := readquery.Parse(url.Values{"name": {c.raw}}, readquery.CountNone)
			if err != nil {
				t.Fatalf("Parse %s: %v", c.raw, err)
			}
			result, err := readquery.Shape(set, query)
			if err != nil {
				t.Fatalf("Shape %s: %v", c.raw, err)
			}
			var gotIDs []int64
			for _, row := range result.Rows {
				gotIDs = append(gotIDs, row.Values[0].(int64))
			}
			if len(gotIDs) != len(c.ids) {
				t.Fatalf("%s: ids = %v, want %v", c.raw, gotIDs, c.ids)
			}
			for i, id := range c.ids {
				if gotIDs[i] != id {
					t.Fatalf("%s: ids[%d] = %d, want %d", c.raw, i, gotIDs[i], id)
				}
			}
		})
	}
}

// Issue #287: large JSON numbers keep exact digits for text compare.
func TestShapeKeepsLargeJSONNumberDigits(t *testing.T) {
	t.Parallel()

	set := []rows.Row{
		{Columns: []string{"id"}, Values: []any{json.Number("9007199254740993")}},
	}
	result, err := readquery.Shape(set, readquery.Query{
		Filters: []readquery.Filter{{Column: "id", Op: readquery.OpLike, Value: "9007199254740993"}},
	})
	if err != nil {
		t.Fatalf("Shape: %v", err)
	}
	if len(result.Rows) != 1 {
		t.Fatalf("rows kept = %d, want 1", len(result.Rows))
	}
}

// Issue #287: JSON numbers sort by value, not by text.
func TestShapeSortsJSONNumbersByValue(t *testing.T) {
	t.Parallel()

	set := []rows.Row{
		{Columns: []string{"id"}, Values: []any{json.Number("10")}},
		{Columns: []string{"id"}, Values: []any{json.Number("9")}},
	}
	result, err := readquery.Shape(set, readquery.Query{
		Order: []readquery.Order{{Column: "id"}},
	})
	if err != nil {
		t.Fatalf("Shape: %v", err)
	}
	if len(result.Rows) != 2 || result.Rows[0].Values[0] != json.Number("9") {
		t.Fatalf("rows = %#v, want 9 first", result.Rows)
	}
}

// Issue #246: a * part beside named columns keeps every row column. The
// named columns keep their place and names, and * does not repeat them.
func TestProjectExpandsStarBesideNamedColumns(t *testing.T) {
	t.Parallel()

	set := []rows.Row{{
		Columns: []string{"id", "name", "orders", "note"},
		Values:  []any{int64(1), "alpha", "embedded", "x"},
	}}
	projected, err := readquery.Project(set, readquery.Query{
		Columns: []readquery.Column{{Name: "name", Alias: "label"}, {Star: true}, {Star: true}, {Name: "id", Alias: "key"}},
		Embeds:  []readquery.Embed{{Resource: "orders"}},
	})
	if err != nil {
		t.Fatalf("Project: %v", err)
	}
	want := rows.Row{
		Columns: []string{"label", "id", "name", "note", "key", "orders"},
		Values:  []any{"alpha", int64(1), "alpha", "x", int64(1), "embedded"},
	}
	if len(projected) != 1 || !reflect.DeepEqual(projected[0], want) {
		t.Fatalf("projected = %#v, want %#v", projected, want)
	}
}

func TestShapeInListScalesLinearly(t *testing.T) {
	// Issue #295: OpIn membership must not linearly scan M values per row.
	const nRows, mVals = 1000, 8000
	set := make([]rows.Row, nRows)
	for i := range set {
		set[i] = rows.Row{
			Columns: []string{"id", "status"},
			Values:  []any{int64(i), "active"},
		}
	}
	parts := make([]string, mVals)
	for i := range parts {
		parts[i] = fmt.Sprintf("val%05d", i)
	}
	parts[mVals-1] = "active"
	query, err := readquery.Parse(url.Values{"status": {"in.(" + strings.Join(parts, ",") + ")"}}, readquery.CountNone)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	start := time.Now()
	result, err := readquery.Shape(set, query)
	if err != nil {
		t.Fatalf("Shape: %v", err)
	}
	elapsed := time.Since(start)
	if len(result.Rows) != nRows {
		t.Fatalf("matched = %d, want %d", len(result.Rows), nRows)
	}
	if elapsed > 250*time.Millisecond {
		t.Fatalf("Shape in-list (N=%d, M=%d) took %v, want <= 250ms (O(N*M) scan)", nRows, mVals, elapsed)
	}
}

func TestShapeRepeatedOrderKeysScaleLinearly(t *testing.T) {
	// Issue #295: repeated order keys on tied rows must not cause O(N log N * K * W) blowup.
	const nRows, nCols, kKeys = 500, 20, 4000
	cols := make([]string, nCols)
	for j := 0; j < nCols-1; j++ {
		cols[j] = fmt.Sprintf("c%02d", j)
	}
	cols[nCols-1] = "status"
	set := make([]rows.Row, nRows)
	for i := range set {
		vals := make([]any, nCols)
		for j := 0; j < nCols-1; j++ {
			vals[j] = int64(j)
		}
		vals[nCols-1] = "active"
		set[i] = rows.Row{Columns: cols, Values: vals}
	}
	orderParts := make([]string, kKeys)
	for i := range orderParts {
		orderParts[i] = "status.asc"
	}
	query, err := readquery.Parse(url.Values{"order": {strings.Join(orderParts, ",")}}, readquery.CountNone)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	start := time.Now()
	result, err := readquery.Shape(set, query)
	if err != nil {
		t.Fatalf("Shape: %v", err)
	}
	elapsed := time.Since(start)
	if len(result.Rows) != nRows {
		t.Fatalf("rows = %d, want %d", len(result.Rows), nRows)
	}
	if elapsed > 250*time.Millisecond {
		t.Fatalf("Shape repeated order (N=%d, W=%d, K=%d) took %v, want <= 250ms", nRows, nCols, kKeys, elapsed)
	}
}

func TestShapeInSetAndOrderEdgeCases(t *testing.T) {
	t.Parallel()

	// Empty row set returns non-nil empty slice without error.
	emptyRes, err := readquery.Shape(nil, readquery.Query{
		Filters: []readquery.Filter{{Column: "v", Op: readquery.OpIn, Values: []string{"1"}}},
		Order:   []readquery.Order{{Column: "missing"}},
	})
	if err != nil || emptyRes.Rows == nil || len(emptyRes.Rows) != 0 {
		t.Fatalf("empty Shape = %#v, %v", emptyRes, err)
	}

	// Single row with unknown order column returns nil (0 comparisons).
	single := []rows.Row{{Columns: []string{"id"}, Values: []any{int64(1)}}}
	if _, err := readquery.Shape(single, readquery.Query{Order: []readquery.Order{{Column: "missing"}}}); err != nil {
		t.Fatalf("single row Shape err = %v, want nil", err)
	}

	// OpIn numeric equivalence (1.0 == 1, -0.0 == 0), booleans (TRUE and FALSE),
	// float NaN (never matches float "nan"), []byte, json.Number, and nil.
	set := []rows.Row{
		{Columns: []string{"v"}, Values: []any{int64(1)}},
		{Columns: []string{"v"}, Values: []any{float64(0)}},
		{Columns: []string{"v"}, Values: []any{true}},
		{Columns: []string{"v"}, Values: []any{false}},
		{Columns: []string{"v"}, Values: []any{nil}},
		{Columns: []string{"v"}, Values: []any{math.NaN()}},
		{Columns: []string{"v"}, Values: []any{[]byte("raw")}},
		{Columns: []string{"v"}, Values: []any{json.Number("42")}},
	}
	res, err := readquery.Shape(set, readquery.Query{
		Filters: []readquery.Filter{{Column: "v", Op: readquery.OpIn, Values: []string{"1.0", "-0.0", "TRUE", "nan", "raw", "42.0"}}},
	})
	if err != nil {
		t.Fatalf("Shape OpIn: %v", err)
	}
	// Matches: int64(1), float64(0), true, []byte("raw"), json.Number("42") -> 5 rows (excludes false, nil, math.NaN()).
	if len(res.Rows) != 5 {
		t.Fatalf("matched %d rows = %#v, want 5", len(res.Rows), res.Rows)
	}

	// Boolean false matches FALSE and excludes true; empty in.() matches nothing; not.in.() matches non-nil.
	boolRes, err := readquery.Shape(set, readquery.Query{
		Filters: []readquery.Filter{{Column: "v", Op: readquery.OpIn, Values: []string{"FALSE"}}},
	})
	if err != nil || len(boolRes.Rows) != 1 || boolRes.Rows[0].Values[0] != false {
		t.Fatalf("bool false match = %#v, %v", boolRes.Rows, err)
	}
	emptyIn, err := readquery.Shape(set, readquery.Query{
		Filters: []readquery.Filter{{Column: "v", Op: readquery.OpIn, Values: []string{}}},
	})
	if err != nil || len(emptyIn.Rows) != 0 {
		t.Fatalf("empty in = %#v, %v", emptyIn.Rows, err)
	}
	// OpIn inside nested OR group and negated filter.
	orQuery, err := readquery.Parse(url.Values{"or": {"(v.in.(raw),v.not.in.(1.0,-0.0,TRUE,FALSE,raw,42.0,NaN))"}}, readquery.CountNone)
	if err != nil {
		t.Fatalf("Parse nested OpIn: %v", err)
	}
	orRes, err := readquery.Shape(set, orQuery)
	if err != nil || len(orRes.Rows) != 2 {
		t.Fatalf("nested OpIn matched %d rows = %#v, %v (want raw + nil)", len(orRes.Rows), orRes.Rows, err)
	}

	// Duplicate order keys keep the first direction (asc wins over later desc).
	nums := []rows.Row{
		{Columns: []string{"id"}, Values: []any{int64(2)}},
		{Columns: []string{"id"}, Values: []any{int64(1)}},
	}
	res, err = readquery.Shape(nums, readquery.Query{
		Order: []readquery.Order{{Column: "id", Desc: false}, {Column: "id", Desc: true}},
	})
	if err != nil {
		t.Fatalf("Shape order dup: %v", err)
	}
	if res.Rows[0].Values[0] != int64(1) {
		t.Fatalf("first row = %#v, want 1 (first direction asc wins)", res.Rows[0])
	}

	// Lazy order error: unused second key with unknown column or JSON path does not fail when first key breaks ties.
	pathOrder := &readquery.JSONPath{Steps: []readquery.PathStep{{Key: "k"}}}
	res, err = readquery.Shape(nums, readquery.Query{
		Order: []readquery.Order{{Column: "id"}, {Column: "missing"}, {Column: "id", Path: pathOrder}},
	})
	if err != nil || len(res.Rows) != 2 {
		t.Fatalf("lazy order err = %v, want nil", err)
	}

	// Tied rows hit second unknown column -> ColumnNotFound, and JSON path -> UnsupportedFeature.
	tied := []rows.Row{
		{Columns: []string{"id"}, Values: []any{int64(1)}},
		{Columns: []string{"id"}, Values: []any{int64(1)}},
	}
	var notFound readquery.ColumnNotFound
	if _, err := readquery.Shape(tied, readquery.Query{
		Order: []readquery.Order{{Column: "id"}, {Column: "missing"}},
	}); !errors.As(err, &notFound) || notFound.Name != "missing" {
		t.Fatalf("err = %v, want ColumnNotFound(missing)", err)
	}
	var unsupported readquery.UnsupportedFeature
	if _, err := readquery.Shape(tied, readquery.Query{
		Order: []readquery.Order{{Column: "id"}, {Column: "id", Path: pathOrder}},
	}); !errors.As(err, &unsupported) {
		t.Fatalf("err = %v, want UnsupportedFeature", err)
	}

	// Duplicate column name in row uses first occurrence; short row.Values sorts missing tail as nil.
	shortRows := []rows.Row{
		{Columns: []string{"a", "a", "b"}, Values: []any{int64(2), int64(0)}},
		{Columns: []string{"a", "a", "b"}, Values: []any{int64(1), int64(99), "z"}},
	}
	res, err = readquery.Shape(shortRows, readquery.Query{
		Order: []readquery.Order{{Column: "b"}, {Column: "a"}},
	})
	if err != nil {
		t.Fatalf("shortRows err = %v", err)
	}
	if res.Rows[0].Values[0] != int64(2) {
		t.Fatalf("short row (nil b) should sort first, got %#v", res.Rows)
	}

	// Heterogeneous row column orders still sort accurately.
	hetero := []rows.Row{
		{Columns: []string{"a", "b"}, Values: []any{int64(2), "x"}},
		{Columns: []string{"b", "a"}, Values: []any{"y", int64(1)}},
	}
	res, err = readquery.Shape(hetero, readquery.Query{
		Order: []readquery.Order{{Column: "a"}, {Column: "a", Desc: true}},
	})
	if err != nil {
		t.Fatalf("Shape hetero: %v", err)
	}
	if res.Rows[0].Values[1] != int64(1) {
		t.Fatalf("hetero first row = %#v, want a=1", res.Rows[0])
	}
}
