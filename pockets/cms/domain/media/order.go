package media

import "github.com/gopernicus/gopernicus/sdk/pkg/list"

// OrderFields is the allow-list of sortable columns for asset lists. created_at
// is the indexed column assets page by (idx_assets_created); the id tiebreak is
// applied by the store, not listed here.
var OrderFields = map[string]list.OrderField{
	"created_at": {Column: "created_at"},
}

// DefaultOrder is the sort applied when an AssetQuery carries a zero-value
// Order: created_at DESC (with the store's id DESC tiebreak), newest first.
var DefaultOrder = list.NewOrder("created_at", list.DESC)

// SearchFields are the columns an asset list's Request.Search matches (a
// case-insensitive literal substring, list.MatchesSearch): the filename only.
var SearchFields = []list.SearchField{{Column: "filename"}}
