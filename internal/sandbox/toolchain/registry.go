package toolchain

import (
	"context"
	"path/filepath"
)

var Registry = map[string]Spec{
	"rust": {
		Name:  		 "rust",
		Probe:		 "cargo",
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
	"node": {
		Name:  		 "node",
		Probe:		 "node",
		BinDirs: 	 []string{"bin"},
		RootFromBin: twoUp,
		//
		Locate: func(ctx context.Context, bin string) (string, error) {
			p, err := askPath(ctx, askOpts{}, bin, "-p", "process.execPath")
			if err != nil {
				return "", err
			}
			return p, err
		},
		//
		Env: func(root, cache string) []string {
			return []string{
				"npm_config_cache=" + filepath.Join(cache, "npm"),
				"npm_config_offline=true",
				"npm_config_update_notifier=false",
			}
		},
	},
	"python": {
		Name:  		 "python",
		Probe:		 "python3",
		BinDirs: 	 []string{"bin"},
		RootFromBin: twoUp,
		//
		Locate: func(ctx context.Context, bin string) (string, error) {
			p, err := askPath(ctx, askOpts{}, bin, "-c", "import sys;print(sys.base_prefix)")
			if err != nil {
				return "", err
			}
			return p, err
		},
		//
		Env: func(root, cache string) []string {
			return []string{
				"PYTHONPYCACHEPREFIX=" + filepath.Join(cache, "pycache"),
				"PIP_CACHE_DIR=" + filepath.Join(cache, "pip"),
				"PIP_NO_INDEX=1",
				"PIP_DISABLE_PIP_VERSION_CHECK=1",
			}
		},
	},
}

