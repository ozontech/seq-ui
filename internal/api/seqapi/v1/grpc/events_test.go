package grpc

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/ozontech/seq-ui/internal/api/seqapi/v1/common"
	"github.com/ozontech/seq-ui/internal/api/seqapi/v1/test"
	"github.com/ozontech/seq-ui/internal/app/config/v2"
	"github.com/ozontech/seq-ui/internal/app/types"
	"github.com/ozontech/seq-ui/internal/pkg/cache"
	mock_cache "github.com/ozontech/seq-ui/internal/pkg/cache/mock"
	mock_pdp "github.com/ozontech/seq-ui/internal/pkg/client/pdp/mock"
	pdpapi "github.com/ozontech/seq-ui/internal/pkg/client/pdp/pdpapi/v1"
	mock_seqdb "github.com/ozontech/seq-ui/internal/pkg/client/seqdb/mock"
	accesspolicy "github.com/ozontech/seq-ui/internal/pkg/service/accesspolicy"
	"github.com/ozontech/seq-ui/pkg/seqapi/v1"
)

func TestGetEvent(t *testing.T) {
	var (
		id1 = "test1"
		id2 = "test2"
		id3 = "test3"
		id4 = "test4"
	)
	event1 := test.MakeEvent(id1, 1, testTimestamp)
	event1json, _ := proto.Marshal(event1)
	event2 := test.MakeEvent(id2, 2, testTimestamp)
	event2json, _ := proto.Marshal(event2)
	event3 := &seqapi.Event{}
	event3json, _ := proto.Marshal(event3)
	cacheTTL := time.Minute

	tests := []struct {
		name string

		req  *seqapi.GetEventRequest
		resp *seqapi.GetEventResponse

		cacheArgs test.CacheMockArgs
		clientErr error
	}{
		{
			name: "ok_no_cached",
			req: &seqapi.GetEventRequest{
				Id: id1,
			},
			resp: &seqapi.GetEventResponse{
				Event: event1,
			},
			cacheArgs: test.CacheMockArgs{
				Key:   "seqapi_event_" + id1,
				Value: string(event1json),
				Err:   errSomethingWrong,
			},
		},
		{
			name: "ok_cached",
			req: &seqapi.GetEventRequest{
				Id: id2,
			},
			resp: &seqapi.GetEventResponse{
				Event: event2,
			},
			cacheArgs: test.CacheMockArgs{
				Key:   "seqapi_event_" + id2,
				Value: string(event2json),
			},
		},
		{
			name: "ok_empty",
			req: &seqapi.GetEventRequest{
				Id: id3,
			},
			resp: &seqapi.GetEventResponse{
				Event: event3,
			},
			cacheArgs: test.CacheMockArgs{
				Key:   "seqapi_event_" + id3,
				Value: string(event3json),
				Err:   errSomethingWrong,
			},
		},
		{
			name: "err_client",
			req: &seqapi.GetEventRequest{
				Id: id4,
			},
			cacheArgs: test.CacheMockArgs{
				Key: "seqapi_event_" + id4,
				Err: errSomethingWrong,
			},
			clientErr: errors.New("client error"),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			seqData := test.APITestData{
				Cfg: config.SeqAPI{
					Options: config.SeqAPIOptions{
						Caches: config.SeqAPICaches{
							Events: &config.HandlerCache{TTL: cacheTTL},
						},
					},
				},
			}
			ctrl := gomock.NewController(t)

			cacheMock := mock_cache.NewMockCache(ctrl)
			cacheMock.EXPECT().
				Get(gomock.Any(), tt.cacheArgs.Key).
				Return(tt.cacheArgs.Value, tt.cacheArgs.Err).
				Times(1)
			seqData.Mocks.Cache = cacheMock

			if tt.cacheArgs.Err != nil {
				seqDbMock := mock_seqdb.NewMockClient(ctrl)
				seqDbMock.EXPECT().
					GetEvent(gomock.Any(), proto.Clone(tt.req)).
					Return(proto.Clone(tt.resp), tt.clientErr).
					Times(1)
				seqData.Mocks.SeqDB = seqDbMock

				if tt.clientErr == nil {
					cacheMock.EXPECT().
						SetWithTTL(gomock.Any(), tt.cacheArgs.Key, tt.cacheArgs.Value, cacheTTL).
						Return(nil).
						Times(1)
				}
			}

			s := setupTestAPI(seqData)

			md := metadata.New(map[string]string{"env": "test"})
			ctx := metadata.NewIncomingContext(context.Background(), md)

			resp, err := s.GetEvent(ctx, tt.req)

			require.Equal(t, tt.clientErr, err)
			if tt.clientErr != nil {
				return
			}

			require.True(t, proto.Equal(tt.resp, resp))
		})
	}
}

