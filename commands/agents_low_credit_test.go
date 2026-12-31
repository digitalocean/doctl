package commands

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitalocean/doctl/do"
	domocks "github.com/digitalocean/doctl/do/mocks"
	"github.com/digitalocean/godo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

const lowCreditNoticeTitle = "Paused because your credit balance is low"

// What harness-api streams for a low credit pause: the event schema has no
// value for it, so it goes out as "manual".
const sessionPausedManualData = `{"status":"paused","pause_reason":"manual","changed_fields":["status","pause_reason"]}`

func pausedSession(reason string) *do.HostedAgentSession {
	return &do.HostedAgentSession{HostedAgentSession: &godo.HostedAgentSession{
		SessionID:   "sess_x",
		Status:      godo.HostedAgentSessionStatusPaused,
		PauseReason: godo.HostedAgentSessionPauseReason(reason),
	}}
}

func TestIsLowCreditPauseReason(t *testing.T) {
	assert.True(t, isLowCreditPauseReason("low_credit_balance"))
	assert.True(t, isLowCreditPauseReason("LOW_CREDIT_BALANCE"))
	assert.True(t, isLowCreditPauseReason("low-credit-balance"))
	// "low_balance" is the old name for zero_balance, a different pause.
	assert.False(t, isLowCreditPauseReason("low_balance"))
	assert.False(t, isLowCreditPauseReason("zero_balance"))
	assert.False(t, isLowCreditPauseReason("manual"))
	assert.False(t, isLowCreditPauseReason(""))
	assert.False(t, isZeroBalancePauseReason("low_credit_balance"))
}

func TestRenderPauseNotice_lowCredit(t *testing.T) {
	var buf bytes.Buffer
	renderPauseNotice(&buf, pauseSubjectSession, "low_credit_balance")

	out := buf.String()
	assert.Contains(t, out, lowCreditNoticeTitle)
	assert.Contains(t, out, "Send any message to continue.")
	assert.Contains(t, out, prepayTopUpURL)
	assert.NotContains(t, out, "prepayment gate", "nothing is blocked at this point")
}

func TestFilterByPauseReason_lowCredit(t *testing.T) {
	sessions := []do.HostedAgentSession{
		*pausedSession("zero_balance"), *pausedSession("low_credit_balance"), *pausedSession("idle"),
	}
	got := filterByPauseReason(sessions, "low-credit-balance")
	require.Len(t, got, 1)
	assert.Equal(t, "low_credit_balance", string(got[0].PauseReason))
}

func TestLivePauseReason(t *testing.T) {
	tests := []struct {
		name     string
		streamed string
		session  *do.HostedAgentSession
		err      error
		lookup   bool
		want     string
	}{
		{"manual hides a low credit pause", "manual", pausedSession("low_credit_balance"), nil, true, "low_credit_balance"},
		{"a real manual pause stays manual", "manual", pausedSession("manual"), nil, true, "manual"},
		{"already resumed keeps the streamed reason", "manual", pausedSession(""), nil, true, "manual"},
		{"a failed read keeps the streamed reason", "manual", nil, errors.New("boom"), true, "manual"},
		{"idle needs no read", "idle", nil, nil, false, "idle"},
		{"zero balance needs no read", "zero_balance", nil, nil, false, "zero_balance"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := domocks.NewMockHostedAgentsService(gomock.NewController(t))
			if tt.lookup {
				svc.EXPECT().GetSession("sess_x").Return(tt.session, tt.err).Times(1)
			}
			assert.Equal(t, tt.want, livePauseReason(context.Background(), svc, "sess_x", tt.streamed))
		})
	}
}

func TestLivePauseReason_slowReadDoesNotStallTheNotice(t *testing.T) {
	orig := pauseReasonLookupTimeout
	pauseReasonLookupTimeout = 10 * time.Millisecond
	t.Cleanup(func() { pauseReasonLookupTimeout = orig })

	release := make(chan struct{})
	finished := make(chan struct{})
	svc := domocks.NewMockHostedAgentsService(gomock.NewController(t))
	svc.EXPECT().GetSession("sess_x").DoAndReturn(func(string) (*do.HostedAgentSession, error) {
		defer close(finished)
		<-release
		return pausedSession("low_credit_balance"), nil
	})

	assert.Equal(t, "manual", livePauseReason(context.Background(), svc, "sess_x", "manual"))
	close(release)
	<-finished
}

// The whole attach path: the stream says "manual", the user is told the truth.
func TestStreamWithReconnect_lowCreditPauseIsExplained(t *testing.T) {
	stubReconnectSleep(t)

	var mu sync.Mutex
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		calls++
		first := calls == 1
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		if first {
			_, _ = io.WriteString(w, sseFrame("evt-1",
				string(godo.HostedAgentEventKindSessionUpdated), sessionPausedManualData))
		}
		_, _ = io.WriteString(w, "data: {not-json\n\n")
	}))
	t.Cleanup(srv.Close)

	client, err := godo.New(nil, godo.SetBaseURL(srv.URL+"/"))
	require.NoError(t, err)
	svc := domocks.NewMockHostedAgentsService(gomock.NewController(t))
	svc.EXPECT().GetSession("sess_x").Return(pausedSession("low_credit_balance"), nil).Times(1)
	svc.EXPECT().StreamSession(gomock.Any(), "sess_x", gomock.Any()).
		DoAndReturn(func(_ context.Context, _ string, opt *godo.HostedAgentSessionStreamOptions) (*godo.HostedAgentSessionStream, error) {
			return openHostedAgentStream(t, client, opt), nil
		}).Times(maxAutoReconnectAttempts)

	var buf bytes.Buffer
	streamWithReconnect(context.Background(), svc, "sess_x", &buf, &pendingHITL{},
		&eventCursor{}, newThinkingState(&buf), nil)

	out := buf.String()
	assert.Equal(t, 1, strings.Count(out, lowCreditNoticeTitle))
	assert.Equal(t, 1, strings.Count(out, msgLowCreditStayingAttached))
	assert.Contains(t, out, msgLowCreditStoppedWatching)
	assert.NotContains(t, out, "manual")
	assert.NotContains(t, out, msgReconnectFailed)
}
