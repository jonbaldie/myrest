package readquery

import (
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// reservedQueryKeys are not column filters.
var reservedQueryKeys = map[string]bool{
	"select":  true,
	"order":   true,
	"limit":   true,
	"offset":  true,
	"and":     true,
	"not.and": true,
	"or":      true,
	"not.or":  true,
	"columns": true,
}

// ParseFailure is a client query that myrest cannot run.
type ParseFailure struct {
	Message string
	// Gap is true when the failure is a documented MySQL semantic gap
	// (MYREST001), not a plain query parse failure (PGRST100).
	Gap bool
}

func (e ParseFailure) Error() string { return e.Message }

// CountMode is the parsed Prefer count value of one request.
type CountMode int

const (
	// CountNone is a request with no valid Prefer count.
	CountNone CountMode = iota
	// CountExact is Prefer: count=exact.
	CountExact
	// CountPlanned is Prefer: count=planned, a Postgres planner estimate.
	CountPlanned
	// CountEstimated is Prefer: count=estimated, a Postgres planner estimate.
	CountEstimated
)

// Parse reads a PostgREST-shaped ordinary-read query from the URL values and
// the parsed Prefer count of the request.
func Parse(values url.Values, count CountMode) (Query, error) {
	var query Query
	rawSelect := values.Get("select")
	if err := parseSelect(rawSelect, &query); err != nil {
		return Query{}, err
	}
	if err := parseOrder(values.Get("order"), &query); err != nil {
		return Query{}, err
	}
	if err := parseLimitOffset(values, &query); err != nil {
		return Query{}, err
	}
	if err := applyCount(count, &query); err != nil {
		return Query{}, err
	}
	if err := parseColumnFilters(values, &query); err != nil {
		return Query{}, err
	}
	if err := parseLogicalGroups(values, &query); err != nil {
		return Query{}, err
	}
	if err := refuseEmbedPresence(query); err != nil {
		return Query{}, err
	}
	return query, nil
}

func parseColumnFilters(values url.Values, query *Query) error {
	var index *embedIndex
	for _, key := range sortedKeys(values) {
		if reservedQueryKeys[key] {
			continue
		}
		if strings.Contains(key, ".") {
			if index == nil {
				index = buildEmbedIndex(query.Embeds)
			}
			if err := attachEmbedParam(index, key, values[key]); err != nil {
				return err
			}
			continue
		}
		for _, raw := range values[key] {
			filter, err := parseFilter(key, raw)
			if err != nil {
				return err
			}
			query.Filters = append(query.Filters, filter)
		}
	}
	return nil
}

// attachEmbedParam applies orders.id=eq.1, orders.order=..., orders.limit=...,
// and orders.offset=... to the matching embed (by alias or resource name).
// A chained key such as orders.items.id=eq.1 walks into the nested embed
// items of orders before it applies the parameter.
func attachEmbedParam(index *embedIndex, key string, values []string) error {
	embed, rest, err := resolveEmbedParam(index, key)
	if err != nil {
		return err
	}
	switch rest {
	case "order":
		return attachEmbedOrder(embed, values)
	case "limit", "offset":
		return attachEmbedPage(embed, rest, values)
	case "and", "or", "not.and", "not.or":
		return attachEmbedGroups(embed, rest, values)
	default:
		return attachEmbedFilters(embed, rest, values)
	}
}

// resolveEmbedParam walks the embed keys at the front of key and returns the
// embed they name with the rest of key (a column or a directive).
func resolveEmbedParam(index *embedIndex, key string) (*Embed, string, error) {
	head, rest, found := strings.Cut(key, ".")
	if !found || rest == "" {
		return nil, "", ParseFailure{Message: "embed parameter '" + key + "' is incomplete"}
	}
	embed := index.top[head]
	for embed != nil && !isEmbedDirective(rest) {
		next, tail, chained := strings.Cut(rest, ".")
		if !chained {
			return embed, rest, nil
		}
		if tail == "" {
			return nil, "", ParseFailure{Message: "embed parameter '" + key + "' is incomplete"}
		}
		head, rest = next, tail
		embed = index.children[embed][head]
	}
	if embed == nil {
		return nil, "", ParseFailure{Message: "no embed named '" + head + "' for parameter '" + key + "'"}
	}
	return embed, rest, nil
}

// isEmbedDirective reports whether rest is a dotted logical-group key, not
// a step into a nested embed.
func isEmbedDirective(rest string) bool {
	return rest == "not.and" || rest == "not.or"
}

func attachEmbedOrder(embed *Embed, values []string) error {
	for _, raw := range values {
		nested := Query{Order: embed.Order}
		if err := parseOrder(raw, &nested); err != nil {
			return err
		}
		embed.Order = nested.Order
	}
	return nil
}

func attachEmbedPage(embed *Embed, field string, values []string) error {
	nested := Query{Limit: embed.Limit, Offset: embed.Offset}
	page := url.Values{}
	page[field] = values
	if err := parseLimitOffset(page, &nested); err != nil {
		return err
	}
	embed.Limit = nested.Limit
	embed.Offset = nested.Offset
	return nil
}

func attachEmbedGroups(embed *Embed, field string, values []string) error {
	nested := Query{Groups: embed.Groups}
	groupValues := url.Values{}
	groupValues[field] = values
	if err := parseLogicalGroups(groupValues, &nested); err != nil {
		return err
	}
	embed.Groups = nested.Groups
	return nil
}

func attachEmbedFilters(embed *Embed, column string, values []string) error {
	for _, raw := range values {
		filter, err := parseFilter(column, raw)
		if err != nil {
			return err
		}
		embed.Filters = append(embed.Filters, filter)
	}
	return nil
}

// embedIndex holds O(1) lookups for dotted embed parameters while keeping
// first-match order and top-level-before-nested fallback.
type embedIndex struct {
	top      map[string]*Embed
	children map[*Embed]map[string]*Embed
}

func buildEmbedIndex(embeds []Embed) *embedIndex {
	index := &embedIndex{
		top:      make(map[string]*Embed),
		children: make(map[*Embed]map[string]*Embed),
	}
	indexEmbedTree(embeds, index.top, index.children)
	return index
}

func indexEmbedTree(embeds []Embed, top map[string]*Embed, children map[*Embed]map[string]*Embed) {
	for i := range embeds {
		recordEmbedName(top, embeds[i].Key(), &embeds[i])
		recordEmbedName(top, embeds[i].Resource, &embeds[i])
	}
	for i := range embeds {
		if len(embeds[i].Embeds) == 0 {
			continue
		}
		direct := make(map[string]*Embed, len(embeds[i].Embeds))
		for j := range embeds[i].Embeds {
			recordEmbedName(direct, embeds[i].Embeds[j].Key(), &embeds[i].Embeds[j])
			recordEmbedName(direct, embeds[i].Embeds[j].Resource, &embeds[i].Embeds[j])
		}
		children[&embeds[i]] = direct
		indexEmbedTree(embeds[i].Embeds, top, children)
	}
}

func recordEmbedName(byName map[string]*Embed, name string, embed *Embed) {
	if _, exists := byName[name]; !exists {
		byName[name] = embed
	}
}

func parseLogicalGroups(values url.Values, query *Query) error {
	for _, raw := range values["or"] {
		group, err := parseGroup(raw, true)
		if err != nil {
			return err
		}
		query.Groups = append(query.Groups, group)
	}
	for _, raw := range values["not.or"] {
		group, err := parseGroup("not."+raw, true)
		if err != nil {
			return err
		}
		query.Groups = append(query.Groups, group)
	}
	for _, raw := range values["and"] {
		group, err := parseGroup(raw, false)
		if err != nil {
			return err
		}
		query.Groups = append(query.Groups, group)
	}
	for _, raw := range values["not.and"] {
		group, err := parseGroup("not."+raw, false)
		if err != nil {
			return err
		}
		query.Groups = append(query.Groups, group)
	}
	return nil
}

func sortedKeys(values url.Values) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func applyCount(count CountMode, query *Query) error {
	switch count {
	case CountExact:
		query.ExactCount = true
	case CountPlanned, CountEstimated:
		return ParseFailure{
			Message: "Prefer count=planned and count=estimated are not available with MySQL",
			Gap:     true,
		}
	}
	return nil
}

func parseSelect(raw string, query *Query) error {
	// An empty select and a whole * value expand to every column.
	if raw == "" || raw == "*" {
		query.SelectAll = true
		return nil
	}
	var closeOf []int
	if strings.IndexByte(raw, '(') >= 0 {
		closeOf = matchSelectParens(raw)
	}
	scanner := selectScanner{src: raw, closeOf: closeOf}
	if err := scanner.parseList(query, false); err != nil {
		return err
	}
	recordSelectAll(query)
	return nil
}

// matchSelectParens maps each '(' byte index to its matching ')' byte index
// in one O(n) pass. Unmatched '(' positions map to -1.
func matchSelectParens(raw string) []int {
	n := len(raw)
	closeOf := make([]int, n)
	var stack []int
	for i := 0; i < n; i++ {
		closeOf[i] = -1
		switch raw[i] {
		case '(':
			stack = append(stack, i)
		case ')':
			if len(stack) > 0 {
				open := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				closeOf[open] = i
			}
		}
	}
	return closeOf
}

type selectScanner struct {
	src     string
	pos     int
	closeOf []int
}

func (s *selectScanner) skipSpace() {
	s.pos = skipSpaceFrom(s.src, s.pos)
}

func skipSpaceFrom(src string, pos int) int {
	end := len(src)
	for pos < end {
		r, size := utf8.DecodeRuneInString(src[pos:])
		if !unicode.IsSpace(r) {
			return pos
		}
		pos += size
	}
	return pos
}

func (s *selectScanner) parseList(query *Query, stopOnClose bool) error {
	end := len(s.src)
	for {
		s.skipSpace()
		if s.pos >= end {
			return nil
		}
		ch := s.src[s.pos]
		if ch == ',' {
			s.pos++
			continue
		}
		if stopOnClose && ch == ')' {
			s.pos++
			return nil
		}
		if err := s.parseItem(query, stopOnClose); err != nil {
			return err
		}
		if s.pos < end && s.src[s.pos] == ',' {
			s.pos++
		}
	}
}

func (s *selectScanner) parseItem(query *Query, stopOnClose bool) error {
	start := s.pos
	s.scanUntilDelimiter(stopOnClose)
	if s.pos < len(s.src) && s.src[s.pos] == '(' {
		return s.parseParenItem(query, start, stopOnClose)
	}
	return appendSelectColumn(query, strings.TrimSpace(s.src[start:s.pos]))
}

func (s *selectScanner) scanUntilDelimiter(stopOnClose bool) {
	end := len(s.src)
	for s.pos < end {
		ch := s.src[s.pos]
		if ch == ',' || ch == '(' || (stopOnClose && ch == ')') {
			return
		}
		s.pos++
	}
}

func (s *selectScanner) parseParenItem(query *Query, start int, stopOnClose bool) error {
	openPos := s.pos
	closePos := s.closeOf[openPos]
	if closePos < 0 || !s.isEmbedBoundary(closePos+1, stopOnClose) {
		s.scanBalancedRest(stopOnClose)
		return appendSelectColumn(query, strings.TrimSpace(s.src[start:s.pos]))
	}
	// Empty name() stays a computed-field or aggregate form, not an embed.
	if skipSpaceFrom(s.src, openPos+1) == closePos {
		s.pos = closePos + 1
		return appendSelectColumn(query, strings.TrimSpace(s.src[start:s.pos]))
	}
	head := strings.TrimSpace(s.src[start:openPos])
	rawPart := strings.TrimSpace(s.src[start : closePos+1])
	if err := validateEmbedHead(head, rawPart); err != nil {
		return err
	}
	s.pos = openPos + 1
	nested := Query{}
	if err := s.parseList(&nested, true); err != nil {
		return err
	}
	embed := buildEmbed(head, nested)
	query.Embeds = append(query.Embeds, embed)
	return nil
}

func (s *selectScanner) isEmbedBoundary(afterClose int, stopOnClose bool) bool {
	next := skipSpaceFrom(s.src, afterClose)
	if next >= len(s.src) {
		return true
	}
	ch := s.src[next]
	return ch == ',' || (stopOnClose && ch == ')')
}

func (s *selectScanner) scanBalancedRest(stopOnClose bool) {
	depth := 0
	end := len(s.src)
	for s.pos < end {
		ch := s.src[s.pos]
		switch ch {
		case '(':
			depth++
		case ')':
			if depth == 0 && stopOnClose {
				return
			}
			if depth > 0 {
				depth--
			}
		case ',':
			if depth == 0 {
				return
			}
		}
		s.pos++
	}
}

func appendSelectColumn(query *Query, part string) error {
	if part == "" {
		return nil
	}
	if part == "*" {
		query.Columns = append(query.Columns, Column{Star: true})
		return nil
	}
	column, err := parseSelectPart(part)
	if err != nil {
		return err
	}
	query.Columns = append(query.Columns, column)
	return nil
}

func validateEmbedHead(head, rawPart string) error {
	_, resource, hint, _ := splitEmbedHead(head)
	for _, modifier := range strings.Split(hint, "!") {
		if modifier == "inner" || modifier == "left" {
			return ParseFailure{
				Message: "PostgREST embed join types !inner and !left are not supported",
				Gap:     true,
			}
		}
	}
	if resource == "" {
		return ParseFailure{Message: "embed select '" + rawPart + "' needs a resource name"}
	}
	return nil
}

func buildEmbed(head string, nested Query) Embed {
	alias, resource, hint, spread := splitEmbedHead(head)
	recordSelectAll(&nested)
	return Embed{
		Resource: resource,
		Alias:    alias,
		Hint:     hint,
		Spread:   spread,
		Columns:  nested.Columns,
		Embeds:   nested.Embeds,
	}
}

// recordSelectAll records select-all when every selected column is a * part.
// Such a select may still hold embed parts. A * part beside named columns
// stays in Columns, so it expands in place.
func recordSelectAll(query *Query) {
	if len(query.Columns) == 0 {
		return
	}
	for _, column := range query.Columns {
		if !column.Star {
			return
		}
	}
	query.Columns = query.Columns[:0]
	query.SelectAll = true
}

// splitEmbedHead reads alias:resource!hint and an optional ... spread mark
// from the text before '('.
func splitEmbedHead(head string) (alias, resource, hint string, spread bool) {
	resource = head
	if strings.HasPrefix(resource, "...") {
		spread = true
		resource = strings.TrimPrefix(resource, "...")
	}
	if name, rest, found := strings.Cut(resource, ":"); found {
		// Spread form is ...resource(...); alias:resource stays non-spread.
		alias = name
		resource = rest
		if strings.HasPrefix(resource, "...") {
			spread = true
			resource = strings.TrimPrefix(resource, "...")
		}
	}
	if name, mark, found := strings.Cut(resource, "!"); found {
		resource = name
		hint = mark
	}
	return alias, resource, hint, spread
}

func parseSelectPart(part string) (Column, error) {
	if strings.Contains(part, "::") {
		return Column{}, ParseFailure{
			Message: "PostgREST domain and cast features are not available with MySQL",
			Gap:     true,
		}
	}
	alias := ""
	field := part
	if name, rest, found := strings.Cut(part, ":"); found {
		alias = name
		field = rest
	}
	if field == "count()" {
		return Column{Alias: alias, Agg: AggCount}, nil
	}
	if source, agg, ok := splitAggregate(field); ok {
		columnName, path, err := parseField(source)
		if err != nil {
			return Column{}, err
		}
		return Column{Name: columnName, Alias: alias, Path: path, Agg: agg}, nil
	}
	if strings.HasSuffix(field, "()") {
		return Column{}, ParseFailure{
			Message: "PostgREST row computed-field features are not available with MySQL",
			Gap:     true,
		}
	}
	columnName, path, err := parseField(field)
	if err != nil {
		return Column{}, err
	}
	return Column{Name: columnName, Alias: alias, Path: path}, nil
}

// splitAggregate reads column.avg|count|max|min|sum() from a select field.
func splitAggregate(field string) (source string, agg Aggregate, ok bool) {
	for _, name := range FullMatchAggregates {
		suffix := "." + string(name) + "()"
		if strings.HasSuffix(field, suffix) {
			return field[:len(field)-len(suffix)], name, true
		}
	}
	return "", "", false
}

func parseOrder(raw string, query *Query) error {
	if raw == "" {
		return nil
	}
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		order, err := parseOrderPart(part)
		if err != nil {
			return err
		}
		query.Order = append(query.Order, order)
	}
	return nil
}

