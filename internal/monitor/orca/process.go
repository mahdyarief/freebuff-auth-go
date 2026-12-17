package orca

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/mahdyarief/freebuff-auth-go/internal/monitor"
)

// Only inspect sessions from the local run store. Never emit the environment.
func handle(pid int) string {
	env, err := os.ReadFile(fmt.Sprintf("/proc/%d/environ", pid))
	if err != nil {
		return ""
	}
	for _, field := range bytes.Split(env, []byte{0}) {
		if v, ok := bytes.CutPrefix(field, []byte("ORCA_TERMINAL_HANDLE=")); ok && validHandle.Match(v) {
			return string(v)
		}
	}
	return ""
}

func children(pid int) []int {
	files, _ := filepath.Glob(fmt.Sprintf("/proc/%d/task/*/children", pid))
	var out []int
	for _, f := range files {
		b, _ := os.ReadFile(f)
		for _, raw := range strings.Fields(string(b)) {
			if n, err := strconv.Atoi(raw); err == nil {
				out = append(out, n)
			}
		}
	}
	return out
}

func procStat(pid int, name string) []string {
	root := fmt.Sprintf("/proc/%d/", pid)
	comm, _ := os.ReadFile(root + "comm")
	if strings.TrimSpace(string(comm)) != name {
		return nil
	}
	data, _ := os.ReadFile(root + "stat")
	i := bytes.LastIndexByte(data, ')')
	if i < 0 {
		return nil
	}
	v := strings.Fields(string(data[i+1:]))
	if len(v) < 20 || v[0] == "Z" {
		return nil
	}
	return v
}

func identity(s monitor.Session) string {
	v := procStat(s.PID, "freebuff-auth")
	if v == nil || v[2] != v[5] || v[5] == "-1" || v[5] == "0" {
		return ""
	}
	dir, err := os.Readlink(fmt.Sprintf("/proc/%d/cwd", s.PID))
	if err != nil || monitor.Canonical(dir) != monitor.Canonical(s.CWD) {
		return ""
	}
	descendants := children(s.PID)
	for _, pid := range descendants {
		descendants = append(descendants, children(pid)...)
	}
	result := ""
	for _, pid := range descendants {
		if child := procStat(pid, "freebuff"); child != nil && child[2] == v[5] {
			if result != "" {
				return ""
			}
			result = fmt.Sprintf("%s/%d/%s", v[19], pid, child[19])
		}
	}
	return result
}
