#!/bin/bash

SCRIPT_DIR="$( cd "$( dirname "${BASH_SOURCE[0]}" )" && pwd )"
REPO_DIR="${SCRIPT_DIR}/.."
DEPLOYMENT_DIR=deployments/node
NODE_ARCHITECTURE="amd64"

generate_invetory_file() {
  python3 "${SCRIPT_DIR}/generate_inventory.py" > "${DEPLOYMENT_DIR}/inventory.yml"
  if [ $? -ne 0 ]; then
    echo "Failed to generate inventory file"
    exit 1
  fi
}

generate_ca_cert() {
  local CERTS_DIR="${REPO_DIR}/certs"
  local CA_KEY="${CERTS_DIR}/ca.key"
  local CA_CERT="${CERTS_DIR}/ca.crt"

  if [ -f "${CA_KEY}" ] && [ -f "${CA_CERT}" ]; then
    echo "CA certificate already exists, skipping generation."
    return 0
  fi

  echo "Generating CA certificate..."
  mkdir -p "${CERTS_DIR}"

  openssl genrsa -out "${CA_KEY}" 4096
  if [ $? -ne 0 ]; then
    echo "Failed to generate CA private key"
    exit 1
  fi

  openssl req -new -x509 -days 3650 -key "${CA_KEY}" -out "${CA_CERT}" \
    -subj "/CN=Keeper CA/O=Keeper/C=RO"
  if [ $? -ne 0 ]; then
    echo "Failed to generate CA certificate"
    exit 1
  fi

  echo "CA certificate generated: ${CA_CERT}"
}

prep_os() {
  ansible-playbook\
    -i "${DEPLOYMENT_DIR}/inventory.yml"\
    "${DEPLOYMENT_DIR}/prep_playbook.yml"
}

build_go() {
	 echo "Building keeper binaries..."
	 mkdir -p "${REPO_DIR}/bin"
	 GOOS=linux GOARCH=${NODE_ARCHITECTURE} go build \
	   -o "${REPO_DIR}/bin/keeper" \
	   "${REPO_DIR}/cmd/keeper"
	 if [ $? -ne 0 ]; then
	   echo "Failed to build keeper binary"
	   exit 1
	 fi

	 GOOS=linux GOARCH=${NODE_ARCHITECTURE} go build \
	   -o "${REPO_DIR}/bin/keepertui" \
	   "${REPO_DIR}/cmd/keepertui"
	 if [ $? -ne 0 ]; then
	   echo "Failed to build keepertui binary"
	   exit 1
	 fi

	 echo "Build complete: bin/keeper and bin/keeperadm bin/keepertui"
}

deploy_keeper() {
  ansible-playbook \
    -i "${DEPLOYMENT_DIR}/inventory.yml" \
    "${DEPLOYMENT_DIR}/deploy_playbook.yml"
}

if [ "$1" == "full" ]; then
  generate_invetory_file
  generate_ca_cert
  prep_os
  build_go
  deploy_keeper
elif [ "$1" == "deploy" ]; then
  generate_invetory_file
  build_go
  deploy_keeper
elif [ "$1" == "deploy_fast" ]; then
  build_go
  IPS=$(sed -n '/nodes:/,$p' config.yml | grep -oE '[0-9]{1,3}(\.[0-9]{1,3}){3}')
  deploy_one_node() {
    local ip=$1
    ssh root@$ip "systemctl stop keeper"
    scp "${SCRIPT_DIR}/../config.yml" root@$ip:/opt/keeper/
    scp "${SCRIPT_DIR}/../bin/keeper" root@$ip:/opt/keeper/
    scp "${SCRIPT_DIR}/../bin/keepertui" root@$ip:/usr/bin/keepertui
    ssh root@$ip "chmod +x /opt/keeper"
    ssh root@$ip "chmod +x /usr/bin/keepertui"
    ssh root@$ip "systemctl start keeper"
  }

  for ip in $IPS; do
    deploy_one_node $ip &
  done
  wait
  echo "Deployment to all nodes completed."
elif [ "$1" == "restart_all" ]; then
  IPS=$(sed -n '/nodes:/,$p' config.yml | grep -oE '[0-9]{1,3}(\.[0-9]{1,3}){3}')
  for ip in $IPS; do
    ssh root@$ip "systemctl restart keeper" &
  done
elif [ "$1" == "stop" ]; then
  IPS=$(sed -n '/nodes:/,$p' config.yml | grep -oE '[0-9]{1,3}(\.[0-9]{1,3}){3}')
  for ip in $IPS; do
    ssh root@$ip "systemctl stop keeper" &
  done
elif [ "$1" == "build" ]; then
  build_go
elif [ "$1" == "test" ]; then
   go test -count=1 "${SCRIPT_DIR}/../internal/cluster/..."
else 
  echo "Usage: $0 full|deploy|deploy_fast|restart_all|stop|build|test

  full - Run the entire installation process (generate inventory, CA cert, prep OS, build Go binaries, deploy)
  deploy - Generate inventory, build Go binaries, and deploy to nodes
  deploy_fast - Only build Go binaries and deploy to nodes through ssh (fastest method for iterative development)
  restart_all - Restart keeper service on all nodes
  stop - Stop keeper daemon on all nodes
  build - Build the Go binaries without deploying
  test - Run unittests
  "
fi
