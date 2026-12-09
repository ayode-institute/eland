// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package eland

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"
)

// MCPServerSpec is one MCP server Eland owns for its lifetime. The command
// states the server and its mode flags; Eland appends --listen and the port it
// allocates, so two Eland instances never contend for one address.
type MCPServerSpec struct {
	Name      string   `json:"name"`
	Command   []string `json:"command"`
	Dir       string   `json:"dir,omitempty"`
	Silo      string   `json:"silo,omitempty"`
	Partition string   `json:"partition,omitempty"`
	// ReadyPath is the path a readiness probe asks for; "/" by default.
	ReadyPath string `json:"readyPath,omitempty"`
}

// MCPServersConfig is the file --mcp-servers names.
type MCPServersConfig struct {
	Servers []MCPServerSpec `json:"servers"`
}

// MCPRegistryEntry is one running server as agents and launchers see it.
type MCPRegistryEntry struct {
	Name      string `json:"name"`
	URL       string `json:"url"`
	Transport string `json:"transport"`
	Silo      string `json:"silo,omitempty"`
	Partition string `json:"partition,omitempty"`
	PID       int    `json:"pid"`
	StartedAt string `json:"startedAt"`
	Health    string `json:"health"`
}

// MCPRegistry is the document each issue leaf carries as `@mcp`.
type MCPRegistry struct {
	Version   int                `json:"version"`
	Owner     string             `json:"owner"`
	UpdatedAt string             `json:"updatedAt"`
	Servers   []MCPRegistryEntry `json:"servers"`
}

type managedMCP struct {
	spec      MCPServerSpec
	command   *exec.Cmd
	done      chan error
	port      int
	startedAt time.Time
	health    string
}

// MCPServers owns the MCP servers one Eland instance starts. It never adopts a
// process it did not start: a second Eland starts its own set, on its own
// ports, and publishes its own registry to the leaves of the runs it serves.
type MCPServers struct {
	mu     sync.Mutex
	owned  []*managedMCP
	leaves map[string]bool
	owner  string
	logger *log.Logger
	now    func() time.Time
	client *http.Client
	writer SassabyRegistry
}

// StartMCPServers starts every server in configPath and waits for each to
// answer its readiness probe. A server that cannot start stops the whole set:
// a run admitted without the tools its plan requires would waste a review
// cycle.
func StartMCPServers(configPath, host string, logger *log.Logger) (*MCPServers, error) {
	data, err := os.ReadFile(configPath)
	if err != nil {
		return nil, fmt.Errorf("mcp servers: %w", err)
	}
	var config MCPServersConfig
	if err = json.Unmarshal(data, &config); err != nil {
		return nil, fmt.Errorf("mcp servers %s: %w", configPath, err)
	}
	if len(config.Servers) == 0 {
		return nil, fmt.Errorf("mcp servers %s declares none", configPath)
	}
	servers := &MCPServers{
		leaves: map[string]bool{},
		owner:  fmt.Sprintf("%s/%d", host, os.Getpid()),
		logger: logger,
		now:    time.Now,
		client: &http.Client{Timeout: 2 * time.Second},
	}
	for _, spec := range config.Servers {
		if err := servers.start(spec); err != nil {
			servers.Stop()
			return nil, err
		}
	}
	for _, server := range servers.owned {
		logger.Printf("eland: mcp %s on %s (pid %d)", server.spec.Name, servers.url(server), server.command.Process.Pid)
	}
	return servers, nil
}

func (servers *MCPServers) start(spec MCPServerSpec) error {
	if spec.Name == "" || len(spec.Command) == 0 {
		return fmt.Errorf("mcp server entry needs a name and a command")
	}
	port, err := freeLoopbackPort()
	if err != nil {
		return err
	}
	args := append(append([]string(nil), spec.Command[1:]...), "--listen", fmt.Sprintf("127.0.0.1:%d", port))
	command := exec.Command(spec.Command[0], args...)
	command.Dir = spec.Dir
	if spec.Dir != "" {
		// launch-tool requires the first PATH entry to be the checkout it is
		// invoked from, so a server started here resolves its tools exactly as
		// an operator standing in that checkout would.
		command.Env = append(os.Environ(), "PATH="+spec.Dir+":"+os.Getenv("PATH"))
	}
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	command.Stdout = os.Stderr
	command.Stderr = os.Stderr
	if err = command.Start(); err != nil {
		return fmt.Errorf("start mcp server %s: %w", spec.Name, err)
	}
	done := make(chan error, 1)
	go func() { done <- command.Wait() }()
	readyPath := spec.ReadyPath
	if readyPath == "" {
		readyPath = "/"
	}
	if err = servers.waitReady(done, port, readyPath); err != nil {
		_ = syscall.Kill(-command.Process.Pid, syscall.SIGTERM)
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			_ = syscall.Kill(-command.Process.Pid, syscall.SIGKILL)
		}
		return fmt.Errorf("mcp server %s did not become ready: %w", spec.Name, err)
	}
	servers.owned = append(servers.owned, &managedMCP{
		spec: spec, command: command, done: done, port: port, startedAt: servers.now().UTC(), health: "ready",
	})
	return nil
}

