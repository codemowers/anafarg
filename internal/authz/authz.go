// Package authz answers authorization questions for verified identities
// through the Kubernetes authorizer (SubjectAccessReview). Positive and
// negative answers are cached for at most TTL; an authorizer failure denies.
package authz

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/codemowers/anafarg/internal/auth"
	"github.com/codemowers/anafarg/internal/compile"
	"golang.org/x/sync/errgroup"
	authorizationv1 "k8s.io/api/authorization/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/client-go/informers"
	"k8s.io/client-go/kubernetes"
	listersv1 "k8s.io/client-go/listers/core/v1"
)

// ErrUnavailable means authorization could not be decided.
var ErrUnavailable = errors.New("authorization is unavailable")

// Attributes is one resource question.
type Attributes struct {
	Group, Resource, Namespace, Name, Verb string
}

type Authorizer struct {
	client     kubernetes.Interface
	namespaces listersv1.NamespaceLister
	synced     func() bool
	TTL        time.Duration

	mu     sync.Mutex
	cache  map[string]cached
	scopes map[string]cachedScope
}

type cached struct {
	allowed bool
	at      time.Time
}

type cachedScope struct {
	scope compile.Scope
	at    time.Time
}

// New starts a namespace informer; client may be nil when Kubernetes is not
// configured, in which case only ReadAll identities are authorized.
func New(ctx context.Context, client kubernetes.Interface) *Authorizer {
	a := &Authorizer{client: client, TTL: 15 * time.Second, cache: map[string]cached{}, scopes: map[string]cachedScope{}}
	if client != nil {
		f := informers.NewSharedInformerFactory(client, 10*time.Minute)
		inf := f.Core().V1().Namespaces()
		a.namespaces = inf.Lister()
		a.synced = inf.Informer().HasSynced
		f.Start(ctx.Done())
	}
	return a
}

func (a *Authorizer) key(id *auth.Identity, at Attributes) string {
	return id.Key() + "\x00" + at.Group + "/" + at.Resource + "/" + at.Namespace + "/" + at.Name + "/" + at.Verb
}

// Allowed reviews one question.
func (a *Authorizer) Allowed(ctx context.Context, id *auth.Identity, at Attributes) (bool, error) {
	if id == nil {
		return false, nil
	}
	if id.ReadAll {
		return true, nil
	}
	if a.client == nil {
		return false, fmt.Errorf("%w: Kubernetes is not configured", ErrUnavailable)
	}
	k := a.key(id, at)
	a.mu.Lock()
	c, ok := a.cache[k]
	a.mu.Unlock()
	if ok && time.Since(c.at) < a.TTL {
		return c.allowed, nil
	}
	review, err := a.client.AuthorizationV1().SubjectAccessReviews().Create(ctx, &authorizationv1.SubjectAccessReview{
		Spec: authorizationv1.SubjectAccessReviewSpec{
			User:   id.User,
			Groups: id.Groups,
			ResourceAttributes: &authorizationv1.ResourceAttributes{
				Group: at.Group, Resource: at.Resource, Namespace: at.Namespace, Name: at.Name, Verb: at.Verb,
			},
		},
	}, metav1.CreateOptions{})
	if err != nil {
		return false, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	allowed := review.Status.Allowed && !review.Status.Denied
	a.mu.Lock()
	a.cache[k] = cached{allowed: allowed, at: time.Now()}
	if len(a.cache) > 50000 {
		a.cache = map[string]cached{}
	}
	a.mu.Unlock()
	return allowed, nil
}

// Scope returns the namespaces whose tenant series the identity may read:
// those where it may list Pods. Cluster-wide list returns All.
func (a *Authorizer) Scope(ctx context.Context, id *auth.Identity) (compile.Scope, error) {
	if id == nil {
		return compile.Scope{}, nil
	}
	if id.ReadAll {
		return compile.Scope{All: true}, nil
	}
	if a.client == nil {
		return compile.Scope{}, fmt.Errorf("%w: Kubernetes is not configured", ErrUnavailable)
	}
	k := id.Key()
	a.mu.Lock()
	c, ok := a.scopes[k]
	a.mu.Unlock()
	if ok && time.Since(c.at) < a.TTL {
		return c.scope, nil
	}
	all, err := a.Allowed(ctx, id, Attributes{Resource: "pods", Verb: "list"})
	if err != nil {
		return compile.Scope{}, err
	}
	scope := compile.Scope{All: all}
	if !all {
		if !a.synced() {
			return compile.Scope{}, fmt.Errorf("%w: namespace list is not synced yet", ErrUnavailable)
		}
		list, err := a.namespaces.List(labels.Everything())
		if err != nil {
			return compile.Scope{}, fmt.Errorf("%w: %v", ErrUnavailable, err)
		}
		var mu sync.Mutex
		g, gctx := errgroup.WithContext(ctx)
		g.SetLimit(16)
		for _, ns := range list {
			if ns.Status.Phase == corev1.NamespaceTerminating {
				continue
			}
			name := ns.Name
			g.Go(func() error {
				ok, err := a.Allowed(gctx, id, Attributes{Resource: "pods", Namespace: name, Verb: "list"})
				if err != nil {
					return err
				}
				if ok {
					mu.Lock()
					scope.Namespaces = append(scope.Namespaces, name)
					mu.Unlock()
				}
				return nil
			})
		}
		if err := g.Wait(); err != nil {
			return compile.Scope{}, err
		}
		sort.Strings(scope.Namespaces)
	}
	a.mu.Lock()
	a.scopes[k] = cachedScope{scope: scope, at: time.Now()}
	if len(a.scopes) > 10000 {
		a.scopes = map[string]cachedScope{}
	}
	a.mu.Unlock()
	return scope, nil
}
