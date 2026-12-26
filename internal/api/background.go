package api

import (
	"context"
	"net/http"
	"sync"
	"time"
)

// background is the work that outlives a request. It ends with Mux.Run.
type background struct {
	ctx  context.Context
	stop context.CancelFunc

	mu   sync.Mutex
	work sync.WaitGroup
}

func newBackground() *background {
	b := &background{}
	b.ctx, b.stop = context.WithCancel(context.Background())
	return b
}

// run starts work, or returns false when the server is stopping.
func (b *background) run(work func(context.Context)) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.ctx.Err() != nil {
		return false
	}
	b.work.Go(func() { work(b.ctx) })
	return true
}

func (b *background) wait() {
	b.mu.Lock() // no work starts after this: the server is stopping
	b.mu.Unlock()
	b.work.Wait()
}

// replyTime is for slow requests. It ends a little before the request limit, so
// the answer can still be written, or when the server stops.
func (b *background) replyTime(r *http.Request) (context.Context, context.CancelFunc) {
	deadline, _ := r.Context().Deadline()
	ctx, cancel := context.WithTimeout(r.Context(), time.Until(deadline)*19/20)
	release := context.AfterFunc(b.ctx, cancel)
	return ctx, func() {
		release()
		cancel()
	}
}
