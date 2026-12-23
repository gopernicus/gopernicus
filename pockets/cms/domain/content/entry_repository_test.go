package content

import (
	"errors"
	"slices"
	"testing"

	"github.com/gopernicus/gopernicus/sdk"
)

func TestEntryQueryTermTypes(t *testing.T) {
	cases := []struct {
		name string
		q    EntryQuery
		want []string
		err  bool
	}{
		{"type", EntryQuery{Type: "article"}, []string{"article"}, false},
		{"types", EntryQuery{Types: []string{"article", "post"}}, []string{"article", "post"}, false},
		{"duplicate types", EntryQuery{Types: []string{"post", "post"}}, []string{"post", "post"}, false},
		{"both", EntryQuery{Type: "article", Types: []string{"post"}}, nil, true},
		{"neither", EntryQuery{}, nil, true},
		{"empty types", EntryQuery{Types: []string{}}, nil, true},
		{"blank element", EntryQuery{Types: []string{"article", ""}}, nil, true},
	}
	for _, c := range cases {
		got, err := c.q.TermTypes()
		if c.err {
			if !errors.Is(err, sdk.ErrInvalidInput) {
				t.Errorf("%s: err = %v, want sdk.ErrInvalidInput", c.name, err)
			}
			continue
		}
		if err != nil || !slices.Equal(got, c.want) {
			t.Errorf("%s: = %v, %v; want %v", c.name, got, err, c.want)
		}
	}
}

func TestEntryQueryListType(t *testing.T) {
	cases := []struct {
		name string
		q    EntryQuery
		want string
		err  bool
	}{
		{"type", EntryQuery{Type: "article"}, "article", false},
		{"empty", EntryQuery{}, "", false},
		{"types", EntryQuery{Types: []string{"article"}}, "", true},
		{"type and types", EntryQuery{Type: "article", Types: []string{"post"}}, "", true},
	}
	for _, c := range cases {
		got, err := c.q.ListType()
		if c.err {
			if !errors.Is(err, sdk.ErrInvalidInput) {
				t.Errorf("%s: err = %v, want sdk.ErrInvalidInput", c.name, err)
			}
			continue
		}
		if err != nil || got != c.want {
			t.Errorf("%s: = %q, %v; want %q", c.name, got, err, c.want)
		}
	}
}
