package integration

import (
	"encoding/json"
	"fmt"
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

const (
	vpcSubnetVPCID    = "f81d4fae-7dec-11d0-a765-00a0c91e6bf6"
	vpcSubnetSubnetID = "4de7ac8b-495b-4884-9a69-1050c6793cd6"
)

func vpcSubnetAuth(t *testing.T, w http.ResponseWriter, req *http.Request) bool {
	t.Helper()
	if req.Header.Get("Authorization") != "Bearer some-magic-token" {
		w.WriteHeader(http.StatusUnauthorized)
		return false
	}
	return true
}

func vpcSubnetUnknown(t *testing.T, req *http.Request) {
	t.Helper()
	dump, err := httputil.DumpRequest(req, true)
	if err != nil {
		t.Fatal("failed to dump request")
	}
	t.Fatalf("received unknown request: %s", dump)
}

var _ = suite("vpcs/subnets/list", func(t *testing.T, when spec.G, it spec.S) {
	var (
		expect *require.Assertions
		server *httptest.Server
	)

	it.Before(func() {
		expect = require.New(t)
		server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			if req.URL.Path != "/v2/vpcs/"+vpcSubnetVPCID+"/subnets" {
				vpcSubnetUnknown(t, req)
			}
			if !vpcSubnetAuth(t, w, req) {
				return
			}
			if req.Method != http.MethodGet {
				w.WriteHeader(http.StatusMethodNotAllowed)
				return
			}
			expect.Equal("1", req.URL.Query().Get("page"))
			expect.Equal("200", req.URL.Query().Get("per_page"))
			w.Write([]byte(vpcSubnetsListResponse))
		}))
	})

	when("command is list", func() {
		it("lists the subnets in a VPC", func() {
			cmd := exec.Command(builtBinaryPath,
				"-t", "some-magic-token",
				"-u", server.URL,
				"vpcs", "subnets", "list", vpcSubnetVPCID,
			)

			output, err := cmd.CombinedOutput()
			expect.NoError(err, fmt.Sprintf("received error output: %s", output))
			expect.Equal(strings.TrimSpace(vpcSubnetsListOutput), strings.TrimSpace(string(output)))
		})
	})

	when("command is ls", func() {
		it("lists the subnets in a VPC", func() {
			cmd := exec.Command(builtBinaryPath,
				"-t", "some-magic-token",
				"-u", server.URL,
				"vpcs", "subnets", "ls", vpcSubnetVPCID,
			)

			output, err := cmd.CombinedOutput()
			expect.NoError(err, fmt.Sprintf("received error output: %s", output))
			expect.Equal(strings.TrimSpace(vpcSubnetsListOutput), strings.TrimSpace(string(output)))
		})
	})

	when("the VPC ID is missing", func() {
		it("returns an error", func() {
			cmd := exec.Command(builtBinaryPath,
				"-t", "some-magic-token",
				"-u", server.URL,
				"vpcs", "subnets", "list",
			)

			output, err := cmd.CombinedOutput()
			expect.Error(err)
			expect.Contains(string(output), "missing required arguments")
		})
	})
})

var _ = suite("vpcs/subnets/get", func(t *testing.T, when spec.G, it spec.S) {
	var (
		expect *require.Assertions
		server *httptest.Server
	)

	it.Before(func() {
		expect = require.New(t)
		server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			if req.URL.Path != "/v2/vpcs/"+vpcSubnetVPCID+"/subnets/"+vpcSubnetSubnetID {
				vpcSubnetUnknown(t, req)
			}
			if !vpcSubnetAuth(t, w, req) {
				return
			}
			if req.Method != http.MethodGet {
				w.WriteHeader(http.StatusMethodNotAllowed)
				return
			}
			w.Write([]byte(vpcSubnetGetResponse))
		}))
	})

	when("the subnet exists", func() {
		it("retrieves the subnet", func() {
			cmd := exec.Command(builtBinaryPath,
				"-t", "some-magic-token",
				"-u", server.URL,
				"vpcs", "subnets", "get", vpcSubnetVPCID, vpcSubnetSubnetID,
			)

			output, err := cmd.CombinedOutput()
			expect.NoError(err, fmt.Sprintf("received error output: %s", output))
			expect.Equal(strings.TrimSpace(vpcSubnetGetOutput), strings.TrimSpace(string(output)))
		})
	})

	when("passing the format flag", func() {
		it("returns only the requested columns", func() {
			cmd := exec.Command(builtBinaryPath,
				"-t", "some-magic-token",
				"-u", server.URL,
				"vpcs", "subnets", "get", vpcSubnetVPCID, vpcSubnetSubnetID,
				"--format", "Name,IPRange",
			)

			output, err := cmd.CombinedOutput()
			expect.NoError(err, fmt.Sprintf("received error output: %s", output))
			expect.Equal(strings.TrimSpace(vpcSubnetGetFormattedOutput), strings.TrimSpace(string(output)))
		})
	})
})

