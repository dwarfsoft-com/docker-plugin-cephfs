package volume

import (
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

const (
	snapshotModeNone  = ""
	snapshotModeSnap  = "snap"
	snapshotModeClone = "clone"

	defaultCloneTimeout = 60 * time.Second
	clonePollInterval   = 500 * time.Millisecond
)

type CephCLI interface {
	CreateSnapshot(cluster, clientName, keyring, fsName, subvol, group, snapName string) error
	DeleteSnapshot(cluster, clientName, keyring, fsName, subvol, group, snapName string) error
	CloneSnapshot(cluster, clientName, keyring, fsName, subvol, group, snapName, cloneName, targetGroup string) error
	WaitCloneComplete(cluster, clientName, keyring, fsName, cloneName, targetGroup string, timeout time.Duration) error
	GetSubvolumePath(cluster, clientName, keyring, fsName, subvol, group string) (string, error)
	DeleteSubvolume(cluster, clientName, keyring, fsName, subvol, group string) error
}

type execCephCLI struct{}

func cephAuthArgs(cluster, clientName, keyring string) []string {
	var args []string
	if cluster != "" {
		args = append(args, "--cluster", cluster)
	}
	if clientName != "" {
		if !strings.HasPrefix(clientName, "client.") {
			clientName = "client." + clientName
		}
		args = append(args, "--name", clientName)
	}
	if keyring != "" {
		args = append(args, "--keyring", keyring)
	}
	return args
}

func runCephCommand(args ...string) ([]byte, error) {
	cmd := exec.Command("ceph", args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return out, fmt.Errorf("ceph %s failed: %s (output: %s)", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return out, nil
}

func (c execCephCLI) CreateSnapshot(cluster, clientName, keyring, fsName, subvol, group, snapName string) error {
	args := cephAuthArgs(cluster, clientName, keyring)
	args = append(args, "fs", "subvolume", "snapshot", "create", fsName, subvol, snapName)
	if group != "" {
		args = append(args, "--group_name", group)
	}
	_, err := runCephCommand(args...)
	return err
}

func (c execCephCLI) DeleteSnapshot(cluster, clientName, keyring, fsName, subvol, group, snapName string) error {
	args := cephAuthArgs(cluster, clientName, keyring)
	args = append(args, "fs", "subvolume", "snapshot", "rm", fsName, subvol, snapName)
	if group != "" {
		args = append(args, "--group_name", group)
	}
	_, err := runCephCommand(args...)
	return err
}

func (c execCephCLI) CloneSnapshot(cluster, clientName, keyring, fsName, subvol, group, snapName, cloneName, targetGroup string) error {
	args := cephAuthArgs(cluster, clientName, keyring)
	args = append(args, "fs", "subvolume", "snapshot", "clone", fsName, subvol, snapName, cloneName)
	if group != "" {
		args = append(args, "--group_name", group)
	}
	if targetGroup != "" {
		args = append(args, "--target_group_name", targetGroup)
	}
	_, err := runCephCommand(args...)
	return err
}

type cephCloneStatusResponse struct {
	Status struct {
		State   string `json:"state"`
		Failure struct {
			Errno  string `json:"errno"`
			ErrStr string `json:"error_msg"`
		} `json:"failure"`
	} `json:"status"`
}

func (c execCephCLI) WaitCloneComplete(cluster, clientName, keyring, fsName, cloneName, targetGroup string, timeout time.Duration) error {
	if timeout <= 0 {
		timeout = defaultCloneTimeout
	}
	deadline := time.Now().Add(timeout)

	args := cephAuthArgs(cluster, clientName, keyring)
	args = append(args, "fs", "clone", "status", fsName, cloneName)
	if targetGroup != "" {
		args = append(args, "--group_name", targetGroup)
	}
	args = append(args, "--format", "json")

	for {
		out, err := runCephCommand(args...)
		if err != nil {
			return err
		}

		var resp cephCloneStatusResponse
		if err := json.Unmarshal(out, &resp); err != nil {
			return fmt.Errorf("could not parse clone status JSON: %s", err)
		}

		switch strings.ToLower(resp.Status.State) {
		case "complete":
			return nil
		case "failed", "canceled":
			return fmt.Errorf("clone %s %s: %s %s", cloneName, resp.Status.State, resp.Status.Failure.Errno, resp.Status.Failure.ErrStr)
		}

		if time.Now().After(deadline) {
			return fmt.Errorf("timed out waiting for clone %s to complete (last state: %s)", cloneName, resp.Status.State)
		}

		time.Sleep(clonePollInterval)
	}
}

func (c execCephCLI) GetSubvolumePath(cluster, clientName, keyring, fsName, subvol, group string) (string, error) {
	args := cephAuthArgs(cluster, clientName, keyring)
	args = append(args, "fs", "subvolume", "getpath", fsName, subvol)
	if group != "" {
		args = append(args, "--group_name", group)
	}
	out, err := runCephCommand(args...)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func (c execCephCLI) DeleteSubvolume(cluster, clientName, keyring, fsName, subvol, group string) error {
	args := cephAuthArgs(cluster, clientName, keyring)
	args = append(args, "fs", "subvolume", "rm", fsName, subvol, "--force")
	if group != "" {
		args = append(args, "--group_name", group)
	}
	_, err := runCephCommand(args...)
	return err
}

func parseSubvolumeFromPath(remotePath string) (group, subvol string) {
	trimmed := strings.Trim(remotePath, "/")
	parts := strings.Split(trimmed, "/")
	if len(parts) >= 3 && parts[0] == "volumes" {
		if parts[1] != "_nogroup" {
			group = parts[1]
		}
		subvol = parts[2]
	}
	return group, subvol
}

func extractMDSNamespace(mountOpts string) string {
	for _, opt := range strings.Split(mountOpts, ",") {
		opt = strings.TrimSpace(opt)
		if strings.HasPrefix(opt, "mds_namespace=") {
			return strings.TrimPrefix(opt, "mds_namespace=")
		}
	}
	return ""
}
