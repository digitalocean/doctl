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
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/digitalocean/doctl"
	"github.com/digitalocean/doctl/do"
	"github.com/digitalocean/doctl/internal/ui"
	"github.com/digitalocean/godo"
	"github.com/stretchr/testify/assert"
)

var (
	testImage = do.Image{Image: &godo.Image{
		ID:      1,
		Slug:    "slug",
		Regions: []string{"test0"},
	}}
	testImageSecondary = do.Image{Image: &godo.Image{
		ID:      2,
		Slug:    "slug-secondary",
		Regions: []string{"test0"},
	}}
	testImageList = do.Images{testImage, testImageSecondary}

	testDropletOneClick = do.OneClick{
		OneClick: &godo.OneClick{
			Slug: "test-slug",
			Type: "droplet",
		},
	}

	testDropletOneClickList = do.OneClicks{
		testOneClick,
	}
)

func TestDropletCommand(t *testing.T) {
	cmd := Droplet()
	assert.NotNil(t, cmd)
	assertCommandNames(t, cmd, "1-click", "actions", "backups", "backup-policies", "create", "delete", "get", "kernels", "list", "list-pending-reclaim", "neighbors", "snapshots", "tag", "untag")
}

func TestDropletActionList(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		tm.droplets.EXPECT().Actions(1).Return(testActionList, nil)

		config.Args = append(config.Args, "1")

		err := RunDropletActions(config)
		assert.NoError(t, err)
	})
}

func TestDropletBackupList(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		tm.droplets.EXPECT().Backups(1).Return(testImageList, nil)

		config.Args = append(config.Args, "1")

		err := RunDropletBackups(config)
		assert.NoError(t, err)
	})
}

func TestDropletCreate(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		volumeUUID := "00000000-0000-4000-8000-000000000000"
		vpcUUID := "00000000-0000-4000-8000-000000000000"
		dcr := &godo.DropletCreateRequest{
			Name:    "droplet",
			Region:  "dev0",
			Size:    "1gb",
			Image:   godo.DropletCreateImage{ID: 0, Slug: "image"},
			SSHKeys: []godo.DropletCreateSSHKey{},
			Volumes: []godo.DropletCreateVolume{
				{Name: "test-volume"},
				{ID: volumeUUID},
			},
			Backups:           false,
			IPv6:              false,
			PrivateNetworking: false,
			Monitoring:        false,
			VPCUUID:           vpcUUID,
			UserData:          "#cloud-config",
			Tags:              []string{"one", "two"},
		}
		tm.droplets.EXPECT().Create(dcr).Return(&testDroplet, nil)

		config.Args = append(config.Args, "droplet")

		config.Doit.Set(config.NS, doctl.ArgRegionSlug, "dev0")
		config.Doit.Set(config.NS, doctl.ArgSizeSlug, "1gb")
		config.Doit.Set(config.NS, doctl.ArgImage, "image")
		config.Doit.Set(config.NS, doctl.ArgUserData, "#cloud-config")
		config.Doit.Set(config.NS, doctl.ArgVPCUUID, vpcUUID)
		config.Doit.Set(config.NS, doctl.ArgVolumeList, []string{"test-volume", volumeUUID})
		config.Doit.Set(config.NS, doctl.ArgTagNames, []string{"one", "two"})

		err := RunDropletCreate(config)
		assert.NoError(t, err)
	})
}

const (
	testPartialCreateFailName = "research-h100-1"
	testPartialCreateOKName   = "research-h100-2"
	testPartialCreateOKID     = 623640220
)

func gpuPartialCreateBaseRequest() godo.DropletCreateRequest {
	return godo.DropletCreateRequest{
		Region:            "ams3",
		Size:              "gpu-h100x1-80gb",
		Image:             godo.DropletCreateImage{Slug: "image"},
		SSHKeys:           []godo.DropletCreateSSHKey{},
		Backups:           false,
		IPv6:              false,
		PrivateNetworking: false,
	}
}

