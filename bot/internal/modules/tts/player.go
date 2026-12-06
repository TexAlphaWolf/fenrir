package tts

import (
	"sync"

	"github.com/disgoorg/disgo/voice"
)

// maxQueuedFrames caps the queue at about 3 minutes of speech (20 ms per frame).
const maxQueuedFrames = 9000

// player is a voice.OpusFrameProvider that plays queued Opus frames in order.
// When the queue is empty it returns no frame, and disgo sends silence and
// clears the speaking indicator on its own.
type player struct {
	mu     sync.Mutex
	frames [][]byte
}

var _ voice.OpusFrameProvider = (*player)(nil)

// Enqueue adds a clip to the queue. It returns false when the queue is full.
func (p *player) Enqueue(frames [][]byte) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.frames)+len(frames) > maxQueuedFrames {
		return false
	}
	p.frames = append(p.frames, frames...)
	return true
}

// Skip drops everything still queued.
func (p *player) Skip() {
	p.mu.Lock()
	p.frames = nil
	p.mu.Unlock()
}

// Busy reports whether audio is still queued.
func (p *player) Busy() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.frames) > 0
}

// ProvideOpusFrame is called by disgo every 20 ms.
func (p *player) ProvideOpusFrame() ([]byte, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.frames) == 0 {
		return nil, nil
	}
	frame := p.frames[0]
	p.frames[0] = nil // let the GC reclaim played frames
	p.frames = p.frames[1:]
	return frame, nil
}

// Close is called by disgo when the audio sender stops.
func (p *player) Close() { p.Skip() }
