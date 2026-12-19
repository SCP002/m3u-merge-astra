package analyzer

import (
	"context"
	"encoding/json/v2"
	"net/http"
	"net/url"
	"time"

	"m3u-merge-astra/util/logger"
	"m3u-merge-astra/util/loop"

	"github.com/cockroachdb/errors"
	"github.com/gorilla/websocket"
	"github.com/samber/lo"
)

// startReq represets start request to analyzer.
type startReq struct {
	Cmd     string `json:"cmd"`
	Address string `json:"address"`
}

// startResp represents response from analyzer start command.
//
// Pointers are to distinguish between undefined and zero value.
type startResp struct {
	OnAir   *bool    `json:"on_air"`
	Cmd     *string  `json:"cmd"`
	Total   *total   `json:"total"`
	Streams []stream `json:"streams"`
}

// total represents aggregated information about stream since previous response.
type total struct {
	BitrateLimit int  `json:"bitrate_limit"`
	CCErrors     int  `json:"cc_errors"`
	Scrambled    bool `json:"scrambled"`
	Packets      int  `json:"packets"`
	Bitrate      int  `json:"bitrate"`
	PCRErrors    int  `json:"pcr_errors"`
	SCErrors     int  `json:"sc_errors"`
	PESErrors    int  `json:"pes_errors"`
}

// stream respresents elementary stream (audio or video).
type stream struct {
	Descriptors []any  `json:"descriptors"`
	TypeID      int    `json:"type_id"`
	Pid         int    `json:"pid"`
	TypeName    string `json:"type_name"`
}

// Result represents check result containing averages of info such as bitrate and various errors.
type Result struct {
	Bitrate   int // Kbit/s
	CCErrors  int
	PCRErrors int
	PESErrors int
	Scrambled bool
	HasAudio  bool
	HasVideo  bool
}

// stopReq represets stop request to analyzer.
type stopReq struct {
	Cmd string `json:"cmd"`
}

// stopWriteTimeout limits how long sending the stop request may delay finishing a check.
const stopWriteTimeout = time.Second

// Analyzer represents astra analyzer client interface.
type Analyzer interface {
	Check(watchTime time.Duration, maxAttempts int, urlToCheck string) (Result, error)
}

// analyzer represents astra analyzer client.
type analyzer struct {
	url    string
	dialer *websocket.Dialer
	log    *logger.Logger
}

// New returns new configured astra analyzer client which connects to `address` in format of 'host:port' with
// `handshakeTimeout`.
func New(log *logger.Logger, address string, handshakeTimeout time.Duration) *analyzer {
	url := url.URL{Scheme: "ws", Host: address, Path: "/api/"}

	return &analyzer{
		url: url.String(),
		dialer: &websocket.Dialer{
			Proxy:            http.ProxyFromEnvironment,
			HandshakeTimeout: handshakeTimeout,
		},
		log: log,
	}
}

// Check returns check result of `urlToCheck` using astra analyzer.
//
// Returns when `watchTime` is up, up to `maxAttempts` times or earlier if average bitrate was > 0 during previous
// attempts.
//
// Does Not return error if `urlToCheck` is dead or invalid, rely on bitrate == 0.
func (a analyzer) Check(watchTime time.Duration, maxAttempts int, urlToCheck string) (Result, error) {
	return a.CheckContext(context.Background(), watchTime, maxAttempts, urlToCheck)
}

// CheckContext is like Check, but also stops when `ctx` is done.
//
// `ctx` bounds dialing and the whole check. `watchTime` bounds one observation attempt after the connection is
// established.
func (a analyzer) CheckContext(ctx context.Context, watchTime time.Duration, maxAttempts int,
	urlToCheck string,
) (Result, error) {
	// Make attempts.
	var result Result
	var err error
	loop.Times(maxAttempts, func(attempt int) bool {
		a.log.DebugFi("Analyzing", "url", urlToCheck, "attempt", attempt)
		result, err = a.check(ctx, watchTime, urlToCheck)
		if result.Bitrate > 0 || err != nil {
			return false // Stop trying.
		}
		return true
	})

	return result, err
}

