package integration

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"testing"

	"github.com/sclevine/spec"
	"github.com/stretchr/testify/require"
)

var _ = suite("database/topics update", func(t *testing.T, when spec.G, it spec.S) {
	var (
		expect *require.Assertions
		server *httptest.Server
		body   []byte
	)

	it.Before(func() {
		expect = require.New(t)

		server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			if req.Method != http.MethodPut || req.URL.Path != "/v2/databases/some-database-id/topics/some-topic" {
				w.WriteHeader(http.StatusNotFound)
				return
			}

			var err error
			body, err = io.ReadAll(req.Body)
			if err != nil {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		}))
	})

	it.After(func() {
		server.Close()
	})

	when("only one setting is passed", func() {
		it("leaves the other settings out of the request", func() {
			cmd := exec.Command(builtBinaryPath,
				"-t", "some-magic-token",
				"-u", server.URL,
				"databases",
				"topics",
				"update",
				"some-database-id",
				"some-topic",
				"--retention-ms", "1000",
			)

			output, err := cmd.CombinedOutput()
			expect.NoError(err, fmt.Sprintf("received error output: %s", output))
			expect.JSONEq(`{"config":{"retention_ms":1000}}`, string(body))
		})
	})
})
