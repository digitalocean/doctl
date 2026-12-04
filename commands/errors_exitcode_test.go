package commands

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestCheckErrExitsWithTheGuestExitCode(t *testing.T) {
	prev := exitProcess
	defer func() { exitProcess = prev }()

	for in, want := range map[int]int{7: 7, 255: 255, 0: 1, -9: 1, 300: 1} {
		got := -1
		exitProcess = func(c int) { got = c }
		checkErr(fmt.Errorf("wrapped: %w", &ExitCodeError{Code: in}))
		assert.Equal(t, want, got, "guest code %d", in)
	}
}