// check performs a single analyzer check and returns when the watch time or `parentCtx` is done or the connection
// fails.
func (a analyzer) check(parentCtx context.Context, watchTime time.Duration, urlToCheck string) (Result, error) {
	// Dialing is bounded by the dialer's handshake timeout or `parentCtx`, but not by `watchTime`: watching starts
	// after the connection is established.
	conn, _, err := a.dialer.DialContext(parentCtx, a.url, nil)
	if err != nil {
		return Result{}, errors.Wrap(err, "Dial")
	}
	defer func() { _ = conn.Close() }()

	ctx, cancel := context.WithTimeout(parentCtx, watchTime)
	defer cancel()

	// Bound socket I/O by the check deadline. The read deadline is a fallback for a stuck reader;
	// normally the context branch below finishes the check first and closes the connection.
	if deadline, ok := ctx.Deadline(); ok {
		if err := conn.SetReadDeadline(deadline.Add(stopWriteTimeout)); err != nil {
			return Result{}, errors.Wrap(err, "Set read deadline")
		}
		if err := conn.SetWriteDeadline(deadline); err != nil {
			return Result{}, errors.Wrap(err, "Set write deadline")
		}
	}

	// Read responses until the connection fails or `check` returns.
	// `done` unblocks a pending response send, the buffer lets the final error send complete without a receiver.
	done := make(chan struct{})
	defer close(done)
	readErrCh := make(chan error, 1)
	readRespCh := make(chan startResp)

	go func() {
		for {
			_, respBytes, err := conn.ReadMessage()
			if err != nil {
				readErrCh <- errors.Wrap(err, "Read response")
				return
			}
			var resp startResp
			err = json.Unmarshal(respBytes, &resp)
			if err != nil {
				readErrCh <- errors.Wrap(err, "Decode response")
				return
			}
			select {
			case readRespCh <- resp:
			case <-done:
				return
			}
		}
	}()

	// Send start request.
	startReqBytes, err := json.Marshal(startReq{Cmd: "start", Address: urlToCheck})
	if err != nil {
		return Result{}, errors.Wrap(err, "Encode start request")
	}
	err = conn.WriteMessage(websocket.TextMessage, startReqBytes)
	if err != nil {
		return Result{}, errors.Wrap(err, "Send start request")
	}

	// Collect, calculate and return the result when context deadline exceeded.
	totalResponsesCount := 0
	var result Result
	finish := func() (Result, error) {
		// The observation deadline has already passed. Give the stop request a short, independent write
		// deadline so a peer which stopped reading cannot keep the check running indefinitely.
		if err := conn.SetWriteDeadline(time.Now().Add(stopWriteTimeout)); err != nil {
			return Result{}, errors.Wrap(err, "Set stop request write deadline")
		}
		stopReqBytes, err := json.Marshal(stopReq{Cmd: "stop"})
		if err != nil {
			return Result{}, errors.Wrap(err, "Encode stop request")
		}
		err = conn.WriteMessage(websocket.TextMessage, stopReqBytes)
		if err != nil {
			return Result{}, errors.Wrap(err, "Send stop request")
		}
		// Closing the connection unblocks the reader goroutine, which may still wait for a response.
		_ = conn.Close()
		// The watch timer is a normal completion. A canceled parent context is an aborted check.
		if err := parentCtx.Err(); err != nil {
			return Result{}, errors.Wrap(err, "Check canceled")
		}
		// Calculate averages and return the result.
		if totalResponsesCount != 0 {
			result.Bitrate = result.Bitrate / totalResponsesCount
			result.CCErrors = result.CCErrors / totalResponsesCount
			result.PCRErrors = result.PCRErrors / totalResponsesCount
			result.PESErrors = result.PESErrors / totalResponsesCount
		}
		return result, nil
	}

	for {
		select {
		case err := <-readErrCh:
			if ctx.Err() != nil {
				return finish()
			}
			// Return on error.
			return Result{}, err
		case resp := <-readRespCh:
			// Collect results.
			if resp.Total != nil {
				totalResponsesCount++
				result.Scrambled = resp.Total.Scrambled
				// Build sums to calculate averages later.
				result.Bitrate += resp.Total.Bitrate
				result.CCErrors += resp.Total.CCErrors
				result.PCRErrors += resp.Total.PCRErrors
				result.PESErrors += resp.Total.PESErrors
			}
			if resp.Streams != nil {
				if !result.HasAudio {
					result.HasAudio = lo.ContainsBy(resp.Streams, func(s stream) bool {
						return s.TypeName == "AUDIO"
					})
				}
				if !result.HasVideo {
					result.HasVideo = lo.ContainsBy(resp.Streams, func(s stream) bool {
						return s.TypeName == "VIDEO"
					})
				}
			}
		case <-ctx.Done():
			return finish()
		}
	}
}
