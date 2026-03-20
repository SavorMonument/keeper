// Package drbd provides functions to manage DRBD resources.
package drbd

import (
	"fmt"
	"log/slog"
	"os/exec"
	"regexp"
	"strings"
)

type DRBDStatus struct {
	Resource  string
	Role      string
	DiskState string
}

type DrbdService struct{}

func (d *DrbdService) UpResource(resource string) error {
	cmd := exec.Command("drbdadm", "up", resource)
	if out, err := cmd.CombinedOutput(); err != nil {
		outStr := string(out)
		lowerOut := strings.ToLower(outStr)
		if strings.Contains(lowerOut, "minor or volume exists already") {
			return nil
		}
		return fmt.Errorf("failed to bring up drbd resource: %w, output: %s", err, outStr)
	}
	return nil
}

func (d *DrbdService) GetStatus(resource string) (*DRBDStatus, error) {
	out, err := exec.Command("drbdadm", "status", resource).Output()
	if err != nil {
		return nil, fmt.Errorf("failed to get status: %w", err)
	}

	slog.Debug("DRBD status output", "output", string(out))
	re := regexp.MustCompile(`(?s)` + resource + ` role:(Primary|Secondary|Unknown)\n.*disk:(.+?)\n.*`)
	matches := re.FindStringSubmatch(string(out))
	if len(matches) < 3 {
		return nil, fmt.Errorf("unexpected status format: %s", string(out))
	}

	slog.Debug("Parsed DRBD status", "role", matches[1], "diskState", matches[2])

	return &DRBDStatus{
		Resource:  resource,
		Role:      matches[1],
		DiskState: matches[2],
	}, nil
}

func (d *DrbdService) PromoteToPrimary(resource string) error {
	cmd := exec.Command("drbdadm", "primary", resource)
	if out, err := cmd.CombinedOutput(); err != nil {
		outStr := string(out)
		return fmt.Errorf("failed to promote to primary: %w, output: %s", err, outStr)
	}
	return nil
}

// func Mount(resource, devPath, mountPoint string) error {
// 	cmd := exec.Command("mount", devPath, mountPoint)
// 	if out, err := cmd.CombinedOutput(); err != nil {
// 		outStr := string(out)
// 		return fmt.Errorf("failed to mount: %w, output: %s", err, outStr)
// 	}
// 	return nil
// }
//
// func Unmount(mountPoint string) error {
// 	cmd := exec.Command("umount", mountPoint)
// 	if out, err := cmd.CombinedOutput(); err != nil {
// 		outStr := string(out)
// 		return fmt.Errorf("failed to unmount: %w, output: %s", err, outStr)
// 	}
// 	return nil
// }

func (d *DrbdService) DemoteToSecondary(resource string) error {
	cmd := exec.Command("drbdadm", "secondary", resource)
	if out, err := cmd.CombinedOutput(); err != nil {
		outStr := string(out)
		return fmt.Errorf("failed to demote to secondary: %w, output: %s", err, outStr)
	}
	return nil
}