func gpuPartialCreateNamedRequest(name string) *godo.DropletCreateRequest {
	req := gpuPartialCreateBaseRequest()
	req.Name = name
	return &req
}

func gpuPartialCreateOKDroplet(status string) *do.Droplet {
	created := *testDroplet.Droplet
	created.ID = testPartialCreateOKID
	created.Name = testPartialCreateOKName
	created.Status = status
	return &do.Droplet{Droplet: &created}
}

func configureGPUPartialCreate(config *CmdConfig, names ...string) {
	config.Args = append(config.Args, names...)
	config.Doit.Set(config.NS, doctl.ArgRegionSlug, "ams3")
	config.Doit.Set(config.NS, doctl.ArgSizeSlug, "gpu-h100x1-80gb")
	config.Doit.Set(config.NS, doctl.ArgImage, "image")
}

func TestDropletCreatePartialFailureShowsSuccesses(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		failReq := gpuPartialCreateNamedRequest(testPartialCreateFailName)
		okReq := gpuPartialCreateNamedRequest(testPartialCreateOKName)
		okDroplet := gpuPartialCreateOKDroplet("")

		tm.droplets.EXPECT().Create(failReq).Return(nil, errors.New("creating this/these droplet(s) will exceed your GPU limit"))
		tm.droplets.EXPECT().Create(okReq).Return(okDroplet, nil)

		var out bytes.Buffer
		config.Out = &out
		configureGPUPartialCreate(config, testPartialCreateFailName, testPartialCreateOKName)

		err := RunDropletCreate(config)
		assert.Error(t, err)
		assert.Contains(t, err.Error(), testPartialCreateFailName)
		assert.Contains(t, err.Error(), "GPU limit")
		assert.Contains(t, out.String(), strconv.Itoa(testPartialCreateOKID))
		assert.Contains(t, out.String(), testPartialCreateOKName)
	})
}

func TestDropletCreateAllFailuresProducesNoTable(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		one := gpuPartialCreateNamedRequest(testPartialCreateFailName)
		two := gpuPartialCreateNamedRequest(testPartialCreateOKName)

		tm.droplets.EXPECT().Create(one).Return(nil, errors.New("creating this/these droplet(s) will exceed your GPU limit"))
		tm.droplets.EXPECT().Create(two).Return(nil, errors.New("creating this/these droplet(s) will exceed your GPU limit"))

		var out bytes.Buffer
		config.Out = &out
		configureGPUPartialCreate(config, testPartialCreateFailName, testPartialCreateOKName)

		err := RunDropletCreate(config)
		assert.Error(t, err)
		assert.Contains(t, err.Error(), testPartialCreateFailName)
		assert.Contains(t, err.Error(), testPartialCreateOKName)
		assert.Contains(t, err.Error(), "GPU limit")
		assert.Empty(t, out.String())

		// Text-mode rendering must keep every sibling failure, not only the
		// first leaf errors.As would pick from the join.
		rendered := formatStructuredError(ui.Plain(io.Discard, io.Discard), err)
		assert.Contains(t, rendered, testPartialCreateFailName)
		assert.Contains(t, rendered, testPartialCreateOKName)
	})
}

func TestDropletCreatePartialFailureProjectAssignErrorShowsSuccesses(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		projectUUID := "00000000-0000-4000-8000-000000000000"
		failReq := gpuPartialCreateNamedRequest(testPartialCreateFailName)
		okReq := gpuPartialCreateNamedRequest(testPartialCreateOKName)
		okDroplet := gpuPartialCreateOKDroplet("")

		tm.droplets.EXPECT().Create(failReq).Return(nil, errors.New("creating this/these droplet(s) will exceed your GPU limit"))
		tm.droplets.EXPECT().Create(okReq).Return(okDroplet, nil)
		tm.projects.EXPECT().Get(projectUUID).Return(&testProject, nil)
		tm.projects.EXPECT().
			AssignResources(projectUUID, []string{okDroplet.URN()}).
			Return(do.ProjectResources{}, errors.New("project assign failed"))

		var out bytes.Buffer
		config.Out = &out
		configureGPUPartialCreate(config, testPartialCreateFailName, testPartialCreateOKName)
		config.Doit.Set(config.NS, doctl.ArgProjectID, projectUUID)

		err := RunDropletCreate(config)
		assert.Error(t, err)
		assert.Contains(t, err.Error(), testPartialCreateFailName)
		assert.Contains(t, err.Error(), "GPU limit")
		assert.Contains(t, err.Error(), "project assign failed")
		assert.Contains(t, out.String(), strconv.Itoa(testPartialCreateOKID))
		assert.Contains(t, out.String(), testPartialCreateOKName)
	})
}

