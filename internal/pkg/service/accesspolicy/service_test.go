package accesspolicy

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/ozontech/seq-ui/internal/app/types"
	"github.com/ozontech/seq-ui/internal/pkg/client/pdp"
	mock_pdp "github.com/ozontech/seq-ui/internal/pkg/client/pdp/mock"
	pdpapi "github.com/ozontech/seq-ui/internal/pkg/client/pdp/pdpapi/v1"
	"github.com/ozontech/seq-ui/pkg/seqapi/v1"
)

func TestAuthorizeQuery_Disabled(t *testing.T) {
	svc := newService(nil)

	effective, resources, err := svc.AuthorizeQuery(testCtx(), "level:error", []string{"db1"})
	require.NoError(t, err)
	require.Equal(t, "level:error", effective)
	require.Nil(t, resources)
	require.False(t, svc.Enabled())
}

func TestAuthorizeQuery_Unauthenticated(t *testing.T) {
	ctrl := gomock.NewController(t)
	svc := newService(mock_pdp.NewMockClient(ctrl))

	_, _, err := svc.AuthorizeQuery(context.Background(), "level:error", []string{"db1"})
	require.ErrorIs(t, err, types.ErrUnauthenticated)
}

func TestAuthorizeQuery_EmptyResources(t *testing.T) {
	ctrl := gomock.NewController(t)
	svc := newService(mock_pdp.NewMockClient(ctrl))

	for _, resources := range [][]string{nil, {}, {""}} {
		_, _, err := svc.AuthorizeQuery(testCtx(), "level:error", resources)
		require.ErrorIs(t, err, types.ErrInvalidRequestField)
	}
}

func TestAuthorizeQuery_DeduplicateResources(t *testing.T) {
	ctrl := gomock.NewController(t)

	pdpClient := mock_pdp.NewMockClient(ctrl)
	pdpClient.EXPECT().
		CheckAccess(gomock.Any(), "user", "database", "db1").
		Times(1).
		Return(allowedResp(scope("level", "error")), nil)
	pdpClient.EXPECT().
		CheckAccess(gomock.Any(), "user", "database", "db2").
		Times(1).
		Return(allowedResp(scope("level", "info")), nil)

	svc := newService(pdpClient)

	_, resources, err := svc.AuthorizeQuery(
		testCtx(), "", []string{"db1", "", "db2", "db1"},
	)
	require.NoError(t, err)
	require.Equal(t, []string{"db1", "db2"}, resources)
}

func TestAuthorizeQuery_Denied(t *testing.T) {
	ctrl := gomock.NewController(t)

	pdpClient := mock_pdp.NewMockClient(ctrl)
	// the second resource must not be checked after denial.
	pdpClient.EXPECT().
		CheckAccess(gomock.Any(), "user", "database", "db1").
		Return(&pdpapi.CheckAccessResponse{Allowed: false, Reason: "no policy"}, nil)

	svc := newService(pdpClient)

	_, _, err := svc.AuthorizeQuery(testCtx(), "", []string{"db1", "db2"})
	require.ErrorIs(t, err, types.ErrPermissionDenied)
}

func TestAuthorizeQuery_PDPTargetError(t *testing.T) {
	ctrl := gomock.NewController(t)

	pdpClient := mock_pdp.NewMockClient(ctrl)
	pdpErr := status.Error(codes.Unavailable, "pdp is down")
	pdpClient.EXPECT().
		CheckAccess(gomock.Any(), "user", "database", "db1").
		Return(nil, pdpErr)

	svc := newService(pdpClient)

	_, _, err := svc.AuthorizeQuery(testCtx(), "", []string{"db1"})
	require.Error(t, err)
	require.NotErrorIs(t, err, types.ErrPermissionDenied)
	require.ErrorIs(t, err, pdpErr)
}

