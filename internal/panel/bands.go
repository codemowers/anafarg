package panel

import (
	"strings"

	"github.com/codemowers/anafarg/internal/api/v1alpha1"
)

// defaultBands gives RSSI metrics a shared signal-strength scale in Explore
// and dashboards. Other dBm measurements do not imply Wi-Fi signal quality.
func defaultBands(metric, unit string) []v1alpha1.Band {
	if unit != "dBm" || !strings.Contains("_"+metric, "_rssi_") {
		return nil
	}
	weak, fair := -80.0, -67.0
	return []v1alpha1.Band{
		{Max: &weak, Color: "#e5484d", Label: "Weak"},
		{Min: &weak, Max: &fair, Color: "#e8c33d", Label: "Fair"},
		{Min: &fair, Color: "#2fb990", Label: "Good"},
	}
}
