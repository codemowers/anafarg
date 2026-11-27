// Package presentation defines series meaning independently of line styling.
package presentation

type Role string

const (
	Usage    Role = "usage"
	Cache    Role = "cache"
	Request  Role = "request"
	Limit    Role = "limit"
	Capacity Role = "capacity"
	Read     Role = "read"
	Write    Role = "write"
	Receive  Role = "receive"
	Transmit Role = "transmit"
)

var Roles = []string{"usage", "cache", "request", "limit", "capacity", "read", "write", "receive", "transmit"}

func (r Role) Valid() bool {
	if r == "" {
		return true
	}
	for _, role := range Roles {
		if string(r) == role {
			return true
		}
	}
	return false
}
func (r Role) Reference() bool { return r == Request || r == Limit || r == Capacity }
func (r Role) Mirrored() bool  { return r == Write || r == Transmit }
func (r Role) Fill() bool      { return r == Usage || r == Cache }
func (r Role) Layer() int {
	if r == Cache {
		return 1
	}
	return 0
}
func (r Role) Palette() string {
	if r == Read || r == Receive {
		return "cold"
	}
	if r == Write || r == Transmit {
		return "warm"
	}
	return ""
}
func (r Role) Color() string {
	switch r {
	case Usage:
		return "#38bdf8"
	case Cache:
		return "#e8c33d"
	case Request:
		return "#2fb990"
	case Limit:
		return "#e5484d"
	case Capacity:
		return "#9498a0"
	}
	return ""
}
func (r Role) Label() string {
	switch r {
	case Usage:
		return "used"
	case Cache:
		return "cache / buffers"
	case Request:
		return "requests"
	case Limit:
		return "limits"
	case Receive:
		return "rx"
	case Transmit:
		return "tx"
	}
	return string(r)
}

// Detail overrides inference without encoding the inference algorithm in CRDs.
type Detail struct {
	SplitBy []string `json:"splitBy"`
}

const DefaultReferenceRevealAt = 0.7
