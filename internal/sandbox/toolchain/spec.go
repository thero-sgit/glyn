package toolchain

import "context"

type Spec struct {
	Name   		string
	Probe  		string
	BinDirs 	[]string
	RootFromBin func(realBin string) string
	Locate		func(ctx context.Context, bin string) (string, error)
	Mounts		func(root string) []string
	Event		func(root, cache string) []string
}

type Resolved struct {
	Name string
	System bool
	ReadOnly []string
	PathDirs []string
	Env		 []string
}