func TestGetEventWithMasking(t *testing.T) {
	var (
		cacheTTL = time.Minute
		errCache = errors.New("test error")
	)

	type seqDBArgs struct {
		req  *seqapi.GetEventRequest
		resp *seqapi.GetEventResponse
	}

	tests := []struct {
		name string

		shouldMask bool
		isCached   bool

		maskingCfg *config.Masking
	}{
		{
			name:       "mask_noncached",
			shouldMask: true,
			isCached:   false,
			maskingCfg: &config.Masking{
				Masks: []config.Mask{
					{
						Re:          `(val1)`,
						Groups:      []int{0},
						Mode:        config.MaskModeReplace,
						ReplaceWord: `***`,
						FieldFilters: &config.FieldFilterSet{
							Condition: config.FieldFilterConditionAnd,
							Filters: []config.FieldFilter{
								{
									Field:  "field1",
									Mode:   "equal",
									Values: []string{"val1"},
								},
							},
						},
					},
				},
			},
		},
		{
			name:       "mask_from_cache",
			shouldMask: true,
			isCached:   true,
			maskingCfg: &config.Masking{
				Masks: []config.Mask{
					{
						Re:          `(val2)`,
						Groups:      []int{0},
						Mode:        config.MaskModeReplace,
						ReplaceWord: `***`,
						FieldFilters: &config.FieldFilterSet{
							Condition: config.FieldFilterConditionAnd,
							Filters: []config.FieldFilter{
								{
									Field:  "field2",
									Mode:   "equal",
									Values: []string{"val2"},
								},
							},
						},
					},
				},
			},
		},
		{
			name:       "do_not_mask_noncached_regex",
			shouldMask: false,
			isCached:   false,
			maskingCfg: &config.Masking{
				Masks: []config.Mask{
					{
						Re:          `(nomask)`,
						Groups:      []int{0},
						Mode:        config.MaskModeReplace,
						ReplaceWord: `***`,
						FieldFilters: &config.FieldFilterSet{
							Condition: config.FieldFilterConditionAnd,
							Filters: []config.FieldFilter{
								{
									Field:  "field3",
									Mode:   "equal",
									Values: []string{"val3"},
								},
							},
						},
					},
				},
			},
		},
		{
			name:       "do_not_mask_from_cache_regex",
			shouldMask: false,
			isCached:   true,
			maskingCfg: &config.Masking{
				Masks: []config.Mask{
					{
						Re:          `(nomask)`,
						Groups:      []int{0},
						Mode:        config.MaskModeReplace,
						ReplaceWord: `***`,
						FieldFilters: &config.FieldFilterSet{
							Condition: config.FieldFilterConditionAnd,
							Filters: []config.FieldFilter{
								{
									Field:  "field4",
									Mode:   "equal",
									Values: []string{"val4"},
								},
							},
						},
					},
				},
			},
		},
		{
			name:       "do_not_mask_noncached_field_filter",
			shouldMask: false,
			isCached:   true,
			maskingCfg: &config.Masking{
				Masks: []config.Mask{
					{
						Re:          `(val5)`,
						Groups:      []int{0},
						Mode:        config.MaskModeReplace,
						ReplaceWord: `***`,
						FieldFilters: &config.FieldFilterSet{
							Condition: config.FieldFilterConditionAnd,
							Filters: []config.FieldFilter{
								{
									Field:  "field5",
									Mode:   "equal",
									Values: []string{"val4"},
								},
							},
						},
					},
				},
			},
		},
		{
			name:       "do_not_mask_from_cache_field_filter",
			shouldMask: false,
			isCached:   true,
			maskingCfg: &config.Masking{
				Masks: []config.Mask{
					{
						Re:          `(val6)`,
						Groups:      []int{0},
						Mode:        config.MaskModeReplace,
						ReplaceWord: `***`,
						FieldFilters: &config.FieldFilterSet{
							Condition: config.FieldFilterConditionAnd,
							Filters: []config.FieldFilter{
								{
									Field:  "field6",
									Mode:   "equal",
									Values: []string{"val4"},
								},
							},
						},
					},
				},
			},
		},
	}

	type eventData struct {
		id        string
		event     *seqapi.Event
		eventJson []byte
		wantResp  *seqapi.GetEventResponse
	}

	formEventData := func(i int, shouldMask bool) eventData {
		num := i + 1
		id := fmt.Sprintf("test%d", num)
		eventField := fmt.Sprintf("field%d", num)
		eventVal := fmt.Sprintf("val%d", num)
		event := &seqapi.Event{
			Id: id,
			Data: map[string]string{
				eventField: eventVal,
			},
			Time: timestamppb.New(testTimestamp),
		}
		if shouldMask {
			event.Data[eventField] = "***"
		}
		eventJson, err := proto.Marshal(event)
		require.NoError(t, err)
		wantResp := &seqapi.GetEventResponse{Event: event}
		return eventData{
			id:        id,
			event:     event,
			eventJson: eventJson,
			wantResp:  wantResp,
		}
	}

	eventsData := make([]eventData, 0, len(tests))
	for i := range len(tests) {
		eventsData = append(eventsData, formEventData(i, tests[i].shouldMask))
	}

	for i, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			curEData := eventsData[i]
			curEID := curEData.id

			seqData := test.APITestData{
				Cfg: config.SeqAPI{
					Options: config.SeqAPIOptions{
						Caches: config.SeqAPICaches{
							Events: &config.HandlerCache{TTL: cacheTTL},
						},
						Masking: tt.maskingCfg,
					},
				},
			}

			ctrl := gomock.NewController(t)
			cacheMock := mock_cache.NewMockCache(ctrl)
			cacheArgs := test.CacheMockArgs{
				Key:   "seqapi_event_" + curEID,
				Value: string(curEData.eventJson),
			}
			if !tt.isCached {
				cacheArgs.Err = errCache
			}
			cacheMock.EXPECT().
				Get(gomock.Any(), cacheArgs.Key).
				Return(cacheArgs.Value, cacheArgs.Err).
				Times(1)
			seqData.Mocks.Cache = cacheMock

			if !tt.isCached {
				seqDBArgs := &seqDBArgs{
					req:  &seqapi.GetEventRequest{Id: curEData.id},
					resp: &seqapi.GetEventResponse{Event: curEData.event},
				}
				seqDbMock := mock_seqdb.NewMockClient(ctrl)
				seqDbMock.EXPECT().
					GetEvent(gomock.Any(), seqDBArgs.req).
					Return(seqDBArgs.resp, nil).
					Times(1)
				seqData.Mocks.SeqDB = seqDbMock

				cacheMock.EXPECT().
					SetWithTTL(gomock.Any(), cacheArgs.Key, cacheArgs.Value, cacheTTL).
					Return(nil).
					Times(1)
			}

			api := setupTestAPI(seqData)
			req := &seqapi.GetEventRequest{Id: curEID}

			resp, err := api.GetEvent(context.Background(), req)
			require.NoError(t, err)
			require.True(t, proto.Equal(curEData.wantResp, resp))
		})
	}
}

