package insights

import "encoding/json"

// quotesOf extracts the quote strings from a kg_claims.evidence JSON array.
func quotesOf(raw []byte) []string {
	var ev []struct {
		Quote string `json:"quote"`
	}
	if json.Unmarshal(raw, &ev) != nil {
		return []string{}
	}
	out := make([]string, 0, len(ev))
	for _, e := range ev {
		if e.Quote != "" {
			out = append(out, e.Quote)
		}
	}
	return out
}
