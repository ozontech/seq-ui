package grpcutil

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/ozontech/seq-ui/internal/app/types"
)

func TestProcessError(t *testing.T) {
	tests := []struct {
		name     string
		err      error
		wantCode codes.Code
	}{
		{name: "unauthenticated", err: types.ErrUnauthenticated, wantCode: codes.Unauthenticated},
		{name: "invalid request", err: types.NewErrInvalidRequestField("resources"), wantCode: codes.InvalidArgument},
		{name: "not found", err: types.ErrNotFound, wantCode: codes.NotFound},
		{name: "permission denied", err: types.NewErrPermissionDenied("search"), wantCode: codes.PermissionDenied},
		{name: "internal", err: errors.New("internal"), wantCode: codes.Internal},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.wantCode, status.Code(ProcessError(tt.err)))
		})
	}
}

func TestProcessErrorPreservesGRPCStatus(t *testing.T) {
	want := status.Error(codes.ResourceExhausted, "rate limited")
	require.Equal(t, want, ProcessError(want))
}

func TestProcessErrorNil(t *testing.T) {
	require.NoError(t, ProcessError(nil))
}
