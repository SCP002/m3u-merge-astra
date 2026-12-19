package api

import (
	"bytes"
	"encoding/json/v2"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"m3u-merge-astra/astra"
	"m3u-merge-astra/astra/api/apitest"
	"m3u-merge-astra/cfg"
	"m3u-merge-astra/util/logger"
	"m3u-merge-astra/util/network"

	"github.com/google/go-cmp/cmp"
	"github.com/samber/lo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSetCategories(t *testing.T) {
	log := logger.New(logger.DebugLevel, os.Stderr)
	httpClient := network.NewHTTPClient(time.Second * 3)
	addr := apitest.NewServer(t).URL
	apiHandler := NewHandler(log, httpClient, addr, apitest.User, apitest.Password)

	// Set.
	idxCategoryMap := []lo.Entry[int, astra.Category]{
		{ // 0
			Key:   -1,
			Value: astra.Category{Name: "Category 1", Groups: []astra.Group{{Name: "Group 1"}, {Name: "Group 2"}}},
		},
		{ // 1
			Key:   -1,
			Value: astra.Category{Name: "Category 2", Groups: []astra.Group{{Name: "Group 3"}, {Name: "Group 4"}}},
		},
		{ // 2
			Key:   -1,
			Value: astra.Category{Name: "Category 3", Groups: []astra.Group{{Name: "Group 5"}, {Name: "Group 6"}}},
		},
		{ // 3
			Key:   -1,
			Value: astra.Category{Name: "Category 4", Groups: []astra.Group{{Name: "Group 7"}, {Name: "Group 8"}}},
		},
		{ // 4
			Key:   -1,
			Value: astra.Category{Name: "Category 5", Groups: []astra.Group{{Name: "Group 9"}, {Name: "Group 10"}}},
		},
		{ // 5
			Key:   1,
			Value: astra.Category{Name: "Category 2*", Groups: []astra.Group{{Name: "Group 3*"}, {Remove: true}}},
		},
		{ // 4
			Key:   -1,
			Value: astra.Category{Name: "Category 6", Groups: []astra.Group{{Name: "Group 11"}, {Name: "Group 12"}}},
		},
		{ // 6
			Key:   4,
			Value: astra.Category{Remove: true},
		},
		{ // 7
			Key:   3,
			Value: astra.Category{Remove: true},
		},
	}
	apiHandler.SetCategories(idxCategoryMap)

	// Check.
	config, err := apiHandler.FetchCfg()
	assert.NoError(t, err)
	expected := []astra.Category{
		{Name: "Category 1", Groups: []astra.Group{{Name: "Group 1"}, {Name: "Group 2"}}},
		{Name: "Category 2*", Groups: []astra.Group{{Name: "Group 3*"}, {Remove: true}}},
		{Name: "Category 3", Groups: []astra.Group{{Name: "Group 5"}, {Name: "Group 6"}}},
		{Name: "Category 6", Groups: []astra.Group{{Name: "Group 11"}, {Name: "Group 12"}}},
	}
	assert.Equal(t, expected, config.Categories)

	// Test log output.
	var out bytes.Buffer
	log = logger.New(logger.DebugLevel, &out)
	httpClient = network.NewHTTPClient(time.Second * 3)
	apiHandler = NewHandler(log, httpClient, addr, apitest.User, apitest.Password)
	idxCategoryMap = []lo.Entry[int, astra.Category]{
		{
			Key:   -1,
			Value: astra.Category{Name: "Category 0", Groups: []astra.Group{{Name: "Group 0"}, {Name: "Group 01"}}},
		},
	}
	apiHandler.SetCategories(idxCategoryMap)
	assert.Contains(t, out.String(), `Successfully set category: name "Category 0", `+
		`groups "[{Name:Group 0 Remove:false Unknown:null} {Name:Group 01 Remove:false Unknown:null}]", `+
		`remove "false"`)
	assert.NotContains(t, out.String(), "Failed")
}

func TestSetCategory(t *testing.T) {
	log := logger.New(logger.DebugLevel, os.Stderr)
	httpClient := network.NewHTTPClient(time.Second * 3)
	addr := apitest.NewServer(t).URL
	apiHandler := NewHandler(log, httpClient, addr, apitest.User, apitest.Password)

	// Set new category.
	err := apiHandler.SetCategory(-1, astra.Category{
		Name:   "Category 1",
		Groups: []astra.Group{{Name: "Group name 1"}, {Name: "Group name 2"}, {Name: "Group name 3"}},
	})
	assert.NoError(t, err)

	// Set new stream (test for crash when changing categories with existing streams).
	err = apiHandler.SetStream("0001", astra.Stream{
		ID:      "0001",
		Name:    "Name 1",
		Enabled: true,
		Type:    string(cfg.SPTS),
	}, 0)
	assert.NoError(t, err)

	modifiedCategory := astra.Category{
		Name: "Category modified",
		Groups: []astra.Group{
			{Name: "Group name 1", Remove: true},
			{Name: "Group modified"},
			{Name: "Group name 3", Remove: true},
		},
	}
	err = apiHandler.SetCategory(0, modifiedCategory)
	assert.NoError(t, err)

	astraCfg, err := apiHandler.FetchCfg()
	assert.NoError(t, err)
	assert.Equal(t, astraCfg.Categories, []astra.Category{modifiedCategory})
}

