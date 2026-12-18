/*
Copyright 2018 The Doctl Authors All rights reserved.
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
	"testing"
	"time"

	"github.com/digitalocean/doctl"
	"github.com/digitalocean/doctl/do"
	"github.com/digitalocean/godo"
	"github.com/stretchr/testify/assert"
)

var testAccount = &do.Account{
	Account: &godo.Account{
		DropletLimit:  10,
		Email:         "user@example.com",
		UUID:          "1234",
		EmailVerified: true,
		Team: &godo.TeamInfo{
			Name: "Test Team",
			UUID: "aaa-bbb-ccc",
		},
	},
}

var testRateLimit = &do.RateLimit{
	Rate: &godo.Rate{
		Limit:     200,
		Remaining: 199,
	},
}

var testResourceLimits = do.ResourceLimits{
	{
		ResourceLimit: &godo.ResourceLimit{
			Product:  "droplet",
			Resource: "droplet_count",
			Limit:    25,
			Unit:     "count",
		},
	},
	{
		ResourceLimit: &godo.ResourceLimit{
			Product:  "volume",
			Resource: "volume_count",
			Limit:    5000,
			Unit:     "count",
		},
	},
}

func TestAccountCommand(t *testing.T) {
	acctCmd := Account()
	assert.NotNil(t, acctCmd)
	assertCommandNames(t, acctCmd, "get", "ratelimit", "resource-limits")
}

func TestAccountGet(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		tm.account.EXPECT().Get().Return(testAccount, nil)

		err := RunAccountGet(config)
		assert.NoError(t, err)
	})
}

func TestAccountGetRateLimit(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		RetryMax = 0
		now := time.Now()
		testRateLimit.Reset = godo.Timestamp{Time: now}
		tm.account.EXPECT().RateLimit().Return(testRateLimit, nil)

		err := RunAccountRateLimit(config)
		assert.NoError(t, err)
	})
}

func TestAccountResourceLimits(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		tm.account.EXPECT().ResourceLimits([]string(nil)).Return(testResourceLimits, nil)

		err := RunAccountResourceLimits(config)
		assert.NoError(t, err)
	})
}

func TestAccountResourceLimitsWithResourcesFlag(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		resources := []string{"droplet_count", "volume_count"}
		config.Doit.Set(config.NS, doctl.ArgResources, resources)
		tm.account.EXPECT().ResourceLimits(resources).Return(testResourceLimits, nil)

		err := RunAccountResourceLimits(config)
		assert.NoError(t, err)
	})
}
