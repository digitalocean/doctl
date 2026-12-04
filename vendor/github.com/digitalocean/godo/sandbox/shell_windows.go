//go:build windows

package sandbox

import "time"

// NotifyResize polls the console size, as Windows has no SIGWINCH.
func (l localShellIO) NotifyResize() (<-chan struct{}, func()) {
	out := make(chan struct{}, 1)
	done := make(chan struct{})
	go func() {
		lastR, lastC, _ := l.Size()
		t := time.NewTicker(500 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-t.C:
				r, c, err := l.Size()
				if err != nil || (r == lastR && c == lastC) {
					continue
				}
				lastR, lastC = r, c
				select {
				case out <- struct{}{}:
				default:
				}
			case <-done:
				return
			}
		}
	}()
	return out, func() { close(done) }
}