func TestSetStreams(t *testing.T) {
	log := logger.New(logger.DebugLevel, os.Stderr)
	httpClient := network.NewHTTPClient(time.Second * 3)
	addr := apitest.NewServer(t).URL
	apiHandler := NewHandler(log, httpClient, addr, apitest.User, apitest.Password)

	// Set.
	streams := []astra.Stream{
		{ID: "0001", Name: "Name 1", Type: string(cfg.SPTS)},
		{ID: "0002", Name: "Name 2", Type: string(cfg.SPTS)},
		{ID: "0003", Name: "Name 3", Type: string(cfg.SPTS)},
	}
	apiHandler.SetStreams(streams, 466563)

	// Check.
	config, err := apiHandler.FetchCfg()
	assert.NoError(t, err)
	assert.Equal(t, streams, config.Streams)
	assert.Exactly(t, 466563, config.GID)

	// Test log output.
	var out bytes.Buffer
	log = logger.New(logger.DebugLevel, &out)
	httpClient = network.NewHTTPClient(time.Second * 3)
	apiHandler = NewHandler(log, httpClient, addr, apitest.User, apitest.Password)
	streams = []astra.Stream{
		{ID: "0000", Name: "Name 0", Type: string(cfg.SPTS)},
	}
	apiHandler.SetStreams(streams, 0)
	assert.Contains(t, out.String(), `Successfully set stream: ID "0000", name "Name 0"`)
	assert.NotContains(t, out.String(), "Failed")
}

func TestSetStream(t *testing.T) {
	log := logger.New(logger.DebugLevel, os.Stderr)
	httpClient := network.NewHTTPClient(time.Second * 3)
	addr := apitest.NewServer(t).URL
	apiHandler := NewHandler(log, httpClient, addr, apitest.User, apitest.Password)

	// Set.
	streamName := "Stream 1"
	err := apiHandler.SetStream("0000", astra.Stream{
		Enabled: true,
		ID:      "0000",
		Inputs:  []string{"http://xxx/2", "http://xxx"},
		Groups:  map[string]string{"Category 1": "Group 1"},
		Name:    streamName,
		Type:    string(cfg.SPTS),
	}, 466561)
	assert.NoError(t, err)

	// Change.
	err = apiHandler.SetStream("0000", astra.Stream{
		Enabled: true,
		ID:      "0000",
		Inputs:  []string{"http://xxx"},
		Name:    streamName,
		Type:    string(cfg.SPTS),
	}, 0)
	assert.NoError(t, err)

	// Check.
	cfg, err := apiHandler.FetchCfg()
	assert.NoError(t, err)
	assert.True(t, lo.ContainsBy(cfg.Streams, func(s astra.Stream) bool {
		return s.ID == "0000" && s.Name == streamName && cmp.Equal(s.Inputs, []string{"http://xxx"})
	}))
	assert.Exactly(t, 466561, cfg.GID, "should not change if 0 is passed")
}

func TestFetchCfg(t *testing.T) {
	log := logger.New(logger.DebugLevel, os.Stderr)
	httpClient := network.NewHTTPClient(time.Second * 3)
	addr := apitest.NewServer(t).URL
	apiHandler := NewHandler(log, httpClient, addr, apitest.User, apitest.Password)
	err := apiHandler.SetStream("0001", astra.Stream{ID: "0001", Name: "Name 1", Type: string(cfg.SPTS)}, 0)
	require.NoError(t, err)

	astraCfg, err := apiHandler.FetchCfg()
	assert.NoError(t, err)
	assert.True(t, lo.ContainsBy(astraCfg.Streams, func(s astra.Stream) bool {
		return s.ID == "0001" && s.Name == "Name 1"
	}))

	// Wrong credentials.
	apiHandler = NewHandler(log, httpClient, addr, apitest.User, "wrong")
	_, err = apiHandler.FetchCfg()
	assert.ErrorContains(t, err, "API responded with status code 403")
}

func TestSetErrors(t *testing.T) {
	log := logger.New(logger.DebugLevel, os.Stderr)
	httpClient := network.NewHTTPClient(time.Second * 3)

	tests := []struct {
		name    string
		resp    string // "CMD" is replaced with requested command.
		wantErr string
	}{
		{name: "bad status", resp: `{"CMD": "er"}`, wantErr: "API responded with bad status (er)"},
		{name: "error", resp: `{"CMD": "ok", "error": "oops"}`, wantErr: "API responded with error (oops)"},
		{name: "invalid", resp: `not json`, wantErr: "Invalid API response"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var req struct {
					Cmd string `json:"cmd"`
				}
				_ = json.UnmarshalRead(r.Body, &req)
				_, _ = w.Write([]byte(strings.ReplaceAll(tt.resp, "CMD", req.Cmd)))
			}))
			defer srv.Close()
			apiHandler := NewHandler(log, httpClient, srv.URL, apitest.User, apitest.Password)

			err := apiHandler.SetStream("0001", astra.Stream{ID: "0001"}, 0)
			assert.ErrorContains(t, err, tt.wantErr)

			err = apiHandler.SetCategory(-1, astra.Category{Name: "Category 1"})
			assert.ErrorContains(t, err, tt.wantErr)
		})
	}
}

func TestRequestTimeout(t *testing.T) {
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case started <- struct{}{}:
		default:
		}
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	defer srv.Close()
	defer close(release)

	const timeout = time.Millisecond * 100
	log := logger.New(logger.FatalLevel, os.Stderr)
	httpClient := network.NewHTTPClient(timeout)
	apiHandler := NewHandler(log, httpClient, srv.URL, apitest.User, apitest.Password)

	start := time.Now()
	_, err := apiHandler.FetchCfg()

	require.Error(t, err)
	var netErr net.Error
	require.ErrorAs(t, err, &netErr)
	assert.True(t, netErr.Timeout())
	assert.Less(t, time.Since(start), time.Second*2)
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("API request did not reach the server")
	}
}