var _ = suite("vpcs/subnets/create", func(t *testing.T, when spec.G, it spec.S) {
	var (
		expect  *require.Assertions
		server  *httptest.Server
		gotBody vpcSubnetWriteBody
	)

	it.Before(func() {
		expect = require.New(t)
		gotBody = vpcSubnetWriteBody{}
		server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			if req.URL.Path != "/v2/vpcs/"+vpcSubnetVPCID+"/subnets" {
				vpcSubnetUnknown(t, req)
			}
			if !vpcSubnetAuth(t, w, req) {
				return
			}
			if req.Method != http.MethodPost {
				w.WriteHeader(http.StatusMethodNotAllowed)
				return
			}

			body, err := io.ReadAll(req.Body)
			expect.NoError(err)
			expect.NoError(json.Unmarshal(body, &gotBody))
			w.WriteHeader(http.StatusCreated)
			w.Write([]byte(vpcSubnetGetResponse))
		}))
	})

	when("name and ip range are set", func() {
		it("creates the subnet", func() {
			cmd := exec.Command(builtBinaryPath,
				"-t", "some-magic-token",
				"-u", server.URL,
				"vpcs", "subnets", "create", vpcSubnetVPCID,
				"--name", "new-subnet",
				"--ip-range", "10.20.0.0/16",
			)

			output, err := cmd.CombinedOutput()
			expect.NoError(err, fmt.Sprintf("received error output: %s", output))
			expect.Equal(strings.TrimSpace(vpcSubnetGetOutput), strings.TrimSpace(string(output)))
			expect.Equal("new-subnet", gotBody.Name)
			expect.Equal("10.20.0.0/16", gotBody.IPRange)
		})
	})

	when("the name flag is missing", func() {
		it("returns an error", func() {
			cmd := exec.Command(builtBinaryPath,
				"-t", "some-magic-token",
				"-u", server.URL,
				"vpcs", "subnets", "create", vpcSubnetVPCID,
			)

			output, err := cmd.CombinedOutput()
			expect.Error(err)
			expect.Contains(string(output), "Missing required flag")
			expect.Contains(string(output), "--name")
		})
	})
})

var _ = suite("vpcs/subnets/create-name-only", func(t *testing.T, when spec.G, it spec.S) {
	var (
		expect *require.Assertions
		server *httptest.Server
	)

	it.Before(func() {
		expect = require.New(t)
		server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			if req.URL.Path != "/v2/vpcs/"+vpcSubnetVPCID+"/subnets" {
				vpcSubnetUnknown(t, req)
			}
			if !vpcSubnetAuth(t, w, req) {
				return
			}
			if req.Method != http.MethodPost {
				w.WriteHeader(http.StatusMethodNotAllowed)
				return
			}

			body, err := io.ReadAll(req.Body)
			expect.NoError(err)
			expect.NotContains(string(body), "ip_range")

			var got vpcSubnetWriteBody
			expect.NoError(json.Unmarshal(body, &got))
			expect.Equal("new-subnet", got.Name)

			w.WriteHeader(http.StatusCreated)
			w.Write([]byte(vpcSubnetGetResponse))
		}))
	})

	when("only the name is set", func() {
		it("omits the IP range", func() {
			cmd := exec.Command(builtBinaryPath,
				"-t", "some-magic-token",
				"-u", server.URL,
				"vpcs", "subnets", "create", vpcSubnetVPCID,
				"--name", "new-subnet",
			)

			output, err := cmd.CombinedOutput()
			expect.NoError(err, fmt.Sprintf("received error output: %s", output))
			expect.Equal(strings.TrimSpace(vpcSubnetGetOutput), strings.TrimSpace(string(output)))
		})
	})
})

