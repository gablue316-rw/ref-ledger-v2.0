package database

import (
	"context"
	"encoding/json"
	"fmt"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
)

// An omitted field preserves memberships during an update. An explicit null
// or empty list clears them.
type OfficialAssociationInput []primitive.ObjectID

func (ids *OfficialAssociationInput) UnmarshalJSON(data []byte) error {
	var decoded []primitive.ObjectID
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	*ids = append(OfficialAssociationInput{}, decoded...)
	return nil
}

// ValidateOfficialAssociationIDs checks that all references belong to the
// account and normalizes an empty selection to BSON null.
func ValidateOfficialAssociationIDs(ctx context.Context, db *mongo.Database, tenantID string, ids []primitive.ObjectID) ([]primitive.ObjectID, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	unique := make([]primitive.ObjectID, 0, len(ids))
	seen := make(map[primitive.ObjectID]bool, len(ids))
	for _, id := range ids {
		if id.IsZero() {
			return nil, fmt.Errorf("invalid official association ID")
		}
		if !seen[id] {
			seen[id] = true
			unique = append(unique, id)
		}
	}
	count, err := db.Collection("associations").CountDocuments(ctx, bson.M{
		"tenantId": tenantID,
		"_id":      bson.M{"$in": unique},
	})
	if err != nil {
		return nil, fmt.Errorf("validate official associations: %w", err)
	}
	if count != int64(len(unique)) {
		return nil, fmt.Errorf("one or more official associations do not exist in this account")
	}
	return unique, nil
}
