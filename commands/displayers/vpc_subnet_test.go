package displayers

import (
	"testing"
	"time"

	"github.com/digitalocean/doctl/do"
	"github.com/digitalocean/godo"
	"github.com/stretchr/testify/assert"
)

func TestVPCSubnetKV(t *testing.T) {
	created := time.Date(2024, 1, 1, 12, 0, 0, 0, time.UTC)
	item := &VPCSubnet{VPCSubnets: do.VPCSubnets{
		{
			VPCSubnet: &godo.VPCSubnet{
				ID:        "4de7ac8b-495b-4884-9a69-1050c6793cd6",
				URN:       "do:vpc_subnet:4de7ac8b-495b-4884-9a69-1050c6793cd6",
				Name:      "new-subnet-01",
				IPRange:   "10.20.0.0/16",
				Region:    "nyc3",
				Type:      "REGULAR",
				Default:   true,
				CreatedAt: created,
				Meta: &godo.VPCSubnetMeta{Stats: &godo.VPCSubnetStats{
					Members:   3,
					Resources: map[string]int{"loadbalancer": 1, "droplet": 2},
				}},
			},
		},
		{
			VPCSubnet: &godo.VPCSubnet{
				ID:   "empty",
				Name: "no-stats",
			},
		},
	}}

	assert.Equal(t, []string{"ID", "URN", "Name", "IPRange", "Region", "Type", "Default", "Members", "Resources", "Created"}, item.Cols())

	kv := item.KV()
	assert.Equal(t, "droplet:2, loadbalancer:1", kv[0]["Resources"])
	assert.Equal(t, 3, kv[0]["Members"])
	assert.Equal(t, "nyc3", kv[0]["Region"])
	assert.Equal(t, created, kv[0]["Created"])
	assert.Equal(t, 0, kv[1]["Members"])
	assert.Equal(t, "", kv[1]["Resources"])
}

func TestVPCSubnetMemberKV(t *testing.T) {
	created := time.Date(2024, 1, 1, 12, 0, 0, 0, time.UTC)
	item := &VPCSubnetMember{Members: do.VPCMembers{{
		VPCMember: &godo.VPCMember{
			URN:       "do:loadbalancer:fb294d78-d193-4cb2-8737-ea620993591b",
			Name:      "nyc1-load-balancer-01",
			CreatedAt: created,
		},
	}}}

	assert.Equal(t, []string{"URN", "Name", "Created"}, item.Cols())
	kv := item.KV()
	assert.Equal(t, "nyc1-load-balancer-01", kv[0]["Name"])
	assert.Equal(t, created, kv[0]["Created"])
}
