package taskrecord

import (
	"encoding/json/jsontext"
	"encoding/json/v2"

	"crdx.org/oh/pkg/agent"
)

var lenientDecoding = json.JoinOptions(jsontext.AllowDuplicateNames(true), jsontext.AllowInvalidUTF8(true))

type recordedID struct {
	ID string `json:"id"`
}

func ListRecordedIDs(events []agent.Event) []string {
	seen := map[string]bool{}
	var ids []string
	add := func(id string) {
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	for _, event := range events {
		if event.Kind == Finished || event.Kind == RunEnded {
			add(event.Name)
		}
		var listingEntries []recordedID
		if event.Kind == Listing && json.Unmarshal(event.State, &listingEntries, lenientDecoding) == nil {
			for _, entry := range listingEntries {
				add(entry.ID)
			}
		}
	}
	return ids
}
