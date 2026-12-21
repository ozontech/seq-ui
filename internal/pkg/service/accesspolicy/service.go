// Package accesspolicy enforces PDP-based access control for log queries,
// events and background results.
package accesspolicy

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/ozontech/seq-ui/internal/app/types"
	"github.com/ozontech/seq-ui/internal/pkg/client/pdp"
	pdpapi "github.com/ozontech/seq-ui/internal/pkg/client/pdp/pdpapi/v1"
	"github.com/ozontech/seq-ui/pkg/seqapi/v1"
)

// Service authorizes access to protected resources and events through the PDP.
// A nil client (or a nil service) means PDP authorization is disabled.
type Service struct {
	client        pdp.Client
	objectType    string
	resourceField string
}

func New(client pdp.Client, objectType, resourceField string) *Service {
	return &Service{
		client:        client,
		objectType:    objectType,
		resourceField: resourceField,
	}
}

// Enabled reports whether PDP authorization is active.
func (s *Service) Enabled() bool {
	return s != nil && s.client != nil
}

// List returns names of all objects of the configured type accessible to the user from the auth context.
func (s *Service) List(ctx context.Context) ([]string, error) {
	username, err := types.GetUserKey(ctx)
	if err != nil {
		return nil, err
	}

	resp, err := s.client.ListAccessibleObjects(ctx, username, s.objectType)
	if err != nil {
		return nil, fmt.Errorf("pdp list accessible objects: %w", err)
	}

	objects := make([]string, 0, len(resp.GetObjects()))
	for _, obj := range resp.GetObjects() {
		objects = append(objects, obj.GetName())
	}
	return objects, nil
}

// AuthorizeQuery checks access to the given resources and returns the user
// query combined with the enforced access policy, plus the normalized list
// of resources to save along with background results.
//
// Error contract:
//   - no username in context -> types.ErrUnauthenticated (401);
//   - empty resources after normalization -> types.ErrInvalidRequestField (400);
//   - access denied for any resource -> types.ErrPermissionDenied (403);
//   - PDP transport failure or malformed response -> any other error (5xx).
//
// When PDP authorization is disabled the query is returned unchanged.
func (s *Service) AuthorizeQuery(
	ctx context.Context,
	query string,
	resources []string,
) (string, []string, error) {
	if !s.Enabled() {
		return query, nil, nil
	}

	username, err := types.GetUserKey(ctx)
	if err != nil {
		return "", nil, err
	}

	checked := normalizeResources(resources)
	if len(checked) == 0 {
		return "", nil, types.NewErrInvalidRequestField(
			"resources must not be empty when pdp authorization is enabled",
		)
	}

	access, err := s.checkAccess(ctx, username, checked)
	if err != nil {
		return "", nil, err
	}

	effective := combineQuery(query, buildPolicyQuery(access, s.resourceField), isSeqQL(ctx))
	return effective, checked, nil
}

// AuthorizeEvent checks that the event belongs to one of the user's access
// scopes. Events without the configured resource field are rejected.
func (s *Service) AuthorizeEvent(ctx context.Context, event *seqapi.Event) error {
	if !s.Enabled() {
		return nil
	}

	username, err := types.GetUserKey(ctx)
	if err != nil {
		return err
	}

	resource := eventResourceValue(event, s.resourceField)
	if resource == "" {
		return types.NewErrPermissionDenied(fmt.Sprintf(
			"event has no %q resource field", s.resourceField,
		))
	}

	resp, err := s.client.CheckAccess(ctx, username, s.objectType, resource)
	if err != nil {
		return fmt.Errorf("pdp check access: %w", err)
	}
	if !resp.GetAllowed() {
		return types.NewErrPermissionDenied(fmt.Sprintf(
			"access to resource %q is denied", resource,
		))
	}

	access := []ResourceAccess{resourceAccessFromProto(resource, resp.GetScope())}
	if err := validateAccess(access); err != nil {
		return err
	}

	// An empty scope means the user is allowed to see the entire resource.
	if !eventMatchesScope(event, access[0].Predicates) {
		return types.NewErrPermissionDenied("event does not match the access scope")
	}
	return nil
}

