package audit

import (
	"context"
	"time"

	"github.com/11DingKing/lushan-inbound-journey-hub/internal/domain"
)

func Event(ctx context.Context, actor domain.User, objectType, objectID, action, result string, now time.Time, metadata map[string]string) domain.AuditEvent {
	if metadata == nil {
		metadata = map[string]string{}
	}
	return domain.AuditEvent{
		ActorID:        actor.ID,
		OrganizationID: actor.Organization.ID,
		ObjectType:     objectType,
		ObjectID:       objectID,
		Action:         action,
		Result:         result,
		RequestID:      RequestID(ctx),
		Metadata:       cloneMetadata(metadata),
		CreatedAt:      now.UTC(),
	}
}

func SystemEvent(ctx context.Context, organizationID, objectType, objectID, action, result string, now time.Time, metadata map[string]string) domain.AuditEvent {
	return domain.AuditEvent{
		ActorID:        "system-worker",
		OrganizationID: organizationID,
		ObjectType:     objectType,
		ObjectID:       objectID,
		Action:         action,
		Result:         result,
		RequestID:      RequestID(ctx),
		Metadata:       cloneMetadata(metadata),
		CreatedAt:      now.UTC(),
	}
}

func cloneMetadata(input map[string]string) map[string]string {
	result := make(map[string]string, len(input))
	for key, value := range input {
		result[key] = value
	}
	return result
}
