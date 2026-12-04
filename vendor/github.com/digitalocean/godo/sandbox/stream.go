package sandbox

import (
	"context"
	"iter"
)

// StreamChunk is one piece of output from a streamed command.
type StreamChunk struct {
	// Stream is "stdout" or "stderr".
	Stream string
	Text   string
}

// ExecStream is a command's output as it arrives. Read it with Chunks, then
// call Wait for the result.
type ExecStream struct {
	chunks <-chan StreamChunk
	done   chan struct{}
	cancel context.CancelFunc
	result *ExecResult
	err    error
}

// Stream runs an executable like Run and returns its output as a stream. The
// OnStdout and OnStderr options are ignored: the stream carries the output.
// Leaving the Chunks loop early stops the command's wait, not the process.
func (e *Exec) Stream(ctx context.Context, argv []string, opts *ExecOptions) *ExecStream {
	o := ExecOptions{}
	if opts != nil {
		o = *opts
	}
	ctx, cancel := context.WithCancel(ctx)
	ch := make(chan StreamChunk)
	s := &ExecStream{chunks: ch, done: make(chan struct{}), cancel: cancel}
	push := func(stream string) func(string) {
		return func(text string) {
			select {
			case ch <- StreamChunk{Stream: stream, Text: text}:
			case <-ctx.Done():
			}
		}
	}
	o.OnStdout, o.OnStderr = push("stdout"), push("stderr")
	go func() {
		defer close(s.done)
		defer close(ch)
		defer cancel()
		s.result, s.err = e.Run(ctx, argv, &o)
	}()
	return s
}

// Chunks yields each chunk of output until the command exits. Wait reports
// how it ended.
func (s *ExecStream) Chunks() iter.Seq[StreamChunk] {
	return func(yield func(StreamChunk) bool) {
		for c := range s.chunks {
			if !yield(c) {
				s.cancel()
				return
			}
		}
	}
}

// Wait returns the result once the command has exited. Unread output is
// dropped.
func (s *ExecStream) Wait() (*ExecResult, error) {
	for range s.chunks {
	}
	<-s.done
	return s.result, s.err
}
