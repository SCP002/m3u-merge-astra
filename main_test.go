package main

import (
	"bytes"
	"m3u-merge-astra/astra"
	"m3u-merge-astra/astra/api"
	"m3u-merge-astra/astra/api/apitest"
	"m3u-merge-astra/cfg"
	"m3u-merge-astra/cli"
	"m3u-merge-astra/util/logger"
	"m3u-merge-astra/util/network"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/samber/lo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRun(t *testing.T) {
	log := logger.New(logger.DebugLevel, os.Stderr)

	// Create program config file.
	programCfgPath := filepath.Join(t.TempDir(), "m3u-merge-astra-main-test.yaml")
	_, _, err := cfg.Init(log, programCfgPath)
	assert.NoError(t, err)

	// Sort inputs by weight, to get inputs of existing stream reordered.
	cfgBytes, err := os.ReadFile(programCfgPath)
	assert.NoError(t, err)
	cfgBytes = bytes.Replace(cfgBytes, []byte("  input_weight_to_type_map: []\n"),
		[]byte("  input_weight_to_type_map:\n    - by: 'fast'\n      weight: 1\n"), 1)
	err = os.WriteFile(programCfgPath, cfgBytes, 0644)
	assert.NoError(t, err)

	// Create M3U file.
	m3uPath := filepath.Join(t.TempDir(), "m3u-merge-astra-main-test.m3u")
	m3uBytes := []byte(`#EXTM3U
	#EXTINF:-1 group-title="Group 1",Channel 1
	http://url/1/new
	#EXTINF:-1 group-title="Group 3",Channel 3
	http://url/3
	#EXTINF:-1 group-title="Group 4",Channel 4
	http://url/4`)
	err = os.WriteFile(m3uPath, m3uBytes, 0644)
	assert.NoError(t, err)

	apiHttpClient := network.NewHTTPClient(time.Second * 10)
	astraAddr := apitest.NewServer(t).URL
	apiHandler := api.NewHandler(log, apiHttpClient, astraAddr, apitest.User, apitest.Password)

	// Add streams.
	apiHandler.SetStreams([]astra.Stream{
		{
			ID:      "0001",
			Name:    "Channel 1",
			Type:    string(cfg.SPTS),
			Enabled: true,
			Inputs:  []string{"http://url/1"},
			Groups:  map[string]string{"Category 1": "Group 1"},
		},
		{
			ID:      "0002",
			Name:    "Channel 2",
			Type:    string(cfg.SPTS),
			Enabled: true,
			Inputs:  []string{"http://url/2"},
			Groups:  map[string]string{"Category 1": "Group 2"},
		},
		{
			ID:      "0003",
			Name:    "Channel 5",
			Type:    string(cfg.SPTS),
			Enabled: true,
			Groups:  map[string]string{"Category 1": "Group 1"},
		},
		{
			ID:      "0004",
			Name:    "Channel 6",
			Type:    string(cfg.SPTS),
			Enabled: true,
			Inputs:  []string{"http://url/6/slow", "http://url/6/fast"},
			Groups:  map[string]string{"Category 1": "Group 1"},
		},
	}, 0)

	flags := cli.Flags{
		Noninteractive: true,
		ProgramCfgPath: programCfgPath,
		M3UPath:        m3uPath,
		AstraAddr:      astraAddr,
		AstraUser:      apitest.User,
		AstraPwd:       apitest.Password,
	}

	// Run program.
	assert.NoError(t, run(log, flags))

	// Read modified astra config.
	astraCfg, err := apiHandler.FetchCfg()
	assert.NoError(t, err)

	// Check modified astra config.
	expectedCategories := []astra.Category{
		{Name: "Category 1", Groups: []astra.Group{{Name: "Group 1"}, {Name: "Group 2"}}},
	}
	assert.Exactly(t, expectedCategories, astraCfg.Categories)

	// Fake astra API moves updated streams to the end, so find them by ID.
	streams := lo.KeyBy(astraCfg.Streams, func(s astra.Stream) string {
		return s.ID
	})
	assert.ElementsMatch(t, []string{"0001", "0002", "0003", "0004", "a001", "a002"}, lo.Keys(streams))
	assert.Exactly(t, "Channel 1", streams["0001"].Name)
	assert.Exactly(t, []string{"http://url/1/new", "http://url/1"}, streams["0001"].Inputs,
		"should send new input of existing stream")
	assert.Exactly(t, "Channel 2", streams["0002"].Name)
	assert.Exactly(t, []string{"http://url/2"}, streams["0002"].Inputs)
	assert.Exactly(t, "_DISABLED: Channel 5", streams["0003"].Name, "should send disabling of existing stream")
	assert.False(t, streams["0003"].Enabled, "should send disabling of existing stream")
	assert.Exactly(t, []string{"http://url/6/fast", "http://url/6/slow"}, streams["0004"].Inputs,
		"should send sorted inputs of existing stream")
	assert.Exactly(t, "_ADDED: Channel 3", streams["a001"].Name)
	assert.Exactly(t, "_ADDED: Channel 4", streams["a002"].Name)
	assert.Exactly(t, 466562, astraCfg.GID)

	// Run program again on the modified astra config.
	assert.NoError(t, run(log, flags))

	astraCfg2, err := apiHandler.FetchCfg()
	assert.NoError(t, err)
	assert.Exactly(t, astraCfg, astraCfg2, "should not change anything on the second run")

	// Run program again with new input of a channel added as new stream.
	m3uBytes = append(m3uBytes, []byte(`
	#EXTINF:-1 group-title="Group 3",Channel 3
	http://url/3/new`)...)
	err = os.WriteFile(m3uPath, m3uBytes, 0644)
	assert.NoError(t, err)
	assert.NoError(t, run(log, flags))

	astraCfg3, err := apiHandler.FetchCfg()
	assert.NoError(t, err)
	streams = lo.KeyBy(astraCfg3.Streams, func(s astra.Stream) string {
		return s.ID
	})
	assert.ElementsMatch(t, []string{"0001", "0002", "0003", "0004", "a001", "a002"}, lo.Keys(streams),
		"should find stream with name prefix by channel name instead of adding a new one")
	assert.Exactly(t, "_ADDED: Channel 3", streams["a001"].Name)
	assert.Exactly(t, []string{"http://url/3/new", "http://url/3"}, streams["a001"].Inputs,
		"should add new input to stream with name prefix")
}

func TestRunEnableDisableInputsByRx(t *testing.T) {
	log := logger.New(logger.DebugLevel, os.Stderr)

	// Create program config file with inputs to enable and disable.
	programCfgPath := filepath.Join(t.TempDir(), "m3u-merge-astra-main-test.yaml")
	_, _, err := cfg.Init(log, programCfgPath)
	assert.NoError(t, err)

	cfgBytes, err := os.ReadFile(programCfgPath)
	assert.NoError(t, err)
	cfgBytes = bytes.Replace(cfgBytes, []byte("  enable_stream_inputs_by_rx_list: []\n"),
		[]byte("  enable_stream_inputs_by_rx_list:\n    - 'restored'\n"), 1)
	cfgBytes = bytes.Replace(cfgBytes, []byte("  disable_stream_inputs_by_rx_list: []\n"),
		[]byte("  disable_stream_inputs_by_rx_list:\n    - 'broken'\n"), 1)
	err = os.WriteFile(programCfgPath, cfgBytes, 0644)
	assert.NoError(t, err)

	// Create M3U file with input to disable.
	m3uPath := filepath.Join(t.TempDir(), "m3u-merge-astra-main-test.m3u")
	err = os.WriteFile(m3uPath, []byte("#EXTM3U\n#EXTINF:-1,Channel 1\nhttp://url/1/broken\n"), 0644)
	assert.NoError(t, err)

	apiHttpClient := network.NewHTTPClient(time.Second * 10)
	astraAddr := apitest.NewServer(t).URL
	apiHandler := api.NewHandler(log, apiHttpClient, astraAddr, apitest.User, apitest.Password)

	// Add stream with input to enable.
	apiHandler.SetStreams([]astra.Stream{{
		ID:             "0001",
		Name:           "Channel 1",
		Type:           string(cfg.SPTS),
		Enabled:        true,
		Inputs:         []string{"http://url/1"},
		DisabledInputs: []string{"http://url/1/restored"},
		Groups:         map[string]string{"Category 1": "Group 1"},
	}}, 0)

	flags := cli.Flags{
		Noninteractive: true,
		ProgramCfgPath: programCfgPath,
		M3UPath:        m3uPath,
		AstraAddr:      astraAddr,
		AstraUser:      apitest.User,
		AstraPwd:       apitest.Password,
	}
	assert.NoError(t, run(log, flags))

	astraCfg, err := apiHandler.FetchCfg()
	assert.NoError(t, err)
	assert.Len(t, astraCfg.Streams, 1)
	assert.Exactly(t, []string{"http://url/1", "http://url/1/restored"}, astraCfg.Streams[0].Inputs,
		"should enable input and disable new input of M3U channel")
	assert.Exactly(t, []string{"http://url/1/broken"}, astraCfg.Streams[0].DisabledInputs)

	// Run program again, M3U channel still has input to disable.
	assert.NoError(t, run(log, flags))

	astraCfg2, err := apiHandler.FetchCfg()
	assert.NoError(t, err)
	assert.Exactly(t, astraCfg, astraCfg2, "should not change anything on the second run")
}

func TestRunDisableDeadInputs(t *testing.T) {
	log := logger.New(logger.DebugLevel, os.Stderr)

	// Create program config file which disables dead inputs.
	programCfgPath := filepath.Join(t.TempDir(), "m3u-merge-astra-main-test.yaml")
	_, _, err := cfg.Init(log, programCfgPath)
	assert.NoError(t, err)

	cfgBytes, err := os.ReadFile(programCfgPath)
	assert.NoError(t, err)
	cfgBytes = bytes.Replace(cfgBytes, []byte("  disable_dead_inputs: false\n"),
		[]byte("  disable_dead_inputs: true\n"), 1)
	err = os.WriteFile(programCfgPath, cfgBytes, 0644)
	assert.NoError(t, err)

	// Reserve a free port and release it, so connections to it get refused.
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	deadURL := "http://" + listener.Addr().String() + "/dead"
	_ = listener.Close()

	// Create M3U file with dead input of existing stream.
	m3uPath := filepath.Join(t.TempDir(), "m3u-merge-astra-main-test.m3u")
	err = os.WriteFile(m3uPath, []byte("#EXTM3U\n#EXTINF:-1,Channel 1\n"+deadURL+"\n"), 0644)
	assert.NoError(t, err)

	apiHttpClient := network.NewHTTPClient(time.Second * 10)
	astraAddr := apitest.NewServer(t).URL
	apiHandler := api.NewHandler(log, apiHttpClient, astraAddr, apitest.User, apitest.Password)

	apiHandler.SetStreams([]astra.Stream{{
		ID:      "0001",
		Name:    "Channel 1",
		Type:    string(cfg.SPTS),
		Enabled: true,
		Inputs:  []string{deadURL},
		Groups:  map[string]string{"Category 1": "Group 1"},
	}}, 0)

	flags := cli.Flags{
		Noninteractive: true,
		ProgramCfgPath: programCfgPath,
		M3UPath:        m3uPath,
		AstraAddr:      astraAddr,
		AstraUser:      apitest.User,
		AstraPwd:       apitest.Password,
	}
	assert.NoError(t, run(log, flags))

	astraCfg, err := apiHandler.FetchCfg()
	assert.NoError(t, err)
	assert.Len(t, astraCfg.Streams, 1)
	assert.Empty(t, astraCfg.Streams[0].Inputs)
	assert.Exactly(t, []string{deadURL}, astraCfg.Streams[0].DisabledInputs, "should disable dead input")

	// Run program again, M3U channel still has the dead input.
	assert.NoError(t, run(log, flags))

	astraCfg2, err := apiHandler.FetchCfg()
	assert.NoError(t, err)
	assert.Exactly(t, astraCfg, astraCfg2, "should not add disabled input again and disable it twice")
}

func TestRunM3UTimeout(t *testing.T) {
	log := logger.New(logger.FatalLevel, os.Stderr)

	programCfgPath := filepath.Join(t.TempDir(), "m3u-merge-astra-main-test.yaml")
	_, _, err := cfg.Init(log, programCfgPath)
	require.NoError(t, err)

	cfgBytes, err := os.ReadFile(programCfgPath)
	require.NoError(t, err)
	const oldTimeout = "\n  resp_timeout: 10s\n"
	const newTimeout = "\n  resp_timeout: 100ms\n"
	require.Contains(t, string(cfgBytes), oldTimeout)
	cfgBytes = bytes.Replace(cfgBytes, []byte(oldTimeout), []byte(newTimeout), 1)
	require.NoError(t, os.WriteFile(programCfgPath, cfgBytes, 0644))

	started := make(chan struct{}, 1)
	release := make(chan struct{})
	m3uSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case started <- struct{}{}:
		default:
		}
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	defer m3uSrv.Close()
	defer close(release)

	astraSrv := apitest.NewServer(t)
	flags := cli.Flags{
		Noninteractive: true,
		ProgramCfgPath: programCfgPath,
		M3UPath:        m3uSrv.URL,
		AstraAddr:      astraSrv.URL,
		AstraUser:      apitest.User,
		AstraPwd:       apitest.Password,
	}

	start := time.Now()
	err = run(log, flags)

	require.Error(t, err)
	assert.Less(t, time.Since(start), time.Second*2)
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("M3U request did not reach the server")
	}
}
