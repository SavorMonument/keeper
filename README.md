# Keeper

Keeper is cluster manager orchestrator for docker container based applications.

## Minimum Requirements

### Installation node

- Ansible 2.19 or higher

### Managed nodes

- Debian 12+/
- Python 3
- User account with ssh access
- 4GB RAM
- 2 CPU cores
- 1 static IP addresses
- 2 disks (1 for OS, 1 for storage)
- Storage disk with at least 100GB of free space unmounted
- SSH access to each node with sudo privileges

### Cluster

- 1 static IP address

## Dev Steps

1. Connect to each node
2. Install requirements
3. Check minimum requirements
4. Format and mount storage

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

### Web application flow

- Deployment node creates CA certificate in bash
- Ansible copies certificate to each node

- DockerService creates nginx configs
  - Create the nginx network at start
  - Attach the nginx network to each service ?? Which one???
  - Create nginx config from template deploy if missing
  - Create generate and deploy certificates for each service
  - Create nginx site config for each service from template and deploy if missing/changed
  - All projects will require one service named 'web' and to be hosted on port 8080


- DockerService creates a certificate for each service 
