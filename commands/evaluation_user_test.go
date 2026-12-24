package commands

import (
	"testing"
	"time"

	"github.com/digitalocean/doctl"
	"github.com/digitalocean/doctl/do"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var (
	testSimulatedUserUUID = "00000000-0000-4000-8000-000000000010"

	testSimulatedUser = do.SimulatedUser{
		UUID:               testSimulatedUserUUID,
		Name:               "frustrated-customer",
		Persona:            "A frustrated customer asking for a refund",
		SimulatorModelUUID: "11111111-1111-4111-8111-111111111111",
		SimulatorModelName: "llama-3-8b",
		CreatedAt:          time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC),
		UpdatedAt:          time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC),
	}
)

func TestUserCommand(t *testing.T) {
	cmd := UserCmd()
	assert.NotNil(t, cmd)
	assert.False(t, cmd.Hidden)
	assertCommandNames(t, cmd, "create", "get", "list", "delete")

	preview := cmd.PersistentFlags().Lookup(doctl.ArgHarborPreview)
	require.NotNil(t, preview)
	assert.True(t, preview.Hidden)
}

// TestUserNamespacesDoNotCollideWithDatabasesUser ensures evaluation user
// subcommands do not share viper namespaces with databases user subcommands.
// Both groups are named "user", so without overrideCmdNS they bind the same
// keys (user.delete.force, user.get.format, …) and the later registration wins.
func TestUserNamespacesDoNotCollideWithDatabasesUser(t *testing.T) {
	var dbUser *Command
	for _, child := range Databases().ChildCommands() {
		if child.Name() == "user" {
			dbUser = child
			break
		}
	}
	require.NotNil(t, dbUser)

	dbNS := map[string]string{}
	for _, child := range dbUser.ChildCommands() {
		dbNS[cmdNS(child)] = child.CommandPath()
	}

	for _, child := range UserCmd().ChildCommands() {
		ns := cmdNS(child)
		if path, ok := dbNS[ns]; ok {
			t.Errorf("evaluation user subcommand %q shares cmdNS %q with databases user subcommand %q",
				child.CommandPath(), ns, path)
		}
	}
}

func TestUserCreate(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		config.Doit.Set(config.NS, doctl.ArgGenAIName, "frustrated-customer")
		config.Doit.Set(config.NS, doctl.ArgSimulatedUserPersona, "A frustrated customer asking for a refund")
		config.Doit.Set(config.NS, doctl.ArgSimulatedUserSimulatorModelUUID, "11111111-1111-4111-8111-111111111111")

		tm.simulatedUsers.EXPECT().Create(&do.SimulatedUserCreateRequest{
			Name:               "frustrated-customer",
			Persona:            "A frustrated customer asking for a refund",
			SimulatorModelUUID: "11111111-1111-4111-8111-111111111111",
		}).Return(&testSimulatedUser, nil)

		err := RunUserCreate(config)
		assert.NoError(t, err)
	})
}

func TestUserGet(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		config.Args = append(config.Args, testSimulatedUserUUID)
		tm.simulatedUsers.EXPECT().Get(testSimulatedUserUUID).Return(&testSimulatedUser, nil)

		err := RunUserGet(config)
		assert.NoError(t, err)
	})
}

func TestUserGetRequiresUUID(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		err := RunUserGet(config)
		assert.Error(t, err)
	})
}

func TestUserGetTooManyArgs(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		config.Args = append(config.Args, testSimulatedUserUUID, "extra")

		err := RunUserGet(config)
		assert.Error(t, err)
	})
}

func TestUserList(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		tm.simulatedUsers.EXPECT().List(do.SimulatedUserListOptions{}).Return([]do.SimulatedUser{testSimulatedUser}, nil)

		err := RunUserList(config)
		assert.NoError(t, err)
	})
}

func TestUserListWithFilters(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		config.Doit.Set(config.NS, doctl.ArgGenAISearch, "frustrated")
		config.Doit.Set(config.NS, doctl.ArgGenAISortBy, "created_at")
		config.Doit.Set(config.NS, doctl.ArgGenAISortDirection, "desc")

		tm.simulatedUsers.EXPECT().List(do.SimulatedUserListOptions{
			Search:        "frustrated",
			SortBy:        "created_at",
			SortDirection: "desc",
		}).Return([]do.SimulatedUser{testSimulatedUser}, nil)

		err := RunUserList(config)
		assert.NoError(t, err)
	})
}

func TestUserDelete(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		config.Args = append(config.Args, testSimulatedUserUUID)
		config.Doit.Set(config.NS, doctl.ArgForce, true)

		tm.simulatedUsers.EXPECT().Delete(testSimulatedUserUUID).Return(nil)

		err := RunUserDelete(config)
		assert.NoError(t, err)
	})
}

func TestUserDeleteRequiresUUID(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		config.Doit.Set(config.NS, doctl.ArgForce, true)

		err := RunUserDelete(config)
		assert.Error(t, err)
	})
}

func TestUserDeleteTooManyArgs(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		config.Args = append(config.Args, testSimulatedUserUUID, "extra")
		config.Doit.Set(config.NS, doctl.ArgForce, true)

		err := RunUserDelete(config)
		assert.Error(t, err)
	})
}
