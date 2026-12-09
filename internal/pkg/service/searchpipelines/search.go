package searchpipelines

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/ozontech/seq-ui/pkg/seqapi/v1"
)

type searchCommand struct {
	query       string
	limit       int32
	order       seqapi.Order
	selection   string
	window      searchWindow
	filters     []searchFilter
	from        *searchSource
	carryFields []string
}

func prepareSearch(params map[string]string, window TimeRange, maxEnvLimit int32, inputs map[string]runInput) (*searchCommand, error) {
	search := &searchCommand{selection: "complete"}
	order := "desc"
	var bounds *searchWindowParams
	var filters []searchFilterParams
	var from *searchSourceParams
	if err := decodeParams(params, map[string]any{
		"query":        &search.query,
		"limit":        &search.limit,
		"order":        &order,
		"selection":    &search.selection,
		"time_range":   &bounds,
		"filters":      &filters,
		"from_step":    &from,
		"carry_fields": &search.carryFields,
	}, "query", "limit"); err != nil {
		return nil, err
	}
	switch {
	case strings.TrimSpace(search.query) == "":
		return nil, errors.New("query must contain text")
	case search.limit <= 0 || search.limit > maxEnvLimit:
		return nil, fmt.Errorf("limit must be between 1 and %d", maxEnvLimit)
	case search.selection != "complete" && search.selection != "top_n":
		return nil, errors.New("selection must be complete or top_n")
	case from == nil && len(search.carryFields) != 0:
		return nil, errors.New("carry_fields requires from_step")
	}
	switch order {
	case "asc":
		search.order = seqapi.Order_ORDER_ASC
	case "desc":
		search.order = seqapi.Order_ORDER_DESC
	default:
		return nil, errors.New("order must be asc or desc")
	}
	var err error
	if from != nil {
		search.from, err = from.prepare()
		if err != nil {
			return nil, err
		}
	}
	seen := make(map[string]bool, len(search.carryFields))
	for _, field := range search.carryFields {
		if !validField(field) || seen[field] {
			return nil, fmt.Errorf("invalid or duplicate carry field %q", field)
		}
		seen[field] = true
	}
	search.filters, err = prepareSearchFilters(filters, inputs)
	if err != nil {
		return nil, err
	}
	search.window, err = prepareSearchWindow(bounds, window, inputs)
	if err != nil {
		return nil, err
	}
	if search.selection == "top_n" && len(search.sources()) != 0 {
		return nil, errors.New("top_n cannot reference previous steps")
	}
	return search, nil
}

func (s *searchCommand) sources() []int {
	var refs []int
	if s.from != nil {
		refs = append(refs, s.from.Step)
	}
	for _, boundary := range []searchBoundary{s.window.from, s.window.to} {
		if boundary.field != nil {
			refs = append(refs, boundary.field.Step)
		}
	}
	return refs
}

func (s *searchCommand) execute(ctx context.Context, run *execution, summary *StepSummary) (Table, error) {
	summary.Search = &SearchSummary{}
	var source Table
	if s.from != nil {
		source = s.from.sourceTable(run, summary)
	}
	query, tuples, err := s.buildQuery(ctx, source)
	if err != nil {
		return Table{}, err
	}
	window, hasWindow, err := s.window.resolve(ctx, run.tables)
	if err != nil {
		return Table{}, err
	}
	if query == "" || !hasWindow {
		table, err := s.resultTable(ctx, nil, run.env.masker, source, nil)
		if err != nil {
			return Table{}, err
		}
		return table, errNoInputValues
	}
	req := &seqapi.SearchRequest{
		Query:     query,
		Limit:     s.limit,
		Order:     s.order,
		WithTotal: true,
		From:      timestamppb.New(window.From),
		To:        timestamppb.New(window.To),
	}
	summary.Search.Count, summary.Search.Attempts = 1, 1
	resp, err := run.env.client.Search(ctx, req)
	if err != nil {
		return Table{}, upstreamError(err)
	}
	if err := s.checkResponse(ctx, resp, run.env.envLimits.MaxSearchTotal, summary.Search); err != nil {
		return Table{}, err
	}
	return s.resultTable(ctx, resp.Events, run.env.masker, source, tuples)
}

func (s *searchCommand) checkResponse(ctx context.Context, resp *seqapi.SearchResponse, maxTotal int64, summary *SearchSummary) error {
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
	if resp.Total < 0 || returned != min(resp.Total, int64(s.limit)) {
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
	if s.selection == "complete" && resp.Total > int64(s.limit) {
		return limitExceeded("incomplete_search", "limit", int64(s.limit), resp.Total)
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
