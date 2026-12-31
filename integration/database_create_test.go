package integration

import (
	"bytes"
	"encoding/json"
	"fmt"
	"html/template"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"os/exec"
	"strings"
	"testing"

	"github.com/sclevine/spec"
	"github.com/stretchr/testify/require"
)

var _ = suite("database/create", func(t *testing.T, when spec.G, it spec.S) {
	var (
		expect *require.Assertions
		server *httptest.Server
	)

	const testUUID = "some-id"

	it.Before(func() {
		expect = require.New(t)

		server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			switch req.URL.Path {
			case "/v2/databases":
				auth := req.Header.Get("Authorization")
				if auth != "Bearer some-magic-token" {
					w.WriteHeader(http.StatusUnauthorized)
					return
				}

				if req.Method != http.MethodPost {
					w.WriteHeader(http.StatusMethodNotAllowed)
					return
				}

				reqBody, err := io.ReadAll(req.Body)
				expect.NoError(err)

				request := struct {
					Name                 string   `json:"name"`
					Engine               string   `json:"engine"`
					Version              string   `json:"version"`
					Region               string   `json:"region"`
					Nodes                int      `json:"num_nodes"`
					Tags                 []string `json:"tags"`
					MySQLReplicationType string   `json:"mysql_replication_type"`
				}{}

				err = json.Unmarshal(reqBody, &request)
				expect.NoError(err)

				var rawBody map[string]any
				err = json.Unmarshal(reqBody, &rawBody)
				expect.NoError(err)
				if request.MySQLReplicationType == "" {
					_, exists := rawBody["mysql_replication_type"]
					expect.False(exists, "mysql_replication_type should be omitted when flag is not passed")
				}

				t, err := template.New("response").Parse(databaseCreateResponse)
				expect.NoError(err)

				var b []byte
				buffer := bytes.NewBuffer(b)
				err = t.Execute(buffer, request)
				expect.NoError(err)

				w.Write(buffer.Bytes())
			case "/v2/databases/" + testUUID:
				auth := req.Header.Get("Authorization")
				if auth != "Bearer some-magic-token" {
					w.WriteHeader(http.StatusUnauthorized)
					return
				}

				if req.Method != http.MethodGet {
					w.WriteHeader(http.StatusMethodNotAllowed)
					return
				}

				w.Write([]byte(databaseWaitGetResponseNoConnection))
			default:
				dump, err := httputil.DumpRequest(req, true)
				if err != nil {
					t.Fatal("failed to dump request")
				}

				t.Fatalf("received unknown request: %s", dump)
			}
		}))
	})

	when("all flags are passed", func() {
		it("creates the databases", func() {
			cmd := exec.Command(builtBinaryPath,
				"-t", "some-magic-token",
				"-u", server.URL,
				"databases",
				"create",
				"my-database-name",
				"--engine", "mysql",
				"--num-nodes", "100",
				"--private-network-uuid", "some-uuid",
				"--region", "nyc3",
				"--size", "biggest",
				"--version", "what-version",
				"--tag", "test",
			)

			output, err := cmd.CombinedOutput()
			expect.NoError(err, fmt.Sprintf("received error output: %s", output))
			expect.Equal(strings.TrimSpace(databasesCreateOutput), strings.TrimSpace(string(output)))

		})
	})

	when("all flags are passed including wait", func() {
		it("creates the databases and outputs the correct URI", func() {
			cmd := exec.Command(builtBinaryPath,
				"-t", "some-magic-token",
				"-u", server.URL,
				"databases",
				"create",
				"my-database-name",
				"--engine", "mysql",
				"--num-nodes", "100",
				"--private-network-uuid", "some-uuid",
				"--region", "nyc3",
				"--size", "biggest",
				"--version", "what-version",
				"--tag", "test",
				"--wait",
			)

			output, err := cmd.CombinedOutput()
			expect.NoError(err, fmt.Sprintf("received error output: %s", output))
			expect.Equal(strings.TrimSpace(databasesWaitCreateOutput), normalizeWaitElapsed(strings.TrimSpace(string(output))))

		})
	})

	when("--mysql-replication-type is passed", func() {
		it("sends mysql_replication_type and outputs it in json", func() {
			cmd := exec.Command(builtBinaryPath,
				"-t", "some-magic-token",
				"-u", server.URL,
				"databases",
				"create",
				"my-advanced-mysql",
				"--engine", "advanced_mysql",
				"--num-nodes", "2",
				"--region", "nyc3",
				"--size", "biggest",
				"--version", "8",
				"--mysql-replication-type", "async",
				"-o", "json",
			)

			output, err := cmd.Output()
			expect.NoError(err, fmt.Sprintf("received error output: %s", output))

			var got []map[string]any
			expect.NoError(json.Unmarshal(output, &got), fmt.Sprintf("unexpected json output: %s", output))
			expect.Len(got, 1)
			expect.Equal("advanced_mysql", got[0]["engine"])
			expect.Equal("async", got[0]["mysql_replication_type"])
		})
	})

})

const (
	databasesCreateOutput = `
Notice: Database created
ID         Name                Engine    Version         Number of Nodes    Region    Status      Size       URI                                                                                     Created At                       Storage (MiB)
some-id    my-database-name    mysql     what-version    100                nyc3      creating    biggest    mysql://doadmin:secret@aaa-bbb-ccc-111-222-333.db.ondigitalocean.com:25060/defaultdb    2019-01-11 18:37:36 +0000 UTC    100
`
	databasesWaitCreateOutput = `
Creating database (some-id) (elapsed)
Database (some-id) is online (elapsed)
Notice: Database created
ID         Name                Engine    Version         Number of Nodes    Region    Status    Size       URI                                                                                     Created At                       Storage (MiB)
some-id    my-database-name    mysql     what-version    100                nyc3      online    biggest    mysql://doadmin:secret@aaa-bbb-ccc-111-222-333.db.ondigitalocean.com:25060/defaultdb    2019-01-11 18:37:36 +0000 UTC    100
`
	databaseCreateResponse = `
{
  "database": {
    "id": "some-id",
    "name": "{{.Name}}",
    "engine": "{{.Engine}}",
    "version": "{{.Version}}",
    "connection": {
      "uri": "{{.Engine}}://doadmin:secret@aaa-bbb-ccc-111-222-333.db.ondigitalocean.com:25060/defaultdb"
    },
    "private_connection": {},
    "users": null,
    "db_names": null,
    "num_nodes": {{.Nodes}},
    "region": "{{.Region}}",
    "status": "creating",
    "created_at": "2019-01-11T18:37:36Z",
    "maintenance_window": null,
    "size": "biggest",
    "tags": ["{{.Tags}}"],
	"storage_size_mib": 100{{if .MySQLReplicationType}},
	"mysql_replication_type": "{{.MySQLReplicationType}}"{{end}}
  }
}`

	databaseWaitGetResponseNoConnection = `
{
  "database": {
    "id": "some-id",
    "name": "my-database-name",
    "engine": "mysql",
    "version": "what-version",
    "connection": {},
    "private_connection": {},
    "users": null,
    "db_names": null,
    "num_nodes": 100,
    "region": "nyc3",
    "status": "online",
    "created_at": "2019-01-11T18:37:36Z",
    "maintenance_window": null,
    "size": "biggest",
    "tags": [
      "test"
    ],
	"storage_size_mib": 100
  }
}`
)
