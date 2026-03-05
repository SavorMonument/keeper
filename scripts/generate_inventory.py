import sys
import yaml

import typing as t


def generate(config: dict[str, t.Any]):
  inventory = {
      "nodes": {
          "hosts": {},
          "vars": {
              "drbd_resource_name": config["drbd"]["resource_name"],
              "drbd_port": config["drbd"]["port"],
              "drbd_device": config["drbd"]["device"],
              "deploy_location": config["deploy_location"],
          },
      }
  }

  nodes = t.cast(list[dict[str, t.Any]], config.get("nodes", []))
  for idx, node in enumerate(nodes):
    inventory["nodes"]["hosts"][node["name"]] = {
        "id": idx + 1,  # DRBD IDs start from 1
        "ansible_host": node.get("ip"),
        "ansible_user": node.get("ssh_user", "root"),
        "drbd_disk": node.get("drbd_disk"),
        "is_primary": (
            idx == 0
        ),  # Designate the first node as the initial sync source
    }

  yaml.dump(inventory, sys.stdout, default_flow_style=False)


if __name__ == "__main__":
  with open("./config.yml", "r") as file:
    config = t.cast(dict[str, t.Any], yaml.safe_load(file))
  generate(config)