var _ = suite("vpcs/subnets/update", func(t *testing.T, when spec.G, it spec.S) {
	var (
		expect  *require.Assertions
		server  *httptest.Server
		gotBody vpcSubnetWriteBody
	)

	it.Before(func() {
		expect = require.New(t)
		gotBody = vpcSubnetWriteBody{}
		server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			if req.URL.Path != "/v2/vpcs/"+vpcSubnetVPCID+"/subnets/"+vpcSubnetSubnetID {
				vpcSubnetUnknown(t, req)
			}
			if !vpcSubnetAuth(t, w, req) {
				return
			}
			if req.Method != http.MethodPatch {
				w.WriteHeader(http.StatusMethodNotAllowed)
				return
			}

			body, err := io.ReadAll(req.Body)
			expect.NoError(err)
			expect.NoError(json.Unmarshal(body, &gotBody))
			w.Write([]byte(vpcSubnetUpdateResponse))
		}))
	})

	when("a new name is provided", func() {
		it("renames the subnet", func() {
			cmd := exec.Command(builtBinaryPath,
				"-t", "some-magic-token",
				"-u", server.URL,
				"vpcs", "subnets", "update", vpcSubnetVPCID, vpcSubnetSubnetID,
				"--name", "renamed-subnet",
			)

			output, err := cmd.CombinedOutput()
			expect.NoError(err, fmt.Sprintf("received error output: %s", output))
			expect.Equal(strings.TrimSpace(vpcSubnetUpdateOutput), strings.TrimSpace(string(output)))
			expect.Equal("renamed-subnet", gotBody.Name)
		})
	})

	when("the name flag is missing", func() {
		it("returns an error", func() {
			cmd := exec.Command(builtBinaryPath,
				"-t", "some-magic-token",
				"-u", server.URL,
				"vpcs", "subnets", "update", vpcSubnetVPCID, vpcSubnetSubnetID,
			)

			output, err := cmd.CombinedOutput()
			expect.Error(err)
			expect.Contains(string(output), "Missing required flag")
			expect.Contains(string(output), "--name")
		})
	})
})

var _ = suite("vpcs/subnets/delete", func(t *testing.T, when spec.G, it spec.S) {
	var (
		expect *require.Assertions
		server *httptest.Server
	)

	it.Before(func() {
		expect = require.New(t)
		server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			if req.URL.Path != "/v2/vpcs/"+vpcSubnetVPCID+"/subnets/"+vpcSubnetSubnetID {
				vpcSubnetUnknown(t, req)
			}
			if !vpcSubnetAuth(t, w, req) {
				return
			}
			if req.Method != http.MethodDelete {
				w.WriteHeader(http.StatusMethodNotAllowed)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		}))
	})

	when("force is set", func() {
		it("deletes the subnet", func() {
			cmd := exec.Command(builtBinaryPath,
				"-t", "some-magic-token",
				"-u", server.URL,
				"vpcs", "subnets", "delete", vpcSubnetVPCID, vpcSubnetSubnetID,
				"--force",
			)

			output, err := cmd.CombinedOutput()
			expect.NoError(err, fmt.Sprintf("received error output: %s", output))
			expect.Empty(output)
		})
	})

	when("force is not set", func() {
		it("requires confirmation", func() {
			cmd := exec.Command(builtBinaryPath,
				"-t", "some-magic-token",
				"-u", server.URL,
				"vpcs", "subnets", "delete", vpcSubnetVPCID, vpcSubnetSubnetID,
			)

			output, err := cmd.CombinedOutput()
			expect.Error(err)
			expect.Equal(confirmNonInteractiveOutput, strings.TrimSpace(string(output)))
		})
	})
})

