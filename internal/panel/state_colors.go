package panel

import (
	"strings"

	"github.com/codemowers/anafarg/internal/frame"
)

// Built-in semantic defaults apply to discovered state labels without YAML.
// Custom chart colors override them; unrecognized states keep a stable color.
var stateColors = map[string]string{
	"idle": "#9498a0", "unknown": "#9498a0", "none": "#9498a0", "paused": "#9498a0", "disabled": "#9498a0", "stopped": "#9498a0",
	"success": "#2fb990", "succeeded": "#2fb990", "successful": "#2fb990", "completed": "#2fb990", "complete": "#2fb990", "done": "#2fb990", "passed": "#2fb990", "ok": "#2fb990",
	"running": "#2fb990", "ready": "#2fb990", "true": "#2fb990", "healthy": "#2fb990", "bound": "#2fb990", "active": "#2fb990", "available": "#2fb990",
	"pending": "#e8a33d", "starting": "#e8a33d", "waiting": "#e8a33d", "released": "#e8a33d", "terminating": "#e8a33d", "throttled": "#e8a33d", "retrying": "#e8a33d",
	"scraping": "#38bdf8", "processing": "#38bdf8", "syncing": "#38bdf8", "reconciling": "#38bdf8", "inprogress": "#38bdf8", "busy": "#38bdf8",
	"failed": "#e5484d", "failure": "#e5484d", "error": "#e5484d", "errored": "#e5484d", "fatal": "#e5484d", "false": "#e5484d", "lost": "#e5484d", "unhealthy": "#e5484d", "notready": "#e5484d", "crashloopbackoff": "#e5484d", "imagepullbackoff": "#e5484d", "errimagepull": "#e5484d",
	"firing": "#e5484d", "conflict": "#a463f2",
}

var stateSeparators = strings.NewReplacer("_", "", "-", "", " ", "")

func normalizeState(name string) string {
	return stateSeparators.Replace(strings.ToLower(strings.TrimSpace(name)))
}

func stateColor(name string) string {
	if color, ok := stateColors[normalizeState(name)]; ok {
		return color
	}
	return frame.HashColor(name)
}
