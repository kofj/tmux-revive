package agent

import (
	"os"
	"path/filepath"
	"strconv"
)

func processCwd(pid int) string {
	cwd, _ := os.Readlink(filepath.Join("/proc", strconv.Itoa(pid), "cwd"))
	return cwd
}
