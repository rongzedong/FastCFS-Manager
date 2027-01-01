package manager

import "time"

type Module string

const (
	ModuleFDIR   Module = "fdir"
	ModuleFStore Module = "fstore"
	ModuleAuth   Module = "auth"
	ModuleVote   Module = "vote"
	ModuleFuse   Module = "fuseclient"
)

var modules = map[Module]moduleInfo{
	ModuleFDIR:   {service: "fastdir", configDir: "fdir", files: set("client.conf", "cluster.conf", "server.conf", "storage.conf", "dbstore.conf")},
	ModuleFStore: {service: "faststore", configDir: "fstore", files: set("client.conf", "cluster.conf", "server.conf", "storage.conf", "dbstore.conf")},
	ModuleAuth:   {service: "fastauth", configDir: "auth", files: set("auth.conf", "client.conf", "cluster.conf", "server.conf", "session.conf")},
	ModuleVote:   {service: "fastvote", configDir: "vote", files: set("client.conf", "cluster.conf", "server.conf")},
	ModuleFuse:   {service: "fastcfs", configDir: "fcfs", files: set("fuse.conf")},
}

type moduleInfo struct {
	service   string
	configDir string
	files     map[string]struct{}
}

func set(values ...string) map[string]struct{} {
	result := make(map[string]struct{}, len(values))
	for _, value := range values {
		result[value] = struct{}{}
	}
	return result
}

type Node struct {
	ID      string   `json:"id"`
	Host    string   `json:"host"`
	User    string   `json:"user,omitempty"`
	Port    int      `json:"port,omitempty"`
	Modules []Module `json:"modules"`
}

type ConfigRevision struct {
	Version   int                                     `json:"version"`
	CreatedAt time.Time                               `json:"created_at"`
	Files     map[Module]map[string]string            `json:"files"`
	NodeFiles map[string]map[Module]map[string]string `json:"node_files,omitempty"`
}

type Cluster struct {
	ID              string           `json:"id"`
	Name            string           `json:"name"`
	Nodes           []Node           `json:"nodes"`
	ConfigVersion   int              `json:"config_version"`
	ConfigRevisions []ConfigRevision `json:"config_revisions,omitempty"`
	CreatedAt       time.Time        `json:"created_at"`
	UpdatedAt       time.Time        `json:"updated_at"`
}

type ClusterSummary struct {
	ID            string    `json:"id"`
	Name          string    `json:"name"`
	NodeCount     int       `json:"node_count"`
	ConfigVersion int       `json:"config_version"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

type Operation struct {
	ID        string       `json:"id"`
	ClusterID string       `json:"cluster_id"`
	Action    string       `json:"action"`
	Module    Module       `json:"module,omitempty"`
	NodeIDs   []string     `json:"node_ids,omitempty"`
	State     string       `json:"state"`
	Results   []NodeResult `json:"results"`
	CreatedAt time.Time    `json:"created_at"`
	UpdatedAt time.Time    `json:"updated_at"`
}

type NodeResult struct {
	NodeID  string `json:"node_id"`
	Module  Module `json:"module"`
	State   string `json:"state"`
	Message string `json:"message,omitempty"`
}

type OperationRequest struct {
	Action  string   `json:"action"`
	Module  Module   `json:"module,omitempty"`
	NodeIDs []string `json:"node_ids,omitempty"`
}

type ConfigRequest struct {
	Files     map[Module]map[string]string            `json:"files"`
	NodeFiles map[string]map[Module]map[string]string `json:"node_files,omitempty"`
}
