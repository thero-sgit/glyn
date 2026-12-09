package toolchain

import (
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
)

var managerPrefixes = []string{
	"/opt/homebrew", 
	"/home/linuxbrew/.linuxbrew",
}

func DefaultSystemPrefixes() []string {
	if runtime.GOOS == "darwin" {
		return []string{"/usr/", "/bin", "/sbin", "/System", "/Library"}
	}

	return []string{"/usr/", "/bin", "/sbin", "/lib", "/lib64", "/etc"}
}

func Detect(s Spec, cache string, systemPrefixes []string) (Resolved, bool) {
	var sys []string
	for _, prefix := range systemPrefixes {
		sys = append(sys, prefix, canonical(prefix))
	}

	bin, err := exec.LookPath(s.Probe)
	if err != nil {
		return Resolved{}, false
	}

	real, err := filepath.EvalSymlinks(bin)
	if err != nil {
		return Resolved{}, false
	}

	root := locateRoot(s, bin, real)
	if root == "" {
		return Resolved{}, false
	}

	if underAny(real, sys) || underAny(root, sys) {
		r := Resolved{
			Name: s.Name,
			System: true,
		}
		if s.Env != nil {
			r.Env = s.Env(root, cache)
		}
		return r, true
	}

	// -
	r := Resolve(s, root, cache)
	r.ReadOnly = existing(r.ReadOnly)

	for _, mp := range managerPrefixes {
		if c := canonical(mp); underAny(root, []string{c}) {
			r.ReadOnly = []string{c}
			break
		}
	}
	
	return r, true
}

func DetectAll(cache string, systemPrefixes []string) []Resolved {
	keys := make([]string, 0, len(Registry))
	for key := range Registry {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	var out []Resolved
	for _, key := range keys {
		if r, ok := Detect(Registry[key], cache, systemPrefixes); ok {
			out = append(out, r)
		}
	}

	return out
}