func TestDropletCreatePartialFailureWithWaitShowsSuccesses(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		failReq := gpuPartialCreateNamedRequest(testPartialCreateFailName)
		okReq := gpuPartialCreateNamedRequest(testPartialCreateOKName)
		okDroplet := gpuPartialCreateOKDroplet("new")
		active := gpuPartialCreateOKDroplet("active")

		tm.droplets.EXPECT().Create(failReq).Return(nil, errors.New("creating this/these droplet(s) will exceed your GPU limit"))
		tm.droplets.EXPECT().Create(okReq).Return(okDroplet, nil)
		tm.droplets.EXPECT().Get(testPartialCreateOKID).Return(active, nil)

		var out, errOut bytes.Buffer
		withUIEnv(t, ui.Plain(&out, &errOut))
		config.Out = &out
		configureGPUPartialCreate(config, testPartialCreateFailName, testPartialCreateOKName)
		config.Doit.Set(config.NS, doctl.ArgCommandWait, true)

		err := RunDropletCreate(config)
		assert.Error(t, err)
		// Create failures were already warned before wait; text mode should
		// point at those warnings instead of reprinting a full create block.
		assert.Contains(t, err.Error(), "see warnings above")
		assert.Contains(t, err.Error(), "GPU limit") // still in Error() for JSON detail
		rendered := formatStructuredError(ui.Plain(io.Discard, io.Discard), err)
		assert.Contains(t, rendered, "see warnings above")
		assert.NotContains(t, rendered, "GPU limit")
		assert.Contains(t, out.String(), strconv.Itoa(testPartialCreateOKID))
		assert.Contains(t, out.String(), testPartialCreateOKName)

		// Pre-wait warnings must name the success and the failure so a long
		// --wait (or Ctrl-C during it) cannot hide them.
		assert.Contains(t, errOut.String(), fmt.Sprintf("%s (%d)", testPartialCreateOKName, testPartialCreateOKID))
		assert.Contains(t, errOut.String(), testPartialCreateFailName)
		assert.Contains(t, errOut.String(), "GPU limit")
	})
}

