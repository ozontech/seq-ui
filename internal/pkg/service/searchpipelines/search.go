package searchpipelines

import (
	"context"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"strings"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/ozontech/seq-ui/pkg/seqapi/v1"
)

func (w TimeRange) validate() error {
	if timestamppb.New(w.From).CheckValid() != nil || timestamppb.New(w.To).CheckValid() != nil {
		return errors.New("time range must contain valid timestamps")
	}
	if w.To.Before(w.From) {
		return errors.New("time range ends before it starts")
	}
	return nil
}

type searchCommand struct {
	req       *seqapi.SearchRequest
	selection string
}

func prepareSearch(params map[string]string, window TimeRange, maxEnvLimit int32) (searchCommand, error) {
	req := &seqapi.SearchRequest{WithTotal: true}
	search := searchCommand{req: req, selection: "complete"}
	order := "desc"
	var explicitWindow *struct {
		From *time.Time `json:"from"`
		To   *time.Time `json:"to"`
	}
	var filters []jsontext.Value
	var carryFields []string
	if err := decodeParams(params, map[string]any{
		"query":        &req.Query,
		"limit":        &req.Limit,
		"order":        &order,
		"selection":    &search.selection,
		"time_range":   &explicitWindow,
		"filters":      &filters,
		"carry_fields": &carryFields,
	}); err != nil {
		return search, err
	}
	switch {
	case strings.TrimSpace(req.Query) == "":
		return search, errors.New("query must contain text")
	case req.Limit <= 0 || req.Limit > maxEnvLimit:
		return search, fmt.Errorf("limit must be between 1 and %d", maxEnvLimit)
	case search.selection != "complete" && search.selection != "top_n":
		return search, errors.New("selection must be complete or top_n")
	case len(filters) != 0 || len(carryFields) != 0:
		return search, errors.New("search with filters or carry_fields is not supported yet")
	}
	switch order {
	case "asc":
		req.Order = seqapi.Order_ORDER_ASC
	case "desc":
		req.Order = seqapi.Order_ORDER_DESC
	default:
		return search, errors.New("order must be asc or desc")
	}
	if explicitWindow != nil {
		if explicitWindow.From == nil || explicitWindow.To == nil {
			return search, errors.New("time_range requires both from and to")
		}
		window = TimeRange{From: *explicitWindow.From, To: *explicitWindow.To}
		if err := window.validate(); err != nil {
			return search, err
		}
	}
	req.From = timestamppb.New(window.From)
	req.To = timestamppb.New(window.To)
	return search, nil
}

func (s searchCommand) sources() []int {
	return nil
}

func (s searchCommand) execute(ctx context.Context, run *execution, summary *StepSummary) (Table, error) {
	summary.Search = &SearchSummary{Count: 1, Attempts: 1}
	resp, err := run.env.client.Search(ctx, s.req)
	if err != nil {
		return Table{}, upstreamError(err)
	}
	if err := s.checkResponse(ctx, resp, run.env.envLimits.MaxSearchTotal, summary.Search); err != nil {
		return Table{}, err
	}
	return tableFromEvents(ctx, resp.Events, run.env.masker)
}

func (s searchCommand) checkResponse(ctx context.Context, resp *seqapi.SearchResponse, maxTotal int64, summary *SearchSummary) error {
	if resp == nil {
		return &ExecutionError{Code: "upstream_error"}
	}
	if resp.PartialResponse || resp.Error.GetCode() == seqapi.ErrorCode_ERROR_CODE_PARTIAL_RESPONSE {
		return &ExecutionError{Code: "upstream_partial_response"}
	}
	if resp.Error != nil && resp.Error.Code != seqapi.ErrorCode_ERROR_CODE_NO {
		return &ExecutionError{Code: "upstream_error"}
	}
	returned := int64(len(resp.Events))
	if resp.Total < 0 || returned != min(resp.Total, int64(s.req.Limit)) {
		return &ExecutionError{Code: "upstream_error"}
	}
	ids := make(map[string]struct{}, len(resp.Events))
	for _, event := range resp.Events {
		if err := ctx.Err(); err != nil {
			return err
		}
		id := event.GetId()
		if id == "" {
			return &ExecutionError{Code: "invalid_runtime_input", Details: map[string]string{"reason": "invalid_value", "field": "__event.id"}}
		}
		if _, ok := ids[id]; ok {
			return &ExecutionError{Code: "upstream_error"}
		}
		ids[id] = struct{}{}
	}
	summary.Result = &SearchResultCounts{Total: resp.Total, Returned: returned, Omitted: resp.Total - returned}
	if resp.Total > maxTotal {
		return limitExceeded("budget_exceeded", "max_search_total_limit", maxTotal, resp.Total)
	}
	if s.selection == "complete" && resp.Total > int64(s.req.Limit) {
		return limitExceeded("incomplete_search", "limit", int64(s.req.Limit), resp.Total)
	}
	return nil
}

func upstreamError(err error) *ExecutionError {
	switch status.Code(err) {
	case codes.DeadlineExceeded:
		return &ExecutionError{Code: "upstream_timeout"}
	case codes.ResourceExhausted:
		return &ExecutionError{Code: "upstream_resource_exhausted"}
	case codes.Unavailable:
		return &ExecutionError{Code: "upstream_unavailable"}
	default:
		return &ExecutionError{Code: "upstream_error"}
	}
}
