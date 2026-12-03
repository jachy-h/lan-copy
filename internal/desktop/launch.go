package desktop

import "time"

// LaunchSpec describes a detached server process started by `lancopy start`
// or by the restart flow. Readiness is reported through the background pipe on
// Unix and by polling HealthURL on Windows.
type LaunchSpec struct {
	Executable string
	Args       []string
	Dir        string
	Env        []string
	LogPath    string
	HealthURL  string
	Timeout    time.Duration
}

// LaunchDetached starts a server that keeps running after the caller exits.
// It returns the startup summary when the platform provides a readiness pipe.
func LaunchDetached(spec LaunchSpec) ([]string, error) {
	if spec.Timeout <= 0 {
		spec.Timeout = backgroundStartTimeout
	}
	if spec.LogPath == "" {
		path, err := LaunchLogPath()
		if err != nil {
			return nil, err
		}
		spec.LogPath = path
	}
	return launchDetached(spec)
}
