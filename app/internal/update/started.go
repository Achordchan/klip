package update

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"
)

// errUpdateBusy is another helper at work on the installation (macOS,
// Linux: holdUpdateExclusion).
var errUpdateBusy = errors.New("another update is under way")

// startWait is how long the helper of a macOS update waits for the new
// version to say it started.
const startWait = 60 * time.Second

type started struct {
	Version string    `json:"version"`
	PID     int       `json:"pid"`
	At      time.Time `json:"at"`
}

// StartedPath is where a start of Klip says it runs (AcknowledgeStart).
func (c *Coordinator) StartedPath() string { return filepath.Join(c.Root, "update-started.json") }

// AcknowledgeStart says that this version has started and is ready: the
// helper of the update that started it waits for it before it keeps the
// update (Plan.StartedFile), and puts the old version back without it.
func (c *Coordinator) AcknowledgeStart() error {
	if err := os.MkdirAll(c.Root, 0o755); err != nil {
		return err
	}
	return writeJSON(c.StartedPath(), started{Version: NormalizeVersion(c.Client.Current), PID: os.Getpid(), At: c.now()})
}

// waitStarted waits up to timeout for path to name version.
func waitStarted(path, version string, timeout time.Duration, sleep func(time.Duration)) bool {
	want := NormalizeVersion(version)
	for waited := time.Duration(0); ; waited += 200 * time.Millisecond {
		if b, err := os.ReadFile(path); err == nil {
			var s started
			if json.Unmarshal(b, &s) == nil && NormalizeVersion(s.Version) == want {
				return true
			}
		}
		if waited >= timeout {
			return false
		}
		sleep(200 * time.Millisecond)
	}
}
