package volume

import (
	"io/ioutil"
	"path/filepath"
	"strings"
	"syscall"
)

func (_ fsMounter) Mount(source string, target string, fstype string, data string) error {
	return syscall.Mount(source, target, fstype, 0, data)
}

func (_ fsMounter) Unmount(target string) error {
	return syscall.Unmount(target, 0)
}

func (_ fsMounter) IsMounted(target string) (bool, error) {
	data, err := ioutil.ReadFile("/proc/mounts")
	if err != nil {
		return false, err
	}

	cleanTarget := filepath.Clean(target)
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		mountPoint := strings.ReplaceAll(fields[1], `\040`, " ")
		if filepath.Clean(mountPoint) == cleanTarget {
			return true, nil
		}
	}

	return false, nil
}