func TestAuthorizeQuery_InvalidScope(t *testing.T) {
	tests := []struct {
		name string
		resp *pdpapi.CheckAccessResponse
	}{
		{
			name: "predicate without conditions",
			resp: allowedResp(&pdpapi.AccessScope{Predicates: []*pdpapi.Predicate{{}}}),
		},
		{
			name: "condition with empty field",
			resp: allowedResp(&pdpapi.AccessScope{Predicates: []*pdpapi.Predicate{
				{Conditions: []*pdpapi.ScopeCondition{{Value: "error"}}},
			}}),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)

			pdpClient := mock_pdp.NewMockClient(ctrl)
			pdpClient.EXPECT().
				CheckAccess(gomock.Any(), "user", "database", "db1").
				Return(tt.resp, nil)

			svc := newService(pdpClient)

			_, _, err := svc.AuthorizeQuery(testCtx(), "", []string{"db1"})
			require.Error(t, err)
			require.False(t, errors.Is(err, types.ErrPermissionDenied))
			require.False(t, errors.Is(err, types.ErrInvalidRequestField))
		})
	}
}

func TestAuthorizeQuery_UnrestrictedScope(t *testing.T) {
	ctrl := gomock.NewController(t)
	pdpClient := mock_pdp.NewMockClient(ctrl)
	svc := newService(pdpClient)

	// Full access to db1 (no scope), scoped access to db2.
	pdpClient.EXPECT().
		CheckAccess(gomock.Any(), "user", "database", "db1").
		Times(3).
		Return(&pdpapi.CheckAccessResponse{Allowed: true}, nil)
	pdpClient.EXPECT().
		CheckAccess(gomock.Any(), "user", "database", "db2").
		Return(allowedResp(scope("level", "error")), nil)

	t.Run("only resource field condition", func(t *testing.T) {
		effective, _, err := svc.AuthorizeQuery(testCtx(), "", []string{"db1"})
		require.NoError(t, err)
		require.Equal(t, `"database":"db1"`, effective)
	})

	t.Run("user query combined with resource field condition", func(t *testing.T) {
		effective, _, err := svc.AuthorizeQuery(testCtx(), "message:some", []string{"db1"})
		require.NoError(t, err)
		require.Equal(t, `(message:some) and ("database":"db1")`, effective)
	})

	t.Run("mixed resources", func(t *testing.T) {
		effective, _, err := svc.AuthorizeQuery(testCtx(), "", []string{"db1", "db2"})
		require.NoError(t, err)
		require.Equal(t,
			`("database":"db1") or ("database":"db2" and "level":"error")`,
			effective,
		)
	})
}

func TestAuthorizeQuery_EffectiveQuery(t *testing.T) {
	ctrl := gomock.NewController(t)

	pdpClient := mock_pdp.NewMockClient(ctrl)
	pdpClient.EXPECT().
		CheckAccess(gomock.Any(), "user", "database", "db1").
		AnyTimes().
		Return(allowedResp(&pdpapi.AccessScope{Predicates: []*pdpapi.Predicate{
			{Conditions: []*pdpapi.ScopeCondition{{Field: "level", Value: "error"}}},
			{Conditions: []*pdpapi.ScopeCondition{{Field: "level", Value: "warning"}}},
		}}), nil)

	svc := newService(pdpClient)
	policy := `"database":"db1" and ("level":"error" or "level":"warning")`

	t.Run("empty user query", func(t *testing.T) {
		effective, resources, err := svc.AuthorizeQuery(testCtx(), "", []string{"db1"})
		require.NoError(t, err)
		require.Equal(t, policy, effective)
		require.Equal(t, []string{"db1"}, resources)
	})

	t.Run("legacy query", func(t *testing.T) {
		effective, _, err := svc.AuthorizeQuery(testCtx(), "service:api", []string{"db1"})
		require.NoError(t, err)
		require.Equal(t, `(service:api) and (`+policy+`)`, effective)
	})

	t.Run("seqql pipes preserved", func(t *testing.T) {
		effective, _, err := svc.AuthorizeQuery(
			seqQLCtx(testCtx()), "level:error | fields message", []string{"db1"},
		)
		require.NoError(t, err)
		require.Equal(t, `(level:error) and (`+policy+`) | fields message`, effective)
	})
}

