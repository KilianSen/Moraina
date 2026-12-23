package history

import (
	"encoding/json"
	"os"
	"sync"
	"time"

	"diskvis/internal/configdir"
)

// AlertsFileName is the name of the file that remembers which low-space
// alerts were shown, in the config folder.
const AlertsFileName = "alerts.json"

// AlertsPath returns where the alert state is stored.
func AlertsPath() (string, error) {
	return configdir.File(AlertsFileName)
}

// Threshold says when a volume counts as low on space: when its free space
// is below Percent of its size and, if GB is not 0, also below GB
// gigabytes; that is, below whichever is smaller. Off turns alerts off for
// the volume.
type Threshold struct {
	Percent int  `json:"percent"`
	GB      int  `json:"gb"`
	Off     bool `json:"off"`
}

// Limit returns the free space in bytes below which a volume of size total
// is low, 0 if alerts are off for it.
func (t Threshold) Limit(total int64) int64 {
	if t.Off || total <= 0 || t.Percent <= 0 {
		return 0
	}
	limit := int64(float64(total) * float64(t.Percent) / 100)
	if t.GB > 0 {
		limit = min(limit, int64(t.GB)*1_000_000_000)
	}
	return limit
}

// Alert repetition.
const (
	// RepeatAfter is how long an alert for the same volume waits, unless
	// the free space dropped by another step.
	RepeatAfter = 24 * time.Hour
	// stepFraction of the limit is how much further the free space must
	// drop to alert again before RepeatAfter.
	stepFraction = 4
)

// alerted is the last alert shown for a volume.
type alerted struct {
	At   int64 `json:"at"`   // Unix seconds
	Free int64 `json:"free"` // free bytes then
}

// Alerts decides which volumes to alert about and remembers the alerts
// shown, in a small JSON file, so that restarting DiskVis does not repeat
// them. It is safe for concurrent use.
type Alerts struct {
	mu    sync.Mutex
	path  string
	state map[string]alerted
}

// OpenAlerts loads the alert state at path ("" keeps it in memory only).
// A missing or unreadable file starts afresh.
func OpenAlerts(path string) *Alerts {
	a := &Alerts{path: path, state: map[string]alerted{}}
	if path == "" {
		return a
	}
	data, err := os.ReadFile(path) //nolint:gosec // our own file in the config folder
	if err == nil {
		_ = json.Unmarshal(data, &a.state)
		if a.state == nil {
			a.state = map[string]alerted{}
		}
	}
	return a
}

// Check reports whether to alert about the volume at path, free of total
// bytes, at now, with its threshold: when it is low and was not alerted
// about within RepeatAfter, or its free space dropped by another quarter of
// the limit since. An alert it reports is remembered as shown.
func (a *Alerts) Check(path string, total, free int64, t Threshold, now time.Time) bool {
	limit := t.Limit(total)
	if limit <= 0 || free >= limit {
		return false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	last, seen := a.state[path]
	step := max(limit/stepFraction, 1)
	due := !seen || now.Sub(time.Unix(last.At, 0)) >= RepeatAfter || free <= last.Free-step
	if !due {
		return false
	}
	a.state[path] = alerted{At: now.Unix(), Free: free}
	// If it cannot be saved, the state lives on in memory.
	_ = a.saveLocked()
	return true
}

func (a *Alerts) saveLocked() error {
	if a.path == "" {
		return nil
	}
	data, err := json.Marshal(a.state)
	if err != nil {
		return err
	}
	return writeAtomic(a.path, data)
}
