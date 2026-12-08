package toolchain

import "path/filepath"

var Registry = map[string]Spec{
	"rust": {
		Name:  		 "rust",
		Probe:		 "rust",
		BinDirs: 	 []string{"bin"},
		RootFromBin: twoUp,
		//
		Mounts: func(root string) []string {
			return []string{
				filepath.Join(root, "bin"),
				rustupHome(),
			}
		},
		//
		Env: func(root, cache string) []string {
			return []string{
				"CARGO_HOME=" + filepath.Join(cache, "cargo"),
				"RUSTUP_HOME=" + rustupHome(),
				"CARGO_NET_OFFLINE=true",
			}
		},
	},
	//
}

