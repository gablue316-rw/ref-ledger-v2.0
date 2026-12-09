package database

import (
	"fmt"
	"net/mail"
	"strings"
)

type AssignorContact struct {
	Name  string  `bson:"name" json:"name"`
	Phone string  `bson:"phone" json:"phone"`
	Email *string `bson:"email,omitempty" json:"email,omitempty"`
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
		if entry.Email != nil {
			email := strings.TrimSpace(*entry.Email)
			entry.Email = &email
			if email != "" {
				address, err := mail.ParseAddress(email)
				if err != nil || address.Address != email || len(email) > 254 {
					return nil, fmt.Errorf("enter a valid email for assignor %q", entry.Name)
				}
			}
		}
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

// PreserveAssignorEmails keeps saved addresses when an older editor omits the
// email property. An explicitly empty address clears it.
func PreserveAssignorEmails(contacts, previous []AssignorContact) {
	for i := range contacts {
		if contacts[i].Email != nil {
			continue
		}
		if j := assignorIndex(previous, strings.TrimSpace(contacts[i].Name)); j >= 0 {
			contacts[i].Email = previous[j].Email
		}
	}
}
