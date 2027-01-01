package manager

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"strings"
)

type RemoteRunner interface {
	Run(context.Context, Node, string, []byte) (string, error)
}

type OpenSSHRunner struct{}

func (OpenSSHRunner) Run(ctx context.Context, node Node, remoteCommand string, input []byte) (string, error) {
	args := []string{
		"-T",
		"-o", "BatchMode=yes",
		"-o", "StrictHostKeyChecking=yes",
		"-o", "ConnectTimeout=5",
		"-p", fmt.Sprint(node.Port),
	}
	if node.User != "" {
		args = append(args, "-l", node.User)
	}
	args = append(args, node.Host, remoteCommand)
	command := exec.CommandContext(ctx, "ssh", args...)
	command.Stdin = bytes.NewReader(input)
	output, err := command.CombinedOutput()
	if err != nil {
		message := strings.TrimSpace(string(output))
		if message == "" {
			message = err.Error()
		}
		return message, fmt.Errorf("ssh to node %s: %s", node.ID, message)
	}
	return strings.TrimSpace(string(output)), nil
}
