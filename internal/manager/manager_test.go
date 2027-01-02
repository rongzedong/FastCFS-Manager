package manager

import (
	"context"
	"encoding/base64"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func testCluster() Cluster {
	return Cluster{
		ID:   "test",
		Name: "Test cluster",
		Nodes: []Node{{
			ID:      "node1",
			Host:    "10.0.0.1",
			User:    "ops",
			Modules: []Module{ModuleFDIR, ModuleFuse},
		}},
	}
}

func TestValidateClusterDefaultsPortAndRejectsCommandInjection(t *testing.T) {
	cluster := testCluster()
	if err := ValidateCluster(cluster); err != nil {
		t.Fatalf("ValidateCluster() error = %v", err)
	}
	if cluster.Nodes[0].Port != 22 {
		t.Fatalf("default port = %d, want 22", cluster.Nodes[0].Port)
	}
	cluster.Nodes[0].Host = "host;touch /tmp/pwned"
	if err := ValidateCluster(cluster); err == nil {
		t.Fatal("ValidateCluster() accepted an invalid host")
	}
}

func TestValidateConfigAllowlist(t *testing.T) {
	if err := ValidateConfig(map[Module]map[string]string{
		ModuleFDIR: {"cluster.conf": "data"},
	}); err != nil {
		t.Fatalf("ValidateConfig() error = %v", err)
	}
	for _, invalid := range []string{"../server.conf", "keys/admin.key", "admin.key"} {
		if err := ValidateConfig(map[Module]map[string]string{
			ModuleAuth: {invalid: "secret"},
		}); err == nil {
			t.Errorf("ValidateConfig() accepted %q", invalid)
		}
	}
}

func TestValidateConfigBundleAllowsNodeOverridesOnlyForHostedModules(t *testing.T) {
	cluster := testCluster()
	valid := ConfigRequest{
		NodeFiles: map[string]map[Module]map[string]string{
			"node1": {ModuleFDIR: {"server.conf": "node-specific"}},
		},
	}
	if err := ValidateConfigBundle(cluster, valid); err != nil {
		t.Fatalf("ValidateConfigBundle() error = %v", err)
	}
	valid.NodeFiles["node1"][ModuleFStore] = map[string]string{"server.conf": "not hosted"}
	if err := ValidateConfigBundle(cluster, valid); err == nil {
		t.Fatal("ValidateConfigBundle() accepted an override for a module not hosted by the node")
	}
}

func TestStorePersistsConfigRevisionsAndRecoversOperations(t *testing.T) {
	path := t.TempDir() + "/state.json"
	store, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := ValidateCluster(testCluster()); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateCluster(testCluster()); err != nil {
		t.Fatal(err)
	}
	config := map[Module]map[string]string{ModuleFDIR: {"cluster.conf": "test"}}
	if _, err := store.AddConfigRevision("test", ConfigRequest{Files: config}); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateOperation(Operation{
		ID: "pending-op", ClusterID: "test", State: "pending",
	}); err != nil {
		t.Fatal(err)
	}
	reloaded, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	revision, err := reloaded.GetConfigRevision("test", 1)
	if err != nil || revision.Files[ModuleFDIR]["cluster.conf"] != "test" {
		t.Fatalf("GetConfigRevision() = %#v, %v", revision, err)
	}
	if err := reloaded.RecoverInterruptedOperations(); err != nil {
		t.Fatal(err)
	}
	operation, err := reloaded.GetOperation("pending-op")
	if err != nil || operation.State != "interrupted" {
		t.Fatalf("recovered operation = %#v, %v", operation, err)
	}
}

type fakeRunner struct {
	mu       sync.Mutex
	commands []string
	uploads  [][]byte
	checksum string
	configs  map[string]map[Module]map[string]string
}

func (r *fakeRunner) Run(_ context.Context, node Node, command string, input []byte) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.commands = append(r.commands, command)
	if strings.Contains(command, "base64 <") {
		var output strings.Builder
		for module, files := range r.configs[node.ID] {
			info := modules[module]
			for name, content := range files {
				path := "/etc/fastcfs/" + info.configDir + "/" + name
				output.WriteString(path)
				output.WriteByte('\t')
				output.WriteString(base64.StdEncoding.EncodeToString([]byte(content)))
				output.WriteByte('\n')
			}
		}
		return output.String(), nil
	}
	if len(input) > 0 {
		r.uploads = append(r.uploads, append([]byte(nil), input...))
		r.checksum = fmt.Sprintf("%x", sha256.Sum256(input))
		return "", nil
	}
	if strings.Contains(command, "sha256sum ") {
		return r.checksum + " " + strings.TrimPrefix(command, "sudo -n sha256sum "), nil
	}
	if strings.HasPrefix(command, "systemctl is-active ") {
		return "active", nil
	}
	return "completed", nil
}

