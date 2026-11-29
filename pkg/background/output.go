package background

import "github.com/cloudposse/atmos/pkg/perf"

// DefaultOutputLimit is the number of bytes of each output stream a supervised process keeps:
// the most recent 1 MiB of stdout and the most recent 1 MiB of stderr. Readiness checks and the
// final result read this tail, so a long-running process cannot grow memory without bound.
const DefaultOutputLimit = 1 << 20

// tailBuffer keeps the last limit bytes written to it. It is not safe for concurrent use; the
// process handle guards it with its mutex.
type tailBuffer struct {
	data  []byte
	limit int
	// dropped counts the bytes discarded from the front of the stream.
	dropped int64
}

// write appends p and discards the oldest bytes beyond the limit. The buffer grows to twice the
// limit before it is compacted, so the copy that discards old output is amortized over at least
// limit bytes of new output.
func (b *tailBuffer) write(p []byte) {
	if len(p) >= b.limit {
		b.dropped += int64(len(b.data) + len(p) - b.limit)
		b.data = append(b.data[:0], p[len(p)-b.limit:]...)
		return
	}
	b.data = append(b.data, p...)
	if len(b.data) > 2*b.limit {
		b.compact()
	}
}

// compact drops everything but the last limit bytes.
func (b *tailBuffer) compact() {
	if len(b.data) <= b.limit {
		return
	}
	excess := len(b.data) - b.limit
	b.dropped += int64(excess)
	b.data = append(b.data[:0], b.data[excess:]...)
}

// String returns the kept tail, at most limit bytes.
func (b *tailBuffer) String() string {
	defer perf.Track(nil, "background.tailBuffer.String")()

	b.compact()
	return string(b.data)
}