func TestAuthorizeQuery_MultipleResources(t *testing.T) {
	ctrl := gomock.NewController(t)

	pdpClient := mock_pdp.NewMockClient(ctrl)
	pdpClient.EXPECT().
		CheckAccess(gomock.Any(), "user", "database", "db2").
		Return(allowedResp(scope("level", "info")), nil)
	pdpClient.EXPECT().
		CheckAccess(gomock.Any(), "user", "database", "db1").
		Return(allowedResp(scope("level", "error")), nil)

	svc := newService(pdpClient)

	effective, _, err := svc.AuthorizeQuery(testCtx(), "", []string{"db2", "db1"})
	require.NoError(t, err)
	require.Equal(t,
		`("database":"db2" and "level":"info") or ("database":"db1" and "level":"error")`,
		effective,
	)
}

func TestAuthorizeEvent(t *testing.T) {
	t.Run("disabled", func(t *testing.T) {
		svc := newService(nil)
		require.NoError(t, svc.AuthorizeEvent(testCtx(), &seqapi.Event{}))
	})

	t.Run("unauthenticated", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		svc := newService(mock_pdp.NewMockClient(ctrl))
		err := svc.AuthorizeEvent(context.Background(), &seqapi.Event{})
		require.ErrorIs(t, err, types.ErrUnauthenticated)
	})

	t.Run("no resource field", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		svc := newService(mock_pdp.NewMockClient(ctrl))
		err := svc.AuthorizeEvent(testCtx(), &seqapi.Event{
			Data: map[string]string{"level": `"error"`},
		})
		require.ErrorIs(t, err, types.ErrPermissionDenied)
	})

	t.Run("denied", func(t *testing.T) {
		ctrl := gomock.NewController(t)

		pdpClient := mock_pdp.NewMockClient(ctrl)
		pdpClient.EXPECT().
			CheckAccess(gomock.Any(), "user", "database", "db1").
			Return(&pdpapi.CheckAccessResponse{Allowed: false}, nil)

		svc := newService(pdpClient)
		err := svc.AuthorizeEvent(testCtx(), &seqapi.Event{
			Data: map[string]string{"database": `"db1"`},
		})
		require.ErrorIs(t, err, types.ErrPermissionDenied)
	})

	t.Run("event matches scope", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		pdpClient := mock_pdp.NewMockClient(ctrl)
		pdpClient.EXPECT().
			CheckAccess(gomock.Any(), "user", "database", "db1").
			Return(allowedResp(&pdpapi.AccessScope{Predicates: []*pdpapi.Predicate{
				{Conditions: []*pdpapi.ScopeCondition{
					{Field: "level", Value: "error"},
					{Field: "service", Value: "api"},
				}},
				{Conditions: []*pdpapi.ScopeCondition{
					{Field: "level", Value: "warning"},
				}},
			}}), nil)

		svc := newService(pdpClient)
		err := svc.AuthorizeEvent(testCtx(), &seqapi.Event{
			Data: map[string]string{
				"database": `"db1"`,
				"level":    `"warning"`,
			},
		})
		require.NoError(t, err)
	})

	t.Run("unrestricted scope matches any event", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		pdpClient := mock_pdp.NewMockClient(ctrl)
		svc := newService(pdpClient)

		pdpClient.EXPECT().
			CheckAccess(gomock.Any(), "user", "database", "db1").
			Return(&pdpapi.CheckAccessResponse{Allowed: true}, nil)

		err := svc.AuthorizeEvent(testCtx(), &seqapi.Event{
			Data: map[string]string{
				"database": `"db1"`,
				"level":    `"info"`,
			},
		})
		require.NoError(t, err)
	})

	t.Run("event does not match scope", func(t *testing.T) {
		ctrl := gomock.NewController(t)

		pdpClient := mock_pdp.NewMockClient(ctrl)
		pdpClient.EXPECT().
			CheckAccess(gomock.Any(), "user", "database", "db1").
			Return(allowedResp(scope("level", "error")), nil)

		svc := newService(pdpClient)
		err := svc.AuthorizeEvent(testCtx(), &seqapi.Event{
			Data: map[string]string{
				"database": `"db1"`,
				"level":    `"info"`,
			},
		})
		require.ErrorIs(t, err, types.ErrPermissionDenied)
	})

	t.Run("raw json value", func(t *testing.T) {
		ctrl := gomock.NewController(t)

		pdpClient := mock_pdp.NewMockClient(ctrl)
		pdpClient.EXPECT().
			CheckAccess(gomock.Any(), "user", "database", "42").
			Return(allowedResp(scope("database", "42")), nil)

		svc := newService(pdpClient)
		err := svc.AuthorizeEvent(testCtx(), &seqapi.Event{
			Data: map[string]string{
				"database": "42",
				"level":    "3",
			},
		})
		require.NoError(t, err)
	})
}

