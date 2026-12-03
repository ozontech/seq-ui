// Package pdp provides a client for the external Policy Decision Point
// (AccessPolicyService served by logging-platform-bridge).
package pdp

import (
	"context"

	"github.com/ozontech/seq-ui/internal/pkg/client/pdp/pdpapi/v1"
)

// Client sends access decisions requests to the PDP.
type Client interface {
	// CheckAccess returns the PDP decision for the given object.
	CheckAccess(ctx context.Context, username, objectType, objectName string) (*pdpapi.CheckAccessResponse, error)

	// ListAccessibleObjects returns all objects of the given type accessible to the user.
	ListAccessibleObjects(ctx context.Context, username, objectType string) (*pdpapi.ListAccessibleObjectsResponse, error)
}