func TestDropletCreateWithBackupPolicy(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		dropletPolicy := godo.DropletBackupPolicyRequest{
			Plan:    "weekly",
			Weekday: "SAT",
			Hour:    godo.PtrTo(0),
		}
		volumeUUID := "00000000-0000-4000-8000-000000000000"
		vpcUUID := "00000000-0000-4000-8000-000000000000"
		dcr := &godo.DropletCreateRequest{
			Name:    "droplet",
			Region:  "dev0",
			Size:    "1gb",
			Image:   godo.DropletCreateImage{ID: 0, Slug: "image"},
			SSHKeys: []godo.DropletCreateSSHKey{},
			Volumes: []godo.DropletCreateVolume{
				{Name: "test-volume"},
				{ID: volumeUUID},
			},
			Backups:           true,
			IPv6:              false,
			PrivateNetworking: false,
			Monitoring:        false,
			VPCUUID:           vpcUUID,
			UserData:          "#cloud-config",
			Tags:              []string{"one", "two"},
			BackupPolicy:      &dropletPolicy,
		}

		tm.droplets.EXPECT().Create(dcr).Return(&testDroplet, nil)

		config.Args = append(config.Args, "droplet")

		config.Doit.Set(config.NS, doctl.ArgRegionSlug, "dev0")
		config.Doit.Set(config.NS, doctl.ArgSizeSlug, "1gb")
		config.Doit.Set(config.NS, doctl.ArgImage, "image")
		config.Doit.Set(config.NS, doctl.ArgUserData, "#cloud-config")
		config.Doit.Set(config.NS, doctl.ArgVPCUUID, vpcUUID)
		config.Doit.Set(config.NS, doctl.ArgVolumeList, []string{"test-volume", volumeUUID})
		config.Doit.Set(config.NS, doctl.ArgTagNames, []string{"one", "two"})
		config.Doit.Set(config.NS, doctl.ArgBackups, true)
		config.Doit.Set(config.NS, doctl.ArgDropletBackupPolicyPlan, dropletPolicy.Plan)
		config.Doit.Set(config.NS, doctl.ArgDropletBackupPolicyWeekday, dropletPolicy.Weekday)
		config.Doit.Set(config.NS, doctl.ArgDropletBackupPolicyHour, dropletPolicy.Hour)

		err := RunDropletCreate(config)
		assert.NoError(t, err)
	})
}

func TestDropletCreateWithTag(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		dcr := &godo.DropletCreateRequest{
			Name:              "droplet",
			Region:            "dev0",
			Size:              "1gb",
			Image:             godo.DropletCreateImage{ID: 0, Slug: "image"},
			SSHKeys:           []godo.DropletCreateSSHKey{},
			Backups:           false,
			IPv6:              false,
			PrivateNetworking: false,
			UserData:          "#cloud-config",
			Tags:              []string{"my-tag"}}
		tm.droplets.EXPECT().Create(dcr).Return(&testDroplet, nil)

		config.Args = append(config.Args, "droplet")

		config.Doit.Set(config.NS, doctl.ArgRegionSlug, "dev0")
		config.Doit.Set(config.NS, doctl.ArgSizeSlug, "1gb")
		config.Doit.Set(config.NS, doctl.ArgImage, "image")
		config.Doit.Set(config.NS, doctl.ArgUserData, "#cloud-config")
		config.Doit.Set(config.NS, doctl.ArgTagName, "my-tag")

		err := RunDropletCreate(config)
		assert.NoError(t, err)
	})
}

func TestDropletCreateUserDataFile(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		userData := `
coreos:
  etcd2:
    discovery: https://discovery.etcd.io/<token>
    advertise-client-urls: http://$private_ipv4:2379,http://$private_ipv4:4001
    initial-advertise-peer-urls: http://$private_ipv4:2380
    listen-client-urls: http://0.0.0.0:2379,http://0.0.0.0:4001
    listen-peer-urls: http://$private_ipv4:2380
  units:
    - name: etcd2.service
      command: start
    - name: fleet.service
      command: start
`

		tmpFile, err := os.CreateTemp(t.TempDir(), "doctlDropletsTest-*.yml")
		assert.NoError(t, err)

		_, err = tmpFile.WriteString(userData)
		assert.NoError(t, err)

		err = tmpFile.Close()
		assert.NoError(t, err)

		dcr := &godo.DropletCreateRequest{
			Name:   "droplet",
			Region: "dev0",
			Size:   "1gb",
			Image: godo.DropletCreateImage{
				ID:   0,
				Slug: "image",
			},
			SSHKeys:           []godo.DropletCreateSSHKey{},
			Backups:           false,
			IPv6:              false,
			PrivateNetworking: false,
			UserData:          userData,
		}
		tm.droplets.EXPECT().Create(dcr).Return(&testDroplet, nil)

		config.Args = append(config.Args, "droplet")

		config.Doit.Set(config.NS, doctl.ArgRegionSlug, "dev0")
		config.Doit.Set(config.NS, doctl.ArgSizeSlug, "1gb")
		config.Doit.Set(config.NS, doctl.ArgImage, "image")
		config.Doit.Set(config.NS, doctl.ArgUserDataFile, tmpFile.Name())

		err = RunDropletCreate(config)
		assert.NoError(t, err)
	})
}

