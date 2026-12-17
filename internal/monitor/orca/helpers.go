package orca

import (
	"fmt"
	"os"
	"path"
	"strings"
	"time"
)

// Stdio services can survive a completed turn. Require a recognized service,
// sleeping state, socket-backed stdio and unchanged process/CPU evidence.
func serviceKey(cmd string) bool {
	args := strings.Split(strings.TrimSuffix(cmd, "\x00"), "\x00")
	if len(args) < 2 {
		return false
	}
	// /proc command lines use Linux paths regardless of the test host.
	exe := path.Base(args[0])
	script := args[1]
	if exe == "uv" && len(args) == 6 && args[1] == "run" && args[2] == "--no-project" && args[3] == "--python" {
		script = args[5]
	} else if exe != "node" && !strings.HasPrefix(exe, "python3") {
		return false
	}
	if !path.IsAbs(script) || path.Clean(script) != script {
		return false
	}
	if exe != "node" {
		return strings.HasSuffix(script, "/mcp_servers/stdio.py")
	}
	return strings.HasSuffix(script, "/lark-mcp/dist/cli.js") ||
		(strings.Contains(script, "/lark-mcp/") && strings.HasSuffix(script, "/wrapper.mjs")) ||
		(strings.Contains(script, "/fastmcp-browser/") && strings.HasSuffix(script, "/launch.mjs")) ||
		(strings.Contains(script, "/web-access/") && strings.HasSuffix(script, "/server.js"))
}

func helperSample(pid int, depth int) string {
	if depth > 1 {
		return ""
	}
	root := fmt.Sprintf("/proc/%d/", pid)
	cmd, err := os.ReadFile(root + "cmdline")
	if err != nil || !serviceKey(string(cmd)) {
		return ""
	}
	for _, fd := range []string{"0", "1"} {
		target, err := os.Readlink(root + "fd/" + fd)
		if err != nil || !strings.HasPrefix(target, "socket:[") {
			return ""
		}
	}
	stat := procStat(pid, "node")
	if stat == nil && depth == 1 {
		name, _ := os.ReadFile(root + "comm")
		if strings.HasPrefix(string(name), "python3") {
			stat = procStat(pid, strings.TrimSpace(string(name)))
		}
	}
	if stat == nil {
		stat = procStat(pid, "uv")
	}
	if stat == nil || stat[0] != "S" {
		return ""
	}
	key := fmt.Sprint(pid, "/", stat[19], "/", stat[11], "/", stat[12])
	for _, child := range children(pid) {
		sub := helperSample(child, depth+1)
		if sub == "" {
			return ""
		}
		key += ":" + sub
	}
	return key
}

func idleHelpers(samples map[int]string) bool {
	if len(samples) == 0 {
		return true
	}
	time.Sleep(150 * time.Millisecond)
	for pid, s := range samples {
		if s == "" || helperSample(pid, 0) != s {
			return false
		}
	}
	return true
}
