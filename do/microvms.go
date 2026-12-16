/*
Copyright 2025 The Doctl Authors All rights reserved.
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

package do

import (
	"context"

	"github.com/digitalocean/godo"
)

// MicroVM wraps a godo.MicroVM.
type MicroVM struct {
	*godo.MicroVM
}

// MicroVMs is a slice of MicroVM.
type MicroVMs []MicroVM

// MicroVMCheckpoint wraps a godo.MicroVMCheckpoint.
type MicroVMCheckpoint struct {
	*godo.MicroVMCheckpoint
}

// MicroVMCheckpoints is a slice of MicroVMCheckpoint.
type MicroVMCheckpoints []MicroVMCheckpoint

//go:generate go run go.uber.org/mock/mockgen -source microvms.go -package=mocks -destination mocks/MicroVMsService.go MicroVMsService

// MicroVMListFilter selects which MicroVMs List returns. Empty fields are
// omitted. Set fields combine with logical AND.
type MicroVMListFilter struct {
	Region  string
	Name    string
	TagName string
	// ForkID selects the copies one fork created; ForkedFrom, the MicroVMs
	// forked from a MicroVM.
	ForkID     string
	ForkedFrom string
}

// MicroVMFork is an accepted fork: the copies, in creating, the id of the
// fork, and the checkpoint the copies start from.
type MicroVMFork struct {
	MicroVMs     MicroVMs
	ForkID       string
	CheckpointID string
}

// MicroVMsService is an interface for interacting with DigitalOcean's
// MicroVM API.
type MicroVMsService interface {
	List(filter MicroVMListFilter) (MicroVMs, error)
	Get(id string) (*MicroVM, error)
	Create(req *godo.MicroVMCreateRequest) (*MicroVM, error)
	Update(id string, req *godo.MicroVMUpdateRequest) (*MicroVM, error)
	Fork(id string, req *godo.MicroVMForkRequest) (*MicroVMFork, error)
	Pause(id string) (*MicroVM, error)
	Resume(id string) (*MicroVM, error)
	Delete(id string) error

	AddURL(microVMID string, req *godo.MicroVMURLCreateRequest) (*godo.MicroVMURL, error)
	RemoveURL(microVMID, urlID string) error

	// CreateAccessToken returns the token value once. ListAccessTokens never
	// returns it.
	CreateAccessToken(microVMID string, req *godo.MicroVMAccessTokenCreateRequest) (*godo.MicroVMAccessTokenCreated, error)
	ListAccessTokens(microVMID string) ([]godo.MicroVMAccessToken, error)
	RevokeAccessToken(microVMID, tokenID string) error

	ListCheckpoints(microVMID string) (MicroVMCheckpoints, error)
	CreateCheckpoint(microVMID string, req *godo.MicroVMCheckpointCreateRequest) (*MicroVMCheckpoint, error)
	CreateCheckpointFromImage(req *godo.MicroVMCheckpointFromImageCreateRequest) (*MicroVMCheckpoint, error)
	GetCheckpoint(id string) (*MicroVMCheckpoint, error)
	DeleteCheckpoint(id string) error

	GetCreateOptions() (*godo.MicroVMCreateOptions, error)

	Exec(id string, req *godo.MicroVMExecRequest) (*godo.MicroVMExecResult, error)
	ConsoleURL(id string, opt *godo.MicroVMConsoleOptions) (string, error)
	PortForwardURL(id string, port int) (string, error)

	UploadFile(id string, req *godo.MicroVMFileUploadRequest) (*godo.MicroVMFileInfo, error)
	// DownloadFile streams a file out of the MicroVM. The caller must read
	// Body to EOF and Close it; Body verifies the SHA-256 digest at EOF.
	DownloadFile(id, path string) (*godo.MicroVMFileDownload, error)
}

type microVMsService struct {
	client *godo.Client
}

var _ MicroVMsService = &microVMsService{}

// NewMicroVMsService builds a MicroVMsService backed by the provided
// godo client.
func NewMicroVMsService(client *godo.Client) MicroVMsService {
	return &microVMsService{client: client}
}

func (s *microVMsService) List(filter MicroVMListFilter) (MicroVMs, error) {
	base := &godo.ListMicroVMsOptions{
		Region:     filter.Region,
		Name:       filter.Name,
		TagName:    filter.TagName,
		ForkID:     filter.ForkID,
		ForkedFrom: filter.ForkedFrom,
	}
	f := func(opt *godo.ListOptions) ([]any, *godo.Response, error) {
		listOpt := *base
		if opt != nil {
			listOpt.ListOptions = *opt
		}
		list, resp, err := s.client.MicroVMs.ListFiltered(context.TODO(), &listOpt)
		if err != nil {
			return nil, nil, err
		}

		si := make([]any, len(list))
		for i := range list {
			si[i] = list[i]
		}

		return si, resp, err
	}

	si, err := PaginateResp(f)
	if err != nil {
		return nil, err
	}

	list := make(MicroVMs, len(si))
	for i := range si {
		md := si[i].(godo.MicroVM)
		list[i] = MicroVM{MicroVM: &md}
	}
	return list, nil
}

func (s *microVMsService) Get(id string) (*MicroVM, error) {
	md, _, err := s.client.MicroVMs.Get(context.TODO(), id)
	if err != nil {
		return nil, err
	}
	return &MicroVM{MicroVM: md}, nil
}

func (s *microVMsService) Create(req *godo.MicroVMCreateRequest) (*MicroVM, error) {
	md, _, err := s.client.MicroVMs.Create(context.TODO(), req)
	if err != nil {
		return nil, err
	}
	return &MicroVM{MicroVM: md}, nil
}

func (s *microVMsService) Update(id string, req *godo.MicroVMUpdateRequest) (*MicroVM, error) {
	md, _, err := s.client.MicroVMs.Update(context.TODO(), id, req)
	if err != nil {
		return nil, err
	}
	return &MicroVM{MicroVM: md}, nil
}

func (s *microVMsService) Fork(id string, req *godo.MicroVMForkRequest) (*MicroVMFork, error) {
	f, _, err := s.client.MicroVMs.Fork(context.TODO(), id, req)
	if err != nil {
		return nil, err
	}
	out := &MicroVMFork{ForkID: f.ForkID, CheckpointID: f.CheckpointID, MicroVMs: make(MicroVMs, len(f.MicroVMs))}
	for i := range f.MicroVMs {
		out.MicroVMs[i] = MicroVM{MicroVM: &f.MicroVMs[i]}
	}
	return out, nil
}

func (s *microVMsService) Pause(id string) (*MicroVM, error) {
	md, _, err := s.client.MicroVMs.Pause(context.TODO(), id)
	if err != nil {
		return nil, err
	}
	return &MicroVM{MicroVM: md}, nil
}

func (s *microVMsService) Resume(id string) (*MicroVM, error) {
	md, _, err := s.client.MicroVMs.Resume(context.TODO(), id)
	if err != nil {
		return nil, err
	}
	return &MicroVM{MicroVM: md}, nil
}

func (s *microVMsService) Delete(id string) error {
	_, err := s.client.MicroVMs.Delete(context.TODO(), id)
	return err
}

func (s *microVMsService) AddURL(microVMID string, req *godo.MicroVMURLCreateRequest) (*godo.MicroVMURL, error) {
	u, _, err := s.client.MicroVMs.AddURL(context.TODO(), microVMID, req)
	if err != nil {
		return nil, err
	}
	return u, nil
}

func (s *microVMsService) RemoveURL(microVMID, urlID string) error {
	_, err := s.client.MicroVMs.RemoveURL(context.TODO(), microVMID, urlID)
	return err
}

func (s *microVMsService) CreateAccessToken(microVMID string, req *godo.MicroVMAccessTokenCreateRequest) (*godo.MicroVMAccessTokenCreated, error) {
	t, _, err := s.client.MicroVMs.CreateAccessToken(context.TODO(), microVMID, req)
	if err != nil {
		return nil, err
	}
	return t, nil
}

func (s *microVMsService) ListAccessTokens(microVMID string) ([]godo.MicroVMAccessToken, error) {
	list, _, err := s.client.MicroVMs.ListAccessTokens(context.TODO(), microVMID)
	if err != nil {
		return nil, err
	}
	return list, nil
}

func (s *microVMsService) RevokeAccessToken(microVMID, tokenID string) error {
	_, err := s.client.MicroVMs.RevokeAccessToken(context.TODO(), microVMID, tokenID)
	return err
}

func (s *microVMsService) ListCheckpoints(microVMID string) (MicroVMCheckpoints, error) {
	f := func(opt *godo.ListOptions) ([]any, *godo.Response, error) {
		listOpt := &godo.ListMicroVMCheckpointsOptions{
			ListOptions: *opt,
			MicroVMID:   microVMID,
		}
		list, resp, err := s.client.MicroVMs.ListCheckpoints(context.TODO(), listOpt)
		if err != nil {
			return nil, nil, err
		}

		si := make([]any, len(list))
		for i := range list {
			si[i] = list[i]
		}

		return si, resp, err
	}

	si, err := PaginateResp(f)
	if err != nil {
		return nil, err
	}

	list := make(MicroVMCheckpoints, len(si))
	for i := range si {
		cp := si[i].(godo.MicroVMCheckpoint)
		list[i] = MicroVMCheckpoint{MicroVMCheckpoint: &cp}
	}
	return list, nil
}

func (s *microVMsService) CreateCheckpoint(microVMID string, req *godo.MicroVMCheckpointCreateRequest) (*MicroVMCheckpoint, error) {
	cp, _, err := s.client.MicroVMs.CreateCheckpoint(context.TODO(), microVMID, req)
	if err != nil {
		return nil, err
	}
	return &MicroVMCheckpoint{MicroVMCheckpoint: cp}, nil
}

func (s *microVMsService) CreateCheckpointFromImage(req *godo.MicroVMCheckpointFromImageCreateRequest) (*MicroVMCheckpoint, error) {
	cp, _, err := s.client.MicroVMs.CreateCheckpointFromImage(context.TODO(), req)
	if err != nil {
		return nil, err
	}
	return &MicroVMCheckpoint{MicroVMCheckpoint: cp}, nil
}

func (s *microVMsService) GetCheckpoint(id string) (*MicroVMCheckpoint, error) {
	cp, _, err := s.client.MicroVMs.GetCheckpoint(context.TODO(), id)
	if err != nil {
		return nil, err
	}
	return &MicroVMCheckpoint{MicroVMCheckpoint: cp}, nil
}

func (s *microVMsService) DeleteCheckpoint(id string) error {
	_, err := s.client.MicroVMs.DeleteCheckpoint(context.TODO(), id)
	return err
}

func (s *microVMsService) GetCreateOptions() (*godo.MicroVMCreateOptions, error) {
	opts, _, err := s.client.MicroVMs.GetCreateOptions(context.TODO())
	return opts, err
}

func (s *microVMsService) Exec(id string, req *godo.MicroVMExecRequest) (*godo.MicroVMExecResult, error) {
	result, _, err := s.client.MicroVMs.Exec(context.TODO(), id, req)
	return result, err
}

func (s *microVMsService) ConsoleURL(id string, opt *godo.MicroVMConsoleOptions) (string, error) {
	return s.client.MicroVMs.ConsoleURL(id, opt)
}

func (s *microVMsService) PortForwardURL(id string, port int) (string, error) {
	return s.client.MicroVMs.PortForwardURL(id, port)
}

func (s *microVMsService) UploadFile(id string, req *godo.MicroVMFileUploadRequest) (*godo.MicroVMFileInfo, error) {
	info, _, err := s.client.MicroVMs.UploadFile(context.TODO(), id, req)
	return info, err
}

func (s *microVMsService) DownloadFile(id, path string) (*godo.MicroVMFileDownload, error) {
	dl, _, err := s.client.MicroVMs.DownloadFile(context.TODO(), id, path)
	return dl, err
}
