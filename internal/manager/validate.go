package manager

import (
	"fmt"
	"net"
	"regexp"
	"strings"
)

var identifierPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,62}$`)
var hostnamePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9.-]*$`)
var usernamePattern = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_-]{0,31}$`)

func ValidateCluster(cluster Cluster) error {
	if !identifierPattern.MatchString(cluster.ID) {
		return fmt.Errorf("cluster id must be 1-63 letters, digits, underscores, or hyphens")
	}
	if strings.TrimSpace(cluster.Name) == "" || len(cluster.Name) > 128 {
		return fmt.Errorf("cluster name is required and must be at most 128 characters")
	}
	if len(cluster.Nodes) == 0 {
		return fmt.Errorf("cluster must contain at least one node")
	}
	nodeIDs := make(map[string]struct{}, len(cluster.Nodes))
	for i := range cluster.Nodes {
		node := &cluster.Nodes[i]
		if !identifierPattern.MatchString(node.ID) {
			return fmt.Errorf("node id %q is invalid", node.ID)
		}
		if _, exists := nodeIDs[node.ID]; exists {
			return fmt.Errorf("duplicate node id %q", node.ID)
		}
		nodeIDs[node.ID] = struct{}{}
		if net.ParseIP(node.Host) == nil && !hostnamePattern.MatchString(node.Host) {
			return fmt.Errorf("node %q has invalid host %q", node.ID, node.Host)
		}
		if node.User != "" && !usernamePattern.MatchString(node.User) {
			return fmt.Errorf("node %q has invalid SSH user", node.ID)
		}
		if node.Port == 0 {
			node.Port = 22
		}
		if node.Port < 1 || node.Port > 65535 {
			return fmt.Errorf("node %q has invalid SSH port", node.ID)
		}
		if len(node.Modules) == 0 {
			return fmt.Errorf("node %q must list at least one module", node.ID)
		}
		seenModules := make(map[Module]struct{}, len(node.Modules))
		for _, module := range node.Modules {
			if _, ok := modules[module]; !ok {
				return fmt.Errorf("node %q has unsupported module %q", node.ID, module)
			}
			if _, exists := seenModules[module]; exists {
				return fmt.Errorf("node %q lists module %q more than once", node.ID, module)
			}
			seenModules[module] = struct{}{}
		}
	}
	return nil
}

func ValidateConfig(files map[Module]map[string]string) error {
	if len(files) == 0 {
		return fmt.Errorf("at least one module configuration is required")
	}
	total := 0
	count, size, err := validateConfigFiles(files)
	if err != nil {
		return err
	}
	total += size
	if count == 0 {
		return fmt.Errorf("at least one configuration file is required")
	}
	if total > 2*1024*1024 {
		return fmt.Errorf("configuration bundle exceeds 2 MiB")
	}
	return nil
}

func ValidateConfigBundle(cluster Cluster, bundle ConfigRequest) error {
	total := 0
	count := 0
	for module, files := range bundle.Files {
		if _, ok := modules[module]; !ok {
			return fmt.Errorf("unsupported module %q", module)
		}
		fileCount, size, err := validateConfigFiles(map[Module]map[string]string{module: files})
		if err != nil {
			return err
		}
		count += fileCount
		total += size
	}
	nodes := make(map[string]Node, len(cluster.Nodes))
	for _, node := range cluster.Nodes {
		nodes[node.ID] = node
	}
	for nodeID, nodeModules := range bundle.NodeFiles {
		node, exists := nodes[nodeID]
		if !exists {
			return fmt.Errorf("configuration override references unknown node %q", nodeID)
		}
		if len(nodeModules) == 0 {
			return fmt.Errorf("node %q has an empty configuration override", nodeID)
		}
		hostedModules := make(map[Module]struct{}, len(node.Modules))
		for _, module := range node.Modules {
			hostedModules[module] = struct{}{}
		}
		for module, files := range nodeModules {
			if _, ok := hostedModules[module]; !ok {
				return fmt.Errorf("node %q does not host module %q", nodeID, module)
			}
			fileCount, size, err := validateConfigFiles(map[Module]map[string]string{module: files})
			if err != nil {
				return fmt.Errorf("node %q: %w", nodeID, err)
			}
			count += fileCount
			total += size
		}
	}
	if count == 0 {
		return fmt.Errorf("at least one configuration file is required")
	}
	if total > 2*1024*1024 {
		return fmt.Errorf("configuration bundle exceeds 2 MiB")
	}
	return nil
}

func validateConfigFiles(files map[Module]map[string]string) (int, int, error) {
	count := 0
	total := 0
	for module, moduleFiles := range files {
		info, ok := modules[module]
		if !ok {
			return 0, 0, fmt.Errorf("unsupported module %q", module)
		}
		if len(moduleFiles) == 0 {
			return 0, 0, fmt.Errorf("module %q has no configuration files", module)
		}
		for name, content := range moduleFiles {
			if _, ok := info.files[name]; !ok {
				return 0, 0, fmt.Errorf("configuration file %q is not allowed for module %q", name, module)
			}
			count++
			total += len(content)
		}
	}
	return count, total, nil
}
