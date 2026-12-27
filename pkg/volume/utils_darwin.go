package volume

import (
	"fmt"
	"os/exec"
	"path"
	"strings"
)

func (_ fsMounter) Mount(source string, target string, fstype string, data string) error {
	cmd := exec.Command("mount", "-t", fstype, "-o", data, source, target)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("error mounting: %s\ncommand output: %s", err, out)
	}

	return nil
}

func (_ fsMounter) Unmount(target string) error {
	cmd := exec.Command("umount", target)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("error mounting: %s\ncommand output: %s", err, out)
	}

	return nil
}

func (_ fsMounter) IsMounted(target string) (bool, error) {
	cmd := exec.Command("mount")
	out, err := cmd.CombinedOutput()
	if err != nil {
		return false, fmt.Errorf("error checking mounts: %s\ncommand output: %s", err, out)
	}

	cleanTarget := path.Clean(target)
	for _, line := range strings.Split(string(out), "\n") {
		if strings.Contains(line, " on "+cleanTarget+" (") {
			return true, nil
		}
	}

	return false, nil
}
