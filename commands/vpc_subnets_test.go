package commands

import (
	"testing"
	"time"

	"github.com/digitalocean/doctl"
	"github.com/digitalocean/doctl/do"
	"github.com/digitalocean/godo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var (
	testVPCSubnetCreatedAt = time.Date(2024, 1, 1, 12, 0, 0, 0, time.UTC)

	testVPCSubnet = do.VPCSubnet{
		VPCSubnet: &godo.VPCSubnet{
			ID:        "4de7ac8b-495b-4884-9a69-1050c6793cd6",
			URN:       "do:vpc_subnet:4de7ac8b-495b-4884-9a69-1050c6793cd6",
			Name:      "new-subnet",
			IPRange:   "10.20.0.0/16",
			Region:    "nyc3",
			Type:      "REGULAR",
			Default:   true,
			CreatedAt: testVPCSubnetCreatedAt,
			Meta: &godo.VPCSubnetMeta{Stats: &godo.VPCSubnetStats{
				Members:   3,
				Resources: map[string]int{"droplet": 2, "loadbalancer": 1},
			}},
		},
	}

	testVPCSubnetList = do.VPCSubnets{testVPCSubnet}

	testVPCSubnetMember = do.VPCMember{
		VPCMember: &godo.VPCMember{
			URN:       "do:loadbalancer:fb294d78-d193-4cb2-8737-ea620993591b",
			Name:      "nyc1-load-balancer-01",
			CreatedAt: testVPCSubnetCreatedAt,
		},
	}

	testVPCSubnetMembers = do.VPCMembers{testVPCSubnetMember}
)

func TestVPCSubnetsCommand(t *testing.T) {
	cmd := VPCSubnets()
	assert.NotNil(t, cmd)
	assertCommandNames(t, cmd, "get", "list", "create", "update", "delete", "members")

	var members *Command
	for _, child := range cmd.childCommands {
		if child.Name() == "members" {
			members = child
			break
		}
	}
	require.NotNil(t, members)
	assertCommandNames(t, members, "list")
}

func TestVPCSubnetGet(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		vpcID := "vpc-uuid"
		subnetID := testVPCSubnet.ID
		tm.vpcs.EXPECT().GetSubnet(vpcID, subnetID).Return(&testVPCSubnet, nil)

		config.Args = append(config.Args, vpcID, subnetID)

		err := RunVPCSubnetGet(config)
		assert.NoError(t, err)
	})
}

func TestVPCSubnetGetMissingArgs(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		err := RunVPCSubnetGet(config)
		assert.Error(t, err)

		config.Args = append(config.Args, "vpc-uuid")
		err = RunVPCSubnetGet(config)
		assert.Error(t, err)
	})
}

func TestVPCSubnetList(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		vpcID := "vpc-uuid"
		tm.vpcs.EXPECT().ListSubnets(vpcID).Return(testVPCSubnetList, nil)

		config.Args = append(config.Args, vpcID)

		err := RunVPCSubnetList(config)
		assert.NoError(t, err)
	})
}

func TestVPCSubnetListNoID(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		err := RunVPCSubnetList(config)
		assert.Error(t, err)
	})
}

func TestVPCSubnetCreate(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		vpcID := "vpc-uuid"
		req := &godo.VPCSubnetCreateRequest{Name: "new-subnet", IPRange: "10.20.0.0/16"}
		tm.vpcs.EXPECT().CreateSubnet(vpcID, req).Return(&testVPCSubnet, nil)

		config.Args = append(config.Args, vpcID)
		config.Doit.Set(config.NS, doctl.ArgVPCSubnetName, "new-subnet")
		config.Doit.Set(config.NS, doctl.ArgVPCSubnetIPRange, "10.20.0.0/16")

		err := RunVPCSubnetCreate(config)
		assert.NoError(t, err)
	})
}

func TestVPCSubnetCreateNameOnly(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		vpcID := "vpc-uuid"
		req := &godo.VPCSubnetCreateRequest{Name: "new-subnet"}
		tm.vpcs.EXPECT().CreateSubnet(vpcID, req).Return(&testVPCSubnet, nil)

		config.Args = append(config.Args, vpcID)
		config.Doit.Set(config.NS, doctl.ArgVPCSubnetName, "new-subnet")

		err := RunVPCSubnetCreate(config)
		assert.NoError(t, err)
	})
}

func TestVPCSubnetCreateNoID(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		config.Doit.Set(config.NS, doctl.ArgVPCSubnetName, "new-subnet")

		err := RunVPCSubnetCreate(config)
		assert.Error(t, err)
	})
}

func TestVPCSubnetUpdate(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		vpcID := "vpc-uuid"
		subnetID := testVPCSubnet.ID
		req := &godo.VPCSubnetUpdateRequest{Name: "renamed-subnet"}
		tm.vpcs.EXPECT().UpdateSubnet(vpcID, subnetID, req).Return(&testVPCSubnet, nil)

		config.Args = append(config.Args, vpcID, subnetID)
		config.Doit.Set(config.NS, doctl.ArgVPCSubnetName, "renamed-subnet")

		err := RunVPCSubnetUpdate(config)
		assert.NoError(t, err)
	})
}

func TestVPCSubnetUpdateNoID(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		config.Doit.Set(config.NS, doctl.ArgVPCSubnetName, "renamed-subnet")

		err := RunVPCSubnetUpdate(config)
		assert.Error(t, err)
	})
}

func TestVPCSubnetDelete(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		vpcID := "vpc-uuid"
		subnetID := testVPCSubnet.ID
		tm.vpcs.EXPECT().DeleteSubnet(vpcID, subnetID).Return(nil)

		config.Args = append(config.Args, vpcID, subnetID)
		config.Doit.Set(config.NS, doctl.ArgForce, true)

		err := RunVPCSubnetDelete(config)
		assert.NoError(t, err)
	})
}

func TestVPCSubnetDeleteRequiresConfirmation(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		config.Args = append(config.Args, "vpc-uuid", testVPCSubnet.ID)

		err := RunVPCSubnetDelete(config)
		assert.Error(t, err)
	})
}

func TestVPCSubnetDeleteNoID(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		err := RunVPCSubnetDelete(config)
		assert.Error(t, err)
	})
}

func TestVPCSubnetMembersList(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		vpcID := "vpc-uuid"
		subnetID := testVPCSubnet.ID
		tm.vpcs.EXPECT().ListSubnetMembers(vpcID, subnetID, "").Return(testVPCSubnetMembers, nil)

		config.Args = append(config.Args, vpcID, subnetID)

		err := RunVPCSubnetMembersList(config)
		assert.NoError(t, err)
	})
}

func TestVPCSubnetMembersListFiltered(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		vpcID := "vpc-uuid"
		subnetID := testVPCSubnet.ID
		tm.vpcs.EXPECT().ListSubnetMembers(vpcID, subnetID, "droplet").Return(testVPCSubnetMembers, nil)

		config.Args = append(config.Args, vpcID, subnetID)
		config.Doit.Set(config.NS, doctl.ArgVPCSubnetResourceType, " droplet ")

		err := RunVPCSubnetMembersList(config)
		assert.NoError(t, err)
	})
}

func TestVPCSubnetMembersListInvalidResourceType(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		config.Args = append(config.Args, "vpc-uuid", testVPCSubnet.ID)
		config.Doit.Set(config.NS, doctl.ArgVPCSubnetResourceType, "volume")

		err := RunVPCSubnetMembersList(config)
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "invalid resource type")
	})
}

func TestVPCSubnetMembersListNoID(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		err := RunVPCSubnetMembersList(config)
		assert.Error(t, err)
	})
}
