package watch

import (
	"fmt"
	"regexp"
	"strings"
	"time"
)

const DefaultResyncInterval = time.Minute
const minInterval = 2 * time.Second

var viewerName = regexp.MustCompile(`^[a-z0-9._-]{1,64}$`)

type Flags struct {
	Project, Viewer string
	Interval        time.Duration
	Once            bool
}

// ParseFlags keeps snapshot validation and both interactive entry points in sync.
func ParseFlags(args []string) (Flags, error) {
	f := Flags{Interval: DefaultResyncInterval}
	for len(args) > 0 {
		flag := args[0]
		args = args[1:]
		switch flag {
		case "--once":
			f.Once = true
			continue
		case "--project":
			if len(args) == 0 || strings.TrimSpace(args[0]) == "" || strings.HasPrefix(args[0], "-") {
				return Flags{}, fmt.Errorf("--project requires a key")
			}
			f.Project = args[0]
		case "--as":
			if len(args) == 0 {
				return Flags{}, fmt.Errorf("--as requires a viewer name")
			}
			f.Viewer = strings.ToLower(strings.TrimSpace(args[0]))
			if f.Viewer == "" || strings.HasPrefix(f.Viewer, "-") {
				return Flags{}, fmt.Errorf("--as requires a viewer name")
			}
			if !viewerName.MatchString(f.Viewer) {
				return Flags{}, fmt.Errorf("--as requires a valid viewer name")
			}
		case "--interval":
			if len(args) == 0 {
				return Flags{}, fmt.Errorf("--interval requires a duration")
			}
			interval, err := time.ParseDuration(args[0])
			if err != nil || interval < minInterval {
				return Flags{}, fmt.Errorf("--interval requires a duration of at least %s, for example 30s or 5m", minInterval)
			}
			f.Interval = interval
		default:
			return Flags{}, fmt.Errorf("unknown watch flag: %s", flag)
		}
		args = args[1:]
	}
	return f, nil
}
