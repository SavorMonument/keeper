// Package drbd provides functions to manage DRBD resources.
package drbd

import (
	"fmt"
	"os/exec"
	"regexp"
)

type DRBDStatus struct {
	Resource  string
	Role      string
	DiskState string
}

func GetStatus(resource string) (*DRBDStatus, error) {
	out, err := exec.Command("drbdadm", "status", resource).Output()
	if err != nil {
		return nil, fmt.Errorf("failed to get status: %w", err)
	}

	re := regexp.MustCompile(`(?s)` + resource + ` role:(Primary|Secondary|Unknown)\n.*disk:(.+?)\n.*`)
	matches := re.FindStringSubmatch(string(out))
	if len(matches) < 3 {
		return nil, fmt.Errorf("unexpected status format: %s", string(out))
	}

	return &DRBDStatus{
		Resource:  resource,
		Role:      matches[1],
		DiskState: matches[2],
	}, nil
}

func PromotePrimary(resource string) error {
	status, err := GetStatus(resource)
	if err != nil {
		return fmt.Errorf("failed to get DRBD status: %w", err)
	}

	if status.DiskState != "UpToDate" {
		return fmt.Errorf("cannot promote: disk state is not UpToDate (current: %s)", status.DiskState)
	}

	cmd := exec.Command("drbdadm", "primary", resource)
	if out, err := cmd.CombinedOutput(); err != nil {
		outStr := string(out)
		return fmt.Errorf("failed to promote to primary: %w, output: %s", err, outStr)
	}
	return nil
}

func Mount(resource, devPath, mountPoint string) error {
	cmd := exec.Command("mount", devPath, mountPoint)
	if out, err := cmd.CombinedOutput(); err != nil {
		outStr := string(out)
		return fmt.Errorf("failed to mount: %w, output: %s", err, outStr)
	}
	return nil
}

func Unmount(mountPoint string) error {
	cmd := exec.Command("umount", mountPoint)
	if out, err := cmd.CombinedOutput(); err != nil {
		outStr := string(out)
		return fmt.Errorf("failed to unmount: %w, output: %s", err, outStr)
	}
	return nil
}

func DemoteSecondary(resource string) error {
	cmd := exec.Command("drbdadm", "secondary", resource)
	if out, err := cmd.CombinedOutput(); err != nil {
		outStr := string(out)
		return fmt.Errorf("failed to demote to secondary: %w, output: %s", err, outStr)
	}
	return nil
}