func (servers *MCPServers) waitReady(done <-chan error, port int, path string) error {
	deadline := time.NewTimer(mcpReadyTimeout)
	defer deadline.Stop()
	poll := time.NewTicker(100 * time.Millisecond)
	defer poll.Stop()
	for {
		select {
		case <-done:
			return fmt.Errorf("process exited")
		case <-deadline.C:
			return fmt.Errorf("readiness timed out")
		case <-poll.C:
			response, err := servers.client.Get(fmt.Sprintf("http://127.0.0.1:%d%s", port, path))
			if err == nil {
				response.Body.Close()
				if response.StatusCode == http.StatusOK {
					return nil
				}
			}
		}
	}
}

// mcpReadyTimeout bounds one server's startup. It is a variable so the
// failure-path test does not wait the production bound.
var mcpReadyTimeout = 30 * time.Second

func freeLoopbackPort() (int, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer listener.Close()
	return listener.Addr().(*net.TCPAddr).Port, nil
}

func (servers *MCPServers) url(server *managedMCP) string {
	return fmt.Sprintf("http://127.0.0.1:%d/mcp", server.port)
}

// Registry is the document this Eland would publish now.
func (servers *MCPServers) Registry() MCPRegistry {
	servers.mu.Lock()
	defer servers.mu.Unlock()
	return servers.registryLocked()
}

func (servers *MCPServers) registryLocked() MCPRegistry {
	registry := MCPRegistry{Version: 1, Owner: servers.owner, UpdatedAt: servers.now().UTC().Format(time.RFC3339Nano)}
	for _, server := range servers.owned {
		registry.Servers = append(registry.Servers, MCPRegistryEntry{
			Name: server.spec.Name, URL: servers.url(server), Transport: "http",
			Silo: server.spec.Silo, Partition: server.spec.Partition,
			PID: server.command.Process.Pid, StartedAt: server.startedAt.Format(time.RFC3339Nano),
			Health: server.health,
		})
	}
	return registry
}

// PublishTo writes the current registry to one issue leaf's `@mcp` snapshot
// and remembers the leaf for later health updates. Klipspringer reads that row
// when it builds each agent session's opencode config.
func (servers *MCPServers) PublishTo(leaf string) error {
	if servers == nil || leaf == "" {
		return nil
	}
	servers.mu.Lock()
	defer servers.mu.Unlock()
	servers.leaves[leaf] = true
	return servers.writer.PublishMCP(leaf, servers.registryLocked())
}

// RunHealth refreshes the registry and marks a server that stopped answering.
// A dead server is reported, not silently dropped: the run that needs it must
// stop rather than proceed without the tools its plan requires.
func (servers *MCPServers) RunHealth(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			servers.check(context.Background())
		}
	}
}

func (servers *MCPServers) check(ctx context.Context) {
	servers.mu.Lock()
	defer servers.mu.Unlock()
	for _, server := range servers.owned {
		response, err := servers.client.Get(fmt.Sprintf("http://127.0.0.1:%d/", server.port))
		if err != nil {
			server.health = "down"
			continue
		}
		response.Body.Close()
		if response.StatusCode == http.StatusOK {
			server.health = "ready"
		} else {
			server.health = "down"
		}
	}
	registry := servers.registryLocked()
	for leaf := range servers.leaves {
		if err := servers.writer.PublishMCP(leaf, registry); err != nil && servers.logger != nil {
			servers.logger.Printf("eland: publish mcp registry to %s: %v", leaf, err)
		}
	}
}

// Stop terminates every process group this Eland started and removes its
// registry from the leaves it served. Servers another Eland started are
// untouched by design.
func (servers *MCPServers) Stop() {
	if servers == nil {
		return
	}
	servers.mu.Lock()
	owned := servers.owned
	leaves := servers.leaves
	servers.owned = nil
	servers.leaves = map[string]bool{}
	servers.mu.Unlock()
	for _, server := range owned {
		if server.command.Process == nil {
			continue
		}
		_ = syscall.Kill(-server.command.Process.Pid, syscall.SIGTERM)
	}
	deadline := time.Now().Add(10 * time.Second)
	for _, server := range owned {
		if server.command.Process == nil {
			continue
		}
		select {
		case <-server.done:
			continue
		case <-time.After(time.Until(deadline)):
			_ = syscall.Kill(-server.command.Process.Pid, syscall.SIGKILL)
			<-server.done
			continue
		}
	}
	for leaf := range leaves {
		_ = servers.writer.RemoveMCP(leaf)
	}
}
