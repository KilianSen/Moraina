package health

import (
	"encoding/json"
	"fmt"
	"os"
	"sync"
	"time"

	"moraina/internal/configdir"
	"moraina/internal/drive"
	"moraina/internal/history"
)

// AlertsFileName is the file that remembers what each drive's health was
// when last alerted about, in the config folder.
const AlertsFileName = "health-alerts.json"

// AlertsPath returns where the health alert state is stored.
func AlertsPath() (string, error) {
	return configdir.File(AlertsFileName)
}

// Alert is a change in a drive's health worth a notification.
type Alert struct {
	// Kind is what changed: "failed", "spare", "warning", "temperature",
	// "wear", "pending", "reallocated", "uncorrectable", "media", "verdict".
	Kind  string `json:"kind"`
	Title string `json:"title"`
	Text  string `json:"text"`
}

// alertState is what a drive's health was when last checked.
type alertState struct {
	At            int64 `json:"at"`
	Failed        bool  `json:"failed,omitempty"`
	SpareLow      bool  `json:"spareLow,omitempty"`
	Warning       int   `json:"warning,omitempty"`
	WearBand      int   `json:"wearBand,omitempty"`
	Pending       int64 `json:"pending,omitempty"`
	Reallocated   int64 `json:"reallocated,omitempty"`
	Uncorrectable int64 `json:"uncorrectable,omitempty"`
	Media         int64 `json:"media,omitempty"`
	// Hot: the drive was too hot (or cold) when last seen; HotAlertAt is
	// when it was last alerted about (Unix seconds).
	Hot        bool  `json:"hot,omitempty"`
	HotAlertAt int64 `json:"hotAlertAt,omitempty"`
	// Verdict is the last known verdict (never "unknown").
	Verdict VerdictLevel `json:"verdict,omitempty"`
}

// AlertInput is what the alerts depend on besides the reading.
type AlertInput struct {
	// Kind is the drive type package drive found: it picks the user's
	// temperature limit.
	Kind   drive.Kind
	Limits Limits
	// Verdict is the drive's verdict now (Judge); "" leaves the verdict
	// out.
	Verdict VerdictLevel
}

// hotCooldown is the least time between two temperature alerts of a
// drive: one whose temperature hovers around its limit alerts once, not
// at every reading that crosses it.
const hotCooldown = 24 * time.Hour

// Alerts decides which health changes to alert about: each change once
// (a SMART failure, the spare dropping below its threshold, a new critical
// warning bit, wear crossing 80, 90 or 100%, more pending, reallocated,
// uncorrectable sectors or media errors than before). What was seen is
// remembered in a small JSON file, keyed by drive ID, so that a restart
// does not repeat alerts. It is safe for concurrent use.
type Alerts struct {
	mu    sync.Mutex
	path  string
	state map[string]alertState
}

// OpenAlerts loads the health alert state at path ("" keeps it in memory
// only). A missing or unreadable file starts afresh.
func OpenAlerts(path string) *Alerts {
	a := &Alerts{path: path, state: map[string]alertState{}}
	if path == "" {
		return a
	}
	if data, err := os.ReadFile(path); err == nil { //nolint:gosec // our own file in the config folder
		_ = json.Unmarshal(data, &a.state)
		if a.state == nil {
			a.state = map[string]alertState{}
		}
	}
	return a
}

// Check compares h with what was seen of the drive before and returns the
// alerts for what got worse (on the first look, for whatever is already
// wrong). The new state is remembered whether or not there are alerts;
// counters that went down (a drive that remapped its pending sectors) are
// lowered so that a new rise alerts again.
//
// Check uses the default limits; CheckWith takes the user's.
func (a *Alerts) Check(h *Health, now time.Time) []Alert {
	return a.CheckWith(h, AlertInput{Limits: DefaultLimits()}, now)
}

