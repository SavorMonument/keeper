#!/bin/bash

SCRIPT_DIR="$( cd "$( dirname "${BASH_SOURCE[0]}" )" && pwd )"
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

if [ "$1" == "install" ]; then

  if [ ! -f "${SCRIPT_DIR}/../.env" ]; then
    echo "Error: .env file not found in the parent directory"
    echo "Please create a .env file with the necessary environment variables before running this script."
    exit 1
  fi

  set -a # Turn on auto-export
  source "${SCRIPT_DIR}/../.env"
  set +a # Turn off auto-export

  generate_invetory_file
  prep_os
else
  echo "Usage: $0 install"
fi
