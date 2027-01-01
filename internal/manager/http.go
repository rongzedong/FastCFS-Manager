package manager

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
)

type HTTPServer struct {
	store  *Store
	runner RemoteRunner
	token  string
}

func NewHTTPServer(store *Store, runner RemoteRunner, token string) http.Handler {
	server := &HTTPServer{store: store, runner: runner, token: token}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", server.health)
	mux.HandleFunc("GET /api/clusters", server.listClusters)
	mux.HandleFunc("POST /api/clusters", server.createCluster)
	mux.HandleFunc("GET /api/clusters/{id}", server.getCluster)
	mux.HandleFunc("PUT /api/clusters/{id}", server.updateCluster)
	mux.HandleFunc("DELETE /api/clusters/{id}", server.deleteCluster)
	mux.HandleFunc("GET /api/clusters/{id}/config", server.getConfig)
	mux.HandleFunc("GET /api/clusters/{id}/config/versions", server.listConfigVersions)
	mux.HandleFunc("PUT /api/clusters/{id}/config", server.putConfig)
	mux.HandleFunc("POST /api/clusters/{id}/config/versions/{version}/restore", server.restoreConfigVersion)
	mux.HandleFunc("POST /api/clusters/{id}/operations", server.createOperation)
	mux.HandleFunc("GET /api/clusters/{id}/operations", server.listOperations)
	mux.HandleFunc("GET /api/operations/{id}", server.getOperation)
	mux.HandleFunc("/", serveUI)
	return server.auth(mux)
}

func (s *HTTPServer) auth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/api/") || r.URL.Path == "/api/health" || s.token == "" {
			next.ServeHTTP(w, r)
			return
		}
		header := r.Header.Get("Authorization")
		if !strings.HasPrefix(header, "Bearer ") {
			writeError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		provided := strings.TrimPrefix(header, "Bearer ")
		if subtle.ConstantTimeCompare([]byte(provided), []byte(s.token)) != 1 {
			writeError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *HTTPServer) health(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *HTTPServer) listClusters(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.store.ListClusters())
}

