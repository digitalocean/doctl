package commands

import (
	"testing"
	"time"

	"github.com/digitalocean/doctl"
	"github.com/digitalocean/godo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

func TestSandboxCreateSendsIngressPorts(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		config.Doit.Set(config.NS, doctl.ArgSandboxTemplate, "coding-base")
		config.Doit.Set(config.NS, doctl.ArgSizeSlug, "mars-2vcpu-4gb")
		config.Doit.Set(config.NS, doctl.ArgSandboxAllowInternetAccess, true)
		config.Doit.Set(config.NS, doctl.ArgSandboxIngressPort, []string{"3000", " 5173"})

		running := testSandbox(godo.SandboxStateRunning)
		tm.sandboxes.EXPECT().Create(&godo.SandboxCreateRequest{
			Template: "coding-base", SizeSlug: "mars-2vcpu-4gb", IngressPorts: []int64{3000, 5173},
		}).Return(&running, nil)

		assert.NoError(t, RunSandboxCreate(config))
	})
}

func TestParseSandboxIngressPorts(t *testing.T) {
	got, err := parseSandboxIngressPorts(nil)
	assert.NoError(t, err)
	assert.Nil(t, got, "no flag leaves the API default ports")

	got, err = parseSandboxIngressPorts([]string{"1024", "65535"})
	assert.NoError(t, err)
	assert.Equal(t, []int64{1024, 65535}, got)

	for _, bad := range [][]string{
		{"80"}, {"1023"}, {"65536"}, {"abc"}, {""}, {"3000", "3000"},
		{"3000", "3001", "3002", "3003", "3004", "3005"},
	} {
		_, err := parseSandboxIngressPorts(bad)
		assert.Error(t, err, "%v", bad)
	}
}

func TestSandboxIngressGet(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		config.Args = []string{testSandboxID}
		config.Doit.Set(config.NS, doctl.ArgSandboxPort, 8080)
		config.Doit.Set(config.NS, doctl.ArgSandboxIngressWait, false)
		tm.sandboxes.EXPECT().GetIngress(testSandboxID, int64(8080)).Return(&godo.SandboxIngressURL{
			ID: "i-1", SandboxID: testSandboxID, Port: 8080, URL: "https://x.example", State: godo.SandboxIngressURLStatePending,
		}, nil)

		assert.NoError(t, RunSandboxIngressGet(config))
	})
}

func TestSandboxIngressGetValidatesBeforeCalling(t *testing.T) {
	for _, port := range []int{0, 80, 1023, 65536} {
		withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
			config.Args = []string{testSandboxID}
			config.Doit.Set(config.NS, doctl.ArgSandboxPort, port)
			config.Doit.Set(config.NS, doctl.ArgSandboxIngressWait, false)
			assert.Error(t, RunSandboxIngressGet(config), "port %d", port)
		})
	}
}

func TestSandboxIngressGetWaitsUntilReady(t *testing.T) {
	prev := sandboxIngressPollInterval
	sandboxIngressPollInterval = time.Millisecond
	defer func() { sandboxIngressPollInterval = prev }()

	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		config.Args = []string{testSandboxID}
		config.Doit.Set(config.NS, doctl.ArgSandboxPort, 8080)
		config.Doit.Set(config.NS, doctl.ArgSandboxIngressWait, true)
		config.Doit.Set(config.NS, doctl.ArgWaitTimeout, time.Minute)
		pending := &godo.SandboxIngressURL{Port: 8080, State: godo.SandboxIngressURLStatePending}
		ready := &godo.SandboxIngressURL{Port: 8080, State: godo.SandboxIngressURLStateReady}
		gomock.InOrder(
			tm.sandboxes.EXPECT().GetIngress(testSandboxID, int64(8080)).Return(pending, nil),
			tm.sandboxes.EXPECT().GetIngress(testSandboxID, int64(8080)).Return(pending, nil),
			tm.sandboxes.EXPECT().GetIngress(testSandboxID, int64(8080)).Return(ready, nil),
		)
		require.NoError(t, RunSandboxIngressGet(config))
	})
}
