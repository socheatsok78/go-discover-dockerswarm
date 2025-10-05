// Package dockerswarm provides service discovery for Docker Service.
package dockerswarm

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"time"

	"github.com/docker/docker/api/types"
	"github.com/docker/docker/api/types/filters"
	"github.com/docker/docker/api/types/swarm"
	"github.com/docker/docker/client"
)

type Provider struct{}

func (p *Provider) Help() string {
	return `Docker Swarm:

    provider:          "dockerswarm"
    host:              "tcp://host:port" or "unix:///path/to/socket" (defaults to "unix:///var/run/docker.sock").

    type:              "node"
    role:              "manager" or "worker" (defaults to "").
    label:             Label selector value to filter nodes.

    type:              "service"
    namespace:         Namespace to search for services (defaults to "default").
    service:           Service name to search for.
    label:             Label selector value to filter services.
    network:           Network selector value to filter services
    external_network:  "true" if service external network should be used.
    host_network:      "true" if service host IP and ports should be used.

    The host endpoint will be searched in the following locations:

      1. Use path from "host" argument option if provided.
      2. Use DOCKER_HOST environment variable if set.
      3. Use "unix:///var/run/docker.sock" by default.

    Note that either "service" or "label" is required when "type" is set to "service".
    The "service" and "label" options are mutually exclusive.

    Note that if "external_network" is set to false (default), then the network name
    will be prefixed with the namespace name and an underscore. For example, if
    the namespace is "production" and the network is "frontend", then the network
    name used to filter services will be "production_frontend".

    Note that if "host_network" is set to true, then only service that have
    a HostIP available will be selected.
`
}

func (p *Provider) Addrs(args map[string]string, l *log.Logger) ([]string, error) {
	if args["provider"] != "dockerswarm" {
		return nil, fmt.Errorf("discover-dockerswarm: invalid provider " + args["provider"])
	}

	host := args["host"]
	if host == "" {
		host = "unix:///var/run/docker.sock"
	}

	hostURL, err := url.Parse(host)
	if err != nil {
		return nil, fmt.Errorf("discover-dockerswarm: invalid host URL %q: %s", host, err)
	}

	opts := []client.Opt{
		client.WithHost(host),
		client.WithHostFromEnv(),
		client.WithAPIVersionNegotiation(),
	}

	// There are other protocols than HTTP supported by the Docker daemon, like
	// unix, which are not supported by the HTTP client. Passing HTTP client
	// options to the Docker client makes those non-HTTP requests fail.
	if hostURL.Scheme == "http" || hostURL.Scheme == "https" {
		opts = append(opts,
			client.WithHTTPClient(&http.Client{
				Timeout: time.Duration(30) * time.Second,
			}),
			client.WithScheme(hostURL.Scheme),
		)
	}

	cli, err := client.NewClientWithOpts(opts...)
	if err != nil {
		return nil, fmt.Errorf("discover-dockerswarm: %s", err)
	}
	defer cli.Close()

	discoverType := args["type"]

	switch discoverType {
	case "node":
		return NodeAddrs(cli, args, l)
	case "service":
		return ServiceAddrs(cli, args, l)
	default:
		return nil, fmt.Errorf("discover-dockerswarm: invalid type %q", discoverType)
	}
}

func NodeAddrs(cli *client.Client, args map[string]string, l *log.Logger) ([]string, error) {
	ctx := context.Background()

	filterArgs := filters.NewArgs()

	role := args["role"]
	if role != "" {
		filterArgs.Add("role", role)
	}

	label := args["label"]
	if label != "" {
		filterArgs.Add("node.label", label)
	}

	nodes, err := cli.NodeList(ctx, types.NodeListOptions{
		Filters: filterArgs,
	})
	if err != nil {
		return nil, fmt.Errorf("discover-dockerswarm: %s", err)
	}

	var addrs []string

	for _, node := range nodes {
		if node.Status.State != swarm.NodeStateReady {
			l.Printf("[DEBUG] discover-dockerswarm: ignoring node %q, not ready state", node.Description.Hostname)
			continue
		}
		if node.Spec.Availability != swarm.NodeAvailabilityActive {
			l.Printf("[DEBUG] discover-dockerswarm: ignoring node %q, not active availability", node.Description.Hostname)
			continue
		}
		addrs = append(addrs, node.Status.Addr)
	}

	return addrs, nil
}

