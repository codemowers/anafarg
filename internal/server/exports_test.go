package server

import (
	"context"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/codemowers/anafarg/internal/api/v1alpha1"
	"github.com/codemowers/anafarg/internal/auth"
	"github.com/codemowers/anafarg/internal/compile"
	"github.com/codemowers/anafarg/internal/store"
)

type streamStore struct {
	store.Store
	reads int
}

func (s *streamStore) Dashboard(name string) (*v1alpha1.ClusterDashboard, bool) {
	s.reads++
	if s.reads > 1 {
		return nil, false
	}
	return s.Store.Dashboard(name)
}

func TestAuthenticatedStreamStopsWhenDashboardDeleted(t *testing.T) {
	s, _ := newTestServer(t)
	s.init()
	d, _ := s.Store.Dashboard("private")
	st := &streamStore{Store: s.Store}
	s.Store = st
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	r := httptest.NewRequest("GET", "/api/v1/dashboards/private/stream.mjpeg?interval=2s&width=320&height=180", nil).WithContext(ctx)
	w := httptest.NewRecorder()
	s.mjpeg(w, r, &access{d: d, viewer: Viewer{Identity: &auth.Identity{ReadAll: true}, Scope: compile.Scope{All: true}}})
	if ctx.Err() != nil {
		t.Fatal("stream continued after the dashboard was deleted")
	}
	if st.reads != 2 || w.Body.Len() < 100 {
		t.Fatalf("expected one frame followed by revocation, reads=%d bytes=%d", st.reads, w.Body.Len())
	}
}
