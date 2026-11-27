package v1alpha1

import (
	"fmt"
	"regexp"
	"slices"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// ClusterDashboardLink publishes a ClusterDashboard. Only cluster
// administrators create it; its scope chooses what the link may read.
type ClusterDashboardLink struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`
	Spec              LinkSpec   `json:"spec"`
	Status            LinkStatus `json:"status,omitempty"`
}

// DashboardLink publishes a shareable ClusterDashboard from a namespace,
// restricted to series labelled with that namespace.
type DashboardLink struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`
	Spec              LinkSpec   `json:"spec"`
	Status            LinkStatus `json:"status,omitempty"`
}

// LinkStatus is written by Anafarg. The URL is visible to whoever may get
// the link, the same audience as Anafarg's links page.
type LinkStatus struct {
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`
	// URL of the link, or its path when Anafarg's public URL is unknown.
	URL string `json:"url,omitempty"`
	// Charts summarizes shown/total charts, e.g. 12/15.
	Charts string `json:"charts,omitempty"`
	// Forbidden lists charts that cross the link's boundary.
	Forbidden  []ForbiddenChart `json:"forbidden,omitempty"`
	Conditions []Condition      `json:"conditions,omitempty"`
}

type ForbiddenChart struct {
	ID     string `json:"id"`
	Reason string `json:"reason"`
}

// Condition mirrors metav1.Condition with string times, so the schema
// generator handles it.
type Condition struct {
	Type               string `json:"type"`
	Status             string `json:"status"`
	Reason             string `json:"reason,omitempty"`
	Message            string `json:"message,omitempty"`
	ObservedGeneration int64  `json:"observedGeneration,omitempty"`
	LastTransitionTime string `json:"lastTransitionTime,omitempty"`
}

// LocalRef names a cluster-scoped object.
type LocalRef struct {
	Name string `json:"name"`
}

type LinkAccess struct {
	// unlisted (default): /d/TOKEN/; public: /public/NAMESPACE/NAME/, with
	// "-" as the namespace of a ClusterDashboardLink.
	Mode string `json:"mode,omitempty"`
}

// LinkScope is the data boundary of a ClusterDashboardLink: all series, or
// only series labelled with one of the namespaces.
type LinkScope struct {
	All        bool     `json:"all,omitempty"`
	Namespaces []string `json:"namespaces,omitempty"`
}

type LinkSpec struct {
	DashboardRef LocalRef   `json:"dashboardRef"`
	Access       LinkAccess `json:"access,omitempty"`
	// Rotation is part of the token input: changing it issues a new URL.
	Rotation string `json:"rotation,omitempty"`
	// Scope is required on ClusterDashboardLink and absent on DashboardLink,
	// whose boundary is its own namespace.
	Scope *LinkScope `json:"scope,omitempty"`
	// Vars pins dashboard variables: their pickers are hidden and URL
	// parameters cannot change them.
	Vars   map[string][]string `json:"vars,omitempty"`
	Time   DashboardTime       `json:"time,omitempty"`
	Scroll *bool               `json:"scroll,omitempty"`
}

var (
	namespaceName = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$`)
	labelNameRe   = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)
)

// Public reports whether the link is served by name instead of token.
func (l *LinkSpec) Public() bool { return l.Access.Mode == "public" }

// Validate checks link invariants; namespaced is true for DashboardLink.
func (l *LinkSpec) Validate(namespaced bool) error {
	if l.DashboardRef.Name == "" {
		return fmt.Errorf("dashboardRef.name is required")
	}
	if l.Access.Mode != "" && !enumValid("LinkAccess.mode", l.Access.Mode) {
		return fmt.Errorf("access.mode must be unlisted or public")
	}
	switch {
	case namespaced && l.Scope != nil:
		return fmt.Errorf("a DashboardLink is scoped to its own namespace and takes no scope")
	case !namespaced && l.Scope == nil:
		return fmt.Errorf("scope is required: {all: true} or {namespaces: [...]}")
	case !namespaced && l.Scope.All == (len(l.Scope.Namespaces) > 0):
		return fmt.Errorf("scope takes exactly one of all or namespaces")
	}
	if l.Scope != nil {
		for _, ns := range l.Scope.Namespaces {
			if !namespaceName.MatchString(ns) {
				return fmt.Errorf("scope.namespaces: %q is not a namespace name", ns)
			}
		}
		if len(l.Scope.Namespaces) > 64 {
			return fmt.Errorf("scope takes at most 64 namespaces")
		}
	}
	for label, values := range l.Vars {
		if !labelNameRe.MatchString(label) {
			return fmt.Errorf("vars: %q is not a label name", label)
		}
		if len(values) == 0 || slices.Contains(values, "") {
			return fmt.Errorf("vars.%s needs non-empty values", label)
		}
	}
	return nil
}
