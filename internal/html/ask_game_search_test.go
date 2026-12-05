package main

import (
	"reflect"
	"testing"
)

func TestParseAskGames(t *testing.T) {
	tests := []struct {
		question string
		want     []askGameName
	}{
		{"How can I find all games officiated at Mill Creek High School?", []askGameName{{"site", "Mill Creek High School"}}},
		{"Find all games player at Mill Creek High School", []askGameName{{"site", "Mill Creek High School"}}},
		{"How to find all games called with Shipley, Kevin?", []askGameName{{"official", "Shipley, Kevin"}}},
		{"Show me all the games I called with Kevin Shipley at Mill Creek High School", []askGameName{{"official", "Kevin Shipley"}, {"site", "Mill Creek High School"}}},
		{"How do I filter games by official?", nil},
		{"Show me games at Mill Creek High School in 2025", nil},
	}
	for _, tt := range tests {
		t.Run(tt.question, func(t *testing.T) {
			if got := parseAskGames(tt.question); !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("parsed %#v, want %#v", got, tt.want)
			}
		})
	}
}

func TestMatchAskGameFilter(t *testing.T) {
	sites := []askGameChoice{{Name: "Mill Creek High School"}, {Name: "Mill Creek High Schools"}, {Name: "Brookwood High School"}}
	exact := matchAskGameFilter(askGameName{"site", " mill creek  high school. "}, sites)
	if !exact.Exact || len(exact.Choices) != 1 || exact.Choices[0].Name != sites[0].Name {
		t.Fatalf("exact match: %+v", exact)
	}
	typo := matchAskGameFilter(askGameName{"site", "Mlli Creek High School"}, sites)
	if typo.Exact || len(typo.Choices) != 2 || typo.Choices[0].Name != sites[0].Name {
		t.Fatalf("ranked typo suggestions: %+v", typo)
	}
	missing := matchAskGameFilter(askGameName{"site", "North Gwinnett High School"}, sites)
	if missing.Exact || len(missing.Choices) != 0 || missing.Create.Name != "North Gwinnett High School" {
		t.Fatalf("missing site: %+v", missing)
	}

	officials := []askGameChoice{{Name: "Kevin Shipley", FirstName: "Kevin", LastName: "Shipley"}}
	reversed := matchAskGameFilter(askGameName{"official", "Shipley, Kevin"}, officials)
	if !reversed.Exact || len(reversed.Choices) != 1 || reversed.Choices[0].Name != "Kevin Shipley" {
		t.Fatalf("reversed name: %+v", reversed)
	}
	officialTypo := matchAskGameFilter(askGameName{"official", "Kevin Shiplely"}, officials)
	if officialTypo.Exact || len(officialTypo.Choices) != 1 || officialTypo.Choices[0].Name != "Kevin Shipley" {
		t.Fatalf("official typo: %+v", officialTypo)
	}
}
