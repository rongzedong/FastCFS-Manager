package manager

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

var ErrNotFound = errors.New("not found")
var ErrConflict = errors.New("already exists")

type diskState struct {
	Clusters   map[string]Cluster   `json:"clusters"`
	Operations map[string]Operation `json:"operations"`
}

type Store struct {
	mu    sync.RWMutex
	path  string
	state diskState
}

func OpenStore(path string) (*Store, error) {
	store := &Store{
		path: path,
		state: diskState{
			Clusters:   make(map[string]Cluster),
			Operations: make(map[string]Operation),
		},
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("read state file: %w", err)
		}
		if err := store.persistLocked(); err != nil {
			return nil, err
		}
		return store, nil
	}
	if err := json.Unmarshal(data, &store.state); err != nil {
		return nil, fmt.Errorf("decode state file: %w", err)
	}
	if store.state.Clusters == nil {
		store.state.Clusters = make(map[string]Cluster)
	}
	if store.state.Operations == nil {
		store.state.Operations = make(map[string]Operation)
	}
	return store, nil
}

func (s *Store) ListClusters() []ClusterSummary {
	s.mu.RLock()
	defer s.mu.RUnlock()
	result := make([]ClusterSummary, 0, len(s.state.Clusters))
	for _, cluster := range s.state.Clusters {
		result = append(result, summary(cluster))
	}
	sort.Slice(result, func(i, j int) bool { return result[i].ID < result[j].ID })
	return result
}

func (s *Store) GetCluster(id string) (Cluster, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	cluster, ok := s.state.Clusters[id]
	if !ok {
		return Cluster{}, ErrNotFound
	}
	return clone(cluster)
}

func (s *Store) CreateCluster(cluster Cluster) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.state.Clusters[cluster.ID]; exists {
		return ErrConflict
	}
	now := time.Now().UTC()
	cluster.CreatedAt = now
	cluster.UpdatedAt = now
	s.state.Clusters[cluster.ID] = cluster
	if err := s.persistLocked(); err != nil {
		delete(s.state.Clusters, cluster.ID)
		return err
	}
	return nil
}

func (s *Store) UpdateCluster(cluster Cluster) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	old, exists := s.state.Clusters[cluster.ID]
	if !exists {
		return ErrNotFound
	}
	cluster.CreatedAt = old.CreatedAt
	cluster.ConfigVersion = old.ConfigVersion
	cluster.ConfigRevisions = old.ConfigRevisions
	cluster.UpdatedAt = time.Now().UTC()
	s.state.Clusters[cluster.ID] = cluster
	if err := s.persistLocked(); err != nil {
		s.state.Clusters[cluster.ID] = old
		return err
	}
	return nil
}

func (s *Store) DeleteCluster(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	old, exists := s.state.Clusters[id]
	if !exists {
		return ErrNotFound
	}
	for _, operation := range s.state.Operations {
		if operation.ClusterID == id && (operation.State == "pending" || operation.State == "running") {
			return ErrConflict
		}
	}
	delete(s.state.Clusters, id)
	if err := s.persistLocked(); err != nil {
		s.state.Clusters[id] = old
		return err
	}
	return nil
}

func (s *Store) AddConfigRevision(id string, bundle ConfigRequest) (Cluster, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cluster, exists := s.state.Clusters[id]
	if !exists {
		return Cluster{}, ErrNotFound
	}
	old := cluster
	version := cluster.ConfigVersion + 1
	cluster.ConfigVersion = version
	cluster.ConfigRevisions = append(cluster.ConfigRevisions, ConfigRevision{
		Version:   version,
		CreatedAt: time.Now().UTC(),
		Files:     bundle.Files,
		NodeFiles: bundle.NodeFiles,
	})
	cluster.UpdatedAt = time.Now().UTC()
	s.state.Clusters[id] = cluster
	if err := s.persistLocked(); err != nil {
		s.state.Clusters[id] = old
		return Cluster{}, err
	}
	return clone(cluster)
}

func (s *Store) CurrentConfig(id string) (ConfigRevision, error) {
	cluster, err := s.GetCluster(id)
	if err != nil {
		return ConfigRevision{}, err
	}
	if len(cluster.ConfigRevisions) == 0 {
		return ConfigRevision{}, ErrNotFound
	}
	return clone(cluster.ConfigRevisions[len(cluster.ConfigRevisions)-1])
}