func TestDropletCreateWithProjectID(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		projectUUID := "00000000-0000-4000-8000-000000000000"

		dcr := &godo.DropletCreateRequest{
			Name:    "droplet",
			Region:  "dev0",
			Size:    "1gb",
			Image:   godo.DropletCreateImage{ID: 0, Slug: "image"},
			SSHKeys: []godo.DropletCreateSSHKey{},
		}
		tm.droplets.EXPECT().Create(dcr).Return(&testDroplet, nil)
		tm.projects.EXPECT().Get(projectUUID).Return(&testProject, nil)
		tm.projects.EXPECT().
			AssignResources(projectUUID, []string{testDroplet.URN()}).
			Return(do.ProjectResources{}, nil)

		config.Args = append(config.Args, "droplet")
		config.Doit.Set(config.NS, doctl.ArgRegionSlug, "dev0")
		config.Doit.Set(config.NS, doctl.ArgSizeSlug, "1gb")
		config.Doit.Set(config.NS, doctl.ArgImage, "image")
		config.Doit.Set(config.NS, doctl.ArgProjectID, projectUUID)

		err := RunDropletCreate(config)
		assert.NoError(t, err)
	})
}

func TestProjectsValidOrInvalidUUID(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		projectUUID := "ab06e011-6dd1-4034-9293-201f71aba299"
		tm.projects.EXPECT().Get(projectUUID).Return(&testProject, nil)
		err := ValidateProjectUUID(config, "ab06e011-6dd1-4034-9293-201f71aba299")
		assert.NoError(t, err)
	})
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		err := ValidateProjectUUID(config, "ab06e011-6dd1-4034-9293-201f71-by299")
		assert.Error(t, err)
	})
}

func TestDropletDelete(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		tm.droplets.EXPECT().Delete(1).Return(nil)

		config.Args = append(config.Args, strconv.Itoa(testDroplet.ID))
		config.Doit.Set(config.NS, doctl.ArgForce, true)

		err := RunDropletDelete(config)
		assert.NoError(t, err)

	})
}

func TestDropletDeleteByTag_DropletsExist(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		tm.droplets.EXPECT().ListByTag("my-tag").Return(testDropletList, nil)
		tm.droplets.EXPECT().DeleteByTag("my-tag").Return(nil)

		config.Doit.Set(config.NS, doctl.ArgTagName, "my-tag")
		config.Doit.Set(config.NS, doctl.ArgForce, true)

		err := RunDropletDelete(config)
		assert.NoError(t, err)
	})
}

func TestDropletDeleteByTag_DropletsMissing(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		tm.droplets.EXPECT().ListByTag("my-tag").Return(do.Droplets{}, nil)

		var buf bytes.Buffer
		config.Out = &buf
		config.Doit.Set(config.NS, doctl.ArgTagName, "my-tag")
		config.Doit.Set(config.NS, doctl.ArgForce, true)

		err := RunDropletDelete(config)
		assert.NoError(t, err)
		assert.Contains(t, buf.String(), "Nothing to delete")
	})
}

func TestDropletDeleteRepeatedID(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		tm.droplets.EXPECT().Delete(1).Return(nil).Times(1)

		id := strconv.Itoa(testDroplet.ID)
		config.Args = append(config.Args, id, id)
		config.Doit.Set(config.NS, doctl.ArgForce, true)

		err := RunDropletDelete(config)
		assert.NoError(t, err)
	})
}

func TestDropletDeleteByName(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		tm.droplets.EXPECT().List().Return(testDropletList, nil)
		tm.droplets.EXPECT().Delete(1).Return(nil)

		config.Args = append(config.Args, testDroplet.Name)
		config.Doit.Set(config.NS, doctl.ArgForce, true)

		err := RunDropletDelete(config)
		assert.NoError(t, err)
	})
}

