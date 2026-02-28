import os
import sys
import yaml


def generate():
  inventory = {
      "nodes": {
          "hosts": {
          },
          "vars": {
              "drbd_resource_name": os.getenv("DRBD_RESOURCE_NAME", "r0"),
              "drbd_port": int(os.getenv("DRBD_PORT", 7789)),
              "drbd_device": os.getenv("DRBD_DEVICE", "/dev/drbd0"),
          }
      }
  }

  i = 0
  while True:
    name = os.getenv(f"NODE_{i}_NAME")
    ip = os.getenv(f"NODE_{i}_IP")
    user = os.getenv(f"NODE_{i}_SSH_USER", "root")
    drbd_disk = os.getenv(f"NODE_{i}_DRBD_DISK")

    if name and (not ip or not user or not drbd_disk):
      print((
          f"Error: NODE_{i}_IP, NODE_{i}_SSH_USER, and NODE_{i}_DRBD_DISK"
          f" environment variables are required for node {name}"
      ))
      sys.exit(1)

    if not name:
      break  # No more nodes defined, exit the loop

    inventory["nodes"]["hosts"][name] = {
        "ansible_host": ip,
        "ansible_user": user,
        "drbd_disk": drbd_disk,
        "is_primary": (i == 0)  # Designate the first node as the initial sync source
    }
    i += 1

  yaml.dump(inventory, sys.stdout, default_flow_style=False)


if __name__ == "__main__":
  generate()
