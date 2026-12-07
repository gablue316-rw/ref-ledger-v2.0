package database

import (
	"fmt"
	"strings"
)

type AssignorContact struct {
	Name  string `bson:"name" json:"name"`
	Phone string `bson:"phone" json:"phone"`
}

func (doc AssociationDoc) EffectiveAssignorContacts() []AssignorContact {
	if doc.AssignorContacts != nil {
		return doc.AssignorContacts
	}
	return AssignorContactsFromNames(doc.Assignors, doc.Contact, doc.Phone, nil)
}

// AssignorContactsFromNames supports legacy clients and retains existing phone
// numbers for names they keep. Only legacy documents inherit the contact phone.
func AssignorContactsFromNames(names, contact, phone string, existing []AssignorContact) []AssignorContact {
	contacts := make([]AssignorContact, 0)
	for part := range strings.SplitSeq(names, ",") {
		name := strings.TrimSpace(part)
		if name == "" || strings.EqualFold(name, "Unassigned") || assignorIndex(contacts, name) >= 0 {
			continue
		}
		entry := AssignorContact{Name: name}
		if i := assignorIndex(existing, name); i >= 0 {
			entry.Phone = existing[i].Phone
		} else if existing == nil && strings.EqualFold(name, strings.TrimSpace(contact)) {
			entry.Phone = strings.TrimSpace(phone)
		}
		contacts = append(contacts, entry)
	}
	return contacts
}

func assignorIndex(contacts []AssignorContact, name string) int {
	for i, entry := range contacts {
		if strings.EqualFold(strings.TrimSpace(entry.Name), name) {
			return i
		}
	}
	return -1
}

func AssignorContactNames(contacts []AssignorContact) string {
	names := make([]string, 0, len(contacts))
	for _, entry := range contacts {
		names = append(names, entry.Name)
	}
	return strings.Join(names, ", ")
}

func NormalizeAssignorContacts(contacts []AssignorContact) ([]AssignorContact, error) {
	result := make([]AssignorContact, 0, len(contacts))
	for _, entry := range contacts {
		entry.Name = strings.TrimSpace(entry.Name)
		entry.Phone = strings.TrimSpace(entry.Phone)
		if entry.Name == "" || strings.Contains(entry.Name, ",") || strings.EqualFold(entry.Name, "Unassigned") {
			return nil, fmt.Errorf("enter an assignor name without commas")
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

func (association *Association) prepareAssignors(previous []AssignorContact) error {
	entries := association.AssignorContacts
	if entries == nil {
		entries = AssignorContactsFromNames(association.Assignors, association.Contact, association.Phone, previous)
	}
	entries, err := NormalizeAssignorContacts(entries)
	if err != nil {
		return err
	}
	association.AssignorContacts = entries
	association.Assignors = AssignorContactNames(entries)
	return nil
}
