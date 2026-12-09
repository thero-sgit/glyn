package toolchain

import (
	j "jailit"
	"path/filepath"
	"slices"
	"strings"
)

func Resolve(s Spec, root, cache string) Resolved {
	r := Resolved{
		Name: s.Name,
	}

	if s.Mounts != nil {
		r.ReadOnly = s.Mounts(root)
	} else {
		r.ReadOnly = []string{root}
	}
	
	for _, d := range s.BinDirs {
		r.PathDirs = append(r.PathDirs, filepath.Join(root, d))
	}

	if s.Env != nil {
		r.Env = s.Env(root, cache)
	}

	return r
}

func Apply(pol *j.Policy, rs []Resolved) {
	var pathDirs []string
	for _, r := range rs {
		for _, ro := range r.ReadOnly {
			if !slices.Contains(pol.ReadOnly, ro) {
				pol.ReadOnly = append(pol.ReadOnly, ro)
			}
		}
		pol.Env = append(pol.Env, r.Env...)
		pathDirs = append(pathDirs, r.PathDirs...)
	}

	pol.Env = slices.DeleteFunc(
		pol.Env,
		func(e string) bool {
			return strings.HasPrefix(e, "PATH=")
		},
	)
	pathDirs = append(pathDirs, "/usr/bin", "/bin")
	pol.Env = append(pol.Env, "PATH="+strings.Join(pathDirs, ":"))
}