func TestAuthorizeResources(t *testing.T) {
	currentScope := scope("level", "error")

	t.Run("disabled", func(t *testing.T) {
		svc := newService(nil)
		require.NoError(t, svc.AuthorizeResources(testCtx(), nil))
	})

	t.Run("unauthenticated", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		svc := newService(mock_pdp.NewMockClient(ctrl))
		err := svc.AuthorizeResources(context.Background(), []string{"db1"})
		require.ErrorIs(t, err, types.ErrUnauthenticated)
	})

	t.Run("no saved resources is denied", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		svc := newService(mock_pdp.NewMockClient(ctrl))
		err := svc.AuthorizeResources(testCtx(), nil)
		require.ErrorIs(t, err, types.ErrPermissionDenied)
	})

	t.Run("valid resources", func(t *testing.T) {
		ctrl := gomock.NewController(t)

		pdpClient := mock_pdp.NewMockClient(ctrl)
		pdpClient.EXPECT().
			CheckAccess(gomock.Any(), "user", "database", "db1").
			Times(2).
			Return(allowedResp(currentScope), nil)

		svc := newService(pdpClient)

		_, _, err := svc.AuthorizeQuery(testCtx(), "", []string{"db1"})
		require.NoError(t, err)

		require.NoError(t, svc.AuthorizeResources(testCtx(), []string{"db1"}))
	})

	t.Run("now denied is denied", func(t *testing.T) {
		ctrl := gomock.NewController(t)

		pdpClient := mock_pdp.NewMockClient(ctrl)
		pdpClient.EXPECT().
			CheckAccess(gomock.Any(), "user", "database", "db1").
			Return(allowedResp(currentScope), nil)
		pdpClient.EXPECT().
			CheckAccess(gomock.Any(), "user", "database", "db1").
			Return(&pdpapi.CheckAccessResponse{Allowed: false}, nil)

		svc := newService(pdpClient)

		_, _, err := svc.AuthorizeQuery(testCtx(), "", []string{"db1"})
		require.NoError(t, err)

		err = svc.AuthorizeResources(testCtx(), []string{"db1"})
		require.ErrorIs(t, err, types.ErrPermissionDenied)
	})

	t.Run("pdp error", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		pdpClient := mock_pdp.NewMockClient(ctrl)
		svc := newService(pdpClient)

		pdpClient.EXPECT().
			CheckAccess(gomock.Any(), "user", "database", "db1").
			Return(allowedResp(currentScope), nil)

		_, _, err := svc.AuthorizeQuery(testCtx(), "", []string{"db1"})
		require.NoError(t, err)

		pdpErr := status.Error(codes.Unavailable, "pdp is down")
		pdpClient.EXPECT().
			CheckAccess(gomock.Any(), "user", "database", "db1").
			Return(nil, pdpErr)

		err = svc.AuthorizeResources(testCtx(), []string{"db1"})
		require.ErrorIs(t, err, pdpErr)
	})
}

func testCtx() context.Context {
	return types.SetUserKey(context.Background(), "user")
}

func seqQLCtx(ctx context.Context) context.Context {
	return context.WithValue(ctx, types.UseSeqQL{}, "1")
}

func scope(fieldValue ...string) *pdpapi.AccessScope {
	p := &pdpapi.Predicate{}
	for i := 0; i+1 < len(fieldValue); i += 2 {
		p.Conditions = append(p.Conditions, &pdpapi.ScopeCondition{Field: fieldValue[i], Value: fieldValue[i+1]})
	}
	return &pdpapi.AccessScope{Predicates: []*pdpapi.Predicate{p}}
}

func allowedResp(scope *pdpapi.AccessScope) *pdpapi.CheckAccessResponse {
	return &pdpapi.CheckAccessResponse{Allowed: true, Scope: scope}
}

func newService(client pdp.Client) *Service {
	return New(client, "database", "database")
}
