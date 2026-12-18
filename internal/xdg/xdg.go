package xdg

import (
	"os"
	"path/filepath"
)

var (
	stateFallback  = filepath.Join(".local", "state")
	configFallback = ".config"
)

func StatePath(parts ...string) string {
	return resolve("XDG_STATE_HOME", stateFallback, parts)
}

func ConfigPath(parts ...string) string {
	return resolve("XDG_CONFIG_HOME", configFallback, parts)
}

func DefaultStatePath(parts ...string) string {
	return underHome(stateFallback, parts)
}

func DefaultConfigPath(parts ...string) string {
	return underHome(configFallback, parts)
}

func resolve(variable string, fallback string, parts []string) string {
	root := os.Getenv(variable)
	if !filepath.IsAbs(root) {
		return underHome(fallback, parts)
	}

	return filepath.Join(append([]string{root}, parts...)...)
}

func underHome(fallback string, parts []string) string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}

	return filepath.Join(append([]string{home, fallback}, parts...)...)
}