func ServiceAddrs(cli *client.Client, args map[string]string, l *log.Logger) ([]string, error) {
	ctx := context.Background()

	filterArgs := filters.NewArgs()

	namespace := args["namespace"]
	if namespace == "" {
		l.Printf("[DEBUG] discover-dockerswarm: namespace not set, using default namespace")
		namespace = "default"
	}

	service := args["service"]
	if service != "" {
		service = fmt.Sprintf("%s_%s", namespace, service)
		filterArgs.Add("service", service)
	}

	// The service service or label is mutually exclusive.
	// If both are set, return an error.

	label := args["label"]
	if label != "" {
		filterArgs.Add("label", label)
	}

	if service == "" && label == "" {
		return nil, fmt.Errorf("discover-dockerswarm: either \"service\" name or \"label\" is required")
	}
	if service != "" && label != "" {
		return nil, fmt.Errorf("discover-dockerswarm: mutually exclusive options: service and label")
	}

	// List all tasks in the Docker Swarm's services.
	tasks, err := cli.TaskList(ctx, types.TaskListOptions{
		Filters: filterArgs,
	})
	if err != nil {
		return nil, fmt.Errorf("discover-dockerswarm: %s", err)
	}

	return TaskAddrs(cli, tasks, args, l)
}

func TaskAddrs(cli *client.Client, tasks []swarm.Task, args map[string]string, l *log.Logger) ([]string, error) {
	hostNetwork := false
	if v := args["host_network"]; v != "" {
		var err error
		hostNetwork, err = strconv.ParseBool(v)
		if err != nil {
			return nil, fmt.Errorf("discover-k8s: host_network must be boolean value: %s", err)
		}
	}

	externalNetwork := false
	if v := args["external_network"]; v != "" {
		var err error
		externalNetwork, err = strconv.ParseBool(v)
		if err != nil {
			return nil, fmt.Errorf("discover-k8s: host_network must be boolean value: %s", err)
		}
	}

	networkSelector := args["network"]
	if hostNetwork && networkSelector != "" {
		return nil, fmt.Errorf("discover-dockerswarm: mutually exclusive options: network and host_network")
	}

	var addrs []string

	for _, task := range tasks {
		// If host_network is true, use the node IP address.
		if hostNetwork {
			node, _, err := cli.NodeInspectWithRaw(context.Background(), task.NodeID)
			if err != nil {
				l.Printf("[DEBUG] discover-dockerswarm: ignoring task %q, cannot inspect node %q: %s", task.ID, task.NodeID, err)
				continue
			}
			if slices.Contains(addrs, node.Status.Addr) {
				continue
			}
			addrs = append(addrs, node.Status.Addr)
			continue
		}

		// Use the service network IP address.
		if networkSelector == "" {
			l.Printf("[DEBUG] discover-dockerswarm: using default network")
			networkSelector = "default"
		}

		if !externalNetwork {
			namespace := task.Spec.ContainerSpec.Labels["com.docker.stack.namespace"]
			networkSelector = fmt.Sprintf("%s_%s", namespace, networkSelector)
		}

		if task.Status.State != swarm.TaskStateRunning {
			l.Printf("[DEBUG] discover-dockerswarm: ignoring task %q, not running state", task.ID)
			continue
		}

		if task.NetworksAttachments == nil {
			l.Printf("[DEBUG] discover-dockerswarm: ignoring task %q, no network attachments", task.ID)
			continue
		}

		// Use the overlay network IP address.
		for _, network := range task.NetworksAttachments {
			if network.Network.DriverState.Name != "overlay" {
				l.Printf("[DEBUG] discover-dockerswarm: ignoring task %q, network %q not an overlay network", task.ID, network.Network.Spec.Name)
				continue
			}
			if network.Network.Spec.Name == networkSelector {
				for _, addr := range network.Addresses {
					if addr == "" {
						l.Printf("[DEBUG] discover-dockerswarm: ignoring task %q, network %q has no address", task.ID, network.Network.Spec.Name)
						continue
					}

					addr = addr[:len(addr)-3] // Remove the subnet mask.
					if slices.Contains(addrs, addr) {
						continue
					}
					addrs = append(addrs, addr)
				}
			}
		}
	}

	return addrs, nil
}
