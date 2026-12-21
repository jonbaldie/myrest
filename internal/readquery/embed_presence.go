package readquery

// refuseEmbedPresence keeps null checks on selected embeds out of the column
// filter path. Parent filtering by embed presence is not supported.
func refuseEmbedPresence(query Query) error {
	if len(query.Embeds) == 0 {
		return nil
	}
	keys := make(map[string]struct{}, len(query.Embeds))
	for _, embed := range query.Embeds {
		keys[embed.Key()] = struct{}{}
	}
	group := Group{Filters: query.Filters, Groups: query.Groups}
	if err := refuseEmbedPresenceGroup(keys, group); err != nil {
		return err
	}
	for _, embed := range query.Embeds {
		nested := Query{Embeds: embed.Embeds, Filters: embed.Filters, Groups: embed.Groups}
		if err := refuseEmbedPresence(nested); err != nil {
			return err
		}
	}
	return nil
}

func isNullCheck(filter Filter) bool {
	return filter.Op == OpIs && filter.Value == "null" && filter.Path == nil && !filter.ValueQuoted
}

func refuseEmbedPresenceGroup(embedKeys map[string]struct{}, group Group) error {
	for _, filter := range group.Filters {
		if !isNullCheck(filter) {
			continue
		}
		if _, matched := embedKeys[filter.Column]; matched {
			return ParseFailure{Gap: true, Message: "PostgREST embed presence filters are not supported"}
		}
	}
	for _, nested := range group.Groups {
		if err := refuseEmbedPresenceGroup(embedKeys, nested); err != nil {
			return err
		}
	}
	return nil
}
