/*
Copyright 2026 The Doctl Authors All rights reserved.
Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at
    http://www.apache.org/licenses/LICENSE-2.0
Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package commands

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/digitalocean/doctl"
	"github.com/digitalocean/doctl/internal/ui"
)

// recordingWaiter returns a waiter that renders to buf so that the progress a
// user would see can be asserted on.
func recordingWaiter(buf *bytes.Buffer, timeout time.Duration) waiter {
	return waiter{
		env:      ui.Detect(nil, buf, ui.WithAnimation(false)),
		timeout:  timeout,
		interval: time.Millisecond,
	}
}

// paintWatcher records what an animated spinner writes and closes seen once
// the output contains want. The spinner paints from its own goroutine, so
// every access goes through mu.
type paintWatcher struct {
	mu   sync.Mutex
	buf  bytes.Buffer
	want string
	once sync.Once
	seen chan struct{}
}

func newPaintWatcher(want string) *paintWatcher {
	return &paintWatcher{want: want, seen: make(chan struct{})}
}

func (p *paintWatcher) Write(b []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	n, err := p.buf.Write(b)
	if strings.Contains(p.buf.String(), p.want) {
		p.once.Do(func() { close(p.seen) })
	}

	return n, err
}

func (p *paintWatcher) String() string {
	p.mu.Lock()
	defer p.mu.Unlock()

	return p.buf.String()
}

func TestWaitPollsUntilDone(t *testing.T) {
	var buf bytes.Buffer
	w := recordingWaiter(&buf, time.Minute)

	calls := 0
	err := w.wait(waitOp{
		Activity: "Creating database (abc)",
		Subject:  "database (abc) to become online",
		Success:  "Database (abc) is online",
	}, func() (bool, string, error) {
		calls++
		return calls == 3, "creating", nil
	})

	require.NoError(t, err)
	assert.Equal(t, 3, calls)
	assert.Contains(t, buf.String(), "Creating database (abc)")
	assert.Contains(t, buf.String(), "Database (abc) is online")
}

// TestWaitProgressStaysShort holds the progress line to the short form while
// leaving the long one to the messages that are read after the fact.
//
// The line a user watches is rewritten every tick and competes with the stage
// detail for the terminal's width, so it says what doctl is doing and no more.
// A timeout error is read once, out of context, often out of a CI log, so it
// spells out what was being waited for and what state it never reached.
func TestWaitProgressStaysShort(t *testing.T) {
	var buf bytes.Buffer
	w := recordingWaiter(&buf, 5*time.Millisecond)

	err := w.wait(waitOp{
		Activity: "Creating Droplet (web-01)",
		Subject:  "Droplet (web-01) to become active",
		Success:  "Droplet (web-01) is active",
	}, func() (bool, string, error) {
		return false, "", nil
	})

	require.Error(t, err)
	assert.Contains(t, buf.String(), "Creating Droplet (web-01)")
	assert.NotContains(t, buf.String(), "Waiting for Droplet (web-01) to become active")
	assert.Contains(t, err.Error(), "waiting for Droplet (web-01) to become active")
}

// TestWaitPollsImmediately guards the case that used to cost a full interval:
// an operation that has already finished should return at once.
func TestWaitPollsImmediately(t *testing.T) {
	var buf bytes.Buffer
	w := recordingWaiter(&buf, time.Minute)

	calls := 0
	start := time.Now()
	err := w.wait(waitOp{
		Activity: "Running action (1)",
		Subject:  "action (1) to complete",
		Success:  "Action (1) completed",
		Interval: time.Hour,
	}, func() (bool, string, error) {
		calls++
		return true, "", nil
	})

	require.NoError(t, err)
	assert.Equal(t, 1, calls)
	assert.Less(t, time.Since(start), time.Second)
}

func TestWaitReturnsPollError(t *testing.T) {
	var buf bytes.Buffer
	w := recordingWaiter(&buf, time.Minute)

	sentinel := errors.New("cluster entered status `errored`")
	err := w.wait(waitOp{
		Activity: "Creating cluster (abc)",
		Subject:  "cluster (abc) to start running",
		Success:  "Cluster (abc) is running",
	}, func() (bool, string, error) {
		return false, "", sentinel
	})

	assert.ErrorIs(t, err, sentinel)
	// The cause is left to the command's own Error line rather than restated
	// here, so the closing line says only what the wait was for.
	assert.Contains(t, buf.String(), "Failed while waiting for cluster (abc) to start running")
}

func TestWaitTimesOut(t *testing.T) {
	var buf bytes.Buffer
	w := recordingWaiter(&buf, 5*time.Millisecond)

	err := w.wait(waitOp{
		Activity: "Creating database (abc)",
		Subject:  "database (abc) to become online",
		Success:  "Database (abc) is online",
	}, func() (bool, string, error) {
		return false, "creating", nil
	})

	var timeout *waitTimeoutError
	require.ErrorAs(t, err, &timeout)

	// The message has to tell the user that the resource is unaffected and how
	// to wait longer, because otherwise a timeout reads like a failed create.
	assert.Contains(t, err.Error(), "timed out after 5ms waiting for database (abc) to become online")
	assert.Contains(t, err.Error(), "still running")
	assert.Contains(t, err.Error(), "--wait-timeout")
	assert.Contains(t, buf.String(), "Timed out waiting for database (abc) to become online")
}

func TestWaitShowsPollDetail(t *testing.T) {
	t.Run("a terminal carries the detail on its updating line", func(t *testing.T) {
		// The animated line is only repainted on the spinner's tick, so a wait
		// that ended after a fixed number of polls could finish before any
		// frame carried the detail. The poll reports done only once a frame
		// has, which keeps the test independent of the tick rate; a line that
		// never carries it runs into the timeout instead.
		buf := newPaintWatcher("2 of 7 steps complete")
		w := waiter{
			env:      ui.Detect(nil, buf, ui.WithAnimation(true)),
			timeout:  10 * time.Second,
			interval: time.Millisecond,
		}

		err := w.wait(waitOp{
			Activity: "Deploying app (abc)",
			Subject:  "app (abc) deployment to complete",
			Success:  "App (abc) deployment is complete",
		}, func() (bool, string, error) {
			select {
			case <-buf.seen:
				return true, "", nil
			default:
				return false, "2 of 7 steps complete", nil
			}
		})

		require.NoError(t, err)
		assert.Contains(t, buf.String(), "2 of 7 steps complete")
	})

	// Without the updating line, each stage has to be reported on its own
	// line: a wait that logged only its opening and closing lines would leave
	// a CI job with no way to tell a slow provision from a stuck one.
	t.Run("a plain stream gets a line per stage change", func(t *testing.T) {
		var buf bytes.Buffer
		w := recordingWaiter(&buf, time.Minute)

		calls := 0
		err := w.wait(waitOp{
			Activity: "Deploying app (abc)",
			Subject:  "app (abc) deployment to complete",
			Success:  "App (abc) deployment is complete",
		}, func() (bool, string, error) {
			calls++
			return calls == 3, fmt.Sprintf("%d of 7 steps complete", calls), nil
		})

		require.NoError(t, err)
		assert.Contains(t, buf.String(), "1 of 7 steps complete")
		assert.Contains(t, buf.String(), "2 of 7 steps complete")
	})
}

func TestWaitNeverWritesToOut(t *testing.T) {
	var out, errOut bytes.Buffer
	w := waiter{
		env:      ui.Detect(&out, &errOut, ui.WithAnimation(true)),
		timeout:  time.Minute,
		interval: time.Millisecond,
	}

	err := w.wait(waitOp{
		Activity: "Creating database (abc)",
		Subject:  "database (abc) to become online",
		Success:  "Database (abc) is online",
	}, func() (bool, string, error) {
		return true, "", nil
	})

	require.NoError(t, err)
	assert.Empty(t, out.String(), "progress must not contaminate piped data")
	assert.NotEmpty(t, errOut.String())
}

// TestWaitFlagDefaults pins the deadline each class of wait applies. The value
// reaches the waiter through the command's own --wait-timeout rather than
// through a default inside the waiter, which is what lets --help state the
// deadline the command will actually apply.
func TestWaitFlagDefaults(t *testing.T) {
	tests := []struct {
		name    string
		cmd     *Command
		sub     string
		timeout time.Duration
	}{
		{
			// A control plane coming up is bounded by provisioning, which is
			// measured in minutes.
			name:    "a resource status wait",
			cmd:     Databases(),
			sub:     "create",
			timeout: defaultWaitTimeout,
		},
		{
			// An image crossing regions is bounded by how much data has to
			// move, which can be hours.
			name:    "an image transfer",
			cmd:     ImageAction(),
			sub:     "transfer",
			timeout: defaultActionWaitTimeout,
		},
		{
			name:    "a disk snapshot",
			cmd:     DropletAction(),
			sub:     "snapshot",
			timeout: defaultActionWaitTimeout,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var sub *cobra.Command
			for _, c := range tt.cmd.Commands() {
				if c.Name() == tt.sub {
					sub = c
					break
				}
			}
			require.NotNil(t, sub, "%s should have a %s subcommand", tt.cmd.Name(), tt.sub)

			flag := sub.Flags().Lookup(doctl.ArgWaitTimeout)
			require.NotNil(t, flag)
			assert.Equal(t, tt.timeout.String(), flag.DefValue)
		})
	}
}

// TestEveryWaitIsBounded walks the whole command tree. A --wait without a
// --wait-timeout beside it is a wait the user has no way to extend, which is
// the pairing AddWaitFlags exists to enforce.
func TestEveryWaitIsBounded(t *testing.T) {
	var walk func(*cobra.Command)
	walk = func(cmd *cobra.Command) {
		if cmd.Flags().Lookup(doctl.ArgCommandWait) != nil {
			assert.NotNil(t, cmd.Flags().Lookup(doctl.ArgWaitTimeout),
				"%s offers --wait without --wait-timeout", cmd.CommandPath())
		}

		for _, sub := range cmd.Commands() {
			walk(sub)
		}
	}

	walk(DoitCmd.Command)
}

func TestNewWaiter(t *testing.T) {
	tests := []struct {
		name     string
		timeout  time.Duration
		expected time.Duration
	}{
		{
			name:     "an explicit timeout is honored",
			timeout:  90 * time.Second,
			expected: 90 * time.Second,
		},
		{
			name:     "an unset timeout falls back to the shared default",
			timeout:  0,
			expected: defaultWaitTimeout,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
				config.Doit.Set(config.NS, doctl.ArgWaitTimeout, tt.timeout)

				w, err := newWaiter(config)
				require.NoError(t, err)
				assert.Equal(t, tt.expected, w.timeout)
			})
		})
	}
}