func TestDropletDeleteByName_Ambiguous(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		list := do.Droplets{testDroplet, testDroplet}
		tm.droplets.EXPECT().List().Return(list, nil)

		config.Args = append(config.Args, testDroplet.Name)
		config.Doit.Set(config.NS, doctl.ArgForce, true)

		err := RunDropletDelete(config)
		t.Log(err)
		assert.Error(t, err)
	})
}

func TestDropletDelete_MixedNameAndType(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		tm.droplets.EXPECT().List().Return(testDropletList, nil)
		tm.droplets.EXPECT().Delete(1).Return(nil).Times(1)

		id := strconv.Itoa(testDroplet.ID)
		config.Args = append(config.Args, id, testDroplet.Name)
		config.Doit.Set(config.NS, doctl.ArgForce, true)

		err := RunDropletDelete(config)
		assert.NoError(t, err)
	})

}

func TestDropletGet(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		tm.droplets.EXPECT().Get(testDroplet.ID).Return(&testDroplet, nil)

		config.Args = append(config.Args, strconv.Itoa(testDroplet.ID))

		err := RunDropletGet(config)
		assert.NoError(t, err)
	})
}

func TestDropletGet_Template(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		tm.droplets.EXPECT().Get(testDroplet.ID).Return(&testDroplet, nil)

		config.Args = append(config.Args, strconv.Itoa(testDroplet.ID))
		config.Doit.Set(config.NS, doctl.ArgTemplate, "{{.Name}}")

		err := RunDropletGet(config)
		assert.NoError(t, err)
	})
}

func TestDropletKernelList(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		tm.droplets.EXPECT().Kernels(testDroplet.ID).Return(testKernelList, nil)

		config.Args = append(config.Args, "1")

		err := RunDropletKernels(config)
		assert.NoError(t, err)
	})
}

func TestDropletListPendingReclaim(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		reclaims := do.DropletPendingReclaims{
			{DropletPendingReclaim: &godo.DropletPendingReclaim{
				DropletID:          testDroplet.ID,
				EstimatedReclaimAt: time.Date(2026, 12, 9, 18, 30, 0, 0, time.UTC),
			}},
		}
		tm.droplets.EXPECT().ListPendingReclaim().Return(reclaims, nil)

		err := RunDropletListPendingReclaim(config)
		assert.NoError(t, err)
	})
}

func TestDropletNeighbors(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		tm.droplets.EXPECT().Neighbors(testDroplet.ID).Return(testDropletList, nil)

		config.Args = append(config.Args, "1")

		err := RunDropletNeighbors(config)
		assert.NoError(t, err)
	})
}

func TestDropletSnapshotList(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		tm.droplets.EXPECT().Snapshots(testDroplet.ID).Return(testImageList, nil)

		config.Args = append(config.Args, "1")

		err := RunDropletSnapshots(config)
		assert.NoError(t, err)
	})
}

func TestDropletsList(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		tm.droplets.EXPECT().List().Return(testDropletList, nil)

		err := RunDropletList(config)
		assert.NoError(t, err)
	})
}

func TestDropletsListByTag(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		tm.droplets.EXPECT().ListByTag("my-tag").Return(testDropletList, nil)

		config.Doit.Set(config.NS, doctl.ArgTagName, "my-tag")

		err := RunDropletList(config)
		assert.NoError(t, err)
	})
}

func TestDropletsListGPUs(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		tm.droplets.EXPECT().ListWithGPUs().Return(testDropletList, nil)

		config.Doit.Set(config.NS, doctl.ArgGPUs, true)
		err := RunDropletList(config)
		assert.NoError(t, err)
	})
}

func TestDropletsTag(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		trr := &godo.TagResourcesRequest{
			Resources: []godo.Resource{
				{ID: "1", Type: godo.DropletResourceType},
			},
		}
		tm.tags.EXPECT().TagResources("my-tag", trr).Return(nil)

		config.Args = append(config.Args, "1")
		config.Doit.Set(config.NS, doctl.ArgTagName, "my-tag")

		err := RunDropletTag(config)
		assert.NoError(t, err)
	})
}

