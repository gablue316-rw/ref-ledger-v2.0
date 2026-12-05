package main

import (
	"context"
	"regexp"
	"sort"
	"strings"
	"unicode"

	"ref-ledger-v2/internal/database"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// Recognize supported game searches locally. Other questions use the FAQ.
var askGamesPattern = regexp.MustCompile(`(?i)^(?:how (?:can|do) i (?:find|see|view|search for)|how to (?:find|see|view|search for)|(?:(?:please|can you|could you) )?(?:show me|show|find|list|look up|search for))\s+(?:all\s+)?(?:my\s+|the\s+)?games(?:\s+(?:i\s+)?(?:played|player|officiated|called|worked))?\s+(at|with)\s+(.+?)\s*[?.!]*$`)
var askGamesJoin = regexp.MustCompile(`(?i)\s+(at|with)\s+`)
var askGamesScope = regexp.MustCompile(`(?i)\s+(?:this|last|next)\s+(?:year|month|week|season)\b|\s+in\s+\d{4}\b|\s+(?:since|before|after|between)\s+`)

type askGameName struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
}

type askGameChoice struct {
	Name      string `json:"name"`
	FirstName string `json:"firstName,omitempty"`
	LastName  string `json:"lastName,omitempty"`
}

type askGameFilter struct {
	askGameName
	Exact   bool            `json:"exact"`
	Choices []askGameChoice `json:"choices"`
	Create  askGameChoice   `json:"create"`
}

func parseAskGames(question string) []askGameName {
	m := askGamesPattern.FindStringSubmatch(strings.Join(strings.Fields(question), " "))
	if m == nil || askGamesScope.MatchString(m[2]) {
		return nil
	}
	kind := map[string]string{"at": "site", "with": "official"}
	firstKind, firstName := kind[strings.ToLower(m[1])], m[2]
	filters := make([]askGameName, 1, 2)
	if join := askGamesJoin.FindStringSubmatchIndex(firstName); join != nil {
		nextKind := kind[strings.ToLower(firstName[join[2]:join[3]])]
		if nextKind == firstKind {
			return nil
		}
		filters = append(filters, askGameName{nextKind, cleanAskName(firstName[join[1]:])})
		firstName = firstName[:join[0]]
	}
	filters[0] = askGameName{firstKind, cleanAskName(firstName)}
	for _, filter := range filters {
		if normalizeAskName(filter.Name) == "" {
			return nil
		}
	}
	return filters
}

func cleanAskName(name string) string {
	return strings.Trim(strings.TrimSpace(name), "\"“”")
}

func normalizeAskName(name string) string {
	return strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		switch {
		case unicode.IsLetter(r) || unicode.IsNumber(r):
			return unicode.ToLower(r)
		case unicode.IsSpace(r) || r == ',' || r == '-':
			return ' '
		default:
			return -1
		}
	}, name)), " ")
}

func askOfficialDraft(name string) askGameChoice {
	draft := askGameChoice{Name: name}
	if last, first, ok := strings.Cut(name, ","); ok {
		draft.FirstName, draft.LastName = strings.TrimSpace(first), strings.TrimSpace(last)
	} else if parts := strings.Fields(name); len(parts) > 0 {
		draft.FirstName = parts[0]
		draft.LastName = strings.Join(parts[1:], " ")
	}
	return draft
}

// Levenshtein distance on Unicode code points, including adjacent transpositions.
func askNameDistance(a, b string) int {
	left, right := []rune(a), []rune(b)
	previous := make([]int, len(right)+1)
	for j := range previous {
		previous[j] = j
	}
	twoBack := make([]int, len(right)+1)
	row := make([]int, len(right)+1)
	for i, x := range left {
		row[0] = i + 1
		for j, y := range right {
			cost := 0
			if x != y {
				cost = 1
			}
			row[j+1] = min(row[j]+1, previous[j+1]+1, previous[j]+cost)
			if i > 0 && j > 0 && left[i-1] == y && right[j-1] == x {
				row[j+1] = min(row[j+1], twoBack[j-1]+1)
			}
		}
		twoBack, previous, row = previous, row, twoBack
	}
	return previous[len(right)]
}

func matchAskGameFilter(query askGameName, records []askGameChoice) askGameFilter {
	result := askGameFilter{askGameName: query, Create: askGameChoice{Name: query.Name}, Choices: []askGameChoice{}}
	if query.Kind == "official" {
		result.Create = askOfficialDraft(query.Name)
	}
	needle := normalizeAskName(query.Name)
	type candidate struct {
		choice   askGameChoice
		distance int
	}
	var near []candidate
	seen := make(map[string]bool)
	limit := min(3, max(1, len([]rune(needle))/6))
	for _, record := range records {
		if record.Name == "" || seen[record.Name] {
			continue
		}
		seen[record.Name] = true
		distance := askNameDistance(needle, normalizeAskName(record.Name))
		if query.Kind == "official" {
			reversed := normalizeAskName(record.LastName + " " + record.FirstName)
			distance = min(distance, askNameDistance(needle, reversed))
		}
		if distance == 0 {
			result.Choices = append(result.Choices, record)
		} else if distance <= limit {
			near = append(near, candidate{record, distance})
		}
	}
	result.Exact = len(result.Choices) == 1
	if len(result.Choices) == 0 {
		sort.Slice(near, func(i, j int) bool {
			if near[i].distance != near[j].distance {
				return near[i].distance < near[j].distance
			}
			return near[i].choice.Name < near[j].choice.Name
		})
		for _, match := range near[:min(5, len(near))] {
			result.Choices = append(result.Choices, match.choice)
		}
	} else {
		sort.Slice(result.Choices, func(i, j int) bool { return result.Choices[i].Name < result.Choices[j].Name })
	}
	return result
}

func lookupAskGameFilters(ctx context.Context, tenant string, queries []askGameName) ([]askGameFilter, error) {
	db := database.Client.Database(database.Database)
	filters := make([]askGameFilter, 0, len(queries))
	for _, query := range queries {
		collection := "sites"
		projection := bson.M{"_id": 0, "name": 1}
		if query.Kind == "official" {
			collection = "officials"
			projection = bson.M{"_id": 0, "firstName": 1, "lastName": 1}
		}
		cursor, err := db.Collection(collection).Find(ctx, bson.M{"tenantId": tenant}, options.Find().SetProjection(projection))
		if err != nil {
			return nil, err
		}
		var names []struct {
			Name      string `bson:"name"`
			FirstName string `bson:"firstName"`
			LastName  string `bson:"lastName"`
		}
		if err := cursor.All(ctx, &names); err != nil {
			return nil, err
		}
		records := make([]askGameChoice, 0, len(names))
		for _, name := range names {
			label := strings.TrimSpace(name.Name)
			if query.Kind == "official" {
				label = strings.TrimSpace(name.FirstName + " " + name.LastName)
			}
			records = append(records, askGameChoice{label, name.FirstName, name.LastName})
		}
		filters = append(filters, matchAskGameFilter(query, records))
	}
	return filters, nil
}