func (s *HTTPServer) createCluster(w http.ResponseWriter, r *http.Request) {
	var cluster Cluster
	if !decodeJSON(w, r, &cluster) {
		return
	}
	if err := ValidateCluster(cluster); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.store.CreateCluster(cluster); err != nil {
		if errors.Is(err, ErrConflict) {
			writeError(w, http.StatusConflict, "cluster id already exists")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	created, err := s.store.GetCluster(cluster.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeCluster(w, http.StatusCreated, created)
}

func (s *HTTPServer) getCluster(w http.ResponseWriter, r *http.Request) {
	cluster, err := s.store.GetCluster(r.PathValue("id"))
	if err != nil {
		handleStoreError(w, err)
		return
	}
	writeCluster(w, http.StatusOK, cluster)
}

func (s *HTTPServer) updateCluster(w http.ResponseWriter, r *http.Request) {
	var cluster Cluster
	if !decodeJSON(w, r, &cluster) {
		return
	}
	if cluster.ID != r.PathValue("id") {
		writeError(w, http.StatusBadRequest, "body id must match URL id")
		return
	}
	if err := ValidateCluster(cluster); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.store.UpdateCluster(cluster); err != nil {
		handleStoreError(w, err)
		return
	}
	updated, err := s.store.GetCluster(cluster.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeCluster(w, http.StatusOK, updated)
}

func (s *HTTPServer) deleteCluster(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	for _, operation := range s.store.ListOperations(id) {
		if operation.State == "pending" || operation.State == "running" {
			writeError(w, http.StatusConflict, "cluster has an operation in progress")
			return
		}
	}
	if err := s.store.DeleteCluster(id); err != nil {
		handleStoreError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *HTTPServer) getConfig(w http.ResponseWriter, r *http.Request) {
	var revision ConfigRevision
	var err error
	if version := r.URL.Query().Get("version"); version != "" {
		parsed, parseErr := strconv.Atoi(version)
		if parseErr != nil || parsed < 1 {
			writeError(w, http.StatusBadRequest, "version must be a positive integer")
			return
		}
		revision, err = s.store.GetConfigRevision(r.PathValue("id"), parsed)
	} else {
		revision, err = s.store.CurrentConfig(r.PathValue("id"))
	}
	if err != nil {
		handleStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, revision)
}

func (s *HTTPServer) listConfigVersions(w http.ResponseWriter, r *http.Request) {
	cluster, err := s.store.GetCluster(r.PathValue("id"))
	if err != nil {
		handleStoreError(w, err)
		return
	}
	versions := make([]map[string]any, 0, len(cluster.ConfigRevisions))
	for _, revision := range cluster.ConfigRevisions {
		versions = append(versions, map[string]any{
			"version":    revision.Version,
			"created_at": revision.CreatedAt,
			"modules":    revisionModules(revision),
		})
	}
	writeJSON(w, http.StatusOK, versions)
}

func (s *HTTPServer) putConfig(w http.ResponseWriter, r *http.Request) {
	var request ConfigRequest
	if !decodeJSON(w, r, &request) {
		return
	}
	cluster, err := s.store.GetCluster(r.PathValue("id"))
	if err != nil {
		handleStoreError(w, err)
		return
	}
	if err := ValidateConfigBundle(cluster, request); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	revision, err := s.store.AddConfigRevision(r.PathValue("id"), request)
	if err != nil {
		handleStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, revision.ConfigRevisions[len(revision.ConfigRevisions)-1])
}

func (s *HTTPServer) restoreConfigVersion(w http.ResponseWriter, r *http.Request) {
	version, err := strconv.Atoi(r.PathValue("version"))
	if err != nil || version < 1 {
		writeError(w, http.StatusBadRequest, "version must be a positive integer")
		return
	}
	revision, err := s.store.GetConfigRevision(r.PathValue("id"), version)
	if err != nil {
		handleStoreError(w, err)
		return
	}
	restored, err := s.store.AddConfigRevision(r.PathValue("id"), ConfigRequest{
		Files:     revision.Files,
		NodeFiles: revision.NodeFiles,
	})
	if err != nil {
		handleStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, restored.ConfigRevisions[len(restored.ConfigRevisions)-1])
}

func (s *HTTPServer) createOperation(w http.ResponseWriter, r *http.Request) {
	cluster, err := s.store.GetCluster(r.PathValue("id"))
	if err != nil {
		handleStoreError(w, err)
		return
	}
	var request OperationRequest
	if !decodeJSON(w, r, &request) {
		return
	}
	if request.Action != "status" && request.Action != "start" &&
		request.Action != "stop" && request.Action != "restart" &&
		request.Action != "sync-config" {
		writeError(w, http.StatusBadRequest, "action must be status, start, stop, restart, or sync-config")
		return
	}
	if request.Action != "status" {
		if _, ok := modules[request.Module]; !ok {
			writeError(w, http.StatusBadRequest, "a supported module is required for this action")
			return
		}
	}
	var config ConfigRevision
	if request.Action == "sync-config" {
		config, err = s.store.CurrentConfig(cluster.ID)
		if err != nil {
			writeError(w, http.StatusConflict, "save a configuration revision before syncing")
			return
		}
		if !revisionHasModule(config, request.Module) {
			writeError(w, http.StatusConflict, "current revision has no files for the selected module")
			return
		}
	}
	targets, err := selectTargets(cluster, request)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if request.Action == "sync-config" {
		for _, target := range targets {
			if len(configFilesForTarget(config, target)) == 0 {
				writeError(w, http.StatusConflict, fmt.Sprintf("current revision has no %s config for node %s", request.Module, target.node.ID))
				return
			}
		}
	}
	operationID, err := newID()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not create operation id")
		return
	}
	operation := Operation{
		ID:        operationID,
		ClusterID: cluster.ID,
		Action:    request.Action,
		Module:    request.Module,
		NodeIDs:   request.NodeIDs,
		State:     "pending",
		Results:   []NodeResult{},
		CreatedAt: time.Now().UTC(),
		UpdatedAt: time.Now().UTC(),
	}
	if err := s.store.CreateOperation(operation); err != nil {
		if errors.Is(err, ErrConflict) {
			writeError(w, http.StatusConflict, "another operation is already running for this cluster")
			return
		}
		if errors.Is(err, ErrNotFound) {
			writeError(w, http.StatusNotFound, "cluster not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	go s.executeOperation(operation.ID, request.Action, targets, config)
	writeJSON(w, http.StatusAccepted, operation)
}

func (s *HTTPServer) listOperations(w http.ResponseWriter, r *http.Request) {
	if _, err := s.store.GetCluster(r.PathValue("id")); err != nil {
		handleStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.store.ListOperations(r.PathValue("id")))
}

func (s *HTTPServer) getOperation(w http.ResponseWriter, r *http.Request) {
	operation, err := s.store.GetOperation(r.PathValue("id"))
	if err != nil {
		handleStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, operation)
}

type operationTarget struct {
	node   Node
	module Module
}

func selectTargets(cluster Cluster, request OperationRequest) ([]operationTarget, error) {
	selectedNodes := make(map[string]struct{}, len(request.NodeIDs))
	for _, id := range request.NodeIDs {
		if _, exists := selectedNodes[id]; exists {
			return nil, fmt.Errorf("node id %q was selected more than once", id)
		}
		selectedNodes[id] = struct{}{}
	}
	foundRequested := make(map[string]struct{}, len(selectedNodes))
	targets := make([]operationTarget, 0)
	for _, node := range cluster.Nodes {
		if len(selectedNodes) > 0 {
			if _, selected := selectedNodes[node.ID]; !selected {
				continue
			}
			foundRequested[node.ID] = struct{}{}
		}
		for _, module := range node.Modules {
			if request.Module != "" && request.Module != module {
				continue
			}
			targets = append(targets, operationTarget{node: node, module: module})
		}
	}
	for id := range selectedNodes {
		if _, exists := foundRequested[id]; !exists {
			return nil, fmt.Errorf("node %q does not exist in this cluster", id)
		}
	}
	if len(targets) == 0 {
		return nil, fmt.Errorf("no nodes match the requested module and node selection")
	}
	return targets, nil
}

func (s *HTTPServer) executeOperation(id, action string, targets []operationTarget, config ConfigRevision) {
	if err := s.store.UpdateOperation(id, func(operation *Operation) {
		operation.State = "running"
	}); err != nil {
		log.Printf("operation %s could not be marked running: %v", id, err)
		return
	}
	allSucceeded := true
	for _, target := range targets {
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		state, message := s.executeTarget(ctx, action, target, config)
		cancel()
		if state == "failed" {
			allSucceeded = false
		}
		result := NodeResult{
			NodeID:  target.node.ID,
			Module:  target.module,
			State:   state,
			Message: message,
		}
		if err := s.store.UpdateOperation(id, func(operation *Operation) {
			operation.Results = append(operation.Results, result)
		}); err != nil {
			log.Printf("operation %s could not record node result: %v", id, err)
			return
		}
	}
	finalState := "succeeded"
	if !allSucceeded {
		finalState = "failed"
	}
	if err := s.store.UpdateOperation(id, func(operation *Operation) {
		operation.State = finalState
	}); err != nil {
		log.Printf("operation %s could not be marked %s: %v", id, finalState, err)
	}
}

func (s *HTTPServer) executeTarget(ctx context.Context, action string, target operationTarget, config ConfigRevision) (string, string) {
	info := modules[target.module]
	if action == "sync-config" {
		files := configFilesForTarget(config, target)
		names := make([]string, 0, len(files))
		for name := range files {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			content := files[name]
			path := "/etc/fastcfs/" + info.configDir + "/" + name
			command := "sudo -n sh -c 'umask 027; cat > " + path + ".manager-tmp && mv " + path + ".manager-tmp " + path + "'"
			if _, err := s.runner.Run(ctx, target.node, command, []byte(content)); err != nil {
				return "failed", err.Error()
			}
			hash := fmt.Sprintf("%x", sha256.Sum256([]byte(content)))
			output, err := s.runner.Run(ctx, target.node, "sudo -n sha256sum "+path, nil)
			if err != nil {
				return "failed", err.Error()
			}
			if !strings.HasPrefix(output, hash+" ") && output != hash {
				return "failed", fmt.Sprintf("checksum mismatch for %s", name)
			}
		}
		return "succeeded", fmt.Sprintf("synced config version %d", config.Version)
	}

	if action == "status" {
		output, err := s.runner.Run(ctx, target.node, "systemctl is-active "+info.service, nil)
		if err == nil {
			return output, ""
		}
		switch output {
		case "inactive", "failed", "activating", "deactivating", "unknown":
			return output, ""
		default:
			return "failed", err.Error()
		}
	}
	command := "sudo -n systemctl " + action + " " + info.service
	output, err := s.runner.Run(ctx, target.node, command, nil)
	if err != nil {
		return "failed", err.Error()
	}
	if output == "" {
		output = action + " completed"
	}
	return "succeeded", output
}

func revisionModules(revision ConfigRevision) []Module {
	set := make(map[Module]struct{})
	for module := range revision.Files {
		set[module] = struct{}{}
	}
	for _, nodeFiles := range revision.NodeFiles {
		for module := range nodeFiles {
			set[module] = struct{}{}
		}
	}
	result := make([]Module, 0, len(set))
	for module := range set {
		result = append(result, module)
	}
	sort.Slice(result, func(i, j int) bool { return result[i] < result[j] })
	return result
}

func revisionHasModule(revision ConfigRevision, module Module) bool {
	if len(revision.Files[module]) > 0 {
		return true
	}
	for _, files := range revision.NodeFiles {
		if len(files[module]) > 0 {
			return true
		}
	}
	return false
}

func configFilesForTarget(revision ConfigRevision, target operationTarget) map[string]string {
	result := make(map[string]string, len(revision.Files[target.module]))
	for name, content := range revision.Files[target.module] {
		result[name] = content
	}
	for name, content := range revision.NodeFiles[target.node.ID][target.module] {
		result[name] = content
	}
	return result
}

func decodeJSON(w http.ResponseWriter, r *http.Request, target any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 2*1024*1024)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return false
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, "request must contain exactly one JSON value")
		return false
	}
	return true
}

func writeCluster(w http.ResponseWriter, status int, cluster Cluster) {
	cluster.ConfigRevisions = nil
	writeJSON(w, status, cluster)
}

func handleStoreError(w http.ResponseWriter, err error) {
	if errors.Is(err, ErrNotFound) {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	if errors.Is(err, ErrConflict) {
		writeError(w, http.StatusConflict, "conflict")
		return
	}
	writeError(w, http.StatusInternalServerError, err.Error())
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