func TestDropletsListGPUsAndTagsExclusive(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		config.Doit.Set(config.NS, doctl.ArgGPUs, true)
		config.Doit.Set(config.NS, doctl.ArgTagName, "my-tag")
		err := RunDropletList(config)
		assert.Error(t, err)
	})
}

func TestDropletsTagMultiple(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		trr := &godo.TagResourcesRequest{
			Resources: []godo.Resource{
				{ID: "1", Type: godo.DropletResourceType},
				{ID: "2", Type: godo.DropletResourceType},
			},
		}
		tm.tags.EXPECT().TagResources("my-tag", trr).Return(nil)

		config.Args = append(config.Args, "1")
		config.Args = append(config.Args, "2")
		config.Doit.Set(config.NS, doctl.ArgTagName, "my-tag")

		err := RunDropletTag(config)
		assert.NoError(t, err)
	})
}

func TestDropletsTagByName(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		trr := &godo.TagResourcesRequest{
			Resources: []godo.Resource{
				{ID: "1", Type: godo.DropletResourceType},
			},
		}
		tm.tags.EXPECT().TagResources("my-tag", trr).Return(nil)
		tm.droplets.EXPECT().List().Return(testDropletList, nil)

		config.Args = append(config.Args, testDroplet.Name)
		config.Doit.Set(config.NS, doctl.ArgTagName, "my-tag")

		err := RunDropletTag(config)
		assert.NoError(t, err)
	})
}

func TestDropletsTagMultipleNameAndID(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		trr := &godo.TagResourcesRequest{
			Resources: []godo.Resource{
				{ID: "1", Type: godo.DropletResourceType},
				{ID: "3", Type: godo.DropletResourceType},
			},
		}
		tm.tags.EXPECT().TagResources("my-tag", trr).Return(nil)
		tm.droplets.EXPECT().List().Return(testDropletList, nil)

		config.Args = append(config.Args, testDroplet.Name)
		config.Args = append(config.Args, strconv.Itoa(anotherTestDroplet.ID))
		config.Doit.Set(config.NS, doctl.ArgTagName, "my-tag")

		err := RunDropletTag(config)
		assert.NoError(t, err)
	})
}

func TestDropletsUntag(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		urr := &godo.UntagResourcesRequest{
			Resources: []godo.Resource{
				{ID: "1", Type: godo.DropletResourceType},
			},
		}

		tm.tags.EXPECT().UntagResources("my-tag", urr).Return(nil)
		tm.droplets.EXPECT().List().Return(testDropletList, nil)

		config.Args = []string{testDroplet.Name}
		config.Doit.Set(config.NS, doctl.ArgTagName, "my-tag")

		err := RunDropletUntag(config)
		assert.NoError(t, err)
	})
}

func Test_extractSSHKey(t *testing.T) {
	cases := []struct {
		in       []string
		expected []godo.DropletCreateSSHKey
	}{
		{
			in:       []string{"1"},
			expected: []godo.DropletCreateSSHKey{{ID: 1}},
		},
		{
			in:       []string{"fingerprint"},
			expected: []godo.DropletCreateSSHKey{{Fingerprint: "fingerprint"}},
		},
		{
			in:       []string{"1", "2"},
			expected: []godo.DropletCreateSSHKey{{ID: 1}, {ID: 2}},
		},
		{
			in:       []string{"1", "fingerprint"},
			expected: []godo.DropletCreateSSHKey{{ID: 1}, {Fingerprint: "fingerprint"}},
		},
	}

	for _, c := range cases {
		got := extractSSHKeys(c.in)
		assert.Equal(t, c.expected, got)
	}
}

func TestDropletOneClickListNoType(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		tm.oneClick.EXPECT().List("droplet").Return(testDropletOneClickList, nil)
		err := RunDropletOneClickList(config)
		assert.NoError(t, err)
	})
}