func TestGetEventWithPolicy(t *testing.T) {
	event := test.MakeEvent("policy-event", 1, testTimestamp)
	event.Data["database"] = `"db1"`
	eventJSON, _ := proto.Marshal(event)
	req := &seqapi.GetEventRequest{Id: event.Id}

	t.Run("cached event is denied", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		cacheMock := mock_cache.NewMockCache(ctrl)
		cacheMock.EXPECT().Get(gomock.Any(), "seqapi_event_"+event.Id).
			Return(string(eventJSON), nil).Times(1)

		pdpClient := mock_pdp.NewMockClient(ctrl)
		pdpClient.EXPECT().CheckAccess(gomock.Any(), "john", "database", "db1").
			Return(&pdpapi.CheckAccessResponse{Allowed: false}, nil).Times(1)

		s := setupTestAPI(test.APITestData{})
		s.paramsByEnv[""].policySvc = accesspolicy.New(pdpClient, "database", "database")
		configureEventCache(t, s, cacheMock)

		ctx := types.SetUserKey(context.Background(), "john")
		_, err := s.GetEvent(ctx, req)
		require.Error(t, err)
		require.Equal(t, codes.PermissionDenied, status.Code(err))
	})

	t.Run("denied event is not cached", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		cacheMock := mock_cache.NewMockCache(ctrl)
		cacheMock.EXPECT().Get(gomock.Any(), "seqapi_event_"+event.Id).
			Return("", cache.ErrNotFound).Times(1)

		seqDB := mock_seqdb.NewMockClient(ctrl)
		seqDB.EXPECT().GetEvent(gomock.Any(), proto.Clone(req)).
			Return(&seqapi.GetEventResponse{Event: event}, nil).Times(1)

		pdpClient := mock_pdp.NewMockClient(ctrl)
		pdpClient.EXPECT().CheckAccess(gomock.Any(), "john", "database", "db1").
			Return(&pdpapi.CheckAccessResponse{Allowed: false}, nil).Times(1)

		seqData := test.APITestData{}
		seqData.Mocks.SeqDB = seqDB
		s := setupTestAPI(seqData)
		s.paramsByEnv[""].policySvc = accesspolicy.New(pdpClient, "database", "database")
		configureEventCache(t, s, cacheMock)

		ctx := types.SetUserKey(context.Background(), "john")
		_, err := s.GetEvent(ctx, req)
		require.Error(t, err)
		require.Equal(t, codes.PermissionDenied, status.Code(err))
	})
}

func configureEventCache(t *testing.T, api *API, cacheMock *mock_cache.MockCache) {
	t.Helper()

	params := api.paramsByEnv[""]
	params.caches.Events = &common.HandlerCache{
		Cache:     cacheMock,
		KeyPrefix: "seqapi_event_",
		TTL:       time.Minute,
	}
	api.paramsByEnv[""] = params
}
