#!/bin/bash

SCRIPT_DIR="$( cd "$( dirname "${BASH_SOURCE[0]}" )" && pwd )"
REPO_DIR="${SCRIPT_DIR}/.."
DEPLOYMENT_DIR=deployments/node

generate_invetory_file() {
  python3 "${SCRIPT_DIR}/generate_inventory.py" > "${DEPLOYMENT_DIR}/inventory.yml"
  if [ $? -ne 0 ]; then
    echo "Failed to generate inventory file"
    exit 1
  fi
}

prep_os() {
  ansible-playbook\
    -i "${DEPLOYMENT_DIR}/inventory.yml"\
    "${DEPLOYMENT_DIR}/prep_playbook.yml"\
    # --tags curent\
    # --ask-become-pass\
}

build_go() {
  echo "Building keeper binary..."
  mkdir -p "${REPO_DIR}/bin"
  GOOS=linux GOARCH=amd64 go build \
    -o "${REPO_DIR}/bin/keeper" \
    "${REPO_DIR}/cmd/keeper"
  if [ $? -ne 0 ]; then
    echo "Failed to build keeper binary"
    exit 1
  fi
  echo "Build complete: bin/keeper"
}

deploy_keeper() {
  ansible-playbook \
    -i "${DEPLOYMENT_DIR}/inventory.yml" \
    "${DEPLOYMENT_DIR}/deploy_playbook.yml"
}

if [ "$1" == "full" ]; then
  generate_invetory_file
  prep_os
  build_go
  deploy_keeper
elif [ "$1" == "deploy" ]; then
  generate_invetory_file
  build_go
  deploy_keeper
elif [ "$1" == "test" ]; then
   go test -count=1 "${SCRIPT_DIR}/../internal/cluster/..."
else 
  echo "Usage: $0 full|deploy|test"
fi
