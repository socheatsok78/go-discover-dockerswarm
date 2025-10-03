# About
A `dockerswarm` provider for https://github.com/hashicorp/go-discover

```
Docker Swarm:

    provider:          "dockerswarm"
    host:              "tcp://host:port" or "unix:///path/to/socket" (defaults to "unix:///var/run/docker.sock").

    type:              "node"
    role:              "manager" or "worker" (defaults to "").
    label:             Label selector value to filter nodes.

    type:              "service"
    namespace:         Namespace to search for services (defaults to "default").
    name:              Service name to search for.
    label:             Label selector value to filter services.
    network:           Network selector value to filter services
    external_network:  "true" if service external network should be used.
    host_network:      "true" if service host IP and ports should be used.

    The host endpoint will be searched in the following locations:

      1. Use path from "host" argument option if provided.
      2. Use DOCKER_HOST environment variable if set.
      3. Use "unix:///var/run/docker.sock" by default.

    Note that if "external_network" is set to false (default), then the network name
    will be prefixed with the namespace name and an underscore. For example, if
    the namespace is "production" and the network is "frontend", then the network
    name used to filter services will be "production_frontend".

    Note that if "host_network" is set to true, then only service that have
    a HostIP available will be selected.
```
