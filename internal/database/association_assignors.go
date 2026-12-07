package database

import (
	"fmt"
	"strings"
)

type AssignorContact struct {
	Name  string `bson:"name" json:"name"`
	Phone string `bson:"phone" json:"phone"`
}

func assignorIndex(contacts []AssignorContact, name string) int {
	for i, entry := range contacts {
		if strings.EqualFold(strings.TrimSpace(entry.Name), name) {
			return i
		}
	}
	return -1
}

func NormalizeAssignorContacts(contacts []AssignorContact) ([]AssignorContact, error) {
	result := make([]AssignorContact, 0, len(contacts))
	for _, entry := range contacts {
		entry.Name = strings.TrimSpace(entry.Name)
		entry.Phone = strings.TrimSpace(entry.Phone)
		if entry.Name == "" || strings.EqualFold(entry.Name, "Unassigned") {
			return nil, fmt.Errorf("enter a valid assignor name")
		}
		if len(entry.Name) > 100 || len(entry.Phone) > 50 {
			return nil, fmt.Errorf("assignor name and phone must be at most 100 and 50 characters")
		}
		if assignorIndex(result, entry.Name) >= 0 {
			return nil, fmt.Errorf("assignor %q appears more than once", entry.Name)
		}
		result = append(result, entry)
	}
	return result, nil
}
