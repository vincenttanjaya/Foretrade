package llm

import (
	"context"
	"fmt"
	"io"
	"sync"
	"sync/atomic"
	"time"
)

// codexCap is how many children run at once, codexBackground how many of them
// background jobs may take: a chat never waits for a news brief to finish.
// ponytail: fixed for the process, about 20 MB each; a setting if a bigger server needs more.
const (
	codexCap        = 4
	codexBackground = 3
)

// codexSlots hands out the right to run a child.
var codexSlots codexQueue

type codexQueue struct {
	mu               sync.Mutex
	busy, background int
	waiting          [2][]chan struct{} // [0] someone is waiting for the answer, [1] background; each in order
}

// acquire waits for a slot. release gives it back.
func (q *codexQueue) acquire(ctx context.Context, background bool) error {
	line := 0
	if background {
		line = 1
	}
	turn := make(chan struct{})
	q.mu.Lock()
	q.waiting[line] = append(q.waiting[line], turn)
	q.next()
	q.mu.Unlock()
	select {
	case <-turn:
		return nil
	case <-ctx.Done():
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	for i, c := range q.waiting[line] {
		if c == turn {
			q.waiting[line] = append(q.waiting[line][:i:i], q.waiting[line][i+1:]...)
			return fmt.Errorf("every Codex slot was busy: %w", ctx.Err())
		}
	}
	q.free(background) // it came just as the caller left
	return ctx.Err()
}

func (q *codexQueue) release(background bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.free(background)
}

// free and next run under mu.
func (q *codexQueue) free(background bool) {
	q.busy--
	if background {
		q.background--
	}
	q.next()
}

// next lets in whoever may go: background jobs only while nobody else waits.
func (q *codexQueue) next() {
	for q.busy < codexCap {
		line := 0
		if len(q.waiting[0]) == 0 {
			if line = 1; len(q.waiting[1]) == 0 || q.background == codexBackground {
				return
			}
			q.background++
		}
		q.busy++
		close(q.waiting[line][0])
		q.waiting[line] = q.waiting[line][1:]
	}
}

// codexLive counts the children there are or are about to be, spare included:
// tests wait for none.
var codexLive atomic.Int64

// codexKeep is how long a spare waits to be used.
var codexKeep = time.Minute

// spare is one child started ahead of the next call of a tool loop: a start
// costs about a tenth of a second and a round trip to OpenAI, on every step of
// a chat's answer. It has been told hello and nothing else, no thread and none
// of any conversation, and serves one call like every other child.
var spare struct {
	mu   sync.Mutex
	p    *codexChild
	cli  CodexCLI
	auth time.Time // the sign-in it has read
	idle *time.Timer
}

// warmUp starts a spare on its own time, unless there is one.
func (cli CodexCLI) warmUp() {
	codexLive.Add(1)
	go func() {
		defer codexLive.Add(-1)
		cli.warm()
	}()
}

func (cli CodexCLI) warm() {
	auth := cli.signedInAt()
	spare.mu.Lock()
	defer spare.mu.Unlock()
	if spare.p != nil && spare.cli == cli && spare.auth.Equal(auth) && !spare.p.dead() {
		spare.idle.Reset(codexKeep)
		return
	}
	dropSpare()
	p, err := cli.spawn(0)
	if err != nil {
		return // the next call starts its own, and says what is wrong
	}
	p.hello()
	spare.p, spare.cli, spare.auth = p, cli, auth
	spare.idle = time.AfterFunc(codexKeep, func() {
		spare.mu.Lock()
		defer spare.mu.Unlock()
		if spare.p == p {
			dropSpare()
		}
	})
}

// takeSpare is the spare, or nil when there is none, it has ended, or the
// owner signed in anew or Codex refreshed the sign-in since it started.
func (cli CodexCLI) takeSpare(echo int64) *codexChild {
	spare.mu.Lock()
	defer spare.mu.Unlock()
	p := spare.p
	if p == nil {
		return nil
	}
	if spare.cli != cli || !spare.auth.Equal(cli.signedInAt()) || p.dead() {
		dropSpare()
		return nil
	}
	spare.idle.Stop()
	spare.p = nil
	p.out.left.Add(echo)
	return p
}

// dropSpare runs under spare.mu.
func dropSpare() {
	if spare.p != nil {
		spare.idle.Stop()
		spare.p.stop()
		spare.p = nil
	}
}

func (p *codexChild) dead() bool {
	select {
	case <-p.gone:
		return true
	default:
		return false
	}
}

// allowance reads at most left bytes; more may be added while it is read.
type allowance struct {
	r    io.Reader
	left atomic.Int64
}

func (a *allowance) Read(b []byte) (int, error) {
	left := a.left.Load()
	if left <= 0 {
		return 0, io.EOF
	}
	n, err := a.r.Read(b[:min(int64(len(b)), left)])
	a.left.Add(int64(-n))
	return n, err
}