func TestHTTPImportNode1ConfigBuildsSharedAndNodeSpecificBundle(t *testing.T) {
	store, err := OpenStore(t.TempDir() + "/state.json")
	if err != nil {
		t.Fatal(err)
	}
	cluster := testCluster()
	cluster.Nodes = append(cluster.Nodes, Node{
		ID: "node2", Host: "10.0.0.2", User: "ops", Modules: []Module{ModuleFDIR, ModuleFuse},
	})
	if err := store.CreateCluster(cluster); err != nil {
		t.Fatal(err)
	}
	runner := &fakeRunner{configs: map[string]map[Module]map[string]string{
		"node1": {
			ModuleFDIR: {"cluster.conf": "shared cluster", "server.conf": "node1 server"},
			ModuleFuse: {"fuse.conf": "node1 mount"},
		},
		"node2": {
			ModuleFDIR: {"cluster.conf": "shared cluster", "server.conf": "node2 server"},
			ModuleFuse: {"fuse.conf": "node2 mount"},
		},
	}}
	server := httptest.NewServer(NewHTTPServer(store, runner, "test-token"))
	defer server.Close()

	request, err := http.NewRequest(http.MethodPost, server.URL+"/api/clusters/test/config/import-node1", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer test-token")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("import status = %d, want %d", response.StatusCode, http.StatusOK)
	}
	var bundle ConfigRequest
	if err := json.NewDecoder(response.Body).Decode(&bundle); err != nil {
		t.Fatal(err)
	}
	if bundle.Files[ModuleFDIR]["cluster.conf"] != "shared cluster" {
		t.Fatalf("shared configuration = %#v", bundle.Files)
	}
	if bundle.NodeFiles["node1"][ModuleFDIR]["server.conf"] != "node1 server" ||
		bundle.NodeFiles["node2"][ModuleFDIR]["server.conf"] != "node2 server" ||
		bundle.NodeFiles["node1"][ModuleFuse]["fuse.conf"] != "node1 mount" ||
		bundle.NodeFiles["node2"][ModuleFuse]["fuse.conf"] != "node2 mount" {
		t.Fatalf("node-specific configuration = %#v", bundle.NodeFiles)
	}
	if _, err := store.CurrentConfig(cluster.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("import created a configuration revision: CurrentConfig() error = %v", err)
	}
}

func TestHTTPConfigSyncIsAuthenticatedAndRecordsOperation(t *testing.T) {
	store, err := OpenStore(t.TempDir() + "/state.json")
	if err != nil {
		t.Fatal(err)
	}
	cluster := testCluster()
	if err := store.CreateCluster(cluster); err != nil {
		t.Fatal(err)
	}
	sharedConfig := "[server-1]\nhost = common.example\n"
	nodeConfig := "[server-1]\nhost = node1.example\n"
	if _, err := store.AddConfigRevision(cluster.ID, ConfigRequest{
		Files: map[Module]map[string]string{
			ModuleFDIR: {"cluster.conf": sharedConfig},
		},
		NodeFiles: map[string]map[Module]map[string]string{
			"node1": {ModuleFDIR: {"cluster.conf": nodeConfig}},
		},
	}); err != nil {
		t.Fatal(err)
	}
	runner := &fakeRunner{}
	server := httptest.NewServer(NewHTTPServer(store, runner, "test-token"))
	defer server.Close()

	response, err := http.Get(server.URL + "/api/clusters")
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status = %d, want %d", response.StatusCode, http.StatusUnauthorized)
	}

	body, _ := json.Marshal(OperationRequest{Action: "sync-config", Module: ModuleFDIR})
	request, _ := http.NewRequest(http.MethodPost, server.URL+"/api/clusters/test/operations", strings.NewReader(string(body)))
	request.Header.Set("Authorization", "Bearer test-token")
	request.Header.Set("Content-Type", "application/json")
	response, err = http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	var submitted Operation
	if err := json.NewDecoder(response.Body).Decode(&submitted); err != nil {
		response.Body.Close()
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusAccepted {
		t.Fatalf("operation response = %d, want %d", response.StatusCode, http.StatusAccepted)
	}

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		operation, err := store.GetOperation(submitted.ID)
		if err != nil {
			t.Fatal(err)
		}
		if operation.State == "succeeded" {
			if len(operation.Results) != 1 || operation.Results[0].State != "succeeded" {
				t.Fatalf("operation results = %#v", operation.Results)
			}
			if len(runner.uploads) != 1 || string(runner.uploads[0]) != nodeConfig {
				t.Fatalf("node-specific config upload = %q, want %q", runner.uploads, nodeConfig)
			}
			return
		}
		if operation.State == "failed" {
			t.Fatalf("operation failed: %#v", operation)
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("operation did not complete")
}