func TestDropletCreateWithAgent(t *testing.T) {
	boolF := false
	boolT := true
	tests := []struct {
		name  string
		agent *bool
	}{
		{
			name:  "with droplet-agent true",
			agent: &boolT,
		},
		{
			name:  "with droplet-agent false",
			agent: &boolF,
		},
		{
			name:  "with droplet-agent unset",
			agent: &boolF,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
				dcr := &godo.DropletCreateRequest{
					Name:              "droplet",
					Region:            "nyc3",
					Size:              "s-1gb-1vcpu",
					Image:             godo.DropletCreateImage{ID: 0, Slug: "image"},
					SSHKeys:           []godo.DropletCreateSSHKey{},
					Backups:           false,
					IPv6:              false,
					PrivateNetworking: false,
				}
				if tt.agent != nil {
					dcr.WithDropletAgent = tt.agent
				}

				tm.droplets.EXPECT().Create(dcr).Return(&testDroplet, nil)

				config.Args = append(config.Args, "droplet")
				config.Doit.Set(config.NS, doctl.ArgRegionSlug, "nyc3")
				config.Doit.Set(config.NS, doctl.ArgSizeSlug, "s-1gb-1vcpu")
				config.Doit.Set(config.NS, doctl.ArgImage, "image")
				if tt.agent != nil {
					config.Doit.Set(config.NS, doctl.ArgDropletAgent, tt.agent)
				}

				err := RunDropletCreate(config)
				assert.NoError(t, err)
			})
		})
	}
}

func TestDropletCreateWithPublicNetworking(t *testing.T) {
	boolF := false
	boolT := true
	tests := []struct {
		name             string
		publicNetworking *bool
	}{
		{
			name:             "with public-networking true",
			publicNetworking: &boolT,
		},
		{
			name:             "with public-networking false",
			publicNetworking: &boolF,
		},
		{
			name:             "with public-networking unset",
			publicNetworking: &boolT,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
				dcr := &godo.DropletCreateRequest{
					Name:              "droplet",
					Region:            "nyc3",
					Size:              "s-1gb-1vcpu",
					Image:             godo.DropletCreateImage{ID: 0, Slug: "image"},
					SSHKeys:           []godo.DropletCreateSSHKey{},
					Backups:           false,
					IPv6:              false,
					PrivateNetworking: false,
					PublicNetworking:  tt.publicNetworking,
				}

				tm.droplets.EXPECT().Create(dcr).Return(&testDroplet, nil)

				config.Args = append(config.Args, "droplet")
				config.Doit.Set(config.NS, doctl.ArgRegionSlug, "nyc3")
				config.Doit.Set(config.NS, doctl.ArgSizeSlug, "s-1gb-1vcpu")
				config.Doit.Set(config.NS, doctl.ArgImage, "image")
				if tt.publicNetworking != nil {
					config.Doit.Set(config.NS, doctl.ArgPublicNetworking, tt.publicNetworking)
				}

				err := RunDropletCreate(config)
				assert.NoError(t, err)
			})
		})
	}
}

func TestDropletGetBackupPolicy(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		tm.droplets.EXPECT().GetBackupPolicy(testDropletBackupPolicy.DropletID).Return(&testDropletBackupPolicy, nil)

		config.Args = append(config.Args, strconv.Itoa(testDropletBackupPolicy.DropletID))

		err := RunDropletGetBackupPolicy(config)
		assert.NoError(t, err)
	})
}

func TestDropletListBackupPolicies(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		tm.droplets.EXPECT().ListBackupPolicies().Return(testDropletBackupPolicies, nil)
		err := RunDropletListBackupPolicies(config)
		assert.NoError(t, err)
	})
}

func TestDropletListSupportedBackupPolicies(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		tm.droplets.EXPECT().ListSupportedBackupPolicies().Return(testDropletSupportedBackupPolicies, nil)
		err := RunDropletListSupportedBackupPolicies(config)
		assert.NoError(t, err)
	})
}
