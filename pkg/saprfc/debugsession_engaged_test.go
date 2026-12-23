package saprfc

import (
	"context"
	"sync"
	"testing"
)

// blockingListenTransport holds every request until release is closed, the
// way a real ADT listen blocks server-side until a debuggee stops.
type blockingListenTransport struct {
	started chan struct{}
	release chan struct{}
	once    sync.Once
}

func (b *blockingListenTransport) Do(ctx context.Context, _ ADTRequest) (*ADTResponse, error) {
	b.once.Do(func() { close(b.started) })
	select {
	case <-b.release:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return &ADTResponse{Status: 200, ReasonPhrase: "OK"}, nil
}

// TestDebuggerEngagedIsRaceFreeDuringListen polls Engaged from another
// goroutine while a listen is blocked on the session's own goroutine. Run
// with -race: a plain bool field is reported as a data race here.
func TestDebuggerEngagedIsRaceFreeDuringListen(t *testing.T) {
	tr := &blockingListenTransport{started: make(chan struct{}), release: make(chan struct{})}
	d := NewADTDebugger(tr, "TESTUSER")
	if d.Engaged() {
		t.Fatal("a fresh debugger must not report engaged")
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = d.ADTListen(context.Background(), "", "ide", "term", 1)
	}()

	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 200; j++ {
				_ = d.Engaged()
			}
		}()
	}
	<-tr.started
	if !d.Engaged() {
		t.Error("Engaged must be true once a listen is in flight")
	}
	wg.Wait()
	close(tr.release)
	<-done
}
