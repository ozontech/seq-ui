package grpc

import (
	"context"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/ozontech/seq-ui/internal/app/types"
	"github.com/ozontech/seq-ui/pkg/seqapi/v1"
)

func (a *API) GetAccessibleObjectsList(
	ctx context.Context,
	_ *seqapi.GetAccessibleObjectsListRequest,
) (*seqapi.GetAccessibleObjectsListResponse, error) {
	if _, err := types.GetUserKey(ctx); err != nil {
		return nil, status.Error(codes.Unauthenticated, err.Error())
	}

	policySvc := a.getPolicySvc()

	if !policySvc.Enabled() {
		// PDP authorization is disabled.
		return &seqapi.GetAccessibleObjectsListResponse{Enabled: false}, nil
	}

	objects, err := policySvc.List(ctx)
	if err != nil {
		// PDP failure must not leak any data.
		return nil, err
	}

	return &seqapi.GetAccessibleObjectsListResponse{
		Enabled: true,
		Objects: objects,
	}, nil
}
