package render

import (
	"fmt"
	"hash/fnv"
	"regexp"
	"strings"
)

// Keep this conservative detection aligned with ui/label-syntax.js. A leading
// SQL comment is useful evidence even for a truncated pgwatch statement.
var sqlLabel = regexp.MustCompile(`(?i)(^| · )((query|sql|statement)\s*=\s*)?(/\*|--|(select|insert|update|delete|with|explain|create|alter|drop|truncate|merge|call|begin|commit|rollback|grant|revoke|vacuum|show|set)\s+)`)

var codePreview = regexp.MustCompile(`… #[0-9a-f]{8}$`)

// textPresentation is shared by measurement, SVG and native raster output.
// It never changes frame labels or series identity.
func textPresentation(s string, w Weight) (string, Weight) {
	if sqlLabel.MatchString(strings.TrimSpace(s)) || codePreview.MatchString(s) {
		w = Mono
	}
	return strings.Join(strings.Fields(s), " "), w
}

func labelID(s string) string {
	h := fnv.New32a()
	_, _ = h.Write([]byte(s))
	return fmt.Sprintf("%08x", h.Sum32())
}