func (s *Store) GetConfigRevision(id string, version int) (ConfigRevision, error) {
	cluster, err := s.GetCluster(id)
	if err != nil {
		return ConfigRevision{}, err
	}
	for _, revision := range cluster.ConfigRevisions {
		if revision.Version == version {
			return revision, nil
		}
	}
	return ConfigRevision{}, ErrNotFound
}

func (s *Store) CreateOperation(operation Operation) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.state.Clusters[operation.ClusterID]; !exists {
		return ErrNotFound
	}
	if _, exists := s.state.Operations[operation.ID]; exists {
		return ErrConflict
	}
	for _, existing := range s.state.Operations {
		if existing.ClusterID == operation.ClusterID &&
			(existing.State == "pending" || existing.State == "running") {
			return ErrConflict
		}
	}
	s.state.Operations[operation.ID] = operation
	if err := s.persistLocked(); err != nil {
		delete(s.state.Operations, operation.ID)
		return err
	}
	return nil
}

func (s *Store) UpdateOperation(id string, update func(*Operation)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	operation, exists := s.state.Operations[id]
	if !exists {
		return ErrNotFound
	}
	old := operation
	update(&operation)
	operation.UpdatedAt = time.Now().UTC()
	s.state.Operations[id] = operation
	if err := s.persistLocked(); err != nil {
		s.state.Operations[id] = old
		return err
	}
	return nil
}

func (s *Store) GetOperation(id string) (Operation, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	operation, exists := s.state.Operations[id]
	if !exists {
		return Operation{}, ErrNotFound
	}
	return clone(operation)
}

func (s *Store) ListOperations(clusterID string) []Operation {
	s.mu.RLock()
	defer s.mu.RUnlock()
	result := make([]Operation, 0)
	for _, operation := range s.state.Operations {
		if clusterID == "" || operation.ClusterID == clusterID {
			operation.NodeIDs = append([]string(nil), operation.NodeIDs...)
			operation.Results = append([]NodeResult(nil), operation.Results...)
			result = append(result, operation)
		}
	}
	sort.Slice(result, func(i, j int) bool {
		return result[i].CreatedAt.After(result[j].CreatedAt)
	})
	return result
}

func (s *Store) RecoverInterruptedOperations() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	changed := false
	for id, operation := range s.state.Operations {
		if operation.State == "pending" || operation.State == "running" {
			operation.State = "interrupted"
			operation.UpdatedAt = time.Now().UTC()
			s.state.Operations[id] = operation
			changed = true
		}
	}
	if changed {
		return s.persistLocked()
	}
	return nil
}

func summary(cluster Cluster) ClusterSummary {
	return ClusterSummary{
		ID:            cluster.ID,
		Name:          cluster.Name,
		NodeCount:     len(cluster.Nodes),
		ConfigVersion: cluster.ConfigVersion,
		CreatedAt:     cluster.CreatedAt,
		UpdatedAt:     cluster.UpdatedAt,
	}
}

func clone[T any](value T) (T, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return value, err
	}
	var result T
	err = json.Unmarshal(data, &result)
	return result, err
}

func (s *Store) persistLocked() error {
	if err := os.MkdirAll(filepath.Dir(s.path), 0700); err != nil {
		return fmt.Errorf("create state directory: %w", err)
	}
	data, err := json.MarshalIndent(s.state, "", "  ")
	if err != nil {
		return fmt.Errorf("encode state: %w", err)
	}
	temp, err := os.CreateTemp(filepath.Dir(s.path), ".fastcfs-manager-*.tmp")
	if err != nil {
		return fmt.Errorf("create temporary state file: %w", err)
	}
	tempName := temp.Name()
	defer os.Remove(tempName)
	if err := temp.Chmod(0600); err != nil {
		temp.Close()
		return fmt.Errorf("set state file permissions: %w", err)
	}
	if _, err := temp.Write(data); err != nil {
		temp.Close()
		return fmt.Errorf("write state file: %w", err)
	}
	if err := temp.Sync(); err != nil {
		temp.Close()
		return fmt.Errorf("sync state file: %w", err)
	}
	if err := temp.Close(); err != nil {
		return fmt.Errorf("close state file: %w", err)
	}
	if err := os.Rename(tempName, s.path); err != nil {
		return fmt.Errorf("replace state file: %w", err)
	}
	return nil
}
