package server

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/nathjw/linear-dependency-map/internal/contract"
	"github.com/nathjw/linear-dependency-map/internal/linear"
)

// MapService is an instance-local orchestration/cache boundary. I1 supplies the
// production builder/analyzer; neither this package nor the loader owns graph
// algorithms. A new service on restart always has an empty cache.
type MapService struct {
	loader      contract.Loader
	builder     contract.Builder
	analyzer    contract.Analyzer
	preferences contract.PreferenceStore
	mu          sync.Mutex
	generation  uint64
	cancel      context.CancelFunc
	cache       map[string]cacheEntry
	// Bound to this service's fixed loader, whose production credential is immutable.
	verifiedIdentity *contract.Identity
}
type cacheEntry struct {
	graph []byte
	stale bool
	used  uint64
}

const cacheCapacity = 32

func NewMapService(loader contract.Loader, builder contract.Builder, analyzer contract.Analyzer, preferences contract.PreferenceStore) (*MapService, error) {
	if loader == nil || builder == nil || analyzer == nil || preferences == nil {
		return nil, errors.New("map services are required")
	}
	return &MapService{loader: loader, builder: builder, analyzer: analyzer, preferences: preferences, cache: map[string]cacheEntry{}}, nil
}
func (s *MapService) Map(parent context.Context, request contract.MapRequest) (contract.MapSnapshot, error) {
	selection, err := contract.CanonicalSelection(request.Selection)
	if err != nil {
		return contract.MapSnapshot{}, err
	}
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	s.mu.Lock()
	if s.cancel != nil {
		s.cancel()
	}
	s.generation++
	generation := s.generation
	s.cancel = cancel
	s.mu.Unlock()
	// Verify on each request, retaining the last account only for transient
	// outages within the lifetime of this fixed loader/credential instance.
	identity, identityErr := s.identityForMap(ctx, generation)
	if identityErr != nil && !contract.ValidID(identity.User.ID) {
		return contract.MapSnapshot{}, identityErr
	}
	keyBytes, _ := json.Marshal(struct {
		Workspace, User contract.ID
		Selection       contract.Selection
	}{identity.Workspace.ID, identity.User.ID, selection})
	key := string(keyBytes)
	prefs, err := s.preferences.Load(ctx)
	if err != nil {
		return contract.MapSnapshot{}, err
	}
	s.mu.Lock()
	cached, found := s.cache[key]
	if found {
		cached.used = generation
		s.cache[key] = cached
	}
	s.mu.Unlock()
	var graph contract.Graph
	var snapshot contract.MapSnapshot
	if identityErr != nil && !found {
		return snapshot, identityErr
	}
	if found && (!request.Refresh || identityErr != nil) {
		if json.Unmarshal(cached.graph, &graph) != nil {
			return snapshot, errors.New("invalid cached graph")
		}
		if cached.stale {
			markStale(&graph.Meta)
		}
		snapshot, err = s.analyze(ctx, graph, prefs.Review)
	} else {
		workCtx, workCancel := context.WithTimeout(ctx, 2*time.Minute)
		defer workCancel()
		input, loadErr := s.loader.Load(workCtx, selection)
		if errors.Is(loadErr, linear.ErrRejected) {
			s.invalidate(generation, ctx)
			return contract.MapSnapshot{}, loadErr
		}
		if loadErr == nil && (input.Identity.User.ID != identity.User.ID || input.Identity.Workspace.ID != identity.Workspace.ID) {
			s.invalidate(generation, ctx)
			return contract.MapSnapshot{}, errors.New("identity changed during load")
		}
		if loadErr == nil {
			// The request's canonical selection is authoritative; adapters cannot let
			// a late response from a previous scope become the current result.
			loadedSelection, e := contract.CanonicalSelection(input.Selection)
			loadedBytes, _ := json.Marshal(loadedSelection)
			requestedBytes, _ := json.Marshal(selection)
			if e != nil || string(loadedBytes) != string(requestedBytes) {
				loadErr = errors.New("selection changed during load")
			}
		}
		if loadErr == nil {
			input.Review = prefs.Review
			graph, loadErr = s.builder.Build(workCtx, input)
		}
		if loadErr == nil {
			snapshot, loadErr = s.analyze(workCtx, graph, prefs.Review)
		}
		if ctx.Err() != nil {
			return contract.MapSnapshot{}, ctx.Err()
		}
		if loadErr != nil || !snapshot.Meta.Completeness.Complete() {
			if found {
				if json.Unmarshal(cached.graph, &graph) != nil {
					return snapshot, errors.New("invalid cached graph")
				}
				markStale(&graph.Meta)
				snapshot, err = s.analyze(ctx, graph, prefs.Review)
				s.mu.Lock()
				if s.generation == generation {
					cached.stale = true
					s.cache[key] = cached
				}
				s.mu.Unlock()
			} else {
				err = loadErr
			} // useful initial partial data is returned, never cached
		} else {
			// Encode before giving ownership to other callers. Cached graph and
			// analyzer inputs never share slices/maps/pointers across requests.
			encoded, e := json.Marshal(graph)
			if e != nil {
				return contract.MapSnapshot{}, e
			}
			s.mu.Lock()
			if s.generation == generation && ctx.Err() == nil {
				if !found && len(s.cache) >= cacheCapacity {
					s.evict()
				}
				s.cache[key] = cacheEntry{graph: encoded, used: generation}
			}
			s.mu.Unlock()
		}
	}
	s.mu.Lock()
	current := s.generation == generation
	s.mu.Unlock()
	if !current {
		return contract.MapSnapshot{}, context.Canceled
	}
	if ctx.Err() != nil {
		return contract.MapSnapshot{}, ctx.Err()
	}
	return snapshot, err
}
func markStale(meta *contract.Metadata) {
	meta.Stale = true
	meta.Warnings = append(meta.Warnings, contract.Warning{Code: "refresh_failed", Message: "Refresh failed; showing the previous successful snapshot.", IssueIDs: []contract.ID{}})
}
func (s *MapService) evict() {
	var oldest string
	var generation uint64 = ^uint64(0)
	for key, entry := range s.cache {
		if entry.used < generation {
			oldest = key
			generation = entry.used
		}
	}
	delete(s.cache, oldest)
}