// CheckWith is Check with the user's limits: the wear from which to alert,
// a temperature limit, whether new bad sectors are alerted about, and
// whether a change of the verdict is. What was seen is remembered either
// way, so that turning an alert on does not report old news.
func (a *Alerts) CheckWith(h *Health, in AlertInput, now time.Time) []Alert {
	if h.ID == "" || !h.HasData() {
		return nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	old := a.state[h.ID]
	cur := alertState{At: now.Unix()}
	name := h.Name()
	if name == "" {
		name = h.Device
	}
	out := verdictAlerts(h, old, &cur, name)
	out = append(out, hotAlerts(h, userTempLimit(in.Kind, in.Limits), old, &cur, name, now)...)
	if h.PercentUsed != nil {
		for _, b := range in.Limits.wearBands() {
			if *h.PercentUsed >= b {
				cur.WearBand = b
			}
		}
		if cur.WearBand > old.WearBand {
			out = append(out, Alert{
				Kind: "wear", Title: fmt.Sprintf("%s has used %d%% of its rated endurance", name, *h.PercentUsed),
				Text: "Keep backups current and plan its replacement.",
			})
		}
	} else {
		cur.WearBand = old.WearBand
	}
	counter := func(v *int64, prev int64, dst *int64, kind, what string) {
		if v == nil {
			*dst = prev
			return
		}
		*dst = *v
		if *v > prev && in.Limits.NewSectors {
			text := fmt.Sprintf("Now %d (was %d). Make sure your backups are current.", *v, prev)
			if prev == 0 {
				text = fmt.Sprintf("%d so far. They often come before a failure: make sure your backups are current.", *v)
			}
			out = append(out, Alert{Kind: kind, Title: name + " has more " + what, Text: text})
		}
	}
	counter(h.Pending, old.Pending, &cur.Pending, "pending", "unreadable (pending) sectors")
	counter(h.Reallocated, old.Reallocated, &cur.Reallocated, "reallocated", "reallocated sectors")
	counter(h.Uncorrectable, old.Uncorrectable, &cur.Uncorrectable, "uncorrectable", "uncorrectable sectors")
	counter(h.MediaErrors, old.Media, &cur.Media, "media", "media errors")

	cur.Verdict = old.Verdict
	if in.Verdict != "" && in.Verdict != VerdictUnknown {
		cur.Verdict = in.Verdict
		if in.Limits.VerdictChange && old.Verdict != "" && old.Verdict != in.Verdict {
			out = append(out, Alert{
				Kind: "verdict", Title: fmt.Sprintf("%s: health is now %s", name, verdictName[in.Verdict]),
				Text: fmt.Sprintf("It was %s. %s", verdictName[old.Verdict], verdictSummary[in.Verdict]),
			})
		}
	}

	a.state[h.ID] = cur
	// If it cannot be saved, the state lives on in memory.
	_ = a.saveLocked()
	return out
}

// verdictAlerts compares what the drive says of itself (its verdict, its
// spare blocks, its critical warning bits) with old and sets them in cur.
func verdictAlerts(h *Health, old alertState, cur *alertState, name string) []Alert {
	var out []Alert
	// What the drive did not tell this time (no verdict, no spare
	// figures, no critical warning) keeps its earlier state, so that
	// failed, then unread, then failed again alerts once.
	cur.Failed = old.Failed
	if h.SmartPassed != nil {
		cur.Failed = !*h.SmartPassed
	}
	if cur.Failed && !old.Failed {
		out = append(out, Alert{
			Kind: "failed", Title: name + " reports that it is failing",
			Text: "The drive's own health check failed. Back up what is on it now.",
		})
	}
	cur.SpareLow = old.SpareLow
	if s, t := h.AvailableSpare, h.AvailableSpareThreshold; s != nil && t != nil {
		cur.SpareLow = *t > 0 && *s < *t
	}
	if cur.SpareLow && !old.SpareLow {
		out = append(out, Alert{
			Kind: "spare", Title: name + " is running out of spare blocks",
			Text: fmt.Sprintf("%d%% left, below its limit of %d%%. It may soon switch to read-only.", *h.AvailableSpare, *h.AvailableSpareThreshold),
		})
	}
	cur.Warning = old.Warning &^ NVMeWarnTemperature
	if h.CriticalWarning != nil {
		// The temperature bit is a temperature alert (hotAlerts), not a
		// critical one.
		cur.Warning = *h.CriticalWarning &^ NVMeWarnTemperature
		// The spare bit is covered above.
		if added := cur.Warning &^ old.Warning &^ NVMeWarnSpare; added != 0 {
			out = append(out, Alert{Kind: "warning", Title: name + " raised a critical warning", Text: criticalWarningText(added)})
		}
	}
	return out
}

// hotAlerts alerts about a drive outside its temperature limits, once per
// hot spell and at most every hotCooldown, and sets its state in cur.
func hotAlerts(h *Health, userLimit int, old alertState, cur *alertState, name string, now time.Time) []Alert {
	var out []Alert
	cur.Hot, cur.HotAlertAt = old.Hot, old.HotAlertAt
	if hot, known := tooHot(h, userLimit); known {
		cur.Hot = hot
		if hot && !old.Hot && now.Unix()-old.HotAlertAt >= int64(hotCooldown/time.Second) {
			cur.HotAlertAt = now.Unix()
			out = append(out, Alert{Kind: "temperature", Title: name + " is outside its temperature limits", Text: hotText(h)})
		}
	}
	return out
}

// tooHot reports whether the drive is outside its temperature limits: its
// NVMe temperature warning bit, or a temperature at or above its own
// critical limit, or at or above the user's limit (userLimit, 0 if none).
// known is false when none of them could be told.
func tooHot(h *Health, userLimit int) (hot, known bool) {
	if h.CriticalWarning != nil {
		known = true
		hot = *h.CriticalWarning&NVMeWarnTemperature != 0
	}
	if h.Temperature != nil && h.TempCritical != nil && *h.TempCritical > 0 {
		known = true
		hot = hot || *h.Temperature >= *h.TempCritical
	}
	if h.Temperature != nil && userLimit > 0 {
		known = true
		hot = hot || *h.Temperature >= userLimit
	}
	return hot, known
}

func hotText(h *Health) string {
	if h.Temperature != nil {
		return fmt.Sprintf("It reports %d °C. Heat shortens a drive's life and makes it slow down: check the cooling.", *h.Temperature)
	}
	return "Heat shortens a drive's life and makes it slow down: check the cooling."
}

func (a *Alerts) saveLocked() error {
	if a.path == "" {
		return nil
	}
	data, err := json.Marshal(a.state)
	if err != nil {
		return err
	}
	return history.WriteAtomic(a.path, data)
}
