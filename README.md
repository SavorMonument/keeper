# Keeper

Keeper is cluster manager/orchestrator for docker container ready web based applications.

## Minimum Requirements

- 2 nodes (1 primary, 1 secondary)
- 3 static IP addresses (1 for each node, 1 for VIP)
- installation machine with Ansible installed and access to each node via ssh

### Installation machine

- Ansible 2.19 or higher

### Cluster nodes

- Debian 12+ or Rocky 9+
- Python 3
- root account with ssh access
- 4GB RAM
- 2 CPU cores
- 1 static IP addresses
- 2 disks (1 for OS, 1 for storage)
- storage disk with at least 32GB of free space

## Installation Steps

1. Create configuration file `config.yml` based on `config.example.yml` and fill in the required values
2. ./scripts/install.sh full

## What can you run

Any web based application that runs in docker.

### Application definition

Create a git repository with one folder for each managed application. Each folder should contain a `docker-compose.yml` file.

The docker compose needs the following:

- the name of the project at the top: `name: project_x`
- one service named "web" that listens on port 8080

There should be no other exposed ports in the docker compose file, the cluster will manage ingress connections using an
nginx reverse proxy.
Any other services like databases, caches, etc. should be defined in the docker compose file and will run normally.

#### Persistent storage

For persistent storage, you should use named volumes declared as **external**. Any volume created as external will be
automatically created and replicated on all nodes.
You should not use other types of volumes (bind mounts, anonymous volumes) as they will not be replicated and will lead to data loss.

## Health checks

### Startup checks

- docker is installed and running
- docker-compose is installed
- storage disk is formatted and mounted
- drbd is installed and configured

### Periodic critical checks for master

- drbd status is primary
- drbd status is up to date
- services are running

### Periodic critical checks for slave

- drbd status is up to date

### Periodic critical checks for all

- connection to other nodes
- connection to "gateway" is working

### Periodic non-critical checks for all

- disk usage
- memory usage
- CPU usage

## Questions

- Can I write the project in English?

## TODOs

- Check and exclude non-external volumes
- Check and exclude port forwards by services
- Webhooks for git repo for services
- Notification service

### Cluster startup issue

- Decide what to do at cluster startup, concrete case:
  - services are started on a node
  - the cluster service restarts
  - the node is no longer primary after the restart
  - services are never stopped on the node and it thinks the are not started

#### Option 1

Serialize cluster state on disk and load on startup

Cons:

- Could load an outdated state by the time the system startup

#### Option 2

Check all services on startup and set the state accordingly

#### Option 3

Start the cluster in "Unknown" state and do the transition from "Unknown" to "Primary" or "Secondary" after the checks are done
All the actions are idempotent
