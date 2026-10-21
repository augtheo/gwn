package cmd

import "runtime/debug"

// Set at build time: -ldflags "-X github.com/augtheo/gwn/cmd.version=v0.1.0"
var version string

func resolveVersion() string {
	if version != "" {
		return version
	}
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
		return info.Main.Version
	}
	return "dev"
}

func init() {
	rootCmd.Version = resolveVersion()
}
