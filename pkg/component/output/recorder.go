package output

import (
	"sync"
	"time"

	"github.com/cloudposse/atmos/pkg/perf"
)

// Read is the record of one lookup of a source component. It carries what Atmos Pro receives
// (FR-010): the values the source published, or the error text when the read failed.
type Read struct {
	Component string
	Stack     string
	Type      string
	Values    map[string]Value
	Err       string
	At        time.Time
}

var (
	readsMu sync.Mutex
	reads   []Read
)

// RecordRead remembers one lookup for the running command. A failed lookup records its error text
// and no values. The record lives in memory for the command only (FR-007: Atmos keeps no output record).
func RecordRead(ref ComponentRef, set *Set, err error) {
	defer perf.Track(nil, "output.RecordRead")()

	read := Read{Component: ref.Component, Stack: ref.Stack, At: time.Now()}
	if err != nil {
		read.Err = err.Error()
	} else if set != nil {
		read.Type = set.Type
		read.Values = make(map[string]Value, len(set.Values))
		for key, value := range set.Values {
			read.Values[key] = value
		}
	}

	readsMu.Lock()
	defer readsMu.Unlock()
	reads = append(reads, read)
}

// Reads returns a copy of the lookups recorded for the running command, in order.
func Reads() []Read {
	defer perf.Track(nil, "output.Reads")()

	readsMu.Lock()
	defer readsMu.Unlock()
	out := make([]Read, len(reads))
	for i := range reads {
		out[i] = reads[i]
		if reads[i].Values != nil {
			out[i].Values = make(map[string]Value, len(reads[i].Values))
			for key, value := range reads[i].Values {
				out[i].Values[key] = value
			}
		}
	}
	return out
}

// ResetReads clears the recorded lookups. A command calls it when it starts, and tests call it for isolation.
func ResetReads() {
	defer perf.Track(nil, "output.ResetReads")()

	readsMu.Lock()
	defer readsMu.Unlock()
	reads = nil
}