var _ contract.MapService = (*MapService)(nil)

// Analyzer owns its argument; keep raw cached graph evidence independent even
// when an adapter mutates issue/status slices while producing its result.
func (s *MapService) analyze(ctx context.Context, g contract.Graph, review contract.ReviewConfig) (contract.MapSnapshot, error) {
	data, err := json.Marshal(g)
	if err != nil {
		return contract.MapSnapshot{}, err
	}
	var copy contract.Graph
	if err = json.Unmarshal(data, &copy); err != nil {
		return contract.MapSnapshot{}, err
	}
	return s.analyzer.Analyze(ctx, copy, review)
}

// A credential rejection or identity mismatch revokes offline fallback until
// the account is verified again. Cached data remains visibly stale.
func (s *MapService) invalidate(generation uint64, ctx context.Context) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.generation != generation || ctx.Err() != nil {
		return
	}
	s.verifiedIdentity = nil
	for key, entry := range s.cache {
		entry.stale = true
		s.cache[key] = entry
	}
}

// identityForMap may return a previously verified account alongside a transient
// error. The caller may then read only that account's matching cached selection;
// it must not start a fresh load. Superseded responses cannot rebind the scope.
func (s *MapService) identityForMap(ctx context.Context, generation uint64) (contract.Identity, error) {
	response, err := s.loader.Identity(ctx)
	if err == nil && (!response.Meta.Completeness.Complete() || !contract.ValidID(response.Data.User.ID) || !contract.ValidID(response.Data.Workspace.ID)) {
		err = errors.New("identity is incomplete")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if ctx.Err() != nil {
		return contract.Identity{}, ctx.Err()
	}
	if s.generation != generation {
		return contract.Identity{}, context.Canceled
	}
	if err == nil {
		identity := response.Data
		s.verifiedIdentity = &identity
		return identity, nil
	}
	for key, entry := range s.cache {
		entry.stale = true
		s.cache[key] = entry
	}
	if s.verifiedIdentity != nil && (errors.Is(err, linear.ErrUnavailable) || errors.Is(err, context.DeadlineExceeded)) {
		return *s.verifiedIdentity, err
	}
	s.verifiedIdentity = nil
	return contract.Identity{}, err
}