// AuthorizeResources re-checks access to the resources saved with a background
// result (async searches, mass exports) for the current user. The result
// itself is not re-checked against the current access scope: it reflects the
// policy at the moment the request was created. Legacy records without saved
// resources are denied.
func (s *Service) AuthorizeResources(ctx context.Context, resources []string) error {
	if !s.Enabled() {
		return nil
	}

	username, err := types.GetUserKey(ctx)
	if err != nil {
		return err
	}

	checked := normalizeResources(resources)
	if len(checked) == 0 {
		return types.NewErrPermissionDenied(
			"legacy result without saved resources, start a new request",
		)
	}

	_, err = s.checkAccess(ctx, username, checked)
	return err
}

// checkAccess requests the PDP for every resource and returns the collected
// access scopes. Any denied resource rejects the whole request.
func (s *Service) checkAccess(
	ctx context.Context,
	username string,
	resources []string,
) ([]ResourceAccess, error) {
	access := make([]ResourceAccess, 0, len(resources))
	for _, resource := range resources {
		resp, err := s.client.CheckAccess(ctx, username, s.objectType, resource)
		if err != nil {
			return nil, fmt.Errorf("pdp check access: %w", err)
		}
		if !resp.GetAllowed() {
			return nil, types.NewErrPermissionDenied(fmt.Sprintf(
				"access to resource %q is denied", resource,
			))
		}
		access = append(access, resourceAccessFromProto(resource, resp.GetScope()))
	}

	if err := validateAccess(access); err != nil {
		return nil, err
	}

	return access, nil
}

// resourceAccessFromProto converts a PDP response scope into the service model.
func resourceAccessFromProto(resource string, scope *pdpapi.AccessScope) ResourceAccess {
	predicates := make([]Predicate, 0, len(scope.GetPredicates()))
	for _, p := range scope.GetPredicates() {
		conditions := make([]Condition, 0, len(p.GetConditions()))
		for _, c := range p.GetConditions() {
			conditions = append(conditions, Condition{Field: c.GetField(), Value: c.GetValue()})
		}
		predicates = append(predicates, Predicate{Conditions: conditions})
	}
	return ResourceAccess{Resource: resource, Predicates: predicates}
}

// validateAccess rejects malformed PDP answers: a predicate without
// conditions or a condition with an empty field cannot be represented as a
// query. An empty scope means unrestricted access to the resource.
func validateAccess(access []ResourceAccess) error {
	for _, ra := range access {
		for _, p := range ra.Predicates {
			if len(p.Conditions) == 0 {
				return fmt.Errorf("pdp returned empty predicate for resource %q", ra.Resource)
			}
			for _, c := range p.Conditions {
				if c.Field == "" {
					return fmt.Errorf("pdp returned condition with empty field for resource %q", ra.Resource)
				}
			}
		}
	}
	return nil
}

// normalizeResources drops empty names and duplicates preserving order.
func normalizeResources(resources []string) []string {
	seen := make(map[string]struct{}, len(resources))
	unique := make([]string, 0, len(resources))
	for _, r := range resources {
		if r == "" {
			continue
		}
		if _, ok := seen[r]; ok {
			continue
		}
		seen[r] = struct{}{}
		unique = append(unique, r)
	}
	return unique
}

// eventResourceValue extracts the resource field value from event data.
// The values of event.Data are JSON-encoded, so JSON strings are unquoted
// while raw values (numbers, booleans) are used as is.
func eventResourceValue(event *seqapi.Event, field string) string {
	if event == nil {
		return ""
	}
	raw, ok := event.Data[field]
	if !ok || raw == "" {
		return ""
	}
	var value string
	if err := json.Unmarshal([]byte(raw), &value); err == nil {
		return value
	}
	return strings.TrimSpace(raw)
}

// eventMatchesPredicate reports whether all predicate conditions are satisfied by the event data.
func eventMatchesPredicate(event *seqapi.Event, p Predicate) bool {
	for _, c := range p.Conditions {
		if eventResourceValue(event, c.Field) != c.Value {
			return false
		}
	}
	return true
}

// eventMatchesScope reports whether the event satisfies at least one of the OR-ed predicates.
func eventMatchesScope(event *seqapi.Event, predicates []Predicate) bool {
	if len(predicates) == 0 {
		return true
	}
	for _, p := range predicates {
		if eventMatchesPredicate(event, p) {
			return true
		}
	}
	return false
}
