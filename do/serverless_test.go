/*
Copyright 2026 The Doctl Authors All rights reserved.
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
	"fmt"
	"os"
	"os/exec"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestServerlessExec(t *testing.T) {
	switch os.Getenv("DOCTL_TEST_SERVERLESS_PLUGIN") {
	case "no-output":
		fmt.Fprintln(os.Stderr, "plugin startup failed")
		os.Exit(42)
	case "structured-error":
		fmt.Println(`{"error":"deployment failed","captured":["deployment transcript"]}`)
		os.Exit(42)
	}

	plugin := func(mode string) *exec.Cmd {
		cmd := exec.Command(os.Args[0], "-test.run=^TestServerlessExec$")
		cmd.Env = append(os.Environ(), "DOCTL_TEST_SERVERLESS_PLUGIN="+mode)
		return cmd
	}
	s := &serverlessService{}

	t.Run("failed plugin without output", func(t *testing.T) {
		output, err := s.Exec(plugin("no-output"))
		assert.Empty(t, output)
		var exitErr *exec.ExitError
		require.ErrorAs(t, err, &exitErr)
		assert.Equal(t, 42, exitErr.ExitCode())
		assert.ErrorContains(t, err, "serverless plugin exited without producing output")
	})

	t.Run("failed plugin with structured output", func(t *testing.T) {
		output, err := s.Exec(plugin("structured-error"))
		require.EqualError(t, err, "deployment failed")
		assert.Equal(t, []string{"deployment transcript"}, output.Captured)
	})
}