var _ = suite("vpcs/subnets/members", func(t *testing.T, when spec.G, it spec.S) {
	var (
		expect *require.Assertions
		server *httptest.Server
	)

	it.Before(func() {
		expect = require.New(t)
		server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			if req.URL.Path != "/v2/vpcs/"+vpcSubnetVPCID+"/subnets/"+vpcSubnetSubnetID+"/members" {
				vpcSubnetUnknown(t, req)
			}
			if !vpcSubnetAuth(t, w, req) {
				return
			}
			if req.Method != http.MethodGet {
				w.WriteHeader(http.StatusMethodNotAllowed)
				return
			}
			expect.Equal("1", req.URL.Query().Get("page"))
			expect.Equal("200", req.URL.Query().Get("per_page"))
			expect.Empty(req.URL.Query().Get("resource_type"))
			w.Write([]byte(vpcSubnetMembersResponse))
		}))
	})

	when("no filter is set", func() {
		it("lists every member", func() {
			cmd := exec.Command(builtBinaryPath,
				"-t", "some-magic-token",
				"-u", server.URL,
				"vpcs", "subnets", "members", "list", vpcSubnetVPCID, vpcSubnetSubnetID,
			)

			output, err := cmd.CombinedOutput()
			expect.NoError(err, fmt.Sprintf("received error output: %s", output))
			expect.Equal(strings.TrimSpace(vpcSubnetMembersOutput), strings.TrimSpace(string(output)))
		})
	})
})

var _ = suite("vpcs/subnets/members-filter", func(t *testing.T, when spec.G, it spec.S) {
	var (
		expect *require.Assertions
		server *httptest.Server
	)

	it.Before(func() {
		expect = require.New(t)
		server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			if req.URL.Path != "/v2/vpcs/"+vpcSubnetVPCID+"/subnets/"+vpcSubnetSubnetID+"/members" {
				vpcSubnetUnknown(t, req)
			}
			if !vpcSubnetAuth(t, w, req) {
				return
			}
			if req.Method != http.MethodGet {
				w.WriteHeader(http.StatusMethodNotAllowed)
				return
			}
			expect.Equal("droplet", req.URL.Query().Get("resource_type"))
			w.Write([]byte(vpcSubnetMembersResponse))
		}))
	})

	when("a resource type is set", func() {
		it("filters the members", func() {
			cmd := exec.Command(builtBinaryPath,
				"-t", "some-magic-token",
				"-u", server.URL,
				"vpcs", "subnets", "members", "list", vpcSubnetVPCID, vpcSubnetSubnetID,
				"--resource-type", "droplet",
			)

			output, err := cmd.CombinedOutput()
			expect.NoError(err, fmt.Sprintf("received error output: %s", output))
			expect.Equal(strings.TrimSpace(vpcSubnetMembersOutput), strings.TrimSpace(string(output)))
		})
	})
})

var _ = suite("vpcs/subnets/members-invalid-type", func(t *testing.T, when spec.G, it spec.S) {
	var expect *require.Assertions

	it.Before(func() {
		expect = require.New(t)
	})

	when("the resource type is not supported", func() {
		it("returns an error before calling the API", func() {
			cmd := exec.Command(builtBinaryPath,
				"-t", "some-magic-token",
				"-u", "https://example.invalid",
				"vpcs", "subnets", "members", "list", vpcSubnetVPCID, vpcSubnetSubnetID,
				"--resource-type", "volume",
			)

			output, err := cmd.CombinedOutput()
			expect.Error(err)
			expect.Contains(string(output), `invalid resource type "volume"`)
		})
	})
})

type vpcSubnetWriteBody struct {
	Name    string `json:"name"`
	IPRange string `json:"ip_range"`
}