func parseOrderPart(part string) (Order, error) {
	field, direction, err := splitOrderDirection(part)
	if err != nil {
		return Order{}, err
	}
	name, path, err := parseField(field)
	if err != nil {
		return Order{}, err
	}
	order := Order{Column: name, Path: path}
	switch direction {
	case "", "asc":
		return order, nil
	case "desc":
		order.Desc = true
		return order, nil
	case "asc.nullsfirst", "asc.nullslast", "desc.nullsfirst", "desc.nullslast", "nullsfirst", "nullslast":
		return Order{}, ParseFailure{
			Message: "Order nulls options are not available with MySQL",
			Gap:     true,
		}
	default:
		return Order{}, ParseFailure{Message: fmt.Sprintf("unknown order direction '%s'", direction)}
	}
}

func splitOrderDirection(part string) (field, direction string, err error) {
	lower := strings.ToLower(part)
	for _, suffix := range []string{
		".asc.nullsfirst", ".asc.nullslast", ".desc.nullsfirst", ".desc.nullslast",
		".nullsfirst", ".nullslast", ".asc", ".desc",
	} {
		if strings.HasSuffix(lower, suffix) {
			return part[:len(part)-len(suffix)], strings.TrimPrefix(suffix, "."), nil
		}
	}
	if strings.Contains(part, "->") {
		return part, "", nil
	}
	name, direction, found := strings.Cut(part, ".")
	if !found {
		return part, "", nil
	}
	return name, direction, nil
}

func parseLimitOffset(values url.Values, query *Query) error {
	if raw := values.Get("limit"); raw != "" {
		limit, err := strconv.ParseUint(raw, 10, 64)
		if err != nil {
			return ParseFailure{Message: "limit must be a non-negative integer"}
		}
		query.Limit = &limit
	}
	if raw := values.Get("offset"); raw != "" {
		offset, err := strconv.ParseUint(raw, 10, 64)
		if err != nil {
			return ParseFailure{Message: "offset must be a non-negative integer"}
		}
		query.Offset = offset
	}
	return nil
}
