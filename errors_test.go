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

package doctl

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestMissingArgsErr(t *testing.T) {
	err := NewMissingArgsErr("test-cmd")
	assert.Equal(t, "(test-cmd) command is missing required arguments", err.Error())
}

func TestMissingArgsErrWithUsage(t *testing.T) {
	err := &MissingArgsErr{Command: "files.upload", Usage: "doctl sandbox files upload <sandbox-id> <local-path> <remote-path>", Got: 1}
	assert.Equal(t, "(files.upload) command is missing required arguments (got 1): usage: doctl sandbox files upload <sandbox-id> <local-path> <remote-path>", err.Error())
}