const (
	vpcSubnetsListOutput = `
ID                                      URN                                                   Name             IP Range         Region    Type       Default    Members    Resources                    Created At
4de7ac8b-495b-4884-9a69-1050c6793cd6    do:vpc_subnet:4de7ac8b-495b-4884-9a69-1050c6793cd6    new-subnet-01    10.20.0.0/16     nyc3      REGULAR    true       3          droplet:2, loadbalancer:1    2024-01-01 12:00:00 +0000 UTC
a0e7a168-a247-4032-a75f-7b63f302ff56    do:vpc_subnet:a0e7a168-a247-4032-a75f-7b63f302ff56    new-subnet-02    10.20.50.0/16    nyc3      REGULAR    false      0                                       2024-01-01 12:00:00 +0000 UTC`

	vpcSubnetsListResponse = `
{
  "vpc_subnets": [
    {
      "id": "4de7ac8b-495b-4884-9a69-1050c6793cd6",
      "urn": "do:vpc_subnet:4de7ac8b-495b-4884-9a69-1050c6793cd6",
      "name": "new-subnet-01",
      "region": "nyc3",
      "ip_range": "10.20.0.0/16",
      "default": true,
      "type": "REGULAR",
      "created_at": "2024-01-01T12:00:00Z",
      "meta": {
        "stats": {
          "members": 3,
          "resources": {
            "loadbalancer": 1,
            "droplet": 2
          }
        }
      }
    },
    {
      "id": "a0e7a168-a247-4032-a75f-7b63f302ff56",
      "urn": "do:vpc_subnet:a0e7a168-a247-4032-a75f-7b63f302ff56",
      "name": "new-subnet-02",
      "region": "nyc3",
      "ip_range": "10.20.50.0/16",
      "default": false,
      "type": "REGULAR",
      "created_at": "2024-01-01T12:00:00Z",
      "meta": {
        "stats": {
          "members": 0,
          "resources": {}
        }
      }
    }
  ],
  "links": {},
  "meta": {
    "total": 2
  }
}`

	vpcSubnetGetOutput = `
ID                                      URN                                                   Name          IP Range        Region    Type       Default    Members    Resources                    Created At
4de7ac8b-495b-4884-9a69-1050c6793cd6    do:vpc_subnet:4de7ac8b-495b-4884-9a69-1050c6793cd6    new-subnet    10.20.0.0/16    nyc3      REGULAR    true       3          droplet:2, loadbalancer:1    2024-01-01 12:00:00 +0000 UTC`

	vpcSubnetGetFormattedOutput = `
Name          IP Range
new-subnet    10.20.0.0/16`

	vpcSubnetGetResponse = `
{
  "vpc_subnet": {
    "id": "4de7ac8b-495b-4884-9a69-1050c6793cd6",
    "urn": "do:vpc_subnet:4de7ac8b-495b-4884-9a69-1050c6793cd6",
    "name": "new-subnet",
    "region": "nyc3",
    "ip_range": "10.20.0.0/16",
    "default": true,
    "type": "REGULAR",
    "created_at": "2024-01-01T12:00:00Z",
    "meta": {
      "stats": {
        "members": 3,
        "resources": {
          "droplet": 2,
          "loadbalancer": 1
        }
      }
    }
  }
}`

	vpcSubnetUpdateOutput = `
ID                                      URN                                                   Name              IP Range        Region    Type       Default    Members    Resources                    Created At
4de7ac8b-495b-4884-9a69-1050c6793cd6    do:vpc_subnet:4de7ac8b-495b-4884-9a69-1050c6793cd6    renamed-subnet    10.20.0.0/16    nyc3      REGULAR    true       3          droplet:2, loadbalancer:1    2024-01-01 12:00:00 +0000 UTC`

	vpcSubnetUpdateResponse = `
{
  "vpc_subnet": {
    "id": "4de7ac8b-495b-4884-9a69-1050c6793cd6",
    "urn": "do:vpc_subnet:4de7ac8b-495b-4884-9a69-1050c6793cd6",
    "name": "renamed-subnet",
    "region": "nyc3",
    "ip_range": "10.20.0.0/16",
    "default": true,
    "type": "REGULAR",
    "created_at": "2024-01-01T12:00:00Z",
    "meta": {
      "stats": {
        "members": 3,
        "resources": {
          "droplet": 2,
          "loadbalancer": 1
        }
      }
    }
  }
}`

	vpcSubnetMembersOutput = `
URN                                                     Name                     Created At
do:loadbalancer:fb294d78-d193-4cb2-8737-ea620993591b    nyc1-load-balancer-01    2024-01-01 12:00:00 +0000 UTC`

	vpcSubnetMembersResponse = `
{
  "members": [
    {
      "urn": "do:loadbalancer:fb294d78-d193-4cb2-8737-ea620993591b",
      "name": "nyc1-load-balancer-01",
      "created_at": "2024-01-01T12:00:00Z"
    }
  ],
  "links": {},
  "meta": {
    "total": 1
  }
}`